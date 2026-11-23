package ipqapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Resinat/Resin/internal/api"
	"github.com/Resinat/Resin/internal/config"
	"github.com/Resinat/Resin/internal/ext/extapi"
	"github.com/Resinat/Resin/internal/ext/ipquality"
	"github.com/Resinat/Resin/internal/ext/ipquality/checkservice"
	"github.com/Resinat/Resin/internal/ext/ipquality/store"
	"github.com/Resinat/Resin/internal/service"
	"github.com/Resinat/Resin/internal/state"
)

const (
	ip1 = "192.0.2.1"
	ip2 = "192.0.2.2"
	ip3 = "192.0.2.3"
	ip4 = "192.0.2.4"
	ip5 = "192.0.2.5"
	ip6 = "192.0.2.6"
	ip7 = "192.0.2.7"
	ip8 = "192.0.2.8"
)

func TestIPQualityListFilters(t *testing.T) {
	registry, _ := testRegistry(t, func(ip netip.Addr) bool {
		return ip.String() == ip2 || ip.String() == ip4
	})
	mux := http.NewServeMux()
	registry.Install(mux)
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"min_score=70", []string{ip1, ip3, ip4}},
		{"max_score=70", []string{ip1, ip2, ip3}},
		{"min_score=70&max_score=70", []string{ip1, ip3}},
		{"usage=residential&usage=hosting", []string{ip1, ip2}},
		{"usage=residential,business", []string{ip1, ip4}},
		{"usage=mobile,%20hosting&usage=business", []string{ip2, ip3, ip4}},
		{"native=true", []string{ip1, ip3}},
		{"native=false", []string{ip2, ip4}},
		{"country=US", []string{ip1, ip4}},
		{"asn=64503", []string{ip2, ip3}},
		{"status=ok", []string{ip1, ip2, ip3, ip4}},
		{"status=pending", []string{ip5}},
		{"status=insufficient_sources", []string{ip6}},
		{"status=failed", []string{ip7}},
		{"has_pinned_port=true", []string{ip2, ip4}},
		{"has_pinned_port=false", []string{ip1, ip3, ip5, ip6, ip7}},
		{"min_score=70&max_score=100&usage=residential,business&native=false&country=us&asn=64501&status=ok&has_pinned_port=true", []string{ip4}},
		{"usage=mobile&country=us", nil},
	} {
		t.Run(tc.query, func(t *testing.T) {
			assertPage(t, mux, tc.query, tc.want, len(tc.want), 50, 0)
		})
	}

	t.Run("provider absent", func(t *testing.T) {
		mux := testMux(t)
		assertPage(t, mux, "has_pinned_port=true", nil, 0, 50, 0)
		assertPage(t, mux, "has_pinned_port=false", []string{ip1, ip2, ip3, ip4, ip5, ip6, ip7}, 7, 50, 0)
		assertPage(t, mux, "has_pinned_port=false&country=us&limit=1&offset=1", []string{ip4}, 2, 1, 1)
	})
}

