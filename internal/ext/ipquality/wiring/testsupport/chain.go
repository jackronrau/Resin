// Package testsupport supplies offline fixtures for IP quality startup tests.
package testsupport

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime/pprof"
	"sync"
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/ext/ipquality"
	"github.com/Resinat/Resin/internal/ext/ipquality/source"
	"github.com/Resinat/Resin/internal/ext/ipquality/store"
	"github.com/Resinat/Resin/internal/ext/ipquality/wiring"
	"github.com/Resinat/Resin/internal/geoip"
	"github.com/Resinat/Resin/internal/node"
)

// ChainOptions writes a local GeoIP fixture and injects offline provider
// responses. The channel reports which node made the first egress trace.
func ChainOptions(t testing.TB, cacheDir string, ip netip.Addr, country string) (wiring.Options, <-chan node.Hash) {
	t.Helper()
	fixture, err := json.Marshal(countryFixture{ip: country})
	if err != nil {
		t.Fatalf("encode GeoIP fixture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "country.mmdb"), fixture, 0o600); err != nil {
		t.Fatalf("write GeoIP fixture: %v", err)
	}

	const traceURL = "https://cloudflare.com/cdn-cgi/trace"
	address := ip.String()
	responses := map[string]string{
		traceURL: "ip=" + address + "\n",
		"https://proxycheck.io/v2/" + address + "?vpn=1&asn=1&risk=1": fmt.Sprintf(
			`{"status":"ok",%q:{"risk":20,"proxy":"no","type":"Residential"}}`, address),
		"https://scamalytics.com/ip/" + address:                     `<div class="score">Fraud Score: <strong>10</strong></div>`,
		"https://api.stopforumspam.org/api?ip=" + address + "&json": `{"success":1,"ip":{"appears":0,"frequency":0}}`,
	}
	firstCheck := make(chan node.Hash, 1)
	var firstTrace sync.Once
	return wiring.Options{
		GeoIPOpen: openCountryFixture,
		Sources:   []source.Source{source.NewProxycheck(), source.NewScamalytics(), source.NewStopForumSpam()},
		FetcherFactory: func(candidate ipquality.Node) source.Fetcher {
			return fetchFunc(func(_ context.Context, url string, _ http.Header) ([]byte, error) {
				if url == traceURL {
					firstTrace.Do(func() { firstCheck <- candidate.Hash })
				}
				body, ok := responses[url]
				if !ok {
					return nil, fmt.Errorf("no fixture for %s", url)
				}
				return []byte(body), nil
			})
		},
	}, firstCheck
}

type countryFixture map[netip.Addr]string

func (f countryFixture) Lookup(ip netip.Addr) string { return f[ip.Unmap()] }
func (countryFixture) Close() error                  { return nil }

func openCountryFixture(path string) (geoip.GeoReader, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var fixture countryFixture
	if err := json.Unmarshal(data, &fixture); err != nil {
		return nil, err
	}
	return fixture, nil
}

type fetchFunc func(context.Context, string, http.Header) ([]byte, error)

func (f fetchFunc) Get(ctx context.Context, url string, headers http.Header) ([]byte, error) {
	return f(ctx, url, headers)
}

// CheckPersistedQuality waits for the worker to write the fixture's score and
// GeoIP country to state.db.
func CheckPersistedQuality(t testing.TB, ctx context.Context, db *sql.DB, ip netip.Addr, country string) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var status string
		var score, sourceCount int
		var gotCountry string
		err := db.QueryRowContext(ctx, "SELECT status, score, source_count, country FROM ext_ip_quality WHERE ip = ?", ip.String()).
			Scan(&status, &score, &sourceCount, &gotCountry)
		if !errors.Is(err, sql.ErrNoRows) {
			if err != nil {
				t.Fatalf("read quality row for %s: %v", ip, err)
			}
			// Risks of 0, 10 and 20 yield a summary score of 90.
			if status != store.StatusOK || score != 90 || sourceCount != 3 || gotCountry != country {
				t.Errorf("quality row for %s = (%s, %d, %d, %q), want (ok, 90, 3, %q)",
					ip, status, score, sourceCount, gotCountry, country)
			}
			return
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("waiting for quality row for %s: %v", ip, ctx.Err())
		}
	}
}

// ShutdownAndCheckWorkers checks for IP quality worker goroutines before and
// after the bounded Resin shutdown. Use it in a test that runs Resin serially.
func ShutdownAndCheckWorkers(t testing.TB, shutdown func(context.Context)) {
	t.Helper()
	if count := runningWorkers(t); count == 0 {
		t.Error("expected IP quality worker goroutines before shutdown")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		shutdown(ctx)
		close(done)
	}()
	select {
	case <-done:
		if count := runningWorkers(t); count != 0 {
			t.Errorf("%d IP quality worker goroutines remain after shutdown", count)
		}
	case <-ctx.Done():
		t.Errorf("Resin shutdown did not complete: %v", ctx.Err())
	}
}

func runningWorkers(t testing.TB) int {
	t.Helper()
	const frame = "github.com/Resinat/Resin/internal/ext/ipquality.(*Service).work("
	var stacks bytes.Buffer
	if err := pprof.Lookup("goroutine").WriteTo(&stacks, 2); err != nil {
		t.Errorf("capture goroutine stacks: %v", err)
	}
	return bytes.Count(stacks.Bytes(), []byte(frame))
}
