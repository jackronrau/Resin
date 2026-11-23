package wiring

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/Resinat/Resin/internal/ext/extapi"
	ipqualitystore "github.com/Resinat/Resin/internal/ext/ipquality/store"
	"github.com/Resinat/Resin/internal/ext/pinport/pinportapi"
	"github.com/Resinat/Resin/internal/subscription"
)

const pinnedPortsPath = "/api/v1/ext/pinned-ports"

func TestCandidatesCountHealthyEnabledNodesPerIPv4(t *testing.T) {
	f := newFixture(t)
	pool := f.deps.Pool
	openIP := netip.MustParseAddr("192.0.2.3")
	disabledIP := netip.MustParseAddr("192.0.2.10")
	for _, n := range []struct {
		name    string
		sub     *subscription.Subscription
		ip      netip.Addr
		healthy bool
	}{
		{name: "disabled-only", sub: f.disabled, ip: disabledIP, healthy: true},
		{name: "open-only", sub: f.enabled, ip: openIP},
		{name: "healthy-other", sub: f.enabled, ip: otherIP, healthy: true},
		{name: "healthy-mapped", sub: f.enabled, ip: netip.MustParseAddr("::ffff:192.0.2.2"), healthy: true},
		{name: "open-other", sub: f.enabled, ip: otherIP},
		{name: "disabled-other", sub: f.disabled, ip: otherIP, healthy: true},
		{name: "healthy-bound", sub: f.enabled, ip: boundIP, healthy: true},
		{name: "ipv6", sub: f.enabled, ip: netip.MustParseAddr("2001:db8::1"), healthy: true},
		{name: "unset", sub: f.enabled, healthy: true},
	} {
		entry := addNode(t, pool, n.sub, n.name, n.ip)
		if n.healthy {
			pool.RecordResult(entry.Hash, true)
		}
	}

	want := []pinportapi.Candidate{
		{IP: boundIP, HealthyNodes: 1},
		{IP: otherIP, HealthyNodes: 2},
		{IP: openIP, HealthyNodes: 0},
		{IP: disabledIP, HealthyNodes: 0},
	}
	if got := (Candidates{pool: pool}).EgressIPs(); !slices.Equal(got, want) {
		t.Fatalf("EgressIPs() = %+v, want %+v", got, want)
	}
}

func TestStartRegistersPinnedPortRoutes(t *testing.T) {
	f := newFixture(t)
	f.deps.Registry = &extapi.Registry{}
	f.deps.GeoCountry = func(ip netip.Addr) string {
		if ip == f.binding.IP {
			return "CA"
		}
		return ""
	}
	f.deps.Token = "test-proxy-token"
	if _, err := f.config.Patch([]byte(`{"public_host":"proxy.example.test"}`)); err != nil {
		t.Fatal(err)
	}
	pool := f.deps.Pool
	for _, name := range []string{"candidate-one", "candidate-two"} {
		entry := addNode(t, pool, f.enabled, name, otherIP)
		pool.RecordResult(entry.Hash, true)
	}
	f.start(t)

	score := 83
	if err := ipqualitystore.New(f.deps.DB).Upsert(ipqualitystore.Record{
		IP: f.binding.IP.String(), Status: ipqualitystore.StatusOK, Score: &score,
	}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	f.deps.Registry.Install(mux)
	for _, route := range []struct {
		method string
		suffix string
	}{
		{http.MethodGet, ""},
		{http.MethodPost, ""},
		{http.MethodPost, "/batch"},
		{http.MethodGet, "/export"},
		{http.MethodGet, "/{id}"},
		{http.MethodPatch, "/{id}"},
		{http.MethodDelete, "/{id}"},
		{http.MethodGet, "/{id}/recommendations"},
		{http.MethodPost, "/{id}/actions/switch"},
	} {
		path := pinnedPortsPath + strings.ReplaceAll(route.suffix, "{id}", f.binding.ID)
		req := httptest.NewRequest(route.method, path, nil)
		want := route.method + " " + pinnedPortsPath + route.suffix
		if _, got := mux.Handler(req); got != want {
			t.Errorf("pattern for %s %s = %q, want %q", route.method, path, got, want)
		}
	}

	get := func(path string) []byte {
		t.Helper()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s returned %d, want 200. Body: %s", path, rec.Code, rec.Body)
		}
		return rec.Body.Bytes()
	}
	var list struct {
		Items []struct {
			ID      string              `json:"id"`
			Port    int                 `json:"port"`
			IP      string              `json:"ip"`
			Country string              `json:"country"`
			Quality *pinportapi.Quality `json:"quality"`
		} `json:"items"`
	}
	if err := json.Unmarshal(get(pinnedPortsPath), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 {
		t.Fatalf("listed %d bindings, want one", len(list.Items))
	}
	binding := list.Items[0]
	if binding.ID != f.binding.ID || binding.Port != f.binding.Port || binding.IP != f.binding.IP.String() || binding.Country != "ca" {
		t.Errorf("listed binding = %+v, want %s at %s:%d with country ca", binding, f.binding.ID, f.binding.IP, f.binding.Port)
	}
	if binding.Quality == nil || binding.Quality.Score == nil || *binding.Quality.Score != score {
		t.Errorf("list quality = %+v, want score %d", binding.Quality, score)
	}

	export := string(get(pinnedPortsPath + "/export?format=hpup"))
	if !strings.HasPrefix(export, "proxy.example.test:") || !strings.Contains(export, f.deps.Token) {
		t.Errorf("export = %q, want configured host and proxy token", export)
	}

	var recommendations struct {
		Items []struct {
			IP           string `json:"ip"`
			HealthyNodes int    `json:"healthy_nodes"`
		} `json:"items"`
	}
	if err := json.Unmarshal(get(pinnedPortsPath+"/"+f.binding.ID+"/recommendations"), &recommendations); err != nil {
		t.Fatal(err)
	}
	if len(recommendations.Items) != 1 || recommendations.Items[0].IP != otherIP.String() || recommendations.Items[0].HealthyNodes != 2 {
		t.Errorf("recommendations = %+v, want %s with 2 healthy nodes", recommendations.Items, otherIP)
	}
}

func TestStartWithoutRegistryOrOnFailureRegistersNothing(t *testing.T) {
	assertNoRoutes := func(t *testing.T, registry *extapi.Registry) {
		t.Helper()
		mux := http.NewServeMux()
		if registry != nil {
			registry.Install(mux)
		}
		req := httptest.NewRequest(http.MethodGet, pinnedPortsPath, nil)
		if _, pattern := mux.Handler(req); pattern != "" {
			t.Errorf("pattern for GET %s = %q, want no match", pinnedPortsPath, pattern)
		}
	}

	t.Run("nil registry", func(t *testing.T) {
		f := newFixture(t)
		f.start(t)
		assertNoRoutes(t, f.deps.Registry)
	})
	t.Run("startup failure", func(t *testing.T) {
		f := newFixture(t)
		f.deps.Registry = &extapi.Registry{}
		injected := errors.New("injected startup failure")
		f.deps.afterStep = func(step startStep) error {
			if step == hintInstalled {
				return injected
			}
			return nil
		}
		if r, err := Start(t.Context(), f.deps); r != nil || !errors.Is(err, injected) {
			t.Fatalf("Start = %v, %v, want nil and %v", r, err, injected)
		}
		assertNoRoutes(t, f.deps.Registry)
	})
}
