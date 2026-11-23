package pinport

import (
	"context"
	"fmt"
	"net"
	"net/netip"

	"github.com/Resinat/Resin/internal/ext/pinport/store"
)

// Switch moves a binding to a new egress IP while keeping its listener.
func (s *Service) Switch(ctx context.Context, id string, toIP netip.Addr) (PortInfo, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return PortInfo{}, net.ErrClosed
	}

	var row store.Row
	var fromIP netip.Addr
	err := s.withBindingTx(ctx, func(q store.Querier) error {
		current, err := store.Get(ctx, q, id)
		if err != nil {
			return err
		}
		fromIP = current.IP.Unmap()
		toIP = toIP.Unmap()
		if !toIP.Is4() || toIP == fromIP {
			return fmt.Errorf("%w: expected a different IPv4 address", ErrInvalidArgument)
		}
		if err := checkOccupancy(ctx, q, toIP, id, current.ForceShared); err != nil {
			return err
		}
		event := store.SwitchEvent{
			FromIP: current.IP.String(),
			ToIP:   toIP.String(),
			AtNS:   s.opts.Now().UnixNano(),
		}
		if err := store.Switch(ctx, q, id, toIP, event); err != nil {
			return err
		}
		row, err = store.Get(ctx, q, id)
		return err
	}, func(pub Publisher) {
		if hook := s.opts.TestHooks.AfterSwitchCommit; hook != nil {
			hook(row.Port)
		}
		pub.Put(bindingFromRow(row))
	})
	info := s.portInfo(row)
	s.mu.Unlock()

	if err != nil {
		return PortInfo{}, err
	}
	if hook := s.opts.OnSwitched; hook != nil {
		hook(row.Port, fromIP, toIP)
	}
	s.addStatus(&info)
	return info, nil
}
