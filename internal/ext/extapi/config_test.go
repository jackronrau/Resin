package extapi

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/api"
	"github.com/Resinat/Resin/internal/config"
	"github.com/Resinat/Resin/internal/ext/extconfig"
	"github.com/Resinat/Resin/internal/ext/extstate"
	"github.com/Resinat/Resin/internal/service"
)

const (
	configPath       = "/api/v1/ext/config"
	defaultBodyLimit = 1 << 20
)

func TestExtConfigAuth(t *testing.T) {
	srv, _, _ := newConfigTestServer(t, defaultBodyLimit)
	for _, tc := range []struct {
		name   string
		method string
		token  string
		body   string
	}{
		{name: "GET without token", method: http.MethodGet},
		{name: "GET with wrong token", method: http.MethodGet, token: "wrong"},
		{name: "PATCH without token", method: http.MethodPatch, body: `{"ipquality_workers":6}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := request(srv, tc.method, configPath, tc.token, tc.body)
			requireAPIError(t, rec, http.StatusUnauthorized, "UNAUTHORIZED", "")
		})
	}
}

func TestExtConfigGetDefaults(t *testing.T) {
	srv, _, _ := newConfigTestServer(t, defaultBodyLimit)
	rec := request(srv, http.MethodGet, configPath, "tok", "")
	requireConfigResponse(t, rec, extconfig.Default())
	if !strings.Contains(rec.Body.String(), `"ipquality_failed_retry_interval":"15m0s"`) {
		t.Errorf("config JSON = %s, want failed retry interval 15m0s", rec.Body)
	}
}

func TestExtConfigPatchValid(t *testing.T) {
	srv, manager, db := newConfigTestServer(t, defaultBodyLimit)
	want := extconfig.Default()
	want.PublicHost = "proxy.example"
	want.IPQualityWorkers = 6
	want.IPQualityServiceURL = "http://example.test/checks"
	want.IPQualityServiceTimeout = config.Duration(2 * time.Minute)

	rec := request(srv, http.MethodPatch, configPath, "tok", `{"public_host":"proxy.example","ipquality_workers":6,"ipquality_service_url":"http://example.test/checks/","ipquality_service_timeout":"2m"}`)
	requireConfigResponse(t, rec, want)
	rec = request(srv, http.MethodGet, configPath, "tok", "")
	requireConfigResponse(t, rec, want)
	requireSnapshot(t, manager, want)
	requireSnapshot(t, newTestManager(t, db), want)
}

func TestExtConfigPatchFailedRetryInterval(t *testing.T) {
	srv, _, _ := newConfigTestServer(t, defaultBodyLimit)
	want := extconfig.Default()
	want.IPQualityFailedRetryInterval = config.Duration(30 * time.Minute)

	rec := request(srv, http.MethodPatch, configPath, "tok", `{"ipquality_failed_retry_interval":"30m"}`)
	requireConfigResponse(t, rec, want)
	rec = request(srv, http.MethodGet, configPath, "tok", "")
	requireConfigResponse(t, rec, want)
	if !strings.Contains(rec.Body.String(), `"ipquality_failed_retry_interval":"30m0s"`) {
		t.Errorf("config JSON = %s, want failed retry interval 30m0s", rec.Body)
	}
}

func TestExtConfigPatchInvalid(t *testing.T) {
	srv, manager, db := newConfigTestServer(t, defaultBodyLimit)
	want := manager.Snapshot()
	for _, tc := range []struct {
		name    string
		body    string
		message string
	}{
		{name: "zero port", body: `{"pinport_port_start":0}`, message: "pinport_port_start"},
		{name: "reversed port range", body: `{"pinport_port_start":21000}`, message: "pinport_port_end"},
		{name: "bad CIDR", body: `{"pinport_client_allowlist":["192.0.2.1/33"]}`, message: "pinport_client_allowlist[0]"},
		{name: "zero workers", body: `{"ipquality_workers":0}`, message: "ipquality_workers"},
		{name: "legacy source settings", body: `{"ipquality_sources":{}}`, message: "ipquality_sources: unknown field"},
		{name: "service URL query", body: `{"ipquality_service_url":"http://example.test/?q=1"}`, message: "ipquality_service_url"},
		{name: "service timeout too short", body: `{"ipquality_service_timeout":"999ms"}`, message: "ipquality_service_timeout"},
		{name: "failed retry interval too short", body: `{"ipquality_failed_retry_interval":"30s"}`, message: "ipquality_failed_retry_interval: must be between 1m and 24h"},
		{name: "scheme in public host", body: `{"public_host":"https://proxy.example"}`, message: "public_host"},
		{name: "short probe interval", body: `{"pinport_egress_probe_interval":"1s"}`, message: "pinport_egress_probe_interval"},
		{name: "unknown field", body: `{"ipquality_workers":6,"unknown_field":true}`, message: "unknown_field"},
		{name: "null field", body: `{"public_host":null}`, message: "public_host"},
		{name: "wrong field type", body: `{"ipquality_workers":"six"}`, message: "ipquality_workers"},
		{name: "null body", body: `null`, message: "JSON object"},
		{name: "non-object", body: `[]`, message: "JSON object"},
		{name: "malformed JSON", body: `{"public_host":`, message: "JSON object"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := request(srv, http.MethodPatch, configPath, "tok", tc.body)
			requireAPIError(t, rec, http.StatusBadRequest, "INVALID_ARGUMENT", tc.message)
			rec = request(srv, http.MethodGet, configPath, "tok", "")
			requireConfigResponse(t, rec, want)
			requireSnapshot(t, manager, want)
		})
	}
	requireSnapshot(t, newTestManager(t, db), want)
}

func TestExtConfigPatchTooLarge(t *testing.T) {
	const limit = 64
	srv, manager, _ := newConfigTestServer(t, limit)
	want := manager.Snapshot()
	body := `{"ipquality_workers":6}` + strings.Repeat(" ", limit)
	rec := request(srv, http.MethodPatch, configPath, "tok", body)
	requireAPIError(t, rec, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "64 bytes")
	requireSnapshot(t, manager, want)
}

func newConfigTestServer(t *testing.T, limit int64) (*api.Server, *extconfig.Manager, *sql.DB) {
	t.Helper()
	db, err := extstate.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open state database: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close state database: %v", err)
		}
	})
	manager := newTestManager(t, db)
	var registry Registry
	RegisterConfig(&registry, manager)
	restore := api.SetExtensionRoutes(registry.Install)
	defer restore()
	return newTestServer(limit), manager, db
}

func newTestServer(limit int64) *api.Server {
	runtimeCfg := &atomic.Pointer[config.RuntimeConfig]{}
	runtimeCfg.Store(config.NewDefaultRuntimeConfig())
	envCfg := &config.EnvConfig{APIMaxBodyBytes: int(limit)}
	systemInfo := service.SystemInfo{Version: "1.0.0-test"}
	return api.NewServer(0, "tok", systemInfo, runtimeCfg, envCfg, nil, limit, nil, nil)
}

func newTestManager(t *testing.T, db *sql.DB) *extconfig.Manager {
	t.Helper()
	manager, err := extconfig.NewManager(db)
	if err != nil {
		t.Fatalf("create config manager: %v", err)
	}
	return manager
}

func request(srv *api.Server, method, path, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

func requireConfigResponse(t *testing.T, rec *httptest.ResponseRecorder, want *extconfig.Config) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body = %s", rec.Code, http.StatusOK, rec.Body)
	}
	wantJSON, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("marshal expected config: %v", err)
	}
	if got := bytes.TrimSpace(rec.Body.Bytes()); !bytes.Equal(got, wantJSON) {
		t.Errorf("config JSON = %s, want %s", got, wantJSON)
	}
}

func requireSnapshot(t *testing.T, manager *extconfig.Manager, want *extconfig.Config) {
	t.Helper()
	if got := manager.Snapshot(); !reflect.DeepEqual(got, want) {
		t.Errorf("snapshot = %+v, want %+v", got, want)
	}
}

func requireAPIError(t *testing.T, rec *httptest.ResponseRecorder, status int, code, message string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d, body = %s", rec.Code, status, rec.Body)
	}
	var response api.ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode error response: %v", err)
	}
	if response.Error.Code != code || !strings.Contains(response.Error.Message, message) {
		t.Errorf("error = %+v, want code %q and message containing %q", response.Error, code, message)
	}
}
