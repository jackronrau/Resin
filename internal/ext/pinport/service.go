package pinport

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Resinat/Resin/internal/ext/extconfig"
	"github.com/Resinat/Resin/internal/ext/pinport/socks5"
	"github.com/Resinat/Resin/internal/ext/pinport/store"
	"github.com/google/uuid"
)

const preferredQueueSize = 64

// Service owns the listeners and publishes committed bindings for connection handlers.
type Service struct {
	opts        Options
	snapshot    Snapshot
	connector   Connector
	settings    atomic.Pointer[listenerSettings]
	unsubscribe func()

	// Mutations take mu before the snapshot lock. Listener shutdown always
	// runs outside mu, and connection handlers never acquire mu.
	mu           sync.Mutex
	listeners    map[int]*socks5.Listener
	listenErrors map[int]string
	closed       bool

	preferredMu      sync.RWMutex
	preferred        chan preferredWrite
	droppedPreferred atomic.Uint64
}

type preferredWrite struct {
	port    int
	id      string
	version uint64
	hash    string
}

// NewService constructs the service and starts its preference writer. The
// caller owns the database and must run store.Migrate before using the service.
func NewService(opts Options) (*Service, error) {
	if opts.DB == nil || opts.Config == nil || opts.Nodes == nil || opts.Dialer == nil {
		return nil, fmt.Errorf("%w: pinport requires a database, config, node source, and dialer", ErrInvalidArgument)
	}
	if opts.ListenHost == "" {
		opts.ListenHost = "0.0.0.0"
	}
	if opts.Logger == nil {
		opts.Logger = log.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	s := &Service{
		opts:         opts,
		listeners:    make(map[int]*socks5.Listener),
		listenErrors: make(map[int]string),
		preferred:    make(chan preferredWrite, preferredQueueSize),
	}
	s.connector = Connector{
		Snapshot:    &s.snapshot,
		Nodes:       opts.Nodes,
		Dialer:      opts.Dialer,
		Feedback:    opts.Feedback,
		OnPreferred: s.queuePreferred,
		Hooks:       ConnectorHooks{BeforeHandoff: opts.TestHooks.BeforeHandoff},
	}

	// Subscribe before reading the initial settings so a concurrent config
	// change cannot be missed. Serialize the reads and stores to keep them ordered.
	var configMu sync.Mutex
	refresh := func() error {
		configMu.Lock()
		defer configMu.Unlock()
		settings, err := readListenerSettings(opts.Config.Snapshot())
		if err == nil {
			s.settings.Store(settings)
		}
		return err
	}
	s.unsubscribe = opts.Config.Subscribe(func(_, _ *extconfig.Config) {
		if err := refresh(); err != nil {
			opts.Logger.Printf("pinport: refresh listener settings: %v", err)
		}
	})
	if err := refresh(); err != nil {
		if s.unsubscribe != nil {
			s.unsubscribe()
		}
		return nil, err
	}
	go s.writePreferences(s.preferred)
	return s, nil
}

// Load populates the routing snapshot and starts listeners for enabled rows.
func (s *Service) Load(ctx context.Context) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return net.ErrClosed
	}
	rows, err := store.List(ctx, s.opts.DB)
	if err != nil {
		listeners := s.detachAll()
		clear(s.listenErrors)
		s.snapshot.Replace(nil)
		s.mu.Unlock()
		s.closeListeners(listeners...)
		return fmt.Errorf("load pinned ports: %w", err)
	}

	var detached []*socks5.Listener
	bindings := make([]Binding, 0, len(rows))
	retained := make(map[int]*socks5.Listener)
	for _, row := range rows {
		bindings = append(bindings, bindingFromRow(row))
		current, _ := s.snapshot.Get(row.Port)
		if row.Enabled && current.ID == row.ID && s.listeners[row.Port] != nil {
			retained[row.Port] = s.listeners[row.Port]
		}
	}
	for port, listener := range s.listeners {
		if retained[port] == nil {
			detached = append(detached, listener)
		}
	}
	s.listeners = retained
	clear(s.listenErrors)
	s.snapshot.Replace(bindings)

	for _, row := range rows {
		if !row.Enabled || s.listeners[row.Port] != nil {
			continue
		}
		listener, err := s.listen(row.Port, row.ID)
		if err != nil {
			s.listenErrors[row.Port] = err.Error()
			s.opts.Logger.Printf("pinport: load listener on port %d: %v", row.Port, err)
			continue
		}
		s.listeners[row.Port] = listener
	}
	s.mu.Unlock()
	s.closeListeners(detached...)
	return nil
}

