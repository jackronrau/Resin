package pinportapi

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Resinat/Resin/internal/api"
	"github.com/Resinat/Resin/internal/config"
	"github.com/Resinat/Resin/internal/service"
)

func TestPinnedPortsActionsAuth(t *testing.T) {
	f := newFixture(t)
	port := createPort(t, f.mux(), `{"ip":"192.0.2.1"}`)
	restore := api.SetExtensionRoutes(f.registry().Install)
	t.Cleanup(restore)
	const token = "test-admin-token"
	const bodyLimit = 1024
	var runtimeCfg atomic.Pointer[config.RuntimeConfig]
	runtimeCfg.Store(config.NewDefaultRuntimeConfig())
	handler := api.NewServer(0, token, service.SystemInfo{}, &runtimeCfg,
		&config.EnvConfig{APIMaxBodyBytes: bodyLimit}, nil, bodyLimit, nil, nil).Handler()

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, route + "/batch", `{"count":1}`},
		{http.MethodGet, route + "/" + port.ID + "/recommendations", ""},
		{http.MethodPost, route + "/" + port.ID + "/actions/switch", `{"to_ip":"192.0.2.2"}`},
		{http.MethodGet, route + "/export?format=uri", ""},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			for _, badToken := range []string{"", "wrong"} {
				rec := request(handler, tc.method, tc.path, badToken, tc.body)
				assertAPIError(t, rec, http.StatusUnauthorized, "UNAUTHORIZED", "")
			}
		})
	}
}

func TestPinnedPortsBatchAllocate(t *testing.T) {
	f := newFixture(t)
	const fourthIP = "192.0.2.4"
	f.deps.Candidates = fakeCandidates{
		{netip.MustParseAddr(firstIP), 2},
		{netip.MustParseAddr(secondIP), 1},
		{netip.MustParseAddr(thirdIP), 1},
		{netip.MustParseAddr(fourthIP), 1},
		{netip.MustParseAddr("192.0.2.5"), 1},
		{netip.MustParseAddr("192.0.2.6"), 1},
		{netip.MustParseAddr("192.0.2.7"), 1},
	}
	quality := fakeQuality{
		firstIP:     {Score: new(100), Usage: new("residential"), Native: new(true)},
		secondIP:    {Score: new(99), Usage: new("residential"), Native: new(true)},
		thirdIP:     {Score: new(86), Usage: new("residential"), Native: new(true)},
		fourthIP:    {Score: new(91), Usage: new("residential"), Native: new(true)},
		"192.0.2.5": {Score: new(99), Usage: new("hosting"), Native: new(true)},
		"192.0.2.6": {Score: new(79), Usage: new("residential"), Native: new(true)},
		"192.0.2.7": {Score: new(99), Usage: new("residential"), Native: new(false)},
	}
	f.deps.Quality = quality
	f.deps.GeoCountry = func(ip netip.Addr) string {
		if ip.String() == secondIP {
			return "CA"
		}
		return "US"
	}
	handler := f.mux()
	occupied := createPort(t, handler, `{"ip":"192.0.2.1","label":"reserved"}`)
	rec := request(handler, http.MethodPatch, route+"/"+occupied.ID, "", `{"enabled":false}`)
	if got := decode[portView](t, rec, http.StatusOK); got.Enabled {
		t.Fatalf("binding remains enabled: %+v", got)
	}

	const filters = `{"country":"US","usage":"residential","min_score":80,"native":true,"label_prefix":"Work Profile","count":%d}`
	rec = request(handler, http.MethodPost, route+"/batch", "", fmt.Sprintf(filters, 3))
	assertAPIError(t, rec, http.StatusConflict, "CONFLICT", "2 candidates matched")
	if got := listPorts(t, handler, "").Total; got != 1 {
		t.Fatalf("bindings after insufficient matches = %d, want 1", got)
	}

	rec = request(handler, http.MethodPost, route+"/batch", "", fmt.Sprintf(filters, 2))
	items := decode[itemsResponse[portView]](t, rec, http.StatusCreated).Items
	wantIPs := []string{fourthIP, thirdIP}
	if len(items) != len(wantIPs) {
		t.Fatalf("batch items = %+v, want %d", items, len(wantIPs))
	}
	for i, item := range items {
		if item.IP != wantIPs[i] || item.Port != f.startPort+i+1 || !item.Enabled ||
			item.Label != fmt.Sprintf("Work Profile-%d", i+1) || item.Country != "us" ||
			item.Quality == nil || item.Quality.Score == nil || *item.Quality.Score != *quality[item.IP].Score {
			t.Fatalf("batch item %d = %+v", i, item)
		}
		conn, err := net.DialTimeout("tcp", loopbackAddress(item.Port), timeout)
		requireOK(t, err)
		requireOK(t, conn.Close())
	}
}

