package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/config"
	"github.com/Resinat/Resin/internal/ext/extconfig"
	"github.com/Resinat/Resin/internal/ext/extruntime"
	"github.com/Resinat/Resin/internal/ext/extstate"
	"github.com/Resinat/Resin/internal/ext/pinport"
	"github.com/Resinat/Resin/internal/model"
	"github.com/Resinat/Resin/internal/netutil"
	"github.com/Resinat/Resin/internal/node"
	"github.com/Resinat/Resin/internal/platform"
	"github.com/Resinat/Resin/internal/state"
	"github.com/Resinat/Resin/internal/subscription"
	"golang.org/x/net/proxy"
)

const pinportTestTimeout = 5 * time.Second

type pinportTestNode struct {
	hash node.Hash
	ip   netip.Addr
}

func TestResinAppPinportWiring(t *testing.T) {
	envCfg, target, nodes := newPinportTestFixture(t)
	var enabledPort, disabledPort int
	if !t.Run("first boot", func(t *testing.T) {
		app := startExtTestApp(t, envCfg)
		enabledPort = createPinportTestBinding(t, app, nodes[0].ip, true)
		disabledPort = createPinportTestBinding(t, app, nodes[2].ip, false)
	}) {
		return
	}

	t.Run("restart", func(t *testing.T) {
		app := startExtTestApp(t, envCfg)
		t.Run("restored listeners and SOCKS5 CONNECT", func(t *testing.T) {
			address := net.JoinHostPort(envCfg.ListenAddress, strconv.Itoa(disabledPort))
			conn, err := net.DialTimeout("tcp", address, pinportTestTimeout)
			if err == nil {
				conn.Close()
			}
			if !errors.Is(err, syscall.ECONNREFUSED) {
				t.Fatalf("dial disabled pinned port %s: %v, want connection refused", address, err)
			}
			address = net.JoinHostPort(envCfg.ListenAddress, strconv.Itoa(enabledPort))
			assertPinportTestEcho(t, address, target, envCfg.ProxyToken)
		})
		t.Run("public pool exclusion", func(t *testing.T) {
			plat, ok := app.topoRuntime.pool.GetPlatform(platform.DefaultPlatformID)
			if !ok {
				t.Fatal("default platform was not restored")
			}
			for _, n := range nodes {
				if !plat.View().Contains(n.hash) {
					t.Fatalf("node %s is absent from the default platform view", n.hash.Hex())
				}
			}
			want := nodes[2]
			for i := range 64 {
				for _, account := range []string{fmt.Sprintf("new-account-%d", i), ""} {
					route, err := app.topoRuntime.router.RouteRequest("", account, target)
					if err != nil {
						t.Fatalf("route account %q: %v", account, err)
					}
					if route.NodeHash != want.hash || route.EgressIP != want.ip || route.LeaseCreated != (account != "") {
						t.Fatalf("route account %q: node=%s IP=%s lease created=%t, want node=%s IP=%s lease created=%t",
							account, route.NodeHash.Hex(), route.EgressIP, route.LeaseCreated, want.hash.Hex(), want.ip, account != "")
					}
				}
			}
		})
		t.Run("egress probe hint survives exclusion change", func(t *testing.T) {
			want := app.ext.Ext().Config.Snapshot()
			if !want.PinportExcludeFromPool {
				t.Fatal("expected pool exclusion to be enabled by default")
			}
			assertPinportTestHints(t, app, nodes, want.PinportEgressProbeInterval.Std())

			response := extConfigRequest(app.endpointManager.apiHandler, http.MethodPatch, envCfg.AdminToken,
				`{"pinport_exclude_from_pool":false}`)
			want.PinportExcludeFromPool = false
			assertExtConfigResponse(t, response, want)
			assertPinportTestHints(t, app, nodes, want.PinportEgressProbeInterval.Std())
		})
	})
}

func TestResinAppPinportStartupFailureReleasesListener(t *testing.T) {
	baseline := extruntime.OpenHandles()
	envCfg, _, nodes := newPinportTestFixture(t)
	var pinnedPort int
	if !t.Run("persist enabled pinned port", func(t *testing.T) {
		app := startExtTestApp(t, envCfg)
		pinnedPort = createPinportTestBinding(t, app, nodes[0].ip, true)
	}) {
		return
	}

	occupied, apiPort := reserveExtTestPort(t)
	t.Cleanup(func() { occupied.Close() })
	envCfg.ResinPort = apiPort
	engine := bootstrapExtTestPersistence(t, envCfg)
	writeExtTestGeoIPFixture(t, envCfg.CacheDir)
	app, err := newResinApp(envCfg, engine)
	if app != nil {
		t.Cleanup(func() { app.shutdown(context.Background()) })
	}
	if err == nil || !strings.Contains(err.Error(), "default endpoint listen") || !errors.Is(err, syscall.EADDRINUSE) {
		t.Fatalf("newResinApp error = %v, want address in use at default endpoint listen", err)
	}

	address := net.JoinHostPort(envCfg.ListenAddress, strconv.Itoa(pinnedPort))
	released, err := net.Listen("tcp", address)
	if err != nil {
		t.Errorf("bind pinned port after failed startup: %v", err)
	} else {
		released.Close()
	}
	if got := extruntime.OpenHandles(); got != baseline {
		t.Errorf("OpenHandles after failed startup = %d, want %d", got, baseline)
	}
}

