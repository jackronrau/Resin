package platquality

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/ext/extapi"
	"github.com/Resinat/Resin/internal/ext/extstate"
	ipqstore "github.com/Resinat/Resin/internal/ext/ipquality/store"
	"github.com/Resinat/Resin/internal/node"
	"github.com/Resinat/Resin/internal/platform"
	"github.com/Resinat/Resin/internal/subscription"
	"github.com/Resinat/Resin/internal/testutil"
	"github.com/Resinat/Resin/internal/topology"
)

func intPtr(v int) *int       { return &v }
func strPtr(v string) *string { return &v }
func boolPtr(v bool) *bool    { return &v }

func TestRule_ValidateAndMatch(t *testing.T) {
	r := Rule{
		MinScore:         intPtr(60),
		AllowedUsages:    []string{"Residential", "mobile", "residential"},
		MaxBlacklistHits: intPtr(0),
		RequireNative:    true,
		AllowUnchecked:   false,
	}
	if err := r.Validate(); err != nil {
		t.Fatalf("Validate valid rule: %v", err)
	}
	if len(r.AllowedUsages) != 2 || r.AllowedUsages[0] != "mobile" || r.AllowedUsages[1] != "residential" {
		t.Fatalf("unexpected normalized usages: %v", r.AllowedUsages)
	}

	good := QualitySnapshot{
		Status: ipqstore.StatusOK, HasScore: true, Score: 85, Usage: "residential",
		HasNative: true, IsNative: true, HasBlacklistHits: true, BlacklistHits: 0,
	}
	if !r.Match(good, true) {
		t.Fatal("expected clean native residential IP to match")
	}

	// Low score (score = 100 - risk; lower is dirtier)
	lowScore := good
	lowScore.Score = 40
	if r.Match(lowScore, true) {
		t.Fatal("expected score 40 < min_score 60 to be rejected")
	}

	// Hosting usage rejected
	hosting := good
	hosting.Usage = "hosting"
	if r.Match(hosting, true) {
		t.Fatal("expected hosting usage to be rejected")
	}

	// Blacklist hit rejected
	bl := good
	bl.BlacklistHits = 1
	if r.Match(bl, true) {
		t.Fatal("expected blacklist_hits 1 > 0 to be rejected")
	}

	// Non-native rejected
	nonNative := good
	nonNative.IsNative = false
	if r.Match(nonNative, true) {
		t.Fatal("expected non-native IP to be rejected")
	}

	// Unchecked rejected when allow_unchecked=false, accepted when true
	if r.Match(QualitySnapshot{}, false) {
		t.Fatal("expected unchecked IP to be rejected when allow_unchecked=false")
	}
	r.AllowUnchecked = true
	if !r.Match(QualitySnapshot{}, false) {
		t.Fatal("expected unchecked IP to be accepted when allow_unchecked=true")
	}
	if !r.Match(QualitySnapshot{Status: ipqstore.StatusFailed}, true) {
		t.Fatal("expected failed-status IP to follow allow_unchecked=true")
	}

	// Invalid bounds wrap ErrInvalidRule
	badScore := Rule{MinScore: intPtr(101)}
	if err := badScore.Validate(); !errors.Is(err, ErrInvalidRule) {
		t.Fatalf("expected ErrInvalidRule for min_score > 100, got %v", err)
	}
	badUsage := Rule{AllowedUsages: []string{"datacenter"}}
	if err := badUsage.Validate(); !errors.Is(err, ErrInvalidRule) {
		t.Fatalf("expected ErrInvalidRule for invalid allowed_usages, got %v", err)
	}
	badBL := Rule{MaxBlacklistHits: intPtr(-1)}
	if err := badBL.Validate(); !errors.Is(err, ErrInvalidRule) {
		t.Fatalf("expected ErrInvalidRule for negative max_blacklist_hits, got %v", err)
	}
}

