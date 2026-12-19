// Package extstack assembles the Resin extension modules (ipquality, pinport,
// and platquality) behind a single lifecycle boundary for cmd/resin.
package extstack

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sync"

	"github.com/Resinat/Resin/internal/ext/extconfig"
	ipqwiring "github.com/Resinat/Resin/internal/ext/ipquality/wiring"
	"github.com/Resinat/Resin/internal/ext/pinport"
	pinportwiring "github.com/Resinat/Resin/internal/ext/pinport/wiring"
	"github.com/Resinat/Resin/internal/ext/platquality"
	"github.com/Resinat/Resin/internal/topology"
)

// Deps supplies the caller-owned Resin core components required by the extension stack.
type Deps struct {
	StateDir   string
	Pool       *topology.GlobalNodePool
	Router     pinportwiring.Router
	Probe      pinportwiring.ProbeManager
	ProxyToken string
	ListenHost string
	GeoCountry func(netip.Addr) string
	IPQuality  ipqwiring.Options
}

// Runtime owns the full extension stack and coordinates startup, shutdown, and rollback.
type Runtime struct {
	ipq         *ipqwiring.Runtime
	pinport     *pinportwiring.Runtime
	platquality *platquality.Service

	closeOnce sync.Once
	closeErr  error
}

// New initializes all extension modules in dependency order, wiring shared storage,
// route registration, and cross-extension hooks. On any failure it automatically
// rolls back already-started modules in reverse order.
func New(ctx context.Context, d Deps) (_ *Runtime, err error) {
	ipq, err := ipqwiring.New(d.StateDir, d.Pool, d.IPQuality)
	if err != nil {
		return nil, fmt.Errorf("extension runtime: %w", err)
	}
	r := &Runtime{ipq: ipq}
	defer func() {
		if err != nil {
			if closeErr := r.Close(); closeErr != nil {
				err = errors.Join(err, closeErr)
			}
		}
	}()

	extCfg := ipq.Ext().Config
	registry := ipq.Ext().Registry
	records := ipq.Records()

	r.pinport, err = pinportwiring.Start(ctx, pinportwiring.Deps{
		DB:           extCfg.StateDB(),
		Config:       extCfg,
		Pool:         d.Pool,
		Router:       d.Router,
		Probe:        d.Probe,
		Token:        d.ProxyToken,
		ListenHost:   d.ListenHost,
		Registry:     registry,
		QualityStore: records,
		GeoCountry:   d.GeoCountry,
	})
	if err != nil {
		return nil, fmt.Errorf("pinport runtime: %w", err)
	}

	r.platquality, err = platquality.Start(platquality.Deps{
		DB:                  extCfg.StateDB(),
		QualitySnapshots:    records,
		Pool:                d.Pool,
		Registry:            registry,
		SetOnQualityUpdated: ipq.SetOnRecordUpdated,
	})
	if err != nil {
		return nil, fmt.Errorf("platform quality runtime: %w", err)
	}

	return r, nil
}

// Start begins background extension workers after bootstrap completes.
func (r *Runtime) Start() {
	if r == nil || r.ipq == nil {
		return
	}
	r.ipq.Start()
}

// Config returns the shared extension configuration manager, or nil when uninitialized.
func (r *Runtime) Config() *extconfig.Manager {
	if r == nil || r.ipq == nil || r.ipq.Ext() == nil {
		return nil
	}
	return r.ipq.Ext().Config
}

// Pinport returns the pinned-port service, or nil when uninitialized.
func (r *Runtime) Pinport() *pinport.Service {
	if r == nil || r.pinport == nil {
		return nil
	}
	return r.pinport.Service()
}

// Close shuts down all extension modules in strict reverse startup order and closes
// the shared extension database. Safe to call repeatedly or on a nil Runtime.
func (r *Runtime) Close() error {
	if r == nil {
		return nil
	}
	r.closeOnce.Do(func() {
		r.platquality.Close()
		pinportErr := r.pinport.Close()
		ipqErr := r.ipq.Close()
		r.closeErr = errors.Join(pinportErr, ipqErr)
	})
	return r.closeErr
}