func createPinportTestBinding(t *testing.T, app *resinApp, ip netip.Addr, enabled bool) int {
	t.Helper()
	if app.pinport == nil {
		t.Fatal("pinport runtime did not start")
	}
	binding, err := app.pinport.Service().Create(context.Background(), pinport.CreateRequest{IP: ip, Enabled: &enabled})
	if err != nil {
		t.Fatalf("create pinned port for %s: %v", ip, err)
	}
	if binding.Port < 4000 || binding.Port > 4999 {
		t.Fatalf("pinned port = %d, want a port in 4000–4999", binding.Port)
	}
	return binding.Port
}

func assertPinportTestHints(t *testing.T, app *resinApp, nodes [3]pinportTestNode, interval time.Duration) {
	t.Helper()
	probeMgr := app.topoRuntime.probeMgr
	hint := probeMgr.SetEgressIntervalHint(nil)
	probeMgr.SetEgressIntervalHint(hint)
	if hint == nil {
		t.Fatal("pinport egress interval hint was not installed")
	}
	for i, n := range nodes {
		entry, ok := app.topoRuntime.pool.GetEntry(n.hash)
		if !ok || entry.GetEgressIP() != n.ip {
			t.Fatalf("node %s was not restored with IP %s", n.hash.Hex(), n.ip)
		}
		got, hasHint := hint(n.hash, entry)
		if i < 2 && (!hasHint || got != interval) {
			t.Errorf("hint for node %s = (%v, %t), want (%v, true)", n.hash.Hex(), got, hasHint, interval)
		}
		if i == 2 && hasHint {
			t.Errorf("hint for node %s = %v, want no hint for the disabled binding", n.hash.Hex(), got)
		}
	}
}

