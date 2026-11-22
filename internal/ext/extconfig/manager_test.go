package extconfig

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/config"
	"github.com/Resinat/Resin/internal/ext/extstate"
)

func TestDefaults(t *testing.T) {
	db := openTestDB(t)
	m := newTestManager(t, db)
	requireConfig(t, m.Snapshot(), Default())
	if rows := readConfigRows(t, db); len(rows) != 0 {
		t.Fatalf("load populated an empty table: %v", rows)
	}
}

func TestManagerPersistRoundTrip(t *testing.T) {
	db := openTestDB(t)
	execTestSQL(t, db, `INSERT INTO ext_config VALUES
		('ipquality_sources', '{"rdap":{"enabled":false},"scamalytics":{"min_interval":"0s"}}', 1),
		('pinport_client_allowlist', '["192.0.2.19/24"]', 1),
		('future_key', 'not JSON', 1)`)
	m := newTestManager(t, db)
	before := Default()
	before.IPQualitySources[SourceRDAP] = SourceConfig{MinInterval: config.Duration(time.Second)}
	before.PinportClientAllowlist = []string{"192.0.2.0/24"}
	requireConfig(t, m.Snapshot(), before)

	got, err := m.Patch([]byte(`{
		"public_host": "proxy.example.com",
		"pinport_port_start": 4000,
		"pinport_port_end": 4999,
		"pinport_exclude_from_pool": false,
		"pinport_egress_probe_interval": "15s",
		"pinport_client_allowlist": ["2001:db8::1"],
		"ipquality_workers": 12,
		"ipquality_reconcile_interval": "2m",
		"ipquality_sources": {"rdap":{"min_interval":"20s"}}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	want := before.Clone()
	want.PublicHost = "proxy.example.com"
	want.PinportPortStart, want.PinportPortEnd = 4000, 4999
	want.PinportExcludeFromPool = false
	want.PinportEgressProbeInterval = config.Duration(15 * time.Second)
	want.PinportClientAllowlist = []string{"2001:db8::1/128"}
	want.IPQualityWorkers = 12
	want.IPQualityReconcileInterval = config.Duration(2 * time.Minute)
	want.IPQualitySources[SourceRDAP] = SourceConfig{MinInterval: config.Duration(20 * time.Second)}
	requireConfig(t, got, want)
	requireConfig(t, newTestManager(t, db).Snapshot(), want)

	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	rows := readConfigRows(t, db)
	if len(rows) != len(fields)+1 || rows["future_key"] != (configRow{"not JSON", 1}) {
		t.Fatalf("unexpected configuration rows: %v", rows)
	}
	stamp := rows["public_host"].updatedAt
	for key, raw := range fields {
		if row := rows[key]; row.value != string(raw) || stamp <= 1 || row.updatedAt != stamp {
			t.Errorf("row %q = %+v, want %s with timestamp %d", key, row, raw, stamp)
		}
	}

	for _, tc := range []struct{ raw, field string }{
		{`0`, "ipquality_workers"},
		{`"12"`, "ipquality_workers"},
		{`null`, "ipquality_workers"},
		{`{`, "ipquality_workers"},
	} {
		t.Run("invalid stored "+tc.raw, func(t *testing.T) {
			execTestSQL(t, db, "UPDATE ext_config SET value_json = ? WHERE key = 'ipquality_workers'", tc.raw)
			m, err := NewManager(db)
			requireValidationError(t, err, tc.field)
			if m != nil {
				t.Fatal("opened a manager with invalid stored configuration")
			}
		})
	}
}

func TestManagerPatchFailureNoChange(t *testing.T) {
	db := openTestDB(t)
	m := newTestManager(t, db)
	before, err := m.Patch([]byte(`{"public_host":"before.example","ipquality_workers":8}`))
	if err != nil {
		t.Fatal(err)
	}
	saved := readConfigRows(t, db)
	calls := 0
	defer m.Subscribe(func(_, _ *Config) { calls++ })()

	_, err = m.Patch([]byte(`{"public_host":"after.example","ipquality_workers":0}`))
	requireValidationError(t, err, "ipquality_workers")
	requireConfig(t, m.Snapshot(), before)
	if rows := readConfigRows(t, db); !reflect.DeepEqual(rows, saved) {
		t.Fatalf("validation failure changed database rows to %v", rows)
	}

	// public_host is written after ipquality_workers, so this error exercises rollback.
	execTestSQL(t, db, `CREATE TRIGGER reject_host BEFORE UPDATE ON ext_config
		WHEN NEW.key = 'public_host'
		BEGIN SELECT RAISE(ABORT, 'injected write failure'); END`)
	result, err := m.Patch([]byte(`{"public_host":"after.example","ipquality_workers":16}`))
	var validation *ValidationError
	if result != nil || err == nil || errors.As(err, &validation) {
		t.Fatalf("persist failure = (%+v, %v), want a non-validation error", result, err)
	}
	requireConfig(t, m.Snapshot(), before)
	requireConfig(t, newTestManager(t, db).Snapshot(), before)
	if rows := readConfigRows(t, db); !reflect.DeepEqual(rows, saved) {
		t.Fatalf("persist failure changed database rows to %v", rows)
	}
	if calls != 0 {
		t.Fatalf("subscriber called %d times on failed patches", calls)
	}
}

func TestSubscribe(t *testing.T) {
	db := openTestDB(t)
	m := newTestManager(t, db)
	calls := 0
	want := Default()
	want.IPQualityWorkers = 9
	cancel := m.Subscribe(func(old, next *Config) {
		calls++
		requireConfig(t, old, Default())
		requireConfig(t, next, want)
		requireConfig(t, m.Snapshot(), want)
		requireConfig(t, newTestManager(t, db).Snapshot(), want)
	})
	_, err := m.Patch([]byte(`{"ipquality_workers":9}`))
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("callbacks before Patch returned = %d, want 1", calls)
	}
	_, err = m.Patch([]byte(`{"ipquality_workers":0}`))
	requireValidationError(t, err, "ipquality_workers")
	if calls != 1 {
		t.Fatalf("callbacks after invalid patch = %d, want 1", calls)
	}
	cancel()
	cancel()
	if _, err := m.Patch([]byte(`{"ipquality_workers":10}`)); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("callbacks after cancellation = %d, want 1", calls)
	}
}

func TestSnapshotIsolation(t *testing.T) {
	m := newTestManager(t, openTestDB(t))
	if _, err := m.Patch([]byte(`{"pinport_client_allowlist":["192.0.2.1"]}`)); err != nil {
		t.Fatal(err)
	}
	wantOld := Default()
	wantOld.PinportClientAllowlist = []string{"192.0.2.1/32"}
	wantNew := wantOld.Clone()
	wantNew.IPQualityWorkers = 7
	wantNew.PinportClientAllowlist = []string{"2001:db8::1/128"}
	wantNew.IPQualitySources[SourceRDAP] = SourceConfig{MinInterval: config.Duration(time.Second)}

	mutate := func(cfg *Config) {
		cfg.PinportClientAllowlist[0] = "changed"
		delete(cfg.IPQualitySources, SourceDNSBL)
		source := cfg.IPQualitySources[SourceRDAP]
		source.Enabled = !source.Enabled
		source.MinInterval++
		cfg.IPQualitySources[SourceRDAP] = source
	}
	mutate(m.Snapshot())
	requireConfig(t, m.Snapshot(), wantOld)

	var firstOld, firstNew, secondOld, secondNew *Config
	defer m.Subscribe(func(old, next *Config) {
		requireConfig(t, old, wantOld)
		requireConfig(t, next, wantNew)
		firstOld, firstNew = old, next
		mutate(old)
		mutate(next)
	})()
	defer m.Subscribe(func(old, next *Config) {
		requireConfig(t, old, wantOld)
		requireConfig(t, next, wantNew)
		requireConfig(t, m.Snapshot(), wantNew)
		secondOld, secondNew = old, next
	})()

	result, err := m.Patch([]byte(`{
		"pinport_client_allowlist":["2001:db8::1"],
		"ipquality_workers":7,
		"ipquality_sources":{"rdap":{"enabled":false}}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	requireConfig(t, result, wantNew)
	mutate(result)
	requireConfig(t, m.Snapshot(), wantNew)
	requireConfig(t, secondOld, wantOld)
	requireConfig(t, secondNew, wantNew)
	mutate(firstOld)
	mutate(firstNew)
	requireConfig(t, secondOld, wantOld)
	requireConfig(t, secondNew, wantNew)
	mutate(secondOld)
	mutate(secondNew)
	requireConfig(t, m.Snapshot(), wantNew)
}

func TestConcurrentSnapshotPatch(t *testing.T) {
	db := openTestDB(t)
	m := newTestManager(t, db)

	allowed := map[string]*Config{"": Default()}
	type update struct {
		raw  []byte
		want *Config
	}
	const writerCount = 3
	var updates [writerCount]update
	for i := range updates {
		host := fmt.Sprintf("proxy-%d.example", i)
		start := 4000 + i*100
		addr := fmt.Sprintf("192.0.2.%d", i+1)
		patch := fmt.Sprintf(`{
			"public_host":%q,"pinport_port_start":%d,"pinport_port_end":%d,
			"pinport_client_allowlist":[%q],"ipquality_workers":%d,
			"ipquality_sources":{"rdap":{"enabled":%t,"min_interval":"%ds"}}
		}`, host, start, start+99, addr, i+10, i%2 == 0, i+2)
		want := Default()
		want.PublicHost = host
		want.PinportPortStart, want.PinportPortEnd = start, start+99
		want.PinportClientAllowlist = []string{addr + "/32"}
		want.IPQualityWorkers = i + 10
		want.IPQualitySources[SourceRDAP] = SourceConfig{
			Enabled: i%2 == 0, MinInterval: config.Duration(time.Duration(i+2) * time.Second),
		}
		updates[i] = update{raw: []byte(patch), want: want}
		allowed[host] = want
	}

	start, stop := make(chan struct{}), make(chan struct{})
	var readers, writers sync.WaitGroup
	for range 4 {
		readers.Go(func() {
			<-start
			for {
				got := m.Snapshot()
				if got == nil || !reflect.DeepEqual(got, allowed[got.PublicHost]) {
					t.Errorf("observed incomplete configuration: %+v", got)
					return
				}
				select {
				case <-stop:
					return
				default:
					runtime.Gosched()
				}
			}
		})
	}
	for _, u := range updates {
		writers.Go(func() {
			<-start
			for range 12 {
				got, err := m.Patch(u.raw)
				if err != nil {
					t.Errorf("patch: %v", err)
					return
				}
				if !reflect.DeepEqual(got, u.want) {
					t.Errorf("patch returned %+v, want %+v", got, u.want)
					return
				}
			}
		})
	}
	close(start)
	writers.Wait()
	close(stop)
	readers.Wait()
	requireConfig(t, newTestManager(t, db).Snapshot(), m.Snapshot())
}

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := extstate.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db
}

func newTestManager(t *testing.T, db *sql.DB) *Manager {
	t.Helper()
	m, err := NewManager(db)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func execTestSQL(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

type configRow struct {
	value     string
	updatedAt int64
}

func readConfigRows(t *testing.T, db *sql.DB) map[string]configRow {
	t.Helper()
	rows, err := db.Query("SELECT key, value_json, updated_at_ns FROM ext_config")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	result := make(map[string]configRow)
	for rows.Next() {
		var key string
		var row configRow
		if err := rows.Scan(&key, &row.value, &row.updatedAt); err != nil {
			t.Fatal(err)
		}
		result[key] = row
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return result
}
