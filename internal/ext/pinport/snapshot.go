package pinport

import (
	"maps"
	"net/netip"
	"slices"
	"sync"
)

// Snapshot is a concurrent view of the committed bindings indexed by port.
// Its zero value is ready to use. Callers publish only committed DB state.
type Snapshot struct {
	mu    sync.RWMutex
	state snapshotState
}

// Publisher stages snapshot updates within Publish. It is valid only during
// the callback and its methods must follow a successful DB commit. SetPreferred
// is a publication step. Any guard for the DB write must run before the write.
type Publisher interface {
	Put(b Binding)
	SetPreferred(port int, id string, version uint64, hash string) bool
	Remove(port int)
}

// Get returns the current binding for port.
func (s *Snapshot) Get(port int) (Binding, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	binding, ok := s.state.bindings[port]
	return binding, ok
}

// PortsByIP returns the port numbers bound to the requested IPs in ascending
// order, including disabled bindings. IPs without bindings are omitted.
func (s *Snapshot) PortsByIP(ips []netip.Addr) map[netip.Addr][]int {
	ports := make(map[netip.Addr][]int)
	if len(ips) == 0 {
		return ports
	}
	wanted := make(map[netip.Addr]struct{}, len(ips))
	for _, ip := range ips {
		wanted[ip] = struct{}{}
	}

	s.mu.RLock()
	for port, binding := range s.state.bindings {
		if _, ok := wanted[binding.IP]; ok {
			ports[binding.IP] = append(ports[binding.IP], port)
		}
	}
	s.mu.RUnlock()

	for _, bound := range ports {
		slices.Sort(bound)
	}
	return ports
}

// Replace loads the full set of committed bindings.
func (s *Snapshot) Replace(all []Binding) {
	s.mu.Lock()
	defer s.mu.Unlock()
	bindings := make(map[int]Binding, len(all))
	for _, binding := range all {
		bindings[binding.Port] = s.state.assignVersion(binding)
	}
	s.state.bindings = bindings
	clear(s.state.ipCounts)
	for _, binding := range bindings {
		s.state.addOccupiedIP(binding)
	}
}

// ValidateHandoff checks the binding and runs check under the same lock used
// to order publications. check runs only when the binding still matches and
// must avoid calling the snapshot.
func (s *Snapshot) ValidateHandoff(port int, id string, version uint64, check func() bool) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	binding, ok := s.state.bindings[port]
	return ok && binding.ID == id && binding.Enabled && binding.Version == version && check()
}

// Put publishes a committed binding and assigns its version.
func (s *Snapshot) Put(b Binding) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Put(b)
}

// SetPreferred publishes a committed preference if the ID and version match.
// It preserves the version. Any guard for the DB write must run before the write.
func (s *Snapshot) SetPreferred(port int, id string, version uint64, hash string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state.SetPreferred(port, id, version, hash)
}

// Remove publishes the removal of a committed binding.
func (s *Snapshot) Remove(port int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Remove(port)
}

// Publish orders a DB commit and its snapshot updates together with respect to
// handoffs. fn commits the transaction before using pub to stage the updates.
// An error discards all staged updates. fn must avoid calling Snapshot methods
// or waiting for connection handlers, the writer, or listener shutdown.
func (s *Snapshot) Publish(fn func(pub Publisher) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	staged := snapshotState{
		bindings:    maps.Clone(s.state.bindings),
		ipCounts:    maps.Clone(s.state.ipCounts),
		lastVersion: s.state.lastVersion,
	}
	if err := fn(&staged); err != nil {
		return err
	}
	s.state = staged
	return nil
}

type snapshotState struct {
	bindings    map[int]Binding
	ipCounts    map[netip.Addr]int
	lastVersion uint64
}

func (s *snapshotState) assignVersion(binding Binding) Binding {
	current, ok := s.bindings[binding.Port]
	if ok && current.ID == binding.ID && current.IP == binding.IP && current.Enabled == binding.Enabled {
		binding.Version = current.Version
	} else {
		s.lastVersion++
		binding.Version = s.lastVersion
	}
	return binding
}

func (s *snapshotState) Put(b Binding) {
	if s.bindings == nil {
		s.bindings = make(map[int]Binding)
	}
	s.removeOccupiedIP(s.bindings[b.Port])
	s.bindings[b.Port] = s.assignVersion(b)
	s.addOccupiedIP(b)
}

func (s *snapshotState) SetPreferred(port int, id string, version uint64, hash string) bool {
	binding, ok := s.bindings[port]
	if !ok || binding.ID != id || binding.Version != version {
		return false
	}
	binding.PreferredNodeHash = hash
	s.bindings[port] = binding
	return true
}

func (s *snapshotState) Remove(port int) {
	s.removeOccupiedIP(s.bindings[port])
	delete(s.bindings, port)
}
