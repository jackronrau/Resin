package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/config"
	"github.com/Resinat/Resin/internal/ext/extconfig"
	"github.com/Resinat/Resin/internal/ext/extruntime"
	"github.com/Resinat/Resin/internal/ext/extstate"
	ipqstore "github.com/Resinat/Resin/internal/ext/ipquality/store"
	"github.com/Resinat/Resin/internal/ext/ipquality/wiring"
	"github.com/Resinat/Resin/internal/ext/ipquality/wiring/testsupport"
	"github.com/Resinat/Resin/internal/ext/platquality"
	"github.com/Resinat/Resin/internal/geoip"
	"github.com/Resinat/Resin/internal/metrics"
	"github.com/Resinat/Resin/internal/model"
	"github.com/Resinat/Resin/internal/node"
	"github.com/Resinat/Resin/internal/outbound"
	"github.com/Resinat/Resin/internal/platform"
	"github.com/Resinat/Resin/internal/proxy"
	"github.com/Resinat/Resin/internal/requestlog"
	"github.com/Resinat/Resin/internal/routing"
	"github.com/Resinat/Resin/internal/state"
	"github.com/Resinat/Resin/internal/subscription"
	"github.com/Resinat/Resin/internal/testutil"
)

func TestBootstrapRestart_RecoversTopologyAndStickyLease(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	cacheDir := filepath.Join(root, "cache")

	envCfg := newDefaultPlatformEnvConfig()
	envCfg.MaxLatencyTableEntries = 16

	const (
		subID        = "sub-restart"
		subName      = "RestartSub"
		platformID   = "plat-restart"
		platformName = "RestartPlat"
		account      = "acct-restart"
		latencyHost  = "example.com"
	)

	raw := json.RawMessage(`{"type":"stub","server":"198.51.100.30","server_port":443}`)
	hash := node.HashFromRawOptions(raw)
	egressIP := netip.MustParseAddr("203.0.113.9")
	egressUpdatedAt := time.Now().UnixNano()
	egressAttemptAt := egressUpdatedAt - int64(5*time.Second)
	latencyAttemptAt := egressUpdatedAt - int64(3*time.Second)
	authorityAttemptAt := egressUpdatedAt - int64(2*time.Second)

	engine1, closer1, err := state.PersistenceBootstrap(stateDir, cacheDir)
	if err != nil {
		t.Fatalf("first PersistenceBootstrap: %v", err)
	}

	now := time.Now().UnixNano()
	if err := engine1.UpsertSubscription(model.Subscription{
		ID:                        subID,
		Name:                      subName,
		URL:                       "https://example.com/sub",
		UpdateIntervalNs:          int64(30 * time.Minute),
		Enabled:                   true,
		Ephemeral:                 false,
		EphemeralNodeEvictDelayNs: int64(72 * time.Hour),
		CreatedAtNs:               now,
		UpdatedAtNs:               now,
	}); err != nil {
		t.Fatalf("UpsertSubscription: %v", err)
	}
	if err := engine1.UpsertPlatform(model.Platform{
		ID:                     platformID,
		Name:                   platformName,
		StickyTTLNs:            int64(12 * time.Hour),
		RegexFilters:           []string{},
		RegionFilters:          []string{},
		ReverseProxyMissAction: "TREAT_AS_EMPTY",
		AllocationPolicy:       "BALANCED",
		UpdatedAtNs:            now,
	}); err != nil {
		t.Fatalf("UpsertPlatform: %v", err)
	}

	runtimeCfg := config.NewDefaultRuntimeConfig()
	subManager1, pool1 := newBootstrapTestRuntime(runtimeCfg)
	if err := bootstrapTopology(engine1, subManager1, pool1, envCfg); err != nil {
		t.Fatalf("first bootstrapTopology: %v", err)
	}

	sub1, ok := subManager1.Get(subID)
	if !ok {
		t.Fatalf("subscription %q not loaded on first boot", subID)
	}
	sub1.ManagedNodes().StoreNode(hash, subscription.ManagedNode{Tags: []string{"restart-tag"}})

	pool1.AddNodeFromSub(hash, raw, subID)
	entry1, ok := pool1.GetEntry(hash)
	if !ok {
		t.Fatalf("node %s missing after AddNodeFromSub", hash.Hex())
	}

	outboundMgr1 := outbound.NewOutboundManager(pool1, &testutil.StubOutboundBuilder{})
	outboundMgr1.EnsureNodeOutbound(hash)
	if !entry1.HasOutbound() {
		t.Fatal("node outbound should be initialized on first boot")
	}
	pool1.RecordResult(hash, true)

	entry1.SetEgressIP(egressIP)
	entry1.SetEgressRegion("hk")
	entry1.LastEgressUpdate.Store(egressUpdatedAt)
	entry1.LastEgressUpdateAttempt.Store(egressAttemptAt)
	entry1.LastLatencyProbeAttempt.Store(latencyAttemptAt)
	entry1.LastAuthorityLatencyProbeAttempt.Store(authorityAttemptAt)
	entry1.FailureCount.Store(2)
	if entry1.LatencyTable == nil {
		t.Fatal("node latency table should be initialized")
	}
	entry1.LatencyTable.Update(latencyHost, 60*time.Millisecond, 5*time.Minute)
	pool1.NotifyNodeDirty(hash)

	plat1, ok := pool1.GetPlatform(platformID)
	if !ok {
		t.Fatalf("platform %q missing after bootstrap", platformID)
	}
	if !plat1.View().Contains(hash) {
		t.Fatal("node should be routable before first shutdown")
	}

	router1 := routing.NewRouter(routing.RouterConfig{
		Pool:            pool1,
		Authorities:     func() []string { return []string{latencyHost} },
		P2CWindow:       func() time.Duration { return 5 * time.Minute },
		NodeTagResolver: pool1.ResolveNodeDisplayTag,
	})

	firstRoute, err := router1.RouteRequest(platformName, account, "https://example.com/restart")
	if err != nil {
		t.Fatalf("first RouteRequest: %v", err)
	}
	if !firstRoute.LeaseCreated {
		t.Fatal("first sticky route should create lease")
	}
	if firstRoute.NodeHash != hash {
		t.Fatalf("first route hash: got %s, want %s", firstRoute.NodeHash.Hex(), hash.Hex())
	}
	if firstRoute.NodeTag != subName+"/restart-tag" {
		t.Fatalf("first route node tag: got %q, want %q", firstRoute.NodeTag, subName+"/restart-tag")
	}
	firstLease := router1.ReadLease(model.LeaseKey{PlatformID: platformID, Account: account})
	if firstLease == nil || firstLease.CreatedAtNs <= 0 {
		t.Fatalf("first lease created_at_ns should be > 0, got %+v", firstLease)
	}

	engine1.MarkNodeStatic(hash.Hex())
	engine1.MarkSubscriptionNode(subID, hash.Hex())
	engine1.MarkNodeDynamic(hash.Hex())
	engine1.MarkNodeLatency(hash.Hex(), latencyHost)
	engine1.MarkLease(platformID, account)
	if err := engine1.FlushDirtySets(newFlushReaders(pool1, subManager1, router1)); err != nil {
		t.Fatalf("first FlushDirtySets: %v", err)
	}

	if err := closer1.Close(); err != nil {
		t.Fatalf("first closer.Close: %v", err)
	}

	engine2, closer2, err := state.PersistenceBootstrap(stateDir, cacheDir)
	if err != nil {
		t.Fatalf("second PersistenceBootstrap: %v", err)
	}
	defer func() { _ = closer2.Close() }()

	subManager2, pool2 := newBootstrapTestRuntime(runtimeCfg)
	if err := bootstrapTopology(engine2, subManager2, pool2, envCfg); err != nil {
		t.Fatalf("second bootstrapTopology: %v", err)
	}

	outboundMgr2 := outbound.NewOutboundManager(pool2, &testutil.StubOutboundBuilder{})
	if err := bootstrapNodes(engine2, pool2, subManager2, outboundMgr2, envCfg, runtimeCfg.LatencyAuthorities); err != nil {
		t.Fatalf("bootstrapNodes: %v", err)
	}
	pool2.RebuildAllPlatforms()

	router2 := routing.NewRouter(routing.RouterConfig{
		Pool:            pool2,
		Authorities:     func() []string { return []string{latencyHost} },
		P2CWindow:       func() time.Duration { return 5 * time.Minute },
		NodeTagResolver: pool2.ResolveNodeDisplayTag,
	})
	leases, err := engine2.LoadAllLeases()
	if err != nil {
		t.Fatalf("LoadAllLeases: %v", err)
	}
	if len(leases) != 1 {
		t.Fatalf("expected 1 persisted lease, got %d", len(leases))
	}
	if leases[0].CreatedAtNs != firstLease.CreatedAtNs {
		t.Fatalf("persisted lease created_at_ns: got %d, want %d", leases[0].CreatedAtNs, firstLease.CreatedAtNs)
	}
	router2.RestoreLeases(leases)
	restoredLease := router2.ReadLease(model.LeaseKey{PlatformID: platformID, Account: account})
	if restoredLease == nil || restoredLease.CreatedAtNs != firstLease.CreatedAtNs {
		t.Fatalf("restored lease created_at_ns: got %+v, want %d", restoredLease, firstLease.CreatedAtNs)
	}

	if _, ok := pool2.GetPlatform(platform.DefaultPlatformID); !ok {
		t.Fatal("default platform should exist after restart")
	}
	if _, ok := pool2.GetPlatform(platformID); !ok {
		t.Fatalf("platform %q should exist after restart", platformID)
	}

	sub2, ok := subManager2.Get(subID)
	if !ok {
		t.Fatalf("subscription %q missing after restart", subID)
	}
	managed, ok := sub2.ManagedNodes().LoadNode(hash)
	if !ok {
		t.Fatalf("subscription node binding for %s missing after restart", hash.Hex())
	}
	tags := managed.Tags
	if !reflect.DeepEqual(tags, []string{"restart-tag"}) {
		t.Fatalf("restored tags: got %v, want %v", tags, []string{"restart-tag"})
	}

	entry2, ok := pool2.GetEntry(hash)
	if !ok {
		t.Fatalf("node %s missing after restart", hash.Hex())
	}
	if got := entry2.FailureCount.Load(); got != 2 {
		t.Fatalf("failure_count: got %d, want %d", got, 2)
	}
	if got := entry2.GetEgressIP(); got != egressIP {
		t.Fatalf("egress_ip: got %s, want %s", got, egressIP)
	}
	if got := entry2.GetEgressRegion(); got != "hk" {
		t.Fatalf("egress_region: got %q, want %q", got, "hk")
	}
	if got := entry2.LastEgressUpdate.Load(); got != egressUpdatedAt {
		t.Fatalf("egress_updated_at_ns: got %d, want %d", got, egressUpdatedAt)
	}
	if got := entry2.LastEgressUpdateAttempt.Load(); got != egressAttemptAt {
		t.Fatalf("last_egress_update_attempt_ns: got %d, want %d", got, egressAttemptAt)
	}
	if got := entry2.LastLatencyProbeAttempt.Load(); got != latencyAttemptAt {
		t.Fatalf("last_latency_probe_attempt_ns: got %d, want %d", got, latencyAttemptAt)
	}
	if got := entry2.LastAuthorityLatencyProbeAttempt.Load(); got != authorityAttemptAt {
		t.Fatalf("last_authority_latency_probe_attempt_ns: got %d, want %d", got, authorityAttemptAt)
	}
	if entry2.LatencyTable == nil {
		t.Fatal("latency table should be restored")
	}
	stats, ok := entry2.LatencyTable.GetDomainStats(latencyHost)
	if !ok {
		t.Fatalf("latency domain %q missing after restart", latencyHost)
	}
	if stats.Ewma != 60*time.Millisecond {
		t.Fatalf("latency ewma: got %v, want %v", stats.Ewma, 60*time.Millisecond)
	}

	subIDs := entry2.SubscriptionIDs()
	if len(subIDs) != 1 || subIDs[0] != subID {
		t.Fatalf("restored subscription ids: got %v, want [%s]", subIDs, subID)
	}

	plat2, _ := pool2.GetPlatform(platformID)
	if !plat2.View().Contains(hash) {
		t.Fatal("node should be routable after restart rebuild")
	}

	secondRoute, err := router2.RouteRequest(platformName, account, "https://example.com/restart")
	if err != nil {
		t.Fatalf("second RouteRequest: %v", err)
	}
	if secondRoute.NodeHash != hash {
		t.Fatalf("restored route hash: got %s, want %s", secondRoute.NodeHash.Hex(), hash.Hex())
	}
	if secondRoute.LeaseCreated {
		t.Fatal("restored sticky lease should be reused, not recreated")
	}
	if secondRoute.NodeTag != subName+"/restart-tag" {
		t.Fatalf("restored route node tag: got %q, want %q", secondRoute.NodeTag, subName+"/restart-tag")
	}
}

