// Package testsupport supplies offline fixtures for IP quality startup tests.
package testsupport

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Resinat/Resin/internal/ext/extstate"
	"github.com/Resinat/Resin/internal/ext/ipquality/migrations"
	"github.com/Resinat/Resin/internal/ext/ipquality/store"
)

// FakeCheckService starts a loopback service for tests that only need offline responses.
func FakeCheckService(t testing.TB) string {
	t.Helper()
	return startCheckService(t, func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"ok":true,"summary":{},"sources":{}}`)
	})
}

// ChainOptions returns a loopback service URL and signals its first check of ip.
func ChainOptions(t testing.TB, ip netip.Addr) (string, <-chan struct{}) {
	t.Helper()
	_, path, _, _ := runtime.Caller(0)
	sample, err := os.ReadFile(filepath.Join(filepath.Dir(path), "../../checkservice/testdata/check_ip_8.8.8.8.json"))
	if err != nil {
		t.Fatalf("read check service fixture: %v", err)
	}
	sample = bytes.ReplaceAll(sample, []byte(`"8.8.8.8"`), []byte(fmt.Sprintf("%q", ip.String())))
	firstCheck := make(chan struct{})
	var once sync.Once
	url := startCheckService(t, func(w http.ResponseWriter, r *http.Request) {
		if query := r.URL.Query(); query.Get("ip") != ip.String() || len(query) != 1 {
			t.Errorf("unexpected check query %s", r.URL.RawQuery)
			http.Error(w, "unexpected check query", http.StatusBadRequest)
			return
		}
		once.Do(func() { close(firstCheck) })
		w.Write(sample)
	})
	return url, firstCheck
}

func startCheckService(t testing.TB, check http.HandlerFunc) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"ok":true}`)
	})
	mux.HandleFunc("GET /check", check)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server.URL
}

// MigrateLegacyQuality applies only the first migration so tests can seed
// records from before the switchover.
func MigrateLegacyQuality(t testing.TB, db *sql.DB) {
	t.Helper()
	legacy := fstest.MapFS{}
	for _, name := range []string{"000001_ext_ip_quality.up.sql", "000001_ext_ip_quality.down.sql"} {
		data, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		legacy[name] = &fstest.MapFile{Data: data}
	}
	if err := extstate.Migrate(db, legacy, ".", "ext_ipquality_schema_migrations"); err != nil {
		t.Fatal(err)
	}
}

// CheckPersistedQuality waits for the fixture result to replace the pending row.
func CheckPersistedQuality(t testing.TB, ctx context.Context, db *sql.DB, ip netip.Addr) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		record, err := store.New(db).Get(ip.String())
		if err != nil {
			t.Fatalf("read quality row for %s: %v", ip, err)
		}
		if record.Status != store.StatusPending {
			if record.Status != store.StatusOK || record.Score == nil || *record.Score != 21 ||
				record.Usage == nil || *record.Usage != "hosting" || record.IsNative == nil ||
				!*record.IsNative || record.Country == nil || *record.Country != "us" || record.SourceCount != 3 {
				t.Errorf("unexpected quality row for %s: %+v", ip, record)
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
