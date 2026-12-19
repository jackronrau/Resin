// Package wiring assembles the IP quality extension for Resin.
package wiring

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/Resinat/Resin/internal/api"
	"github.com/Resinat/Resin/internal/ext/extconfig"
	"github.com/Resinat/Resin/internal/ext/extruntime"
	"github.com/Resinat/Resin/internal/ext/ipquality"
	"github.com/Resinat/Resin/internal/ext/ipquality/ipqapi"
	"github.com/Resinat/Resin/internal/ext/ipquality/nodelist"
	"github.com/Resinat/Resin/internal/ext/ipquality/store"
	pinportstore "github.com/Resinat/Resin/internal/ext/pinport/store"
	"github.com/Resinat/Resin/internal/node"
	"github.com/Resinat/Resin/internal/topology"
)

// Options overrides production dependencies for integration tests.
type Options struct {
	HTTPClient *http.Client
}

// Runtime owns the extension lifecycle and its shared state.db handle.
type Runtime struct {
	ext             *extruntime.Runtime
	records         *store.Store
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
func New(stateDir string, pool *topology.GlobalNodePool, opts Options) (*Runtime, error) {
	ext, err := extruntime.Start(stateDir)
	if err != nil {
		return nil, err
	}
	db := ext.Config.StateDB()
	if err := store.Migrate(db); err != nil {
		return nil, errors.Join(fmt.Errorf("migrate IP quality: %w", err), ext.Close())
	}
	records := store.New(db)
	isPinned := pinnedIPChecker(db)
	cfg := ext.Config.Snapshot()
	quality := ipquality.New(ipquality.Options{
		Store: records, Nodes: newNodeView(pool), PinnedIPChecker: isPinned,
		Clock: reconcileClock{config: ext.Config}, Workers: cfg.IPQualityWorkers,
		ServiceURL: cfg.IPQualityServiceURL, ServiceTimeout: cfg.IPQualityServiceTimeout.Std(),
		FailedRetryInterval: cfg.IPQualityFailedRetryInterval.Std(),
		HTTPClient:          opts.HTTPClient,
	})
	r := &Runtime{ext: ext, records: records, service: quality}
	ipqapi.Register(ext.Registry, records, quality, isPinned)
	r.restoreNodeList = api.SetNodeListExtension(nodelist.New(records))
	pool.SetOnEgressIPChanged(r.onEgressIPChanged)
	return r, nil
}

// Ext returns the shared extension runtime owned by r.
func (r *Runtime) Ext() *extruntime.Runtime {
	return r.ext
}

// Records returns the shared IP quality store owned by r.
func (r *Runtime) Records() *store.Store {
	if r == nil {
		return nil
	}
	return r.records
}

// SetOnRecordUpdated registers or clears a callback invoked whenever an IP
// quality check persists a record.
func (r *Runtime) SetOnRecordUpdated(fn func(netip.Addr, store.Record)) {
	if r == nil || r.service == nil {
		return
	}
	r.service.SetOnRecordUpdated(fn)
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
	if err := r.service.StartupScan(); err != nil {
		log.Printf("[ipquality] startup scan: %v", err)
	}
	r.service.Start(context.Background())
	r.started = true
}

func (r *Runtime) onConfigChanged(old, next *extconfig.Config) {
	if old.IPQualityWorkers == next.IPQualityWorkers &&
		old.IPQualityServiceURL == next.IPQualityServiceURL &&
		old.IPQualityServiceTimeout == next.IPQualityServiceTimeout &&
		old.IPQualityFailedRetryInterval == next.IPQualityFailedRetryInterval {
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

func pinnedIPChecker(db *sql.DB) func(netip.Addr) bool {
	return func(ip netip.Addr) bool {
		rows, err := pinportstore.ListByIP(context.Background(), db, ip.Unmap())
		return err == nil && len(rows) > 0
	}
}

type reconcileClock struct{ config *extconfig.Manager }

func (reconcileClock) Now() time.Time { return time.Now() }

func (c reconcileClock) NewTicker(time.Duration) ipquality.Ticker {
	return ticker{time.NewTicker(c.config.Snapshot().IPQualityReconcileInterval.Std())}
}

type ticker struct{ *time.Ticker }

func (t ticker) C() <-chan time.Time { return t.Ticker.C }