func TestBootstrapRestart_RecoversObservabilityPersistence(t *testing.T) {
	root := t.TempDir()
	logDir := filepath.Join(root, "logs")
	metricsDBPath := filepath.Join(logDir, "metrics.db")

	const platformID = "plat-observability"

	// First run: produce request logs and metric events, then graceful stop.
	reqRepo1 := requestlog.NewRepo(logDir, 64*1024*1024, 5)
	if err := reqRepo1.Open(); err != nil {
		t.Fatalf("reqRepo1.Open: %v", err)
	}
	reqSvc1 := requestlog.NewService(requestlog.ServiceConfig{
		Repo:          reqRepo1,
		QueueSize:     8,
		FlushBatch:    16,
		FlushInterval: time.Hour,
	})
	reqSvc1.Start()
	reqSvc1.EmitRequestLog(proxy.RequestLogEntry{
		StartedAtNs:  time.Now().UnixNano(),
		ProxyType:    proxy.ProxyTypeForward,
		ClientIP:     "127.0.0.1",
		PlatformID:   platformID,
		PlatformName: "Observability",
		Account:      "acct-observability",
		TargetHost:   "example.com",
		TargetURL:    "https://example.com/obs",
		DurationNs:   int64(25 * time.Millisecond),
		NetOK:        true,
		HTTPMethod:   "GET",
		HTTPStatus:   200,
	})
	reqSvc1.Stop() // flush queued entries on graceful stop
	if err := reqRepo1.Close(); err != nil {
		t.Fatalf("reqRepo1.Close: %v", err)
	}

	metricsRepo1, err := metrics.NewMetricsRepo(metricsDBPath)
	if err != nil {
		t.Fatalf("metrics.NewMetricsRepo(first): %v", err)
	}
	metricsMgr1 := metrics.NewManager(metrics.ManagerConfig{
		Repo:                        metricsRepo1,
		LatencyBinMs:                100,
		LatencyOverflowMs:           3000,
		BucketSeconds:               300,
		ThroughputRealtimeCapacity:  16,
		ThroughputIntervalSec:       1,
		ConnectionsRealtimeCapacity: 16,
		ConnectionsIntervalSec:      5,
		LeasesRealtimeCapacity:      16,
		LeasesIntervalSec:           5,
	})
	metricsMgr1.OnTrafficDelta(100, 200)
	metricsMgr1.OnRequestFinished(proxy.RequestFinishedEvent{
		PlatformID: platformID,
		ProxyType:  proxy.ProxyTypeForward,
		NetOK:      true,
		DurationNs: int64(120 * time.Millisecond),
	})
	metricsMgr1.OnRequestFinished(proxy.RequestFinishedEvent{
		PlatformID: platformID,
		ProxyType:  proxy.ProxyTypeForward,
		NetOK:      false,
		DurationNs: int64(240 * time.Millisecond),
	})
	metricsMgr1.OnProbeEvent(metrics.ProbeEvent{Kind: metrics.ProbeKindEgress})
	metricsMgr1.OnLeaseEvent(metrics.LeaseMetricEvent{
		PlatformID: platformID,
		Op:         metrics.LeaseOpRemove,
		LifetimeNs: int64(30 * time.Second),
	})
	metricsMgr1.ThroughputRing().Push(metrics.RealtimeSample{
		Timestamp:  time.Now(),
		IngressBPS: 123,
		EgressBPS:  456,
	})
	metricsMgr1.Stop() // graceful stop flushes current in-memory bucket
	if err := metricsRepo1.Close(); err != nil {
		t.Fatalf("metricsRepo1.Close: %v", err)
	}

	// Restart: reopen repos and validate persistence + recovery semantics.
	reqRepo2 := requestlog.NewRepo(logDir, 64*1024*1024, 5)
	if err := reqRepo2.Open(); err != nil {
		t.Fatalf("reqRepo2.Open: %v", err)
	}
	defer reqRepo2.Close()

	rows, hasMore, nextCursor, err := reqRepo2.List(requestlog.ListFilter{
		PlatformID: platformID,
		Limit:      10,
	})
	if err != nil {
		t.Fatalf("reqRepo2.List: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("request log rows: got %d, want %d", len(rows), 1)
	}
	if hasMore {
		t.Fatalf("request log hasMore: got %v, want false", hasMore)
	}
	if nextCursor != nil {
		t.Fatalf("request log nextCursor: got %+v, want nil", nextCursor)
	}
	if rows[0].TargetURL != "https://example.com/obs" {
		t.Fatalf("request log target_url: got %q, want %q", rows[0].TargetURL, "https://example.com/obs")
	}

	metricsRepo2, err := metrics.NewMetricsRepo(metricsDBPath)
	if err != nil {
		t.Fatalf("metrics.NewMetricsRepo(restart): %v", err)
	}
	defer metricsRepo2.Close()

	from, to := int64(0), time.Now().Add(time.Hour).Unix()
	trafficRows, err := metricsRepo2.QueryTraffic(from, to)
	if err != nil {
		t.Fatalf("QueryTraffic: %v", err)
	}
	if len(trafficRows) != 1 || trafficRows[0].IngressBytes != 100 || trafficRows[0].EgressBytes != 200 {
		t.Fatalf("traffic rows: got %+v", trafficRows)
	}

	requestRows, err := metricsRepo2.QueryRequests(from, to, platformID)
	if err != nil {
		t.Fatalf("QueryRequests: %v", err)
	}
	if len(requestRows) != 1 || requestRows[0].TotalRequests != 2 || requestRows[0].SuccessRequests != 1 {
		t.Fatalf("request rows: got %+v", requestRows)
	}

	probeRows, err := metricsRepo2.QueryProbes(from, to)
	if err != nil {
		t.Fatalf("QueryProbes: %v", err)
	}
	if len(probeRows) != 1 || probeRows[0].TotalCount != 1 {
		t.Fatalf("probe rows: got %+v", probeRows)
	}

	leaseRows, err := metricsRepo2.QueryLeaseLifetime(from, to, platformID)
	if err != nil {
		t.Fatalf("QueryLeaseLifetime: %v", err)
	}
	if len(leaseRows) != 1 || leaseRows[0].SampleCount != 1 {
		t.Fatalf("lease lifetime rows: got %+v", leaseRows)
	}

	metricsMgr2 := metrics.NewManager(metrics.ManagerConfig{
		Repo:                        metricsRepo2,
		LatencyBinMs:                100,
		LatencyOverflowMs:           3000,
		BucketSeconds:               300,
		ThroughputRealtimeCapacity:  16,
		ThroughputIntervalSec:       1,
		ConnectionsRealtimeCapacity: 16,
		ConnectionsIntervalSec:      5,
		LeasesRealtimeCapacity:      16,
		LeasesIntervalSec:           5,
	})
	if _, ok := metricsMgr2.ThroughputRing().Latest(); ok {
		t.Fatal("realtime throughput ring should not be recovered after restart")
	}
	if _, ok := metricsMgr2.ConnectionsRing().Latest(); ok {
		t.Fatal("realtime connections ring should not be recovered after restart")
	}
	if _, ok := metricsMgr2.LeasesRing().Latest(); ok {
		t.Fatal("realtime leases ring should not be recovered after restart")
	}
}

func TestBootstrapRestart_IPQualityChain(t *testing.T) {
	envCfg := newExtStartupEnv(t)
	envCfg.ProbeTimeout = time.Second
	fakeProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(fakeProxy.Close)

	const subID = "sub-ip-quality"
	egressIP := netip.MustParseAddr("203.0.113.9")
	content := fakeProxy.URL
	nodes, err := subscription.ParseGeneralSubscription([]byte(content))
	if err != nil || len(nodes) != 1 {
		t.Fatalf("parse local proxy subscription: got %d nodes, error %v", len(nodes), err)
	}
	parsed := nodes[0]
	hash := node.HashFromRawOptions(parsed.RawOptions)
	serviceURL, firstCheck := testsupport.ChainOptions(t, egressIP)

	if !t.Run("seed persistence", func(t *testing.T) {
		engine := bootstrapExtTestPersistence(t, envCfg)
		db := openExtTestState(t, envCfg.StateDir)
		testsupport.MigrateLegacyQuality(t, db)
		if _, err := db.Exec(`INSERT INTO ext_config (key, value_json, updated_at_ns) VALUES
			('ipquality_service_url', ?, 1), ('ipquality_sources', ?, 1)`,
			strconv.Quote(serviceURL), `{"retired_source":{"enabled":true}}`); err != nil {
			t.Fatalf("seed check service and legacy config: %v", err)
		}
		if _, err := db.Exec(`INSERT INTO ext_ip_quality (ip, status, score, checked_at_ns, updated_at_ns)
			VALUES (?, 'ok', 90, 1, 1)`, egressIP.String()); err != nil {
			t.Fatalf("seed legacy IP quality: %v", err)
		}
		now := time.Now().UnixNano()
		if err := engine.UpsertSubscription(model.Subscription{
			ID:               subID,
			Name:             "IP Quality",
			SourceType:       subscription.SourceTypeLocal,
			Content:          content,
			Enabled:          true,
			UpdateIntervalNs: int64(time.Hour),
			CreatedAtNs:      now,
			UpdatedAtNs:      now,
		}); err != nil {
			t.Fatalf("persist local subscription: %v", err)
		}
		runtimeCfg := config.NewDefaultRuntimeConfig()
		runtimeCfg.MaxConsecutiveFailures = 100
		runtimeCfg.MaxLatencyTestInterval = config.Duration(time.Hour)
		runtimeCfg.MaxAuthorityLatencyTestInterval = config.Duration(time.Hour)
		runtimeCfg.MaxEgressTestInterval = config.Duration(time.Hour)
		runtimeCfg.LatencyTestURL = fakeProxy.URL
		if err := engine.SaveSystemConfig(runtimeCfg, 1, now); err != nil {
			t.Fatalf("persist probe settings: %v", err)
		}
		if err := engine.FlushTx(state.FlushOps{
			UpsertNodesStatic: []model.NodeStatic{{
				Hash: hash.Hex(), RawOptions: parsed.RawOptions, CreatedAtNs: now,
			}},
			UpsertSubscriptionNodes: []model.SubscriptionNode{{
				SubscriptionID: subID, NodeHash: hash.Hex(), Tags: []string{parsed.Tag},
			}},
			UpsertNodesDynamic: []model.NodeDynamic{{
				Hash:                               hash.Hex(),
				EgressIP:                           egressIP.String(),
				EgressUpdatedAtNs:                  now,
				LastEgressUpdateAttemptNs:          now,
				LastLatencyProbeAttemptNs:          now,
				LastAuthorityLatencyProbeAttemptNs: now,
			}},
		}); err != nil {
			t.Fatalf("persist node state: %v", err)
		}
	}) {
		return
	}

	engine := bootstrapExtTestPersistence(t, envCfg)
	writeExtTestGeoIPFixture(t, envCfg.CacheDir)
	listener, port := reserveExtTestPort(t)
	envCfg.ResinPort = port
	if err := listener.Close(); err != nil {
		t.Fatalf("release reserved loopback port: %v", err)
	}

	// Bound the check from before boot so periodic reconciliation cannot satisfy it.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	app, err := newResinAppWithIPQualityOptions(envCfg, engine, wiring.Options{}, geoip.MMDBOpen)
	if err != nil {
		t.Fatalf("restart Resin: %v", err)
	}
	t.Cleanup(func() { testsupport.ShutdownAndCheckWorkers(t, app.shutdown) })

	select {
	case <-firstCheck:
	case <-ctx.Done():
		t.Fatalf("startup scan did not start a check for %s: %v", egressIP, ctx.Err())
	}

	db := openExtTestStateReadOnly(t, envCfg.StateDir)
	testsupport.CheckPersistedQuality(t, ctx, db, egressIP)
	assertExtStartupMigration(t, db, "ext_ipquality_schema_migrations", 2)
}

func TestResinAppMountsExtConfig(t *testing.T) {
	envCfg := newExtStartupEnv(t)
	baseline := extruntime.OpenHandles()
	want := extconfig.Default()
	want.IPQualityServiceURL = testsupport.FakeCheckService(t)
	if !t.Run("seed offline check service", func(t *testing.T) {
		bootstrapExtTestPersistence(t, envCfg)
		seedExtTestCheckService(t, envCfg.StateDir, want.IPQualityServiceURL)
	}) {
		return
	}

	if !t.Run("first startup", func(t *testing.T) {
		app := startExtTestApp(t, envCfg)
		handler := app.endpointManager.apiHandler
		response := extConfigRequest(handler, http.MethodGet, envCfg.AdminToken, "")
		assertExtConfigResponse(t, response, want)

		response = extConfigRequest(handler, http.MethodGet, "", "")
		if response.Code != http.StatusUnauthorized {
			t.Errorf("GET without token returned %d, want 401, body = %s", response.Code, response.Body)
		}

		want.PublicHost = "example.test"
		response = extConfigRequest(handler, http.MethodPatch, envCfg.AdminToken, `{"public_host":"example.test"}`)
		assertExtConfigResponse(t, response, want)
	}) {
		return
	}
	if got := extruntime.OpenHandles(); got != baseline {
		t.Fatalf("OpenHandles after first shutdown = %d, want %d", got, baseline)
	}

	t.Run("restart", func(t *testing.T) {
		app := startExtTestApp(t, envCfg)
		response := extConfigRequest(app.endpointManager.apiHandler, http.MethodGet, envCfg.AdminToken, "")
		assertExtConfigResponse(t, response, want)
	})
	if got := extruntime.OpenHandles(); got != baseline {
		t.Errorf("OpenHandles after second shutdown = %d, want %d", got, baseline)
	}
	assertExtStartupMigration(t, openExtTestStateReadOnly(t, envCfg.StateDir), "schema_migrations", 10)
}

func TestResinAppStartupFailureClosesExtDB(t *testing.T) {
	envCfg := newExtStartupEnv(t)
	baseline := extruntime.OpenHandles()
	listener, port := reserveExtTestPort(t)
	t.Cleanup(func() {
		if err := listener.Close(); err != nil {
			t.Errorf("close occupied port: %v", err)
		}
	})
	envCfg.ResinPort = port

	engine := bootstrapExtTestPersistence(t, envCfg)
	seedExtTestCheckService(t, envCfg.StateDir, testsupport.FakeCheckService(t))
	writeExtTestGeoIPFixture(t, envCfg.CacheDir)
	app, err := newResinAppWithIPQualityOptions(envCfg, engine, wiring.Options{}, geoip.MMDBOpen)
	if app != nil {
		t.Cleanup(func() { app.shutdown(context.Background()) })
	}
	if err == nil || !strings.Contains(err.Error(), "default endpoint listen") {
		t.Fatalf("newResinApp error = %v, want default endpoint listen error", err)
	}

	db := openExtTestStateReadOnly(t, envCfg.StateDir)
	assertExtStartupMigration(t, db, "ext_schema_migrations", 1)
	assertExtStartupMigration(t, db, "schema_migrations", 10)
	if got := extruntime.OpenHandles(); got != baseline {
		t.Errorf("OpenHandles after startup failure = %d, want %d", got, baseline)
	}
}

func newExtStartupEnv(t *testing.T) *config.EnvConfig {
	t.Helper()
	root := t.TempDir()
	envCfg := newDefaultPlatformEnvConfig()
	envCfg.StateDir = filepath.Join(root, "state")
	envCfg.CacheDir = filepath.Join(root, "cache")
	envCfg.LogDir = filepath.Join(root, "logs")
	envCfg.ListenAddress = "127.0.0.1"
	envCfg.AdminToken = "test-admin-token"
	envCfg.APIMaxBodyBytes = 1 << 20
	envCfg.GeoIPUpdateSchedule = "0 0 29 2 *"
	return envCfg
}

func writeExtTestGeoIPFixture(t *testing.T, cacheDir string) {
	t.Helper()
	// Use the default filename from geoip.NewService. Writing it keeps the mtime fresh.
	path := filepath.Join(cacheDir, "country.mmdb")
	if err := os.WriteFile(path, []byte("offline GeoIP fixture"), 0o600); err != nil {
		t.Fatalf("write GeoIP fixture: %v", err)
	}
}

func reserveExtTestPort(t *testing.T) (net.Listener, int) {
	t.Helper()
	for range 10 {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("reserve loopback port: %v", err)
		}
		port := listener.Addr().(*net.TCPAddr).Port
		if port != 0 && port != 2260 && port != 2261 {
			return listener, port
		}
		if err := listener.Close(); err != nil {
			t.Fatalf("close unsuitable loopback port %d: %v", port, err)
		}
	}
	t.Fatal("could not reserve a loopback port other than 0, 2260, or 2261")
	return nil, 0
}