func TestIPQualityListSortPagination(t *testing.T) {
	registry, _ := testRegistry(t, func(ip netip.Addr) bool { return ip.String() == ip2 || ip.String() == ip4 })
	mux := http.NewServeMux()
	registry.Install(mux)
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"sort_by=score&sort_order=asc", []string{ip2, ip1, ip3, ip4, ip5, ip6, ip7}},
		{"sort_by=score&sort_order=DESC", []string{ip4, ip1, ip3, ip2, ip5, ip6, ip7}},
		{"sort_by=checked_at&sort_order=asc", []string{ip5, ip1, ip4, ip3, ip2, ip6, ip7}},
		{"sort_by=checked_at&sort_order=desc", []string{ip7, ip6, ip2, ip3, ip1, ip4, ip5}},
		{"sort_by=country&sort_order=asc", []string{ip2, ip3, ip1, ip4, ip5, ip6, ip7}},
		{"sort_by=country&sort_order=desc", []string{ip1, ip4, ip3, ip2, ip5, ip6, ip7}},
		{"sort_by=asn&sort_order=asc", []string{ip4, ip1, ip2, ip3, ip5, ip6, ip7}},
		{"sort_by=asn&sort_order=desc", []string{ip2, ip3, ip1, ip4, ip5, ip6, ip7}},
		{"sort_by=score", []string{ip2, ip1, ip3, ip4, ip5, ip6, ip7}},
	} {
		t.Run(tc.query, func(t *testing.T) {
			assertPage(t, mux, tc.query, tc.want, 7, 50, 0)
		})
	}
	for _, tc := range []struct {
		query                string
		want                 []string
		total, limit, offset int
	}{
		{"limit=2", []string{ip1, ip2}, 7, 2, 0},
		{"limit=2&offset=2", []string{ip3, ip4}, 7, 2, 2},
		{"limit=2&offset=6", []string{ip7}, 7, 2, 6},
		{"limit=2&offset=7", nil, 7, 2, 7},
		{"limit=2&offset=8", nil, 7, 2, 8},
		{"limit=0&offset=6", []string{ip7}, 7, 50, 6},
		{"limit=100000&offset=6", []string{ip7}, 7, 100000, 6},
		{"has_pinned_port=true&sort_by=score&sort_order=desc&limit=1&offset=1", []string{ip2}, 2, 1, 1},
		{"has_pinned_port=false&sort_by=score&sort_order=desc&limit=1&offset=1", []string{ip3}, 5, 1, 1},
		{"has_pinned_port=true&limit=1&offset=2", nil, 2, 1, 2},
	} {
		t.Run(tc.query, func(t *testing.T) {
			assertPage(t, mux, tc.query, tc.want, tc.total, tc.limit, tc.offset)
		})
	}
}

func TestIPQualityInvalidParams(t *testing.T) {
	mux := testMux(t)
	for _, query := range []string{
		"min_score=bad", "min_score=-1", "max_score=101", "max_score=1.5", "min_score=80&max_score=70",
		"usage=unknown", "usage=mobile&usage=unknown", "usage=mobile,", "usage=",
		"native=maybe", "native=1", "native=", "country=usa", "country=u1", "country=",
		"asn=AS64501", "asn=0", "asn=-1", "asn=4294967296", "status=done", "status=",
		"has_pinned_port=maybe", "has_pinned_port=1", "has_pinned_port=",
		"sort_by=unknown", "sort_order=up", "sort_by=Score",
		"limit=bad", "limit=-1", "limit=100001", "offset=-1", "offset=bad", "status=%ZZ",
	} {
		t.Run(query, func(t *testing.T) {
			rec := request(mux, http.MethodGet, route+"?"+query, "")
			assertAPIError(t, rec, http.StatusBadRequest, "INVALID_ARGUMENT")
		})
	}
}

func TestIPQualityStatsRoute(t *testing.T) {
	registry, quality := testRegistry(t, nil)
	if err := quality.Recheck(netip.MustParseAddr(ip8)); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	registry.Install(mux)
	rec := request(mux, http.MethodGet, route+"/stats", "")
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	var serviceFields map[string]json.RawMessage
	if err := json.Unmarshal(fields["service"], &serviceFields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"url", "healthy", "last_health_at_ns", "last_health_error", "consecutive_failures", "last_check_at_ns", "last_check_error"} {
		if _, ok := serviceFields[key]; !ok {
			t.Errorf("missing service field %q in %s", key, fields["service"])
		}
	}
	if len(serviceFields) != 7 || fields["sources"] != nil {
		t.Fatalf("unexpected stats fields: %s", rec.Body)
	}
	got := decode[struct {
		ipquality.Stats
		QueueLength int `json:"queue_length"`
	}](t, rec, http.StatusOK)
	wantCounts := map[string]int{
		store.StatusOK: 4, store.StatusPending: 1, store.StatusInsufficientSources: 1, store.StatusFailed: 1,
	}
	want := ipquality.Stats{
		Queue: ipquality.QueueStats{High: 1}, StatusCounts: wantCounts,
		Service: ipquality.ServiceStats{URL: "http://example.test"},
	}
	if !reflect.DeepEqual(got.Stats, want) || got.QueueLength != 1 {
		t.Fatalf("stats = %+v, want %+v and queue_length = 1", got, want)
	}
}

