// Package extruntime assembles the Resin extensions and owns their lifecycle.
package extruntime

import (
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/Resinat/Resin/internal/api"
	"github.com/Resinat/Resin/internal/ext/extapi"
	"github.com/Resinat/Resin/internal/ext/extconfig"
	"github.com/Resinat/Resin/internal/ext/extstate"
)

// Runtime owns the extension database and route registration.
type Runtime struct {
	Config   *extconfig.Manager
	Registry *extapi.Registry

	db            *sql.DB
	restoreRoutes func()
	closeOnce     sync.Once
	closeErr      error
}

var openHandles atomic.Int64

// OpenHandles returns the number of open extension state.db handles.
func OpenHandles() int {
	return int(openHandles.Load())
}

// Start opens extension storage, loads configuration, and installs the route
// hook for API servers built while the runtime is active.
func Start(stateDir string) (_ *Runtime, err error) {
	db, err := extstate.Open(stateDir)
	if err != nil {
		return nil, fmt.Errorf("open extension state: %w", err)
	}
	rt := &Runtime{db: db}
	openHandles.Add(1)
	defer func() {
		if err != nil {
			if closeErr := rt.Close(); closeErr != nil {
				err = errors.Join(err, closeErr)
			}
		}
	}()

	rt.Config, err = extconfig.NewManager(db)
	if err != nil {
		return nil, err
	}
	rt.Registry = &extapi.Registry{}
	extapi.RegisterConfig(rt.Registry, rt.Config)
	rt.restoreRoutes = api.SetExtensionRoutes(rt.Registry.Install)
	return rt, nil
}

// Close restores the previous route hook and closes extension storage.
func (r *Runtime) Close() error {
	if r == nil || r.db == nil {
		return nil
	}
	r.closeOnce.Do(func() {
		if r.restoreRoutes != nil {
			r.restoreRoutes()
		}
		if err := r.db.Close(); err != nil {
			r.closeErr = fmt.Errorf("close extension state: %w", err)
		}
		openHandles.Add(-1)
	})
	return r.closeErr
}