func bootstrapExtTestPersistence(t *testing.T, envCfg *config.EnvConfig) *state.StateEngine {
	t.Helper()
	engine, closer, err := state.PersistenceBootstrap(envCfg.StateDir, envCfg.CacheDir)
	if err != nil {
		t.Fatalf("PersistenceBootstrap: %v", err)
	}
	t.Cleanup(func() {
		if err := closer.Close(); err != nil {
			t.Errorf("close persistence: %v", err)
		}
	})
	return engine
}

func startExtTestApp(t *testing.T, envCfg *config.EnvConfig) *resinApp {
	t.Helper()
	engine := bootstrapExtTestPersistence(t, envCfg)
	writeExtTestGeoIPFixture(t, envCfg.CacheDir)
	listener, port := reserveExtTestPort(t)
	envCfg.ResinPort = port
	if err := listener.Close(); err != nil {
		t.Fatalf("release reserved loopback port: %v", err)
	}
	app, err := newResinAppWithIPQualityOptions(envCfg, engine, wiring.Options{}, geoip.MMDBOpen)
	if err != nil {
		t.Fatalf("newResinApp: %v", err)
	}
	t.Cleanup(func() { app.shutdown(context.Background()) })
	return app
}

func extConfigRequest(handler http.Handler, method, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/v1/ext/config", strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func assertExtConfigResponse(t *testing.T, response *httptest.ResponseRecorder, want *extconfig.Config) {
	t.Helper()
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body = %s", response.Code, response.Body)
	}
	var got extconfig.Config
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode extension configuration: %v", err)
	}
	if !reflect.DeepEqual(&got, want) {
		t.Errorf("extension configuration = %+v, want %+v", got, *want)
	}
}

