// Package wiring assembles the IP quality extension for Resin.
package wiring

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/netip"
	"sync"
	"time"

	"github.com/Resinat/Resin/internal/api"
	"github.com/Resinat/Resin/internal/ext/extconfig"
	"github.com/Resinat/Resin/internal/ext/extruntime"
	"github.com/Resinat/Resin/internal/ext/ipquality"
	"github.com/Resinat/Resin/internal/ext/ipquality/ipqapi"
	"github.com/Resinat/Resin/internal/ext/ipquality/nodelist"
	"github.com/Resinat/Resin/internal/ext/ipquality/source"
	"github.com/Resinat/Resin/internal/ext/ipquality/store"
	"github.com/Resinat/Resin/internal/geoip"
	"github.com/Resinat/Resin/internal/node"
	"github.com/Resinat/Resin/internal/topology"
)

// Options overrides production dependencies for integration tests.
type Options struct {
	FetcherFactory ipquality.FetcherFactory
	Sources        []source.Source // nil selects the production sources
	GeoIPOpen      geoip.OpenFunc
}

// GeoIPOpener returns the opener for Resin's shared GeoIP service.
func (o Options) GeoIPOpener() geoip.OpenFunc {
	if o.GeoIPOpen != nil {
		return o.GeoIPOpen
	}
	return geoip.MMDBOpen
}

// Runtime owns the extension lifecycle and its shared state.db handle.
type Runtime struct {
	ext             *extruntime.Runtime
	service         *ipquality.Service
	restoreNodeList func()
	unsubscribe     func()

	mu        sync.RWMutex
	started   bool
	closed    bool
	closeOnce sync.Once
	closeErr  error
}

// New migrates the shared extension database and installs the API and topology
// hooks. Call it before building the API server or starting topology workers.
func New(stateDir string, pool *topology.GlobalNodePool, triggerProbe func(node.Hash), geoCountry func(netip.Addr) string, opts Options) (*Runtime, error) {
	ext, err := extruntime.Start(stateDir)
	if err != nil {
		return nil, err
	}
	db := ext.Config.StateDB()
	if err := store.Migrate(db); err != nil {
		return nil, errors.Join(fmt.Errorf("migrate IP quality: %w", err), ext.Close())
	}
	records := store.New(db)
	nodes := newNodeView(pool)
	if opts.FetcherFactory == nil {
		opts.FetcherFactory = nodes.fetcher
	}
	if opts.Sources == nil {
		opts.Sources = []source.Source{
			source.NewProxycheck(),
			source.NewScamalytics(),
			source.NewStopForumSpam(),
			source.NewDNSBL(source.DNSBLOptions{}),
			source.NewIPAPI(),
			source.NewIP2Location(),
			source.NewRDAP(),
		}
	}
	quality := ipquality.New(ipquality.Options{
		Store:              records,
		Nodes:              nodes,
		FetcherFactory:     opts.FetcherFactory,
		TriggerEgressProbe: triggerProbe,
		GeoCountry:         geoCountry,
		Clock:              reconcileClock{config: ext.Config},
		Sources:            opts.Sources,
	})
	r := &Runtime{ext: ext, service: quality}
	ipqapi.Register(ext.Registry, records, quality, nil)
	r.restoreNodeList = api.SetNodeListExtension(nodelist.New(records))
	pool.SetOnEgressIPChanged(r.onEgressIPChanged)
	return r, nil
}

// Ext returns the shared extension runtime owned by r.
func (r *Runtime) Ext() *extruntime.Runtime {
	return r.ext
}

// Start applies the current settings, starts workers and seeds the queue with
// the restored topology. Call it after bootstrap and before serving the API.
func (r *Runtime) Start() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.started || r.closed {
		return
	}
	r.unsubscribe = r.ext.Config.Subscribe(r.onConfigChanged)
	r.service.ApplyConfig(r.ext.Config.Snapshot())
	r.service.Start(context.Background())
	if err := r.service.StartupScan(); err != nil {
		log.Printf("[ipquality] startup scan: %v", err)
	}
	r.started = true
}

func (r *Runtime) onConfigChanged(old, next *extconfig.Config) {
	if old.IPQualityWorkers == next.IPQualityWorkers && maps.Equal(old.IPQualitySources, next.IPQualitySources) {
		return
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !r.closed {
		r.service.ApplyConfig(next)
	}
}

func (r *Runtime) onEgressIPChanged(hash node.Hash, _, ip netip.Addr) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.started && !r.closed {
		if err := r.service.OnEgressIPChanged(hash, ip); err != nil {
			log.Printf("[ipquality] enqueue egress %s: %v", ip, err)
		}
	}
}

// Close drains IP quality work before closing the shared extension database.
func (r *Runtime) Close() error {
	if r == nil {
		return nil
	}
	r.closeOnce.Do(func() {
		// The topology setter is only safe before producers start. Gate
		// callbacks here while Resin shuts down the remaining producers.
		r.mu.Lock()
		r.closed = true
		r.mu.Unlock()
		if r.unsubscribe != nil {
			r.unsubscribe()
		}
		r.service.Stop()
		r.restoreNodeList()
		r.closeErr = r.ext.Close()
	})
	return r.closeErr
}

type reconcileClock struct{ config *extconfig.Manager }

func (reconcileClock) Now() time.Time { return time.Now() }

func (c reconcileClock) NewTicker(time.Duration) ipquality.Ticker {
	return ticker{time.NewTicker(c.config.Snapshot().IPQualityReconcileInterval.Std())}
}

type ticker struct{ *time.Ticker }

func (t ticker) C() <-chan time.Time { return t.Ticker.C }
