package ipquality

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/Resinat/Resin/internal/ext/ipquality/source"
	"github.com/Resinat/Resin/internal/ext/ipquality/store"
	"github.com/Resinat/Resin/internal/node"
)

const (
	defaultWorkers           = 4
	defaultReconcileInterval = time.Minute
)

// ErrUnknownEgressIP indicates that there is no current node for the requested IP.
var ErrUnknownEgressIP = errors.New("unknown IPv4 egress IP")

// Node is a current egress node and its eligibility for quality checks.
type Node struct {
	Hash    node.Hash
	Healthy bool
	Enabled bool
}

func (n Node) usable() bool { return n.Healthy && n.Enabled }

// NodeView exposes the current egress IPs and their nodes, including disabled
// and unhealthy nodes. Implementations must support concurrent calls.
type NodeView interface {
	NodesForEgressIP(netip.Addr) []Node
	RangeEgressIPs(func(netip.Addr) bool)
}

// RecordStore is the persistence used by the scheduler and checker.
type RecordStore interface {
	Has(ip string) (bool, error)
	MissingIPs(ips []string) ([]string, error)
	Get(ip string) (*store.Record, error)
	Upsert(store.Record) error
	Stats() (map[string]int, error)
}

// Ticker drives reconciliation. Its channel remains open when stopped.
type Ticker interface {
	C() <-chan time.Time
	Stop()
}

// Clock provides record timestamps and the reconciliation ticker.
type Clock interface {
	Now() time.Time
	NewTicker(time.Duration) Ticker
}

type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }
func (wallClock) NewTicker(interval time.Duration) Ticker {
	return wallTicker{time.NewTicker(interval)}
}

type wallTicker struct{ *time.Ticker }

func (t wallTicker) C() <-chan time.Time { return t.Ticker.C }

// Options contains the service's dependencies and its initial worker count.
// Store, Nodes and FetcherFactory are required. Clock defaults to wall time.
type Options struct {
	Store              RecordStore
	Nodes              NodeView
	FetcherFactory     FetcherFactory
	TriggerEgressProbe func(node.Hash)
	GeoCountry         func(netip.Addr) string
	PinnedIPChecker    func(netip.Addr) bool
	Clock              Clock
	Sources            []source.Source
	Workers            int
}

// Service schedules IP quality checks and owns their workers.
type Service struct {
	opts    Options
	sources []*sourceState

	mu        sync.Mutex
	ready     *sync.Cond
	queue     workQueue
	workers   int
	completed uint64
	run       *serviceRun
}

type serviceRun struct {
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	wg      sync.WaitGroup
	workers int // protected by Service.mu
}

// New constructs a service. Enqueue methods may be used before Start.
func New(opts Options) *Service {
	if opts.Clock == nil {
		opts.Clock = wallClock{}
	}
	if opts.Workers <= 0 {
		opts.Workers = defaultWorkers
	}
	s := &Service{
		opts:    opts,
		workers: opts.Workers,
		queue:   workQueue{jobs: make(map[netip.Addr]*job)},
	}
	s.ready = sync.NewCond(&s.mu)
	for _, provider := range opts.Sources {
		s.sources = append(s.sources, &sourceState{Source: provider, enabled: true})
	}
	return s
}

// Start launches the workers and periodic reconciliation. StartupScan can be
// called separately to seed all known, unmeasured IPv4 egress IPs.
func (s *Service) Start(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run != nil || ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	run := &serviceRun{ctx: ctx, cancel: cancel, done: make(chan struct{})}
	ticker := s.opts.Clock.NewTicker(defaultReconcileInterval)
	s.run = run
	s.resizeWorkers()
	go s.reconcileLoop(run, ticker)
}

// Stop cancels the current run and waits for its workers to exit. Queued and
// interrupted checks are retained if the service is started again.
func (s *Service) Stop() {
	s.mu.Lock()
	run := s.run
	if run != nil {
		run.cancel()
	}
	s.mu.Unlock()
	if run != nil {
		<-run.done
	}
}

func (s *Service) reconcileLoop(run *serviceRun, ticker Ticker) {
	for run.ctx.Err() == nil {
		select {
		case <-run.ctx.Done():
		case <-ticker.C():
			if err := s.Reconcile(); err != nil {
				log.Printf("[ipquality] reconcile: %v", err)
			}
		}
	}
	ticker.Stop()

	s.mu.Lock()
	s.ready.Broadcast()
	s.mu.Unlock()
	run.wg.Wait()

	s.mu.Lock()
	s.run = nil
	close(run.done)
	s.mu.Unlock()
}

// resizeWorkers starts workers with the service mutex held. Excess workers
// retire the next time they try to dequeue.
func (s *Service) resizeWorkers() {
	run := s.run
	if run == nil || run.ctx.Err() != nil {
		return
	}
	for run.workers < s.workers {
		run.workers++
		run.wg.Add(1)
		go s.work(run)
	}
}