func openExtTestState(t *testing.T, stateDir string) *sql.DB {
	t.Helper()
	db, err := extstate.Open(stateDir)
	if err != nil {
		t.Fatalf("open extension state: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close extension state: %v", err)
		}
	})
	return db
}

func seedExtTestCheckService(t *testing.T, stateDir, serviceURL string) {
	t.Helper()
	db := openExtTestState(t, stateDir)
	if _, err := db.Exec(`INSERT INTO ext_config (key, value_json, updated_at_ns) VALUES
		('ipquality_service_url', ?, 1)`, strconv.Quote(serviceURL)); err != nil {
		t.Fatalf("seed offline check service: %v", err)
	}
}

func openExtTestStateReadOnly(t *testing.T, stateDir string) *sql.DB {
	t.Helper()
	dsn := url.URL{Scheme: "file", Path: filepath.Join(stateDir, "state.db"), RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		t.Fatalf("open state.db read-only: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close read-only state.db: %v", err)
		}
	})
	return db
}

func assertExtStartupMigration(t *testing.T, db *sql.DB, table string, want int) {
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

func TestBootstrapRestart_PlatformQualityRuleChain(t *testing.T) {
	envCfg := newExtStartupEnv(t)
	envCfg.ProbeTimeout = time.Second
	envCfg.MaxLatencyTableEntries = 16
	baseline := extruntime.OpenHandles()

	fakeProxyClean := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(fakeProxyClean.Close)
	fakeProxyDirty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(fakeProxyDirty.Close)

	const (
		subID      = "sub-plat-quality"
		platformID = "plat-quality"
	)
	cleanIP := netip.MustParseAddr("198.51.100.10")
	dirtyIP := netip.MustParseAddr("198.51.100.20")

	content := fakeProxyClean.URL + "\n" + fakeProxyDirty.URL
	nodes, err := subscription.ParseGeneralSubscription([]byte(content))
	if err != nil || len(nodes) != 2 {
		t.Fatalf("parse local proxy subscription: got %d nodes, err=%v", len(nodes), err)
	}
	hClean := node.HashFromRawOptions(nodes[0].RawOptions)
	hDirty := node.HashFromRawOptions(nodes[1].RawOptions)
	checkSvcURL := testsupport.FakeCheckService(t)

	if !t.Run("seed persistence", func(t *testing.T) {
		engine := bootstrapExtTestPersistence(t, envCfg)
		seedExtTestCheckService(t, envCfg.StateDir, checkSvcURL)

		db := openExtTestState(t, envCfg.StateDir)
		if err := ipqstore.Migrate(db); err != nil {
			t.Fatalf("ipqstore.Migrate: %v", err)
		}
		now := time.Now().UnixNano()
		scoreClean, scoreDirty := 90, 25
		usageRes, usageHost := "residential", "hosting"
		nativeTrue, nativeFalse := true, false
		blZero, blTwo := 0, 2
		ipStore := ipqstore.New(db)
		if err := ipStore.Upsert(ipqstore.Record{
			IP: cleanIP.String(), Status: ipqstore.StatusOK,
			Score: &scoreClean, Usage: &usageRes, IsNative: &nativeTrue, BlacklistHits: &blZero,
			CheckedAtNS: now, UpdatedAtNS: now,
		}); err != nil {
			t.Fatalf("seed clean IP quality: %v", err)
		}
		if err := ipStore.Upsert(ipqstore.Record{
			IP: dirtyIP.String(), Status: ipqstore.StatusOK,
			Score: &scoreDirty, Usage: &usageHost, IsNative: &nativeFalse, BlacklistHits: &blTwo,
			CheckedAtNS: now, UpdatedAtNS: now,
		}); err != nil {
			t.Fatalf("seed dirty IP quality: %v", err)
		}

		if err := engine.UpsertSubscription(model.Subscription{
			ID:               subID,
			Name:             "PlatQualitySub",
			SourceType:       subscription.SourceTypeLocal,
			Content:          content,
			Enabled:          true,
			UpdateIntervalNs: int64(time.Hour),
			CreatedAtNs:      now,
			UpdatedAtNs:      now,
		}); err != nil {
			t.Fatalf("persist subscription: %v", err)
		}
		if err := engine.UpsertPlatform(model.Platform{
			ID:                     platformID,
			Name:                   "cf-clean",
			StickyTTLNs:            int64(12 * time.Hour),
			RegexFilters:           []string{},
			RegionFilters:          []string{},
			ReverseProxyMissAction: "TREAT_AS_EMPTY",
			AllocationPolicy:       "BALANCED",
			UpdatedAtNs:            now,
		}); err != nil {
			t.Fatalf("persist platform: %v", err)
		}
		runtimeCfg := config.NewDefaultRuntimeConfig()
		runtimeCfg.MaxConsecutiveFailures = 100
		runtimeCfg.MaxLatencyTestInterval = config.Duration(time.Hour)
		runtimeCfg.MaxAuthorityLatencyTestInterval = config.Duration(time.Hour)
		runtimeCfg.MaxEgressTestInterval = config.Duration(time.Hour)
		runtimeCfg.LatencyTestURL = fakeProxyClean.URL
		if err := engine.SaveSystemConfig(runtimeCfg, 1, now); err != nil {
			t.Fatalf("persist runtime config: %v", err)
		}

		if err := engine.FlushTx(state.FlushOps{
			UpsertNodesStatic: []model.NodeStatic{
				{Hash: hClean.Hex(), RawOptions: nodes[0].RawOptions, CreatedAtNs: now},
				{Hash: hDirty.Hex(), RawOptions: nodes[1].RawOptions, CreatedAtNs: now},
			},
			UpsertSubscriptionNodes: []model.SubscriptionNode{
				{SubscriptionID: subID, NodeHash: hClean.Hex(), Tags: []string{"clean-res"}},
				{SubscriptionID: subID, NodeHash: hDirty.Hex(), Tags: []string{"dirty-host"}},
			},
			UpsertNodesDynamic: []model.NodeDynamic{
				{
					Hash:                               hClean.Hex(),
					EgressIP:                           cleanIP.String(),
					EgressUpdatedAtNs:                  now,
					LastEgressUpdateAttemptNs:          now,
					LastLatencyProbeAttemptNs:          now,
					LastAuthorityLatencyProbeAttemptNs: now,
				},
				{
					Hash:                               hDirty.Hex(),
					EgressIP:                           dirtyIP.String(),
					EgressUpdatedAtNs:                  now,
					LastEgressUpdateAttemptNs:          now,
					LastLatencyProbeAttemptNs:          now,
					LastAuthorityLatencyProbeAttemptNs: now,
				},
			},
			UpsertNodeLatency: []model.NodeLatency{
				{NodeHash: hClean.Hex(), Domain: "gstatic.com", EwmaNs: int64(40 * time.Millisecond), LastUpdatedNs: now},
				{NodeHash: hDirty.Hex(), Domain: "gstatic.com", EwmaNs: int64(40 * time.Millisecond), LastUpdatedNs: now},
			},
		}); err != nil {
			t.Fatalf("persist node state: %v", err)
		}
	}) {
		return
	}

	reqRule := func(handler http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	if !t.Run("first boot configure rule", func(t *testing.T) {
		app := startExtTestApp(t, envCfg)
		handler := app.endpointManager.apiHandler

		// Unauthenticated request must be rejected.
		unauth := reqRule(handler, http.MethodGet, "/api/v1/ext/platform-quality-rules", "", "")
		if unauth.Code != http.StatusUnauthorized {
			t.Fatalf("GET without token status=%d, want 401", unauth.Code)
		}

		plat, ok := app.topoRuntime.pool.GetPlatform(platformID)
		if !ok {
			t.Fatalf("missing platform %s", platformID)
		}
		if plat.View().Size() != 2 {
			t.Fatalf("expected 2 routable nodes before rule, got %d", plat.View().Size())
		}

		putBody := `{"min_score":60,"allowed_usages":["residential"],"max_blacklist_hits":0,"require_native":true,"allow_unchecked":false}`
		rec := reqRule(handler, http.MethodPut, "/api/v1/ext/platform-quality-rules/"+platformID, envCfg.AdminToken, putBody)
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT rule status=%d body=%s", rec.Code, rec.Body.String())
		}
		var view platquality.RuleView
		if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
			t.Fatalf("decode PUT rule response: %v", err)
		}
		if view.RoutableNodeCount != 1 || view.PlatformName != "cf-clean" {
			t.Fatalf("unexpected rule view: %+v", view)
		}
		if !plat.View().Contains(hClean) || plat.View().Contains(hDirty) {
			t.Fatalf("first boot view mismatch: hClean=%v hDirty=%v", plat.View().Contains(hClean), plat.View().Contains(hDirty))
		}
	}) {
		return
	}
	if got := extruntime.OpenHandles(); got != baseline {
		t.Fatalf("OpenHandles after first shutdown = %d, want %d", got, baseline)
	}

	if !t.Run("restart restores rule and filters platform", func(t *testing.T) {
		app := startExtTestApp(t, envCfg)
		handler := app.endpointManager.apiHandler

		plat, ok := app.topoRuntime.pool.GetPlatform(platformID)
		if !ok {
			t.Fatalf("missing restored platform %s", platformID)
		}
		if !plat.View().Contains(hClean) || plat.View().Contains(hDirty) {
			t.Fatalf("restored platform view did not enforce persisted rule: hClean=%v hDirty=%v",
				plat.View().Contains(hClean), plat.View().Contains(hDirty))
		}

		rec := reqRule(handler, http.MethodGet, "/api/v1/ext/platform-quality-rules/"+platformID, envCfg.AdminToken, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET restored rule status=%d body=%s", rec.Code, rec.Body.String())
		}
		var view platquality.RuleView
		if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
			t.Fatalf("decode GET rule response: %v", err)
		}
		if view.MinScore == nil || *view.MinScore != 60 || view.RoutableNodeCount != 1 {
			t.Fatalf("unexpected restored rule view: %+v", view)
		}
	}) {
		return
	}
	if got := extruntime.OpenHandles(); got != baseline {
		t.Fatalf("OpenHandles after restart shutdown = %d, want %d", got, baseline)
	}

	db := openExtTestStateReadOnly(t, envCfg.StateDir)
	assertExtStartupMigration(t, db, "ext_platquality_schema_migrations", 1)
	assertExtStartupMigration(t, db, "schema_migrations", 10)
}