func TestIPQualityDetail(t *testing.T) {
	mux := testMux(t)
	rec := request(mux, http.MethodGet, route+"/"+ip1, "")
	got := decode[map[string]any](t, rec, http.StatusOK)
	const expected = `{
		"ip":"192.0.2.1", "status":"ok", "score":70, "usage":"residential", "usage_disputed":true,
		"is_native":true, "country":"us", "asn":64502, "as_org":"Example ISP", "blacklist_hits":0,
		"source_count":3,
		"sources":[{"source":"ippure","ok":true,"status":200,"ms":17,"via":"direct","error":""},
		           {"source":"ipsuper","ok":false,"status":503,"ms":10,"via":"","error":"unavailable"}],
		"check_summary":{"risk":30,"risk_level":null,"risk_source":"ippure","trust":null,"verdict":null},
		"raw":{"ok":true},
		"checked_at_ns":10, "updated_at_ns":11
	}`
	var want map[string]any
	if err := json.Unmarshal([]byte(expected), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("detail = %s, want %s", rec.Body, expected)
	}
	rec = request(mux, http.MethodGet, route+"?limit=1", "")
	page := decode[api.PageResponse[map[string]any]](t, rec, http.StatusOK)
	if len(page.Items) != 1 {
		t.Fatalf("list returned %d items, want 1", len(page.Items))
	}
	delete(want, "sources")
	delete(want, "check_summary")
	delete(want, "raw")
	if !reflect.DeepEqual(page.Items[0], want) {
		t.Fatalf("list summary = %v, want %v", page.Items[0], want)
	}

	assertAPIError(t, request(mux, http.MethodGet, route+"/"+ip8, ""), http.StatusNotFound, "NOT_FOUND")
	for _, invalid := range []string{"not-an-ip", "2001:db8::1", "::ffff:192.0.2.1"} {
		assertAPIError(t, request(mux, http.MethodGet, route+"/"+invalid, ""), http.StatusBadRequest, "INVALID_ARGUMENT")
	}
}

func TestIPQualityRecheckAccepted(t *testing.T) {
	registry, quality := testRegistry(t, nil)
	mux := http.NewServeMux()
	registry.Install(mux)
	recheck := func(ip string) *httptest.ResponseRecorder {
		return request(mux, http.MethodPost, route+"/"+ip+"/actions/recheck", "")
	}
	// A historical record alone does not make its IP a current egress IP.
	assertAPIError(t, recheck(ip2), http.StatusNotFound, "NOT_FOUND")
	assertAPIError(t, recheck("2001:db8::1"), http.StatusBadRequest, "INVALID_ARGUMENT")
	for _, ip := range []string{ip8, ip1, ip1} {
		if rec := recheck(ip); rec.Code != http.StatusAccepted {
			t.Fatalf("recheck %s returned %d, want 202, body = %s", ip, rec.Code, rec.Body)
		}
	}
	stats, err := quality.Stats()
	if err != nil || stats.Queue != (ipquality.QueueStats{High: 2}) || stats.InFlight != 0 {
		t.Fatalf("stats after recheck = %+v, error = %v, want two queued high-priority checks", stats, err)
	}
}

func TestIPQualityAuth(t *testing.T) {
	registry, quality := testRegistry(t, nil)
	restore := api.SetExtensionRoutes(registry.Install)
	defer restore()
	const token = "test-admin-token"
	var runtimeCfg atomic.Pointer[config.RuntimeConfig]
	runtimeCfg.Store(config.NewDefaultRuntimeConfig())
	const bodyLimit = 1024
	srv := api.NewServer(0, token, service.SystemInfo{}, &runtimeCfg,
		&config.EnvConfig{APIMaxBodyBytes: bodyLimit}, nil, bodyLimit, nil, nil)
	for _, tc := range []struct {
		name, method, path string
		status             int
	}{
		{"list", http.MethodGet, route, http.StatusOK},
		{"stats", http.MethodGet, route + "/stats", http.StatusOK},
		{"detail", http.MethodGet, route + "/" + ip1, http.StatusOK},
		{"recheck", http.MethodPost, route + "/" + ip8 + "/actions/recheck", http.StatusAccepted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, badToken := range []string{"", "wrong"} {
				rec := request(srv.Handler(), tc.method, tc.path, badToken)
				assertAPIError(t, rec, http.StatusUnauthorized, "UNAUTHORIZED")
			}
			stats, err := quality.Stats()
			if err != nil || stats.Queue.High != 0 {
				t.Fatalf("queue before authenticated request = %+v, error = %v", stats.Queue, err)
			}
			if rec := request(srv.Handler(), tc.method, tc.path, token); rec.Code != tc.status {
				t.Fatalf("status with admin token = %d, want %d, body = %s", rec.Code, tc.status, rec.Body)
			}
		})
	}
}

