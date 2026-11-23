package nodelist_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Resinat/Resin/internal/api"
	"github.com/Resinat/Resin/internal/ext/ipquality/nodelist"
	"github.com/Resinat/Resin/internal/ext/ipquality/store"
	"github.com/Resinat/Resin/internal/node"
	"github.com/Resinat/Resin/internal/service"
	"github.com/Resinat/Resin/internal/subscription"
	"github.com/Resinat/Resin/internal/testutil"
	"github.com/Resinat/Resin/internal/topology"
)

const adminToken = "node-list-test-token"

type fakeSource struct {
	summaries map[string]store.Summary
	calls     [][]string
}

func (s *fakeSource) Summaries(ips []string) (map[string]store.Summary, error) {
	s.calls = append(s.calls, slices.Clone(ips))
	result := make(map[string]store.Summary)
	for _, ip := range ips {
		if summary, ok := s.summaries[ip]; ok {
			result[ip] = summary
		}
	}
	return result, nil
}

func pointer[T any](value T) *T { return &value }

type fixture struct {
	handler  http.Handler
	upstream http.Handler
	source   *fakeSource
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	source := &fakeSource{summaries: map[string]store.Summary{
		"192.0.2.1": {Score: pointer(75), Usage: pointer("residential"), Native: pointer(false)},
		"192.0.2.2": {Score: pointer(0), Usage: pointer("mobile"), Native: pointer(true)},
		"192.0.2.3": {Score: pointer(100), Usage: pointer("hosting"), Native: pointer(false)},
		"192.0.2.4": {Score: pointer(75), Usage: pointer("business"), Native: pointer(true)},
		"192.0.2.6": {Score: pointer(55)},
	}}
	subMgr := topology.NewSubscriptionManager()
	pool := topology.NewGlobalNodePool(topology.PoolConfig{
		SubLookup:              subMgr.Lookup,
		MaxConsecutiveFailures: func() int { return 3 },
		MaxLatencyTableEntries: 32,
	})
	cp := &service.ControlPlaneService{Pool: pool, SubMgr: subMgr}
	sub := subscription.NewSubscription("11111111-1111-1111-1111-111111111111", "test", "", true, false)
	subMgr.Register(sub)
	for i, data := range []struct {
		tag     string
		ip      string
		healthy bool
	}{
		{"alpha", "192.0.2.1", true},
		{"bravo", "192.0.2.2", true},
		{"charlie", "192.0.2.3", false},
		{"delta", "192.0.2.4", true},
		{"echo", "192.0.2.1", false},
		{"foxtrot", "192.0.2.5", true},
		{"golf", "", false},
		{"hotel", "192.0.2.6", true},
	} {
		raw := []byte(fmt.Sprintf(`{"type":"ss","server":"198.51.100.%d","port":443}`, i+1))
		hash := node.HashFromRawOptions(raw)
		pool.AddNodeFromSub(hash, raw, sub.ID)
		sub.ManagedNodes().StoreNode(hash, subscription.ManagedNode{Tags: []string{data.tag}})
		entry, ok := pool.GetEntry(hash)
		if !ok {
			t.Fatalf("missing node %s", data.tag)
		}
		if data.ip != "" {
			entry.SetEgressIP(netip.MustParseAddr(data.ip))
		}
		if data.healthy {
			outbound := testutil.NewNoopOutbound()
			entry.Outbound.Store(&outbound)
			entry.CircuitOpenSince.Store(0)
		}
		entry.FailureCount.Store(int32(i))
	}

	newHandler := func() http.Handler {
		return api.NewServer(0, adminToken, service.SystemInfo{}, nil, nil, cp, 0, nil, nil).Handler()
	}
	upstream := newHandler()
	restore := api.SetNodeListExtension(nodelist.New(source))
	defer restore()
	return fixture{handler: newHandler(), upstream: upstream, source: source}
}

type listItem map[string]json.RawMessage

type listPage struct {
	api.PageResponse[listItem]
	UniqueEgressIPs        int `json:"unique_egress_ips"`
	UniqueHealthyEgressIPs int `json:"unique_healthy_egress_ips"`
}

