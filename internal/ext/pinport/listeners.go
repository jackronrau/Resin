package pinport

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"

	"github.com/Resinat/Resin/internal/ext/extconfig"
	"github.com/Resinat/Resin/internal/ext/pinport/socks5"
	"github.com/Resinat/Resin/internal/ext/pinport/store"
)

type listenerSettings struct {
	portStart int
	portEnd   int
	allowlist []netip.Prefix
}

func readListenerSettings(cfg *extconfig.Config) (*listenerSettings, error) {
	if cfg == nil || cfg.PinportPortStart < 1 || cfg.PinportPortEnd > 65535 || cfg.PinportPortStart > cfg.PinportPortEnd {
		return nil, fmt.Errorf("%w: invalid configured pinport range", ErrInvalidArgument)
	}
	allowlist, err := socks5.ParseAllowlist(cfg.PinportClientAllowlist)
	if err != nil {
		return nil, fmt.Errorf("%w: pinport client allowlist: %v", ErrInvalidArgument, err)
	}
	return &listenerSettings{portStart: cfg.PinportPortStart, portEnd: cfg.PinportPortEnd, allowlist: allowlist}, nil
}

func (s *Service) listen(port int, id string) (*socks5.Listener, error) {
	listener, err := socks5.Listen(socks5.Config{
		Host:    s.opts.ListenHost,
		Port:    port,
		Name:    id,
		Token:   func() string { return s.opts.Token },
		Logger:  s.opts.Logger,
		Limiter: s.opts.Limiter,
		Allowlist: func() []netip.Prefix {
			return s.settings.Load().allowlist
		},
		Admit: func() bool {
			binding, ok := s.snapshot.Get(port)
			return ok && binding.Enabled && binding.ID == id
		},
		Connect: func(ctx context.Context, target string) (net.Conn, error) {
			conn, _, err := s.connector.Connect(ctx, port, "tcp", target)
			if err != nil {
				return nil, socks5.ErrReject
			}
			return conn, nil
		},
	})
	if err != nil {
		return nil, fmt.Errorf("%w: port %d: %v", ErrPortUnavailable, port, err)
	}
	return listener, nil
}

func (s *Service) reservePort(ctx context.Context, q store.Querier, row store.Row) (*socks5.Listener, error) {
	_, err := store.GetByPort(ctx, q, row.Port)
	switch {
	case err == nil:
		return nil, ErrPortInUse
	case !errors.Is(err, store.ErrNotFound):
		return nil, err
	case row.Enabled:
		return s.listen(row.Port, row.ID)
	default:
		return nil, nil
	}
}

func (s *Service) allocatePort(ctx context.Context, q store.Querier, settings *listenerSettings, id string) (int, *socks5.Listener, error) {
	used, err := store.UsedPorts(ctx, q, settings.portStart, settings.portEnd)
	if err != nil {
		return 0, nil, err
	}
	for port := settings.portStart; port <= settings.portEnd; port++ {
		if err := ctx.Err(); err != nil {
			return 0, nil, err
		}
		if len(used) != 0 && port == used[0] {
			used = used[1:]
			continue
		}
		if listener, err := s.listen(port, id); err == nil {
			return port, listener, nil
		}
	}
	return 0, nil, ErrPortRangeExhausted
}

// detachAll runs with mu held.
func (s *Service) detachAll() []*socks5.Listener {
	detached := make([]*socks5.Listener, 0, len(s.listeners))
	for _, listener := range s.listeners {
		detached = append(detached, listener)
	}
	clear(s.listeners)
	return detached
}

// closeListeners runs outside mu because Close waits for connection handlers.
func (s *Service) closeListeners(listeners ...*socks5.Listener) error {
	var closeErr error
	for _, listener := range listeners {
		if listener != nil {
			closeErr = errors.Join(closeErr, listener.Close())
		}
	}
	if closeErr != nil {
		s.opts.Logger.Printf("pinport: close listeners: %v", closeErr)
	}
	return closeErr
}

// portInfo and portStats run with mu held.
func (s *Service) portInfo(row store.Row) PortInfo {
	return PortInfo{Row: row, Stats: s.portStats(row.Port), ListenError: s.listenErrors[row.Port]}
}

func (s *Service) portStats(port int) socks5.Stats {
	if listener := s.listeners[port]; listener != nil {
		return listener.Stats()
	}
	return socks5.Stats{}
}

func (s *Service) addStatus(info *PortInfo) {
	info.HealthyNodes = len(s.opts.Nodes.HealthyNodesByIP(info.IP))
	info.Status = ComputeStatus(info.Enabled, info.HealthyNodes)
	if info.Enabled && info.ListenError != "" {
		info.Status = StatusDown
	}
}