// Close stops the writer and force-closes the listeners. The database remains
// owned by the caller.
func (s *Service) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	listeners := s.detachAll()
	s.mu.Unlock()

	s.preferredMu.Lock()
	close(s.preferred)
	s.preferred = nil
	s.preferredMu.Unlock()

	if s.unsubscribe != nil {
		s.unsubscribe()
	}
	return s.closeListeners(listeners...)
}

// SnapshotBinding reads the published routing state for a port.
func (s *Service) SnapshotBinding(port int) (Binding, bool) {
	return s.snapshot.Get(port)
}

// PinnedPortsByIP returns the published port numbers for the requested IPs,
// including disabled bindings.
func (s *Service) PinnedPortsByIP(ips []netip.Addr) map[netip.Addr][]int {
	return s.snapshot.PortsByIP(ips)
}

func (s *Service) List(ctx context.Context) ([]PortInfo, error) {
	s.mu.Lock()
	rows, err := store.List(ctx, s.opts.DB)
	ports := make([]PortInfo, 0, len(rows))
	for _, row := range rows {
		ports = append(ports, s.portInfo(row))
	}
	s.mu.Unlock()

	if err != nil {
		return nil, err
	}
	for i := range ports {
		s.addStatus(&ports[i])
	}
	return ports, nil
}

func (s *Service) Get(ctx context.Context, id string) (PortInfo, error) {
	s.mu.Lock()
	row, err := store.Get(ctx, s.opts.DB, id)
	info := s.portInfo(row)
	s.mu.Unlock()

	if err != nil {
		return PortInfo{}, serviceStoreError(err)
	}
	s.addStatus(&info)
	return info, nil
}

func (s *Service) Create(ctx context.Context, req CreateRequest) (PortInfo, error) {
	ports, err := s.CreateMany(ctx, []CreateRequest{req})
	if err != nil {
		return PortInfo{}, err
	}
	return ports[0], nil
}

func (s *Service) CreateMany(ctx context.Context, requests []CreateRequest) ([]PortInfo, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, net.ErrClosed
	}

	settings := s.settings.Load()
	rows := make([]store.Row, 0, len(requests))
	bound := make([]*socks5.Listener, 0, len(requests))
	err := s.withBindingTx(ctx, func(q store.Querier) error {
		for _, req := range requests {
			row, listener, err := s.createRow(ctx, q, settings, req)
			bound = append(bound, listener)
			if err != nil {
				return err
			}
			rows = append(rows, row)
		}
		return nil
	}, func(pub Publisher) {
		for i, row := range rows {
			pub.Put(bindingFromRow(row))
			if row.Enabled {
				s.listeners[row.Port] = bound[i]
				bound[i] = nil
			}
		}
	})
	ports := make([]PortInfo, 0, len(rows))
	if err == nil {
		for _, row := range rows {
			ports = append(ports, s.portInfo(row))
		}
	}
	s.mu.Unlock()
	s.closeListeners(bound...)

	if err != nil {
		return nil, err
	}
	for i := range ports {
		s.addStatus(&ports[i])
	}
	return ports, nil
}

