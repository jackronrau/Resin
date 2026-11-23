package pinport

import "net/netip"

// IsOccupiedIP reports whether any published enabled binding uses ip.
func (s *Service) IsOccupiedIP(ip netip.Addr) bool {
	s.snapshot.mu.RLock()
	defer s.snapshot.mu.RUnlock()
	return s.snapshot.state.ipCounts[ip.Unmap()] > 0
}

func (s *snapshotState) addOccupiedIP(b Binding) {
	if !b.Enabled {
		return
	}
	if s.ipCounts == nil {
		s.ipCounts = make(map[netip.Addr]int)
	}
	s.ipCounts[b.IP.Unmap()]++
}

func (s *snapshotState) removeOccupiedIP(b Binding) {
	if !b.Enabled {
		return
	}
	ip := b.IP.Unmap()
	if s.ipCounts[ip] == 1 {
		delete(s.ipCounts, ip)
	} else {
		s.ipCounts[ip]--
	}
}