func assertPinportTestEcho(t *testing.T, address, target, token string) {
	t.Helper()
	dialer, err := proxy.SOCKS5("tcp", address, &proxy.Auth{User: "arbitrary-user", Password: token}, &net.Dialer{})
	if err != nil {
		t.Fatalf("create SOCKS5 dialer: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), pinportTestTimeout)
	defer cancel()
	conn, err := dialer.(proxy.ContextDialer).DialContext(ctx, "tcp", target)
	if err != nil {
		t.Fatalf("authenticated SOCKS5 CONNECT through %s: %v", address, err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(pinportTestTimeout)); err != nil {
		t.Fatal(err)
	}
	const payload = "restored pinport echo"
	if _, err := io.WriteString(conn, payload); err != nil {
		t.Fatalf("write SOCKS5 payload: %v", err)
	}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, got); err != nil || string(got) != payload {
		t.Fatalf("SOCKS5 echo = %q, error = %v, want %q", got, err, payload)
	}
}

func newPinportTestFixture(t *testing.T) (*config.EnvConfig, string, [3]pinportTestNode) {
	t.Helper()
	envCfg := newExtStartupEnv(t)
	envCfg.ProxyToken = "test-pinport-proxy-token"
	envCfg.ProbeTimeout = time.Second
	envCfg.MaxLatencyTableEntries = 4
	target := startPinportTestEchoTarget(t)
	nodes := [3]pinportTestNode{
		{ip: netip.MustParseAddr("203.0.113.9")},
		{ip: netip.MustParseAddr("203.0.113.9")},
		{ip: netip.MustParseAddr("203.0.113.10")},
	}
	var urls [3]string
	for i := range urls {
		fakeProxy := httptest.NewServer(pinportTestConnectProxy(target))
		t.Cleanup(fakeProxy.Close)
		urls[i] = fakeProxy.URL
	}
	if !t.Run("seed offline persistence", func(t *testing.T) {
		engine := bootstrapExtTestPersistence(t, envCfg)
		db, err := extstate.Open(envCfg.StateDir)
		if err != nil {
			t.Fatalf("open extension state: %v", err)
		}
		t.Cleanup(func() {
			if err := db.Close(); err != nil {
				t.Errorf("close extension state: %v", err)
			}
		})
		manager, err := extconfig.NewManager(db)
		if err != nil {
			t.Fatalf("load extension config: %v", err)
		}
		sources := make(map[string]map[string]bool)
		for name := range manager.Snapshot().IPQualitySources {
			sources[name] = map[string]bool{"enabled": false}
		}
		patch, err := json.Marshal(map[string]any{
			"ipquality_sources":  sources,
			"pinport_port_start": 4000,
			"pinport_port_end":   4999,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := manager.Patch(patch); err != nil {
			t.Fatalf("persist offline extension config: %v", err)
		}
		seedPinportTestNodes(t, engine, target, urls, &nodes)
	}) {
		t.FailNow()
	}
	return envCfg, target, nodes
}

func seedPinportTestNodes(t *testing.T, engine *state.StateEngine, target string, urls [3]string, nodes *[3]pinportTestNode) {
	t.Helper()
	const subID = "sub-pinport"
	var ops state.FlushOps
	now := time.Now().UnixNano()
	latencyDomain := netutil.ExtractDomain(target)
	for i, proxyURL := range urls {
		parsed, err := subscription.ParseGeneralSubscription([]byte(proxyURL))
		if err != nil || len(parsed) != 1 {
			t.Fatalf("parse local CONNECT proxy: got %d nodes, error %v", len(parsed), err)
		}
		n := &nodes[i]
		n.hash = node.HashFromRawOptions(parsed[0].RawOptions)
		ops.UpsertNodesStatic = append(ops.UpsertNodesStatic, model.NodeStatic{
			Hash: n.hash.Hex(), RawOptions: parsed[0].RawOptions, CreatedAtNs: now,
		})
		ops.UpsertSubscriptionNodes = append(ops.UpsertSubscriptionNodes, model.SubscriptionNode{
			SubscriptionID: subID, NodeHash: n.hash.Hex(), Tags: []string{parsed[0].Tag},
		})
		ops.UpsertNodesDynamic = append(ops.UpsertNodesDynamic, model.NodeDynamic{
			Hash:                               n.hash.Hex(),
			EgressIP:                           n.ip.String(),
			EgressUpdatedAtNs:                  now,
			LastEgressUpdateAttemptNs:          now,
			LastLatencyProbeAttemptNs:          now,
			LastAuthorityLatencyProbeAttemptNs: now,
		})
		// The default platform requires a latency sample for each routable node.
		ops.UpsertNodeLatency = append(ops.UpsertNodeLatency, model.NodeLatency{
			NodeHash: n.hash.Hex(), Domain: latencyDomain, EwmaNs: int64(time.Millisecond), LastUpdatedNs: now,
		})
	}
	if err := engine.UpsertSubscription(model.Subscription{
		ID: subID, Name: "Pinport", SourceType: subscription.SourceTypeLocal,
		Content: strings.Join(urls[:], "\n"), Enabled: true, UpdateIntervalNs: int64(time.Hour),
		CreatedAtNs: now, UpdatedAtNs: now,
	}); err != nil {
		t.Fatalf("persist local proxy subscription: %v", err)
	}
	runtimeCfg := config.NewDefaultRuntimeConfig()
	runtimeCfg.MaxConsecutiveFailures = 100
	runtimeCfg.MaxLatencyTestInterval = config.Duration(time.Hour)
	runtimeCfg.MaxAuthorityLatencyTestInterval = config.Duration(time.Hour)
	runtimeCfg.MaxEgressTestInterval = config.Duration(time.Hour)
	runtimeCfg.LatencyTestURL = "http://" + target
	if err := engine.SaveSystemConfig(runtimeCfg, 1, now); err != nil {
		t.Fatalf("persist probe settings: %v", err)
	}
	if err := engine.FlushTx(ops); err != nil {
		t.Fatalf("persist node state: %v", err)
	}
}

func startPinportTestEchoTarget(t *testing.T) string {
	t.Helper()
	listener, _ := reserveExtTestPort(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(pinportTestTimeout))
		io.Copy(conn, conn)
	}()
	t.Cleanup(func() {
		listener.Close()
		<-done
	})
	return listener.Addr().String()
}

func pinportTestConnectProxy(target string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != target {
			http.Error(w, "only CONNECT to the echo target is allowed", http.StatusForbidden)
			return
		}
		upstream, err := net.DialTimeout("tcp", target, pinportTestTimeout)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer upstream.Close()
		downstream, buffered, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer downstream.Close()
		deadline := time.Now().Add(pinportTestTimeout)
		upstream.SetDeadline(deadline)
		downstream.SetDeadline(deadline)
		if _, err := io.WriteString(downstream, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
			return
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			io.Copy(upstream, buffered)
			upstream.Close()
		}()
		io.Copy(downstream, upstream)
		downstream.Close()
		<-done
	}
}