func (s *Service) createRow(ctx context.Context, q store.Querier, settings *listenerSettings, req CreateRequest) (store.Row, *socks5.Listener, error) {
	ip := req.IP.Unmap()
	if !ip.Is4() || req.Port < 0 || req.Port > 65535 {
		return store.Row{}, nil, fmt.Errorf("%w: expected an IPv4 address and port from 0 to 65535", ErrInvalidArgument)
	}
	if err := checkOccupancy(ctx, q, ip, "", req.ForceShared); err != nil {
		return store.Row{}, nil, err
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return store.Row{}, nil, err
	}
	now := s.opts.Now().UnixNano()
	row := store.Row{
		ID: id.String(), Port: req.Port, IP: ip, Label: req.Label, ForceShared: req.ForceShared,
		Enabled: req.Enabled == nil || *req.Enabled, CreatedAtNS: now, UpdatedAtNS: now,
		SwitchHistory: []store.SwitchEvent{},
	}
	var listener *socks5.Listener
	if row.Port == 0 {
		row.Port, listener, err = s.allocatePort(ctx, q, settings, row.ID)
	} else {
		listener, err = s.reservePort(ctx, q, row)
	}
	if err != nil {
		return store.Row{}, listener, err
	}
	return row, listener, store.Insert(ctx, q, row)
}

func (s *Service) Patch(ctx context.Context, id string, req PatchRequest) (PortInfo, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return PortInfo{}, net.ErrClosed
	}

	var row store.Row
	var opened, detached *socks5.Listener
	err := s.withBindingTx(ctx, func(q store.Querier) error {
		current, err := store.Get(ctx, q, id)
		if err != nil {
			return err
		}
		if req.ForceShared != nil {
			if err := checkOccupancy(ctx, q, current.IP, id, *req.ForceShared); err != nil {
				return err
			}
		}
		if req.Enabled != nil && *req.Enabled && s.listeners[current.Port] == nil {
			opened, err = s.listen(current.Port, id)
			if err != nil {
				return err
			}
		}
		row, err = patchRow(ctx, q, current, req)
		return err
	}, func(pub Publisher) {
		pub.Put(bindingFromRow(row))
		if !row.Enabled {
			detached = s.listeners[row.Port]
			delete(s.listeners, row.Port)
			delete(s.listenErrors, row.Port)
		}
		if opened != nil {
			s.listeners[row.Port] = opened
			delete(s.listenErrors, row.Port)
			opened = nil
		}
	})
	info := s.portInfo(row)
	s.mu.Unlock()
	s.closeListeners(opened, detached)

	if err != nil {
		return PortInfo{}, err
	}
	s.addStatus(&info)
	return info, nil
}

func patchRow(ctx context.Context, q store.Querier, row store.Row, req PatchRequest) (store.Row, error) {
	if req.Label != nil && *req.Label != row.Label {
		if err := store.SetLabel(ctx, q, row.ID, *req.Label); err != nil {
			return store.Row{}, err
		}
	}
	if req.ForceShared != nil && *req.ForceShared != row.ForceShared {
		if err := store.SetForceShared(ctx, q, row.ID, *req.ForceShared); err != nil {
			return store.Row{}, err
		}
	}
	if req.Enabled != nil && *req.Enabled != row.Enabled {
		if err := store.SetEnabled(ctx, q, row.ID, *req.Enabled); err != nil {
			return store.Row{}, err
		}
	}
	return store.Get(ctx, q, row.ID)
}

func (s *Service) Delete(ctx context.Context, id string) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return net.ErrClosed
	}

	var row store.Row
	var detached *socks5.Listener
	err := s.withBindingTx(ctx, func(q store.Querier) error {
		var err error
		row, err = store.Get(ctx, q, id)
		if err != nil {
			return err
		}
		return store.Delete(ctx, q, id)
	}, func(pub Publisher) {
		pub.Remove(row.Port)
		detached = s.listeners[row.Port]
		delete(s.listeners, row.Port)
		delete(s.listenErrors, row.Port)
	})
	s.mu.Unlock()
	s.closeListeners(detached)
	return err
}

// withBindingTx runs with mu held. The transaction's commit and publication
// share the snapshot lock, so a handoff cannot observe the interval between them.
func (s *Service) withBindingTx(ctx context.Context, write func(store.Querier) error, publish func(Publisher)) error {
	return s.snapshot.Publish(func(pub Publisher) error {
		if err := store.WithTx(ctx, s.opts.DB, write); err != nil {
			return serviceStoreError(err)
		}
		publish(pub)
		return nil
	})
}