func (s *Service) work(run *serviceRun) {
	defer run.wg.Done()
	s.mu.Lock()
	for run.ctx.Err() == nil && run.workers <= s.workers {
		item := s.queue.take()
		if item == nil {
			s.ready.Wait()
			continue
		}
		s.mu.Unlock()

		written, err := s.check(run.ctx, item.ip)
		if err != nil && run.ctx.Err() == nil {
			log.Printf("[ipquality] check %s: %v", item.ip, err)
		}

		s.mu.Lock()
		if written {
			s.completed++
		}
		s.queue.finish(item, !written && run.ctx.Err() != nil)
	}
	run.workers--
	s.mu.Unlock()
}

// OnEgressIPChanged schedules the new IPv4 egress IP if it has no stored row.
// The IP may be shared by several nodes, so priority uses the current view.
func (s *Service) OnEgressIPChanged(_ node.Hash, newIP netip.Addr) error {
	ip := newIP.Unmap()
	if !ip.Is4() {
		return nil
	}
	level := s.priorityFor(ip, s.hasHealthyNode(ip))

	s.mu.Lock()
	defer s.mu.Unlock()
	exists, err := s.opts.Store.Has(ip.String())
	if err == nil && !exists {
		s.queue.enqueue(ip, level)
		s.ready.Signal()
	}
	return err
}

// StartupScan schedules every current IPv4 egress IP without a stored row.
func (s *Service) StartupScan() error { return s.scanMissing(false) }

// Reconcile schedules current, unmeasured IPv4 egress IPs with an eligible
// node. An IP whose check found no usable node remains unmeasured in the view
// until it can be checked after recovery.
func (s *Service) Reconcile() error { return s.scanMissing(true) }

func (s *Service) scanMissing(onlyHealthy bool) error {
	var ips []string
	seen := make(map[netip.Addr]struct{})
	s.opts.Nodes.RangeEgressIPs(func(ip netip.Addr) bool {
		ip = ip.Unmap()
		if _, duplicate := seen[ip]; ip.Is4() && !duplicate {
			seen[ip] = struct{}{}
			ips = append(ips, ip.String())
		}
		return true
	})
	missing, err := s.opts.Store.MissingIPs(ips)
	if err != nil {
		return err
	}

	priorities := make(map[string]priority, len(missing))
	candidates := missing[:0]
	for _, address := range missing {
		ip := netip.MustParseAddr(address)
		healthy := s.hasHealthyNode(ip)
		if healthy || !onlyHealthy {
			priorities[address] = s.priorityFor(ip, healthy)
			candidates = append(candidates, address)
		}
	}
	if len(candidates) == 0 {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	// A worker may have committed a result and released its queue entry
	// since the first read. Recheck under the same lock as queue completion.
	missing, err = s.opts.Store.MissingIPs(candidates)
	if err != nil {
		return err
	}
	for _, address := range missing {
		ip := netip.MustParseAddr(address)
		if onlyHealthy && s.queue.jobs[ip] != nil {
			continue
		}
		s.queue.enqueue(ip, priorities[address])
	}
	s.ready.Broadcast()
	return nil
}

// Recheck gives a known egress IP top priority regardless of any stored row.
func (s *Service) Recheck(ip netip.Addr) error {
	ip = ip.Unmap()
	if !ip.Is4() || len(s.opts.Nodes.NodesForEgressIP(ip)) == 0 {
		return fmt.Errorf("%w: %s", ErrUnknownEgressIP, ip)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queue.enqueue(ip, priorityHigh)
	s.ready.Signal()
	return nil
}

func (s *Service) hasHealthyNode(ip netip.Addr) bool {
	return slices.ContainsFunc(s.opts.Nodes.NodesForEgressIP(ip), Node.usable)
}

func (s *Service) priorityFor(ip netip.Addr, healthy bool) priority {
	if s.opts.PinnedIPChecker != nil && s.opts.PinnedIPChecker(ip) {
		return priorityHigh
	}
	if healthy {
		return priorityHealthy
	}
	return priorityOther
}

// QueueStats reports the number of waiting IPs in each priority level.
type QueueStats struct {
	High    int `json:"high"`
	Healthy int `json:"healthy"`
	Other   int `json:"other"`
}

// Stats combines current scheduler activity with stored statuses and source
// availability. Completed counts successful writes since construction.
type Stats struct {
	Queue        QueueStats             `json:"queue"`
	InFlight     int                    `json:"in_flight"`
	Completed    uint64                 `json:"completed"`
	StatusCounts map[string]int         `json:"status_counts"`
	Sources      map[string]SourceStats `json:"sources"`
}

// Stats returns the current service statistics.
func (s *Service) Stats() (Stats, error) {
	s.mu.Lock()
	stats := Stats{
		Queue: QueueStats{
			High:    s.queue.levels[priorityHigh].Len(),
			Healthy: s.queue.levels[priorityHealthy].Len(),
			Other:   s.queue.levels[priorityOther].Len(),
		},
		InFlight:  s.queue.inFlight,
		Completed: s.completed,
		Sources:   make(map[string]SourceStats, len(s.sources)),
	}
	for _, provider := range s.sources {
		stats.Sources[provider.Name()] = provider.stats()
	}
	s.mu.Unlock()

	var err error
	stats.StatusCounts, err = s.opts.Store.Stats()
	return stats, err
}