func requestNodes(handler http.Handler, query string, authorized bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/nodes?"+query, nil)
	if authorized {
		req.Header.Set("Authorization", "Bearer "+adminToken)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func getPage(t *testing.T, handler http.Handler, query string) listPage {
	t.Helper()
	rec := requestNodes(handler, query, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("query %q: status %d, body %s", query, rec.Code, rec.Body)
	}
	var page listPage
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	return page
}

func assertTags(t *testing.T, page listPage, want ...string) {
	t.Helper()
	var got []string
	for _, item := range page.Items {
		var tags []service.NodeTag
		if err := json.Unmarshal(item["tags"], &tags); err != nil || len(tags) != 1 {
			t.Fatalf("expected one node tag, got %s", item["tags"])
		}
		got = append(got, strings.TrimPrefix(tags[0].Tag, "test/"))
	}
	if !slices.Equal(got, want) {
		t.Errorf("node tags = %v, want %v", got, want)
	}
}

func assertField(t *testing.T, page listPage, key string, want ...string) {
	t.Helper()
	got := make([]string, 0, len(page.Items))
	for _, item := range page.Items {
		got = append(got, string(item[key]))
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s = %q, want %q", key, got, want)
	}
}

func TestNodeListQualityFields(t *testing.T) {
	f := newFixture(t)
	page := getPage(t, f.handler, "")
	assertTags(t, page, "alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf", "hotel")
	assertField(t, page, "quality_score", "75", "0", "100", "75", "75", "null", "null", "55")
	assertField(t, page, "quality_usage", `"residential"`, `"mobile"`, `"hosting"`, `"business"`, `"residential"`, "null", "null", "null")
	assertField(t, page, "quality_native", "false", "true", "false", "true", "false", "null", "null", "null")
	if len(f.source.calls) != 1 {
		t.Fatalf("quality lookup calls = %v, want one", f.source.calls)
	}
	gotIPs := slices.Sorted(slices.Values(f.source.calls[0]))
	wantIPs := []string{"192.0.2.1", "192.0.2.2", "192.0.2.3", "192.0.2.4", "192.0.2.5", "192.0.2.6"}
	if !slices.Equal(gotIPs, wantIPs) {
		t.Errorf("quality lookup IPs = %v, want %v", gotIPs, wantIPs)
	}

	for _, item := range page.Items {
		delete(item, "quality_score")
		delete(item, "quality_usage")
		delete(item, "quality_native")
		delete(item, "pinned_ports")
	}
	if upstream := getPage(t, f.upstream, ""); !reflect.DeepEqual(page, upstream) {
		t.Errorf("extended page differs from upstream after removing extension fields")
	}
}

func TestNodeListPinnedPorts(t *testing.T) {
	f := newFixture(t)
	page := getPage(t, f.handler, "")
	assertField(t, page, "pinned_ports", "[]", "[]", "[]", "[]", "[]", "[]", "[]", "[]")

	var calls [][]string
	sharedPorts := []int{4003, 4001}
	restore := nodelist.SetPinnedPortLookup(func(ips []string) map[string][]int {
		calls = append(calls, slices.Clone(ips))
		return map[string][]int{
			"192.0.2.1": sharedPorts,
			"192.0.2.3": {4002},
		}
	})
	t.Cleanup(restore)
	page = getPage(t, f.handler, "")
	assertTags(t, page, "alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf", "hotel")
	assertField(t, page, "pinned_ports", "[4001,4003]", "[]", "[4002]", "[]", "[4001,4003]", "[]", "[]", "[]")
	if len(calls) != 1 {
		t.Fatalf("pinned port lookup calls = %v, want one", calls)
	}
	gotIPs := slices.Sorted(slices.Values(calls[0]))
	wantIPs := []string{"192.0.2.1", "192.0.2.2", "192.0.2.3", "192.0.2.4", "192.0.2.5", "192.0.2.6"}
	if !slices.Equal(gotIPs, wantIPs) {
		t.Errorf("pinned port lookup IPs = %v, want %v", gotIPs, wantIPs)
	}
	if !slices.Equal(sharedPorts, []int{4003, 4001}) {
		t.Errorf("lookup ports were modified: %v", sharedPorts)
	}
}

func TestNodeListHasPinnedPortFilter(t *testing.T) {
	f := newFixture(t)
	page := getPage(t, f.handler, "has_pinned_port=true")
	if page.Total != 0 || page.UniqueEgressIPs != 0 || page.UniqueHealthyEgressIPs != 0 {
		t.Errorf("with no lookup, got %+v, want no matches", page)
	}
	assertTags(t, getPage(t, f.handler, "has_pinned_port=false"), "alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf", "hotel")

	restore := nodelist.SetPinnedPortLookup(func([]string) map[string][]int {
		return map[string][]int{"192.0.2.1": {4001}, "192.0.2.3": {4002}}
	})
	t.Cleanup(restore)
	for _, tc := range []struct {
		query                  string
		tags                   []string
		total, unique, healthy int
	}{
		{"has_pinned_port=true", []string{"alpha", "charlie", "echo"}, 3, 2, 1},
		{"has_pinned_port=false", []string{"bravo", "delta", "foxtrot", "golf", "hotel"}, 5, 4, 4},
		{"has_pinned_port=true&limit=1&offset=1", []string{"charlie"}, 3, 2, 1},
		{"has_pinned_port=true&quality_usage=residential&sort_by=failure_count&sort_order=desc&limit=1", []string{"echo"}, 2, 1, 1},
	} {
		t.Run(tc.query, func(t *testing.T) {
			page := getPage(t, f.handler, tc.query)
			assertTags(t, page, tc.tags...)
			if page.Total != tc.total || page.UniqueEgressIPs != tc.unique || page.UniqueHealthyEgressIPs != tc.healthy {
				t.Errorf("total, unique IPs, healthy IPs = %d, %d, %d, want %d, %d, %d",
					page.Total, page.UniqueEgressIPs, page.UniqueHealthyEgressIPs, tc.total, tc.unique, tc.healthy)
			}
		})
	}
	for _, value := range []string{"1", "t", "TRUE", "", "maybe"} {
		query := "has_pinned_port=" + value
		t.Run(query, func(t *testing.T) {
			rec := requestNodes(f.handler, query, true)
			var body api.ErrorResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if rec.Code != http.StatusBadRequest || body.Error.Code != "INVALID_ARGUMENT" || body.Error.Message != "has_pinned_port: must be true or false" {
				t.Errorf("status %d, error %+v, want 400 INVALID_ARGUMENT and the has_pinned_port error", rec.Code, body.Error)
			}
		})
	}
}

func TestNodeListQualityFilters(t *testing.T) {
	f := newFixture(t)
	for _, tc := range []struct {
		query string
		tags  []string
	}{
		{"min_quality_score=75", []string{"alpha", "charlie", "delta", "echo"}},
		{"max_quality_score=55", []string{"bravo", "hotel"}},
		{"quality_usage=mobile,business", []string{"bravo", "delta"}},
		{"quality_native=true", []string{"bravo", "delta"}},
		{"quality_native=false", []string{"alpha", "charlie", "echo"}},
		{"min_quality_score=75&max_quality_score=75&quality_usage=residential&quality_native=false", []string{"alpha", "echo"}},
		{"quality_usage=residential&tag_keyword=echo", []string{"echo"}},
	} {
		t.Run(tc.query, func(t *testing.T) {
			assertTags(t, getPage(t, f.handler, tc.query), tc.tags...)
		})
	}
}

func TestNodeListSortQualityScore(t *testing.T) {
	f := newFixture(t)
	assertField(t, getPage(t, f.handler, "sort_by=quality_score&sort_order=asc"), "quality_score",
		"0", "55", "75", "75", "75", "100", "null", "null")
	assertField(t, getPage(t, f.handler, "sort_by=quality_score&sort_order=desc"), "quality_score",
		"100", "75", "75", "75", "55", "0", "null", "null")
}

func TestNodeListSortQualityUsage(t *testing.T) {
	f := newFixture(t)
	assertField(t, getPage(t, f.handler, "sort_by=quality_usage&sort_order=asc"), "quality_usage",
		`"mobile"`, `"hosting"`, `"residential"`, `"residential"`, `"business"`, "null", "null", "null")
	assertField(t, getPage(t, f.handler, "sort_by=quality_usage&sort_order=desc"), "quality_usage",
		`"business"`, `"residential"`, `"residential"`, `"hosting"`, `"mobile"`, "null", "null", "null")
}

func TestNodeListSortQualityNative(t *testing.T) {
	f := newFixture(t)
	assertField(t, getPage(t, f.handler, "sort_by=quality_native&sort_order=asc"), "quality_native",
		"true", "true", "false", "false", "false", "null", "null", "null")
	assertField(t, getPage(t, f.handler, "sort_by=quality_native&sort_order=desc"), "quality_native",
		"false", "false", "false", "true", "true", "null", "null", "null")
}

func TestNodeListQualityPaginationTotals(t *testing.T) {
	f := newFixture(t)
	filter := "min_quality_score=75&quality_native=false&sort_by=quality_score&sort_order=desc&limit=1"
	for _, offset := range []int{0, 1, 4} {
		page := getPage(t, f.handler, fmt.Sprintf("%s&offset=%d", filter, offset))
		if page.Total != 3 || page.UniqueEgressIPs != 2 || page.UniqueHealthyEgressIPs != 1 || page.Limit != 1 || page.Offset != offset {
			t.Errorf("wrong page metadata for offset %d: %+v", offset, page)
		}
		switch offset {
		case 0:
			assertTags(t, page, "charlie")
		case 1:
			assertField(t, page, "quality_score", "75")
		case 4:
			if page.Items == nil || len(page.Items) != 0 {
				t.Errorf("expected an empty items array for offset 4, got %v", page.Items)
			}
		}
	}
}

func TestNodeListUpstreamSortStillWorks(t *testing.T) {
	f := newFixture(t)
	page := getPage(t, f.handler, "sort_by=failure_count&sort_order=desc&min_quality_score=75")
	assertTags(t, page, "echo", "delta", "charlie", "alpha")
	assertField(t, page, "failure_count", "4", "3", "2", "0")
}

func assertError(t *testing.T, rec *httptest.ResponseRecorder, status int, code, messagePrefix string) {
	t.Helper()
	var body api.ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if rec.Code != status || body.Error.Code != code || !strings.HasPrefix(body.Error.Message, messagePrefix) {
		t.Errorf("status %d, error %+v, want status %d, %s and message beginning %q", rec.Code, body.Error, status, code, messagePrefix)
	}
}

func TestNodeListQualityInvalidParams(t *testing.T) {
	f := newFixture(t)
	for _, query := range []string{
		"min_quality_score=-1", "min_quality_score=", "min_quality_score=90&max_quality_score=80",
		"max_quality_score=101", "max_quality_score=1.5", "quality_usage=mobile,unknown",
		"quality_usage=hosting,", "quality_native=maybe", "quality_native=",
		"sort_by=unknown", "sort_order=up", "limit=-1", "offset=abc",
	} {
		t.Run(query, func(t *testing.T) {
			key, _, _ := strings.Cut(query, "=")
			assertError(t, requestNodes(f.handler, query, true), http.StatusBadRequest, "INVALID_ARGUMENT", key+":")
		})
	}
	assertError(t, requestNodes(f.handler, "quality_usage=%ZZ", true), http.StatusBadRequest, "INVALID_ARGUMENT", "query:")
	if len(f.source.calls) != 0 {
		t.Errorf("unexpected lookup for invalid requests: %v", f.source.calls)
	}
}

func TestNodeListQualityAuth(t *testing.T) {
	f := newFixture(t)
	rec := requestNodes(f.handler, "sort_by=quality_score", false)
	assertError(t, rec, http.StatusUnauthorized, "UNAUTHORIZED", "missing Authorization")
	if len(f.source.calls) != 0 {
		t.Errorf("unexpected lookup for unauthenticated request: %v", f.source.calls)
	}
}