func makeReadyPool(t *testing.T) (*topology.GlobalNodePool, *platform.Platform, node.Hash, node.Hash) {
	t.Helper()
	subMgr := topology.NewSubscriptionManager()
	sub := subscription.NewSubscription("s1", "Sub1", "http://example.com", true, false)
	subMgr.Register(sub)

	pool := topology.NewGlobalNodePool(topology.PoolConfig{
		SubLookup:              subMgr.Lookup,
		GeoLookup:              func(netip.Addr) string { return "us" },
		MaxLatencyTableEntries: 16,
		MaxConsecutiveFailures: func() int { return 3 },
		LatencyDecayWindow:     func() time.Duration { return 10 * time.Minute },
	})

	plat := platform.NewPlatform("plat-clean", "cf-clean", nil, nil)
	pool.RegisterPlatform(plat)

	addReadyNode := func(raw, tag, ip string) node.Hash {
		h := node.HashFromRawOptions([]byte(raw))
		mn := sub.ManagedNodes()
		mn.StoreNode(h, subscription.ManagedNode{Tags: []string{tag}})
		pool.AddNodeFromSub(h, []byte(raw), sub.ID)
		entry, ok := pool.GetEntry(h)
		if !ok {
			t.Fatalf("missing node %s", tag)
		}
		ob := testutil.NewNoopOutbound()
		entry.Outbound.Store(&ob)
		entry.CircuitOpenSince.Store(0)
		entry.SetEgressIP(netip.MustParseAddr(ip))
		entry.LatencyTable.LoadEntry("gstatic.com", node.DomainLatencyStats{
			Ewma:        50 * time.Millisecond,
			LastUpdated: time.Now(),
		})
		return h
	}

	hRes := addReadyNode(`{"type":"ss","server":"1.1.1.1"}`, "res-node", "1.1.1.1")
	hHost := addReadyNode(`{"type":"ss","server":"2.2.2.2"}`, "host-node", "2.2.2.2")
	pool.RebuildAllPlatforms()
	return pool, plat, hRes, hHost
}

func TestServiceAndHandlers_EndToEnd(t *testing.T) {
	db, err := extstate.Open(t.TempDir())
	if err != nil {
		t.Fatalf("extstate.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	if err := ipqstore.Migrate(db); err != nil {
		t.Fatalf("ipqstore.Migrate: %v", err)
	}
	ipStore := ipqstore.New(db)
	if err := ipStore.Upsert(ipqstore.Record{
		IP: "1.1.1.1", Status: ipqstore.StatusOK, Score: intPtr(88),
		Usage: strPtr("residential"), IsNative: boolPtr(true), BlacklistHits: intPtr(0),
	}); err != nil {
		t.Fatalf("upsert 1.1.1.1: %v", err)
	}
	if err := ipStore.Upsert(ipqstore.Record{
		IP: "2.2.2.2", Status: ipqstore.StatusOK, Score: intPtr(25),
		Usage: strPtr("hosting"), IsNative: boolPtr(false), BlacklistHits: intPtr(2),
	}); err != nil {
		t.Fatalf("upsert 2.2.2.2: %v", err)
	}

	pool, plat, hRes, hHost := makeReadyPool(t)
	if plat.View().Size() != 2 {
		t.Fatalf("expected 2 routable nodes before rules, got %d", plat.View().Size())
	}

	var qualityCB func(netip.Addr, ipqstore.Record)
	reg := &extapi.Registry{}
	svc, err := Start(Deps{DB: db, QualitySnapshots: ipStore, Pool: pool, Registry: reg, SetOnQualityUpdated: func(fn func(netip.Addr, ipqstore.Record)) { qualityCB = fn }})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(svc.Close)

	mux := http.NewServeMux()
	reg.Install(mux)

	// PUT rule requiring residential + min_score 60 + 0 blacklist hits
	putBody := `{"min_score":60,"allowed_usages":["residential"],"max_blacklist_hits":0,"allow_unchecked":false}`
	req := httptest.NewRequest(http.MethodPut, route+"/plat-clean", bytes.NewBufferString(putBody))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT rule status=%d body=%s", rec.Code, rec.Body.String())
	}
	var view RuleView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatalf("decode PUT response: %v", err)
	}
	if view.RoutableNodeCount != 1 || view.PlatformName != "cf-clean" {
		t.Fatalf("unexpected PUT response view: %+v", view)
	}
	if !plat.View().Contains(hRes) || plat.View().Contains(hHost) {
		t.Fatalf("expected only hRes routable, hRes=%v hHost=%v", plat.View().Contains(hRes), plat.View().Contains(hHost))
	}

	// Simulate ReplacePlatform (e.g. platform config update) — filter must stay attached!
	nextPlat := platform.NewPlatform("plat-clean", "cf-clean", nil, nil)
	if err := pool.ReplacePlatform(nextPlat); err != nil {
		t.Fatalf("ReplacePlatform: %v", err)
	}
	if !nextPlat.View().Contains(hRes) || nextPlat.View().Contains(hHost) {
		t.Fatalf("ReplacePlatform lost egress quality filter: hRes=%v hHost=%v", nextPlat.View().Contains(hRes), nextPlat.View().Contains(hHost))
	}

	// Simulate live IP quality recheck upgrading 2.2.2.2 to clean residential -> must admit hHost in real time!
	if qualityCB == nil {
		t.Fatal("expected quality update callback to be registered")
	}
	qualityCB(netip.MustParseAddr("2.2.2.2"), ipqstore.Record{
		IP: "2.2.2.2", Status: ipqstore.StatusOK, Score: intPtr(90),
		Usage: strPtr("residential"), BlacklistHits: intPtr(0),
	})
	if !nextPlat.View().Contains(hHost) {
		t.Fatal("expected hHost to become routable immediately after OnQualityUpdated")
	}

	// GET list & single
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, route, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET list status=%d", rec.Code)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, route+"/plat-clean", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET single status=%d", rec.Code)
	}

	// Unknown platform PUT -> 404
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, route+"/nonexistent", bytes.NewBufferString(`{"min_score":50}`)))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("PUT unknown platform status=%d, want 404", rec.Code)
	}

	// DELETE rule -> 204
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, route+"/plat-clean", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE rule status=%d, want 204", rec.Code)
	}
	// DELETE again -> 404
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, route+"/plat-clean", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("second DELETE rule status=%d, want 404", rec.Code)
	}
}

