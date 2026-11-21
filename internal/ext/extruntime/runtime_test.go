package extruntime_test

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Resinat/Resin/internal/api"
	"github.com/Resinat/Resin/internal/config"
	"github.com/Resinat/Resin/internal/ext/extruntime"
	"github.com/Resinat/Resin/internal/ext/extstate"
	"github.com/Resinat/Resin/internal/service"
	"github.com/Resinat/Resin/internal/state"
)

const (
	adminToken = "test-admin-token"
	configPath = "/api/v1/ext/config"
)

func TestStartFreshV10(t *testing.T) {
	stateDir := bootstrapStateDir(t)
	db := openStateDB(t, stateDir)
	assertMigration(t, db, "schema_migrations", 10)

	rt := startRuntime(t, stateDir)
	if rt.Config == nil || rt.Registry == nil {
		t.Fatal("extension runtime is missing its configuration manager or route registry")
	}
	assertMigration(t, db, extstate.ExtMigrationsTable, 1)
	assertMigration(t, db, "schema_migrations", 10)

	handler := newAPIHandler()
	assertGETStatus(t, handler, configPath, adminToken, http.StatusOK)
	assertGETStatus(t, handler, configPath, "", http.StatusUnauthorized)
}

func TestStartInvalidPersistedConfigCleansUp(t *testing.T) {
	stateDir := bootstrapStateDir(t)
	db := openStateDB(t, stateDir)
	if err := extstate.MigrateExt(db); err != nil {
		t.Fatalf("migrate extension state: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO ext_config (key, value_json, updated_at_ns)
		VALUES ('pinport_port_start', '0', 0)`); err != nil {
		t.Fatalf("insert invalid configuration: %v", err)
	}

	baseline := extruntime.OpenHandles()
	rt, err := extruntime.Start(stateDir)
	if rt != nil {
		t.Cleanup(func() { _ = rt.Close() })
		t.Error("Start returned a runtime for invalid configuration")
	}
	if err == nil || !strings.Contains(err.Error(), "pinport_port_start") {
		t.Fatalf("Start error = %v, want a pinport_port_start validation error", err)
	}
	if got := extruntime.OpenHandles(); got != baseline {
		t.Errorf("OpenHandles after failed Start = %d, want %d", got, baseline)
	}
	assertGETStatus(t, newAPIHandler(), configPath, adminToken, http.StatusNotFound)
}

func TestCloseIdempotent(t *testing.T) {
	stateDir := bootstrapStateDir(t)
	const previousRoute = "/api/v1/ext/previous"
	restore := api.SetExtensionRoutes(func(mux *http.ServeMux) {
		mux.HandleFunc("GET "+previousRoute, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		})
	})
	t.Cleanup(restore)

	baseline := extruntime.OpenHandles()
	rt := startRuntime(t, stateDir)
	if got := extruntime.OpenHandles(); got != baseline+1 {
		t.Errorf("OpenHandles after Start = %d, want %d", got, baseline+1)
	}
	assertGETStatus(t, newAPIHandler(), previousRoute, adminToken, http.StatusNotFound)
	for range 2 {
		if err := rt.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if got := extruntime.OpenHandles(); got != baseline {
			t.Errorf("OpenHandles after Close = %d, want %d", got, baseline)
		}
	}
	handler := newAPIHandler()
	assertGETStatus(t, handler, configPath, adminToken, http.StatusNotFound)
	assertGETStatus(t, handler, previousRoute, adminToken, http.StatusNoContent)

	var nilRuntime *extruntime.Runtime
	if err := nilRuntime.Close(); err != nil {
		t.Errorf("nil runtime Close: %v", err)
	}
}

func bootstrapStateDir(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	_, closer, err := state.PersistenceBootstrap(stateDir, filepath.Join(root, "cache"))
	if err != nil {
		t.Fatalf("PersistenceBootstrap: %v", err)
	}
	t.Cleanup(func() {
		if err := closer.Close(); err != nil {
			t.Errorf("close persistence: %v", err)
		}
	})
	return stateDir
}

func openStateDB(t *testing.T, stateDir string) *sql.DB {
	t.Helper()
	db, err := state.OpenDB(filepath.Join(stateDir, "state.db"))
	if err != nil {
		t.Fatalf("open state.db: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close state.db: %v", err)
		}
	})
	return db
}

func assertMigration(t *testing.T, db *sql.DB, table string, want int) {
	t.Helper()
	var version int
	var dirty bool
	if err := db.QueryRow("SELECT version, dirty FROM "+table).Scan(&version, &dirty); err != nil {
		t.Fatalf("read %s: %v", table, err)
	}
	if version != want || dirty {
		t.Errorf("%s has version=%d dirty=%t, want version=%d dirty=false", table, version, dirty, want)
	}
}

func startRuntime(t *testing.T, stateDir string) *extruntime.Runtime {
	t.Helper()
	rt, err := extruntime.Start(stateDir)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		if err := rt.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return rt
}

func newAPIHandler() http.Handler {
	var runtimeCfg atomic.Pointer[config.RuntimeConfig]
	runtimeCfg.Store(config.NewDefaultRuntimeConfig())
	const bodyLimit = 1 << 20
	envCfg := &config.EnvConfig{APIMaxBodyBytes: bodyLimit}
	return api.NewServer(0, adminToken, service.SystemInfo{}, &runtimeCfg, envCfg, nil, bodyLimit, nil, nil).Handler()
}

func assertGETStatus(t *testing.T, handler http.Handler, path, token string, want int) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != want {
		t.Errorf("GET %s returned %d, want %d, body = %s", path, rec.Code, want, rec.Body)
	}
}
