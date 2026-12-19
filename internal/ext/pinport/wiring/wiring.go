// Package wiring connects the pinned-port service to routing and probing.
package wiring

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"sync"
	"time"

	"github.com/Resinat/Resin/internal/ext/extapi"
	"github.com/Resinat/Resin/internal/ext/extconfig"
	"github.com/Resinat/Resin/internal/ext/ipquality/nodelist"
	ipqualitystore "github.com/Resinat/Resin/internal/ext/ipquality/store"
	"github.com/Resinat/Resin/internal/ext/pinport"
	"github.com/Resinat/Resin/internal/ext/pinport/pinportapi"
	"github.com/Resinat/Resin/internal/ext/pinport/store"
	"github.com/Resinat/Resin/internal/ext/pinport/topoadapter"
	"github.com/Resinat/Resin/internal/node"
	"github.com/Resinat/Resin/internal/probe"
	"github.com/Resinat/Resin/internal/routing"
	"github.com/Resinat/Resin/internal/topology"
)

// Router installs the filter used for new allocations.
type Router interface {
	SetNewAllocationFilter(routing.AllocationFilter) routing.AllocationFilter
}

// ProbeManager installs egress interval hints and enqueues immediate probes.
type ProbeManager interface {
	SetEgressIntervalHint(probe.EgressIntervalHint) probe.EgressIntervalHint
	TriggerImmediateEgressProbe(node.Hash)
}

// Deps supplies the caller-owned components used by the pinned-port runtime.
type Deps struct {
	DB     *sql.DB
	Config interface {
		Snapshot() *extconfig.Config
		Subscribe(func(old, new *extconfig.Config)) func()
	}
	Pool         *topology.GlobalNodePool
	Router       Router
	Probe        ProbeManager
	Token        string
	ListenHost   string
	Logger       *log.Logger
	Registry     *extapi.Registry
	QualityStore *ipqualitystore.Store
	GeoCountry   func(netip.Addr) string

	afterStep func(startStep) error // Test-only failure injection.
}

type startStep int

const (
	migrated startStep = iota
	adapterBuilt
	serviceCreated
	serviceLoaded
	filterInstalled
	hintInstalled
)

// Runtime owns the service and its installed callbacks.
type Runtime struct {
	service             *pinport.Service
	restorePinnedLookup func()
	restoreFilter       func()
	restoreHint         func()
	closeOnce           sync.Once
	closeErr            error
}

// Start loads the service and installs its callbacks after listeners are started.
func Start(ctx context.Context, d Deps) (_ *Runtime, err error) {
	if d.DB == nil || d.Config == nil || d.Pool == nil || d.Router == nil || d.Probe == nil {
		return nil, errors.New("pinport wiring requires a database, config, topology pool, router, and probe manager")
	}
	afterStep := d.afterStep
	if afterStep == nil {
		afterStep = func(startStep) error { return nil }
	}
	if err := store.Migrate(d.DB); err != nil {
		return nil, fmt.Errorf("migrate pinport store: %w", err)
	}
	if err := afterStep(migrated); err != nil {
		return nil, err
	}
	adapter := topoadapter.New(d.Pool)
	if err := afterStep(adapterBuilt); err != nil {
		return nil, err
	}
	probeManager := d.Probe
	service, err := pinport.NewService(pinport.Options{
		DB:         d.DB,
		Config:     d.Config,
		Nodes:      adapter,
		Dialer:     adapter,
		Feedback:   adapter,
		Token:      d.Token,
		ListenHost: d.ListenHost,
		Logger:     d.Logger,
		OnSwitched: func(_ int, _, toIP netip.Addr) {
			go func() {
				for _, hash := range adapter.ProbeCandidatesByIP(toIP) {
					probeManager.TriggerImmediateEgressProbe(hash)
				}
			}()
		},
	})
	if err != nil {
		return nil, err
	}
	r := &Runtime{service: service}
	defer func() {
		if err != nil {
			if closeErr := r.Close(); closeErr != nil {
				err = errors.Join(err, closeErr)
			}
		}
	}()
	if err := afterStep(serviceCreated); err != nil {
		return nil, err
	}
	if err := service.Load(ctx); err != nil {
		return nil, err
	}
	if err := afterStep(serviceLoaded); err != nil {
		return nil, err
	}
	r.restorePinnedLookup = nodelist.SetPinnedPortLookup(func(ips []string) map[string][]int {
		parsed := make(map[string]netip.Addr, len(ips))
		addrs := make([]netip.Addr, 0, len(ips))
		for _, ip := range ips {
			if addr, err := netip.ParseAddr(ip); err == nil {
				addr = addr.Unmap()
				parsed[ip] = addr
				addrs = append(addrs, addr)
			}
		}
		byAddr := service.PinnedPortsByIP(addrs)
		ports := make(map[string][]int, len(byAddr))
		for ip, addr := range parsed {
			if bound, ok := byAddr[addr]; ok {
				ports[ip] = bound
			}
		}
		return ports
	})

	cfg := d.Config
	router := d.Router
	previousFilter := router.SetNewAllocationFilter(func(_ node.Hash, egressIP netip.Addr) bool {
		return !cfg.Snapshot().PinportExcludeFromPool || !service.IsOccupiedIP(egressIP)
	})
	r.restoreFilter = func() { router.SetNewAllocationFilter(previousFilter) }
	if err := afterStep(filterInstalled); err != nil {
		return nil, err
	}
	previousHint := probeManager.SetEgressIntervalHint(func(_ node.Hash, entry *node.NodeEntry) (time.Duration, bool) {
		if entry == nil || !service.IsOccupiedIP(entry.GetEgressIP()) {
			return 0, false
		}
		return cfg.Snapshot().PinportEgressProbeInterval.Std(), true
	})
	r.restoreHint = func() { probeManager.SetEgressIntervalHint(previousHint) }
	if err := afterStep(hintInstalled); err != nil {
		return nil, err
	}
	if d.Registry != nil {
		// The IP quality migration must already have run on d.DB.
		// Production calls ipquality wiring.New before Start.
		qualityStore := d.QualityStore
		if qualityStore == nil {
			qualityStore = ipqualitystore.New(d.DB)
		}
		pinportapi.Register(d.Registry, pinportapi.Deps{
			Service:    service,
			Config:     d.Config,
			Quality:    pinportapi.QualityFromStore(qualityStore),
			Candidates: Candidates{pool: d.Pool},
			GeoCountry: d.GeoCountry,
			ProxyToken: func() string { return d.Token },
		})
	}
	return r, nil
}

// Service returns the pinned-port service.
func (r *Runtime) Service() *pinport.Service {
	return r.service
}

// Close restores the previous callbacks, then stops the service. The database
// remains open for the caller. Close is safe to call repeatedly or on a nil Runtime.
func (r *Runtime) Close() error {
	if r == nil || r.service == nil {
		return nil
	}
	r.closeOnce.Do(func() {
		if r.restorePinnedLookup != nil {
			r.restorePinnedLookup()
		}
		if r.restoreFilter != nil {
			r.restoreFilter()
		}
		if r.restoreHint != nil {
			r.restoreHint()
		}
		r.closeErr = r.service.Close()
	})
	return r.closeErr
}