func TestPinnedPortsBatchValidation(t *testing.T) {
	handler := newFixture(t).mux()
	for _, tc := range []struct{ name, body, message string }{
		{"missing count", `{}`, "count"},
		{"zero count", `{"count":0}`, "count"},
		{"count above max", `{"count":101}`, "count"},
		{"negative score", `{"count":1,"min_score":-1}`, "min_score"},
		{"score above max", `{"count":1,"min_score":101}`, "min_score"},
		{"unknown field", `{"count":1,"extra":true}`, `unknown field "extra"`},
		{"control in prefix", `{"count":1,"label_prefix":"first\nsecond"}`, "control"},
		{"longest generated label", fmt.Sprintf(`{"count":10,"label_prefix":%q}`, strings.Repeat("界", 126)), "128"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := request(handler, http.MethodPost, route+"/batch", "", tc.body)
			assertAPIError(t, rec, http.StatusBadRequest, "INVALID_ARGUMENT", tc.message)
			if got := listPorts(t, handler, "").Total; got != 0 {
				t.Fatalf("bindings after invalid request = %d, want 0", got)
			}
		})
	}
	rec := request(handler, http.MethodPost, route+"/batch", "", `{"count":3}`)
	assertAPIError(t, rec, http.StatusConflict, "CONFLICT", "2 candidates matched")
	// A 125-rune prefix plus "-10" reaches the 128-rune limit.
	body := fmt.Sprintf(`{"count":10,"label_prefix":%q}`, strings.Repeat("界", 125))
	rec = request(handler, http.MethodPost, route+"/batch", "", body)
	assertAPIError(t, rec, http.StatusConflict, "CONFLICT", "2 candidates matched")
	if got := listPorts(t, handler, "").Total; got != 0 {
		t.Fatalf("bindings after insufficient matches = %d, want 0", got)
	}
	rec = request(handler, http.MethodPost, route+"/batch", "", `{"count":1,"min_score":0}`)
	items := decode[itemsResponse[portView]](t, rec, http.StatusCreated).Items
	if len(items) != 1 || items[0].Label != "" {
		t.Fatalf("batch with no label prefix = %+v, want one unlabeled binding", items)
	}
}

func TestPinnedPortsSwitch(t *testing.T) {
	handler := newFixture(t).mux()
	port := createPort(t, handler, `{"ip":"192.0.2.1","label":"Keep me"}`)
	createPort(t, handler, `{"ip":"192.0.2.3"}`)
	itemPath := route + "/" + port.ID
	path := itemPath + "/actions/switch"
	rec := request(handler, http.MethodPost, path, "", `{"to_ip":"192.0.2.2"}`)
	item := decode[portView](t, rec, http.StatusOK)
	if item.ID != port.ID || item.Port != port.Port || item.IP != secondIP || item.Label != port.Label || item.Country != "ca" {
		t.Fatalf("switched binding = %+v, previous = %+v", item, port)
	}
	if len(item.SwitchHistory) != 1 || item.LastSwitchedAtNS == nil {
		t.Fatalf("switch history = %+v, last switched = %v", item.SwitchHistory, item.LastSwitchedAtNS)
	}
	event := item.SwitchHistory[0]
	if event.FromIP != firstIP || event.ToIP != secondIP || event.AtNS != *item.LastSwitchedAtNS {
		t.Fatalf("switch event = %+v, last switched = %d", event, *item.LastSwitchedAtNS)
	}

	for _, tc := range []struct{ name, body, message string }{
		{"missing ip", `{}`, "to_ip"},
		{"invalid ip", `{"to_ip":"invalid"}`, "IPv4"},
		{"IPv6", `{"to_ip":"2001:db8::1"}`, "IPv4"},
		{"same IP", `{"to_ip":"192.0.2.2"}`, "different IPv4"},
		{"unknown field", `{"to_ip":"192.0.2.1","force_shared":true}`, "unknown field"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := request(handler, http.MethodPost, path, "", tc.body)
			assertAPIError(t, rec, http.StatusBadRequest, "INVALID_ARGUMENT", tc.message)
		})
	}
	rec = request(handler, http.MethodPost, path, "", `{"to_ip":"192.0.2.3"}`)
	assertAPIError(t, rec, http.StatusConflict, "CONFLICT", "IP")
	rec = request(handler, http.MethodPost, route+"/missing/actions/switch", "", `{"to_ip":"192.0.2.1"}`)
	assertAPIError(t, rec, http.StatusNotFound, "NOT_FOUND", "binding")
	stored := decode[portView](t, request(handler, http.MethodGet, itemPath, "", ""), http.StatusOK)
	if stored.IP != secondIP || !slices.Equal(stored.SwitchHistory, item.SwitchHistory) {
		t.Fatalf("binding after rejected switches = %+v", stored)
	}
}