func checkOccupancy(ctx context.Context, q store.Querier, ip netip.Addr, exceptID string, forceShared bool) error {
	if forceShared {
		return nil
	}
	rows, err := store.ListByIP(ctx, q, ip)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row.ID != exceptID {
			return ErrIPOccupied
		}
	}
	return nil
}

func serviceStoreError(err error) error {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, store.ErrPortTaken):
		return ErrPortInUse
	default:
		return err
	}
}

func bindingFromRow(row store.Row) Binding {
	return Binding{
		ID: row.ID, Port: row.Port, IP: row.IP, Enabled: row.Enabled,
		PreferredNodeHash: row.PreferredNodeHash,
	}
}

// Stats returns runtime counters keyed by the ports of the persisted bindings.
func (s *Service) Stats(ctx context.Context) (map[int]socks5.Stats, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := store.List(ctx, s.opts.DB)
	if err != nil {
		return nil, err
	}
	stats := make(map[int]socks5.Stats, len(rows))
	for _, row := range rows {
		stats[row.Port] = s.portStats(row.Port)
	}
	return stats, nil
}

func (s *Service) OccupiedIPs(ctx context.Context) (map[netip.Addr]struct{}, error) {
	rows, err := store.List(ctx, s.opts.DB)
	if err != nil {
		return nil, err
	}
	ips := make(map[netip.Addr]struct{})
	for _, row := range rows {
		if row.Enabled {
			ips[row.IP] = struct{}{}
		}
	}
	return ips, nil
}

func (s *Service) NodesInUse(ctx context.Context) (map[string]struct{}, error) {
	ips, err := s.OccupiedIPs(ctx)
	if err != nil {
		return nil, err
	}
	nodes := make(map[string]struct{})
	for ip := range ips {
		for _, node := range s.opts.Nodes.HealthyNodesByIP(ip) {
			if node.EgressIP == ip {
				nodes[node.Hash] = struct{}{}
			}
		}
	}
	return nodes, nil
}

func (s *Service) queuePreferred(port int, id string, version uint64, hash string) {
	// Close takes the exclusive lock to shut down the queue. Handlers can
	// skip enqueueing during shutdown without waiting for that lock.
	if !s.preferredMu.TryRLock() {
		return
	}
	defer s.preferredMu.RUnlock()
	if s.preferred == nil {
		return
	}
	select {
	case s.preferred <- preferredWrite{port: port, id: id, version: version, hash: hash}:
	default:
		// Report overflow from the writer so a slow logger cannot hold up handoff.
		s.droppedPreferred.Add(1)
	}
}

func (s *Service) writePreferences(queue <-chan preferredWrite) {
	reportDropped := func() {
		if dropped := s.droppedPreferred.Swap(0); dropped != 0 {
			s.opts.Logger.Printf("pinport: dropped %d preferred node writes because the queue was full", dropped)
		}
	}
	for write := range queue {
		reportDropped()
		if hook := s.opts.TestHooks.BeforePreferredLock; hook != nil {
			hook()
		}
		applied, stale, err := s.applyPreferred(write)
		if err != nil {
			s.opts.Logger.Printf("pinport: update preferred node for port %d (binding %q): %v", write.port, write.id, err)
		}
		if stale && s.opts.TestHooks.PreferredDiscarded != nil {
			s.opts.TestHooks.PreferredDiscarded(write.port, write.id, int64(write.version))
		}
		if hook := s.opts.TestHooks.AfterPreferredWrite; hook != nil {
			hook(write.port, write.id, write.hash, applied, err)
		}
	}
	reportDropped()
}

func (s *Service) applyPreferred(write preferredWrite) (applied, stale bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false, false, nil
	}
	binding, ok := s.snapshot.Get(write.port)
	if !ok || !binding.Enabled || binding.ID != write.id || binding.Version != write.version || s.listeners[write.port] == nil {
		return false, true, nil
	}
	updated, err := store.UpdatePreferred(context.Background(), s.opts.DB, write.id, binding.IP, write.hash)
	if err != nil {
		return false, false, err
	}
	if !updated {
		return false, false, errors.New("preferred node update affected no row")
	}
	return s.snapshot.SetPreferred(write.port, write.id, write.version, write.hash), false, nil
}
