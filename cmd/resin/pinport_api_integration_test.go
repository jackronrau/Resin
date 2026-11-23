package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/api"
	"github.com/Resinat/Resin/internal/ext/extstate"
	ipqualitystore "github.com/Resinat/Resin/internal/ext/ipquality/store"
	"github.com/Resinat/Resin/internal/ext/ipquality/wiring"
	"github.com/Resinat/Resin/internal/ext/pinport"
	"github.com/Resinat/Resin/internal/ext/pinport/pinportapi"
	"github.com/Resinat/Resin/internal/geoip"
)

func TestResinAppServesPinnedPortAPI(t *testing.T) {
	const (
		portsPath        = "/api/v1/ext/pinned-ports"
		configPath       = "/api/v1/ext/config"
		createBody       = `{"ip":"203.0.113.9"}`
		publicHost       = "proxy.example.test"
		configBody       = `{"public_host":"` + publicHost + `"}`
		seededScore      = 87
		recommendationIP = "203.0.113.10"
	)

	envCfg, _, nodes := newPinportTestFixture(t)
	seedPinportAPIQuality(t, envCfg.StateDir, nodes[0].ip.String(), seededScore)

	engine := bootstrapExtTestPersistence(t, envCfg)
	writeExtTestGeoIPFixture(t, envCfg.CacheDir)
	listener, port := reserveExtTestPort(t)
	envCfg.ResinPort = port
	if err := listener.Close(); err != nil {
		t.Fatalf("release reserved loopback port: %v", err)
	}
	app, err := newResinAppWithIPQualityOptions(envCfg, engine, wiring.Options{
		GeoIPOpen: func(string) (geoip.GeoReader, error) {
			return pinportAPIGeoReader{nodes[0].ip, nodes[2].ip}, nil
		},
	})
	if err != nil {
		t.Fatalf("newResinAppWithIPQualityOptions: %v", err)
	}
	t.Cleanup(func() { app.shutdown(context.Background()) })
	serverErrors := app.startServers()
	waitForPinportAPIServer(t, formatListenAddress(envCfg.ListenAddress, envCfg.ResinPort), serverErrors)

	baseURL := formatListenURL(envCfg.ListenAddress, envCfg.ResinPort)
	client := &http.Client{
		Transport: &http.Transport{},
		Timeout:   pinportTestTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	t.Cleanup(client.CloseIdleConnections)
	token := envCfg.AdminToken

	type portItem struct {
		ID      string              `json:"id"`
		Port    int                 `json:"port"`
		IP      string              `json:"ip"`
		Country string              `json:"country"`
		Quality *pinportapi.Quality `json:"quality"`
	}
	body := pinportAPIRequest(t, client, http.MethodPost, baseURL+portsPath, token, createBody,
		http.StatusCreated, http.StatusOK)
	created := decodePinportAPIResponse[portItem](t, body)
	if created.ID == "" || created.Port < 4000 || created.Port > 4999 {
		t.Fatalf("create pinned port returned ID %q and port %d, want an ID and port in 4000–4999", created.ID, created.Port)
	}
	portPath := portsPath + "/" + url.PathEscape(created.ID)
	recommendationsPath := portPath + "/recommendations"
	exportPath := portsPath + "/export?format=bitbrowser&ids=" + url.QueryEscape(created.ID)

	body = pinportAPIRequest(t, client, http.MethodGet, baseURL+portsPath, token, "", http.StatusOK)
	list := decodePinportAPIResponse[api.PageResponse[portItem]](t, body)
	if len(list.Items) != 1 {
		t.Fatalf("pinned port list returned %d items, want 1: %s", len(list.Items), body)
	}
	item := list.Items[0]
	if item.ID != created.ID || item.Port != created.Port || item.IP != nodes[0].ip.String() || item.Country != "us" {
		t.Fatalf("pinned port list returned %s, want ID %q, port %d, IP %s and country us", body, created.ID, created.Port, nodes[0].ip)
	}
	if item.Quality == nil || item.Quality.Score == nil || *item.Quality.Score != seededScore {
		t.Fatalf("pinned port list returned %s, want quality score %d", body, seededScore)
	}

	type recommendation struct {
		IP           string `json:"ip"`
		HealthyNodes int    `json:"healthy_nodes"`
	}
	body = pinportAPIRequest(t, client, http.MethodGet, baseURL+recommendationsPath, token, "", http.StatusOK)
	recommendations := decodePinportAPIResponse[struct {
		Items []recommendation `json:"items"`
	}](t, body)
	if !slices.ContainsFunc(recommendations.Items, func(item recommendation) bool {
		return item.IP == recommendationIP && item.HealthyNodes >= 1
	}) {
		t.Fatalf("recommendations returned %s, want %s with at least one healthy node", body, recommendationIP)
	}

	pinportAPIRequest(t, client, http.MethodPatch, baseURL+configPath, token, configBody, http.StatusOK)
	body = pinportAPIRequest(t, client, http.MethodGet, baseURL+exportPath, token, "", http.StatusOK)
	line := strings.TrimSpace(string(body))
	hostPort := net.JoinHostPort(publicHost, strconv.Itoa(created.Port))
	if !strings.HasPrefix(line, hostPort+":") || !strings.HasSuffix(line, ":"+envCfg.ProxyToken) {
		t.Fatalf("BitBrowser export returned %q, want host and port %s with the fixture proxy token", body, hostPort)
	}

	pinportAPIRequest(t, client, http.MethodDelete, baseURL+portPath, token, "", http.StatusNoContent)
	body = pinportAPIRequest(t, client, http.MethodGet, baseURL+portPath, token, "", http.StatusNotFound)
	missing := decodePinportAPIResponse[api.ErrorResponse](t, body)
	if missing.Error.Code != "NOT_FOUND" || missing.Error.Message != pinport.ErrNotFound.Error() {
		t.Fatalf("get deleted pinned port returned %s, want the pinned-port NOT_FOUND error", body)
	}
	listener, err = net.Listen("tcp", formatListenAddress(envCfg.ListenAddress, created.Port))
	if err != nil {
		t.Fatalf("listen on deleted pinned port %d: %v", created.Port, err)
	}
	if err := listener.Close(); err != nil {
		t.Fatalf("close released pinned port %d: %v", created.Port, err)
	}

	for _, route := range []struct {
		name, method, path, body string
	}{
		{"list", http.MethodGet, portsPath, ""},
		{"create", http.MethodPost, portsPath, createBody},
		{"get", http.MethodGet, portPath, ""},
		{"recommendations", http.MethodGet, recommendationsPath, ""},
		{"export", http.MethodGet, exportPath, ""},
		{"delete", http.MethodDelete, portPath, ""},
		{"patch config", http.MethodPatch, configPath, configBody},
	} {
		t.Run("unauthorized "+route.name, func(t *testing.T) {
			pinportAPIRequest(t, client, route.method, baseURL+route.path, "", route.body, http.StatusUnauthorized)
		})
	}
}

func seedPinportAPIQuality(t *testing.T, stateDir, ip string, score int) {
	t.Helper()
	db, err := extstate.Open(stateDir)
	if err != nil {
		t.Fatalf("open extension state: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("close extension state: %v", err)
		}
	}()
	if err := ipqualitystore.Migrate(db); err != nil {
		t.Fatalf("migrate IP quality: %v", err)
	}
	now := time.Now().UnixNano()
	if err := ipqualitystore.New(db).Upsert(ipqualitystore.Record{
		IP: ip, Status: ipqualitystore.StatusOK, Score: &score, CheckedAtNS: now, UpdatedAtNS: now,
	}); err != nil {
		t.Fatalf("seed IP quality for %s: %v", ip, err)
	}
}

type pinportAPIGeoReader [2]netip.Addr

func (r pinportAPIGeoReader) Lookup(ip netip.Addr) string {
	if slices.Contains(r[:], ip) {
		return "US"
	}
	return ""
}

func (pinportAPIGeoReader) Close() error { return nil }

func waitForPinportAPIServer(t *testing.T, address string, serverErrors <-chan error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), pinportTestTimeout)
	defer cancel()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	dialer := net.Dialer{}
	for {
		conn, err := dialer.DialContext(ctx, "tcp", address)
		if err == nil {
			_ = conn.Close()
			return
		}
		select {
		case err := <-serverErrors:
			t.Fatalf("start API listener: %v", err)
		case <-ctx.Done():
			t.Fatalf("wait for API listener at %s: %v", address, err)
		case <-ticker.C:
		}
	}
}

func pinportAPIRequest(t *testing.T, client *http.Client, method, url, token, body string, wantStatuses ...int) []byte {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatalf("build %s %s: %v", method, url, err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s %s response: %v", method, url, err)
	}
	if !slices.Contains(wantStatuses, resp.StatusCode) {
		t.Fatalf("%s %s returned %d, want %v: %s", method, url, resp.StatusCode, wantStatuses, data)
	}
	return data
}

func decodePinportAPIResponse[T any](t *testing.T, body []byte) T {
	t.Helper()
	var got T
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("decode response %q: %v", body, err)
	}
	return got
}