func testMux(t *testing.T) *http.ServeMux {
	t.Helper()
	registry, _ := testRegistry(t, nil)
	mux := http.NewServeMux()
	registry.Install(mux)
	return mux
}

func testRegistry(t *testing.T, pinned func(netip.Addr) bool) (*extapi.Registry, *ipquality.Service) {
	t.Helper()
	db, err := state.OpenDB(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	records := store.New(db)
	for _, row := range []store.Record{
		{
			IP: ip1, Status: store.StatusOK, Score: new(70), Usage: new("residential"), UsageDisputed: true,
			IsNative: new(true), Country: new("us"), ASN: new(64502), ASOrg: new("Example ISP"), BlacklistHits: new(0),
			SourceCount: 3,
			RiskScores: store.RiskScores{
				Sources: []checkservice.SourceStatus{
					{Source: "ippure", OK: true, Status: 200, MS: 17, Via: "direct"},
					{Source: "ipsuper", Status: 503, MS: 10, Error: "unavailable"},
				},
				Summary: &checkservice.ResultSummary{Risk: new(30.0), RiskSource: new("ippure")},
			},
			Raw:         json.RawMessage(`{"ok":true}`),
			CheckedAtNS: 10, UpdatedAtNS: 11,
		},
		{IP: ip2, Status: store.StatusOK, Score: new(40), Usage: new("hosting"), IsNative: new(false), Country: new("ca"), ASN: new(64503), CheckedAtNS: 40},
		{IP: ip3, Status: store.StatusOK, Score: new(70), Usage: new("mobile"), IsNative: new(true), Country: new("gb"), ASN: new(64503), CheckedAtNS: 30},
		{IP: ip4, Status: store.StatusOK, Score: new(90), Usage: new("business"), IsNative: new(false), Country: new("us"), ASN: new(64501), CheckedAtNS: 10},
		{IP: ip5, Status: store.StatusPending},
		{IP: ip6, Status: store.StatusInsufficientSources, CheckedAtNS: 50},
		{IP: ip7, Status: store.StatusFailed, CheckedAtNS: 60},
	} {
		if err := records.Upsert(row); err != nil {
			t.Fatalf("seed %s: %v", row.IP, err)
		}
	}
	nodes := testNodes{
		netip.MustParseAddr(ip1): {{Healthy: true, Enabled: true}},
		netip.MustParseAddr(ip8): {{}},
	}
	quality := ipquality.New(ipquality.Options{Store: records, Nodes: nodes, ServiceURL: "http://example.test"})
	registry := &extapi.Registry{}
	Register(registry, records, quality, pinned)
	return registry, quality
}

type testNodes map[netip.Addr][]ipquality.Node

func (n testNodes) NodesForEgressIP(ip netip.Addr) []ipquality.Node { return n[ip] }

func (n testNodes) RangeEgressIPs(yield func(netip.Addr) bool) {
	for ip := range n {
		if !yield(ip) {
			return
		}
	}
}

func request(handler http.Handler, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder, status int) T {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("HTTP status = %d, want %d, body = %s", rec.Code, status, rec.Body)
	}
	if contentType := rec.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", contentType)
	}
	var response T
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode %q: %v", rec.Body, err)
	}
	return response
}

func assertAPIError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	got := decode[api.ErrorResponse](t, rec, status).Error
	if got.Code != code || got.Message == "" {
		t.Fatalf("error = %+v, want code %q and a message", got, code)
	}
}

func assertPage(t *testing.T, handler http.Handler, query string, want []string, total, limit, offset int) {
	t.Helper()
	rec := request(handler, http.MethodGet, route+"?"+query, "")
	page := decode[api.PageResponse[summary]](t, rec, http.StatusOK)
	if page.Total != total || page.Limit != limit || page.Offset != offset || page.Items == nil {
		t.Fatalf("page = %s, want total=%d, limit=%d, offset=%d, and an items array", rec.Body, total, limit, offset)
	}
	got := make([]string, 0, len(page.Items))
	for _, item := range page.Items {
		got = append(got, item.IP)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("IP order = %v, want %v", got, want)
	}
}