func TestPinnedPortsRecommendations(t *testing.T) {
	f := newFixture(t)
	const fourthIP = "192.0.2.4"
	f.deps.Candidates = fakeCandidates{
		{netip.MustParseAddr(thirdIP), 1},
		{netip.MustParseAddr(fourthIP), 2},
		{netip.MustParseAddr(secondIP), 1},
	}
	f.deps.Quality = fakeQuality{
		firstIP:  {Score: new(87), Usage: new("residential"), Native: new(true)},
		secondIP: {Score: new(100), Usage: new("residential")},
		thirdIP:  {Score: new(99), Usage: new("residential")},
		fourthIP: {Score: new(75), Usage: new("residential"), Native: new(false)},
	}
	f.deps.GeoCountry = func(ip netip.Addr) string {
		if ip.String() == secondIP {
			return "CA"
		}
		return "US"
	}
	handler := f.mux()
	port := createPort(t, handler, `{"ip":"192.0.2.1"}`)
	createPort(t, handler, `{"ip":"192.0.2.3"}`)
	path := route + "/" + port.ID + "/recommendations"
	items := readRecommendations(t, handler, path+"?force_shared=true")
	if len(items) != 3 || items[0].IP != fourthIP || items[1].IP != thirdIP || items[2].IP != secondIP {
		t.Fatalf("recommendation order = %+v", items)
	}
	first := items[0]
	if first.Occupied || !items[1].Occupied || items[2].SameCountry || first.Country != "us" ||
		!first.SameCountry || !first.SameUsage || first.HealthyNodes != 2 ||
		first.Quality == nil || first.Quality.Score == nil || *first.Quality.Score != 75 ||
		first.Quality.Usage == nil || *first.Quality.Usage != "residential" ||
		first.Quality.Native == nil || *first.Quality.Native {
		t.Fatalf("recommendation fields = %+v, first quality = %+v", items, first.Quality)
	}
	if limited := readRecommendations(t, handler, path+"?limit=1"); len(limited) != 1 || limited[0].IP != fourthIP {
		t.Fatalf("recommendations with limit=1 = %+v", limited)
	}
	for _, query := range []string{"limit=0", "limit=-1", "limit=201", "limit=n/a", "limit=", "force_shared=n/a", "force_shared="} {
		rec := request(handler, http.MethodGet, path+"?"+query, "", "")
		assertAPIError(t, rec, http.StatusBadRequest, "INVALID_ARGUMENT", strings.SplitN(query, "=", 2)[0])
	}
	rec := request(handler, http.MethodGet, route+"/missing/recommendations", "", "")
	assertAPIError(t, rec, http.StatusNotFound, "NOT_FOUND", "binding")

	f.deps.Quality = nil
	items = readRecommendations(t, f.mux(), path)
	if len(items) != 2 || items[0].IP != fourthIP || items[1].IP != secondIP || items[0].Quality != nil ||
		!items[0].SameCountry || items[0].SameUsage {
		t.Fatalf("recommendations without quality = %+v", items)
	}
	for i := 5; i < 25; i++ {
		f.deps.Candidates = append(f.deps.Candidates.(fakeCandidates), Candidate{IP: netip.AddrFrom4([4]byte{192, 0, 2, byte(i)}), HealthyNodes: 1})
	}
	handler = f.mux()
	if got := len(readRecommendations(t, handler, path)); got != 20 {
		t.Fatalf("default recommendation count = %d, want 20", got)
	}
	if got := len(readRecommendations(t, handler, path+"?limit=200")); got != 22 {
		t.Fatalf("recommendation count with limit=200 = %d, want 22", got)
	}
}

func TestPinnedPortsRecommendationsDisabledOccupied(t *testing.T) {
	f := newFixture(t)
	f.deps.Candidates = append(f.deps.Candidates.(fakeCandidates), Candidate{IP: netip.MustParseAddr(thirdIP), HealthyNodes: 1})
	f.deps.Quality = fakeQuality{
		firstIP: {Score: new(100)},
		thirdIP: {Score: new(70)},
	}
	f.deps.GeoCountry = func(netip.Addr) string { return "US" }
	handler := f.mux()
	port := createPort(t, handler, `{"ip":"192.0.2.2"}`)
	occupied := createPort(t, handler, `{"ip":"192.0.2.1"}`)
	item := decode[portView](t, request(handler, http.MethodPatch, route+"/"+occupied.ID, "", `{"enabled":false}`), http.StatusOK)
	if item.Enabled || item.Status != "disabled" {
		t.Fatalf("reserved binding = %+v, want disabled", item)
	}
	path := route + "/" + port.ID + "/recommendations"
	items := readRecommendations(t, handler, path)
	if len(items) != 1 || items[0].IP != thirdIP || items[0].Occupied {
		t.Fatalf("default recommendations = %+v", items)
	}
	items = readRecommendations(t, handler, path+"?force_shared=true")
	if len(items) != 2 || items[0].IP != thirdIP || items[0].Occupied || items[1].IP != firstIP || !items[1].Occupied {
		t.Fatalf("shared recommendations = %+v", items)
	}
}

func readRecommendations(t *testing.T, handler http.Handler, path string) []recommendationView {
	t.Helper()
	rec := request(handler, http.MethodGet, path, "", "")
	return decode[itemsResponse[recommendationView]](t, rec, http.StatusOK).Items
}