func TestService_RestartHydrationAndClose(t *testing.T) {
	dir := t.TempDir()
	db, err := extstate.Open(dir)
	if err != nil {
		t.Fatalf("extstate.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	if err := ipqstore.Migrate(db); err != nil {
		t.Fatalf("ipqstore.Migrate: %v", err)
	}
	ipStore := ipqstore.New(db)
	if err := ipStore.Upsert(ipqstore.Record{
		IP: "1.1.1.1", Status: ipqstore.StatusOK, Score: intPtr(85),
		Usage: strPtr("residential"), IsNative: boolPtr(true), BlacklistHits: intPtr(0),
	}); err != nil {
		t.Fatalf("upsert 1.1.1.1: %v", err)
	}
	if err := ipStore.Upsert(ipqstore.Record{
		IP: "2.2.2.2", Status: ipqstore.StatusOK, Score: intPtr(30),
		Usage: strPtr("hosting"), IsNative: boolPtr(false), BlacklistHits: intPtr(3),
	}); err != nil {
		t.Fatalf("upsert 2.2.2.2: %v", err)
	}

	// First run: persist rule
	pool1, plat1, _, _ := makeReadyPool(t)
	svc1, err := Start(Deps{DB: db, QualitySnapshots: ipStore, Pool: pool1})
	if err != nil {
		t.Fatalf("Start 1: %v", err)
	}
	if _, err := svc1.UpsertRule("plat-clean", Rule{
		MinScore:         intPtr(70),
		AllowedUsages:    []string{"residential"},
		MaxBlacklistHits: intPtr(0),
		RequireNative:    true,
		AllowUnchecked:   false,
	}); err != nil {
		t.Fatalf("UpsertRule: %v", err)
	}
	if plat1.View().Size() != 1 {
		t.Fatalf("expected 1 node after rule, got %d", plat1.View().Size())
	}
	svc1.Close()

	// Second run: fresh pool starts with 2 nodes; Start must hydrate rule and filter immediately.
	pool2, plat2, hRes2, hHost2 := makeReadyPool(t)
	if plat2.View().Size() != 2 {
		t.Fatalf("expected 2 nodes before restart Start, got %d", plat2.View().Size())
	}
	var cb func(netip.Addr, ipqstore.Record)
	svc2, err := Start(Deps{DB: db, QualitySnapshots: ipStore, Pool: pool2, SetOnQualityUpdated: func(fn func(netip.Addr, ipqstore.Record)) { cb = fn }})
	if err != nil {
		t.Fatalf("Start 2: %v", err)
	}
	if !plat2.View().Contains(hRes2) || plat2.View().Contains(hHost2) {
		t.Fatalf("restart Start did not enforce persisted rule: hRes=%v hHost=%v", plat2.View().Contains(hRes2), plat2.View().Contains(hHost2))
	}
	if cb == nil {
		t.Fatal("expected callback registered on Start 2")
	}

	// Close detaches callback, clears egress filter, and immediately restores unfiltered views.
	svc2.Close()
	if cb != nil {
		t.Fatal("expected Close to detach quality callback")
	}
	if plat2.View().Size() != 2 {
		t.Fatalf("expected 2 nodes immediately after Close clears filter, got %d", plat2.View().Size())
	}
}

func TestHandlers_ValidationAndErrors(t *testing.T) {
	db, err := extstate.Open(t.TempDir())
	if err != nil {
		t.Fatalf("extstate.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	pool, _, _, _ := makeReadyPool(t)
	reg := &extapi.Registry{}
	svc, err := Start(Deps{DB: db, Pool: pool, Registry: reg})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(svc.Close)

	mux := http.NewServeMux()
	reg.Install(mux)

	// GET missing rule -> 404
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, route+"/plat-clean", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET missing rule status=%d, want 404", rec.Code)
	}

	// PUT unknown JSON field -> 400
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, route+"/plat-clean", bytes.NewBufferString(`{"min_score":50,"bogus":1}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT unknown field status=%d, want 400", rec.Code)
	}

	// PUT trailing JSON -> 400
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, route+"/plat-clean", bytes.NewBufferString(`{"min_score":50}{}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT trailing JSON status=%d, want 400", rec.Code)
	}

	// PUT out-of-bounds min_score -> 400
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, route+"/plat-clean", bytes.NewBufferString(`{"min_score":150}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT out-of-bounds min_score status=%d, want 400", rec.Code)
	}

	// PUT JSON null body must be rejected (must not silently reset rule to empty)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, route+"/plat-clean", bytes.NewBufferString(`null`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT null body status=%d, want 400", rec.Code)
	}

	// PUT empty body -> 400
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, route+"/plat-clean", bytes.NewBufferString(``)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT empty body status=%d, want 400", rec.Code)
	}

	// PUT oversized body via outer MaxBytesReader -> 413
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, route+"/plat-clean", bytes.NewBufferString(`{"min_score":50,"allowed_usages":["residential"]}`))
	req.Body = http.MaxBytesReader(rec, req.Body, 8)
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("PUT outer oversized body status=%d, want 413", rec.Code)
	}

	// PUT unwrapped oversized body exceeding handler maxRuleBodyBytes -> 413
	rec = httptest.NewRecorder()
	huge := `{"allowed_usages":["` + strings.Repeat("a", maxRuleBodyBytes+128) + `"]}`
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, route+"/plat-clean", bytes.NewBufferString(huge)))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("PUT unwrapped oversized body status=%d, want 413", rec.Code)
	}

	// PUT omitting allow_unchecked defaults to true
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, route+"/plat-clean", bytes.NewBufferString(`{"min_score":50}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT default allow_unchecked status=%d body=%s", rec.Code, rec.Body.String())
	}
	var view RuleView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !view.AllowUnchecked {
		t.Fatal("expected omitted allow_unchecked to default to true")
	}
}

func TestService_ConcurrentUpsertDeleteAndAllow(t *testing.T) {
	db, err := extstate.Open(t.TempDir())
	if err != nil {
		t.Fatalf("extstate.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	pool, _, _, _ := makeReadyPool(t)
	svc, err := Start(Deps{DB: db, Pool: pool})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(svc.Close)

	ip := netip.MustParseAddr("1.1.1.1")
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				score := 50 + (id+j)%40
				_, _ = svc.UpsertRule("plat-clean", Rule{MinScore: &score, AllowUnchecked: false})
				svc.OnQualityUpdated(ip, ipqstore.Record{
					IP: ip.String(), Status: ipqstore.StatusOK, Score: intPtr(80),
				})
				_ = svc.Allow("plat-clean", ip)
				_ = svc.DeleteRule("plat-clean")
			}
		}(i)
	}
	wg.Wait()
}
