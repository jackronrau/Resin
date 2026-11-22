package store_test

import (
	"database/sql"
	"errors"
	"fmt"
	"net/netip"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/Resinat/Resin/internal/ext/pinport/migrations"
	"github.com/Resinat/Resin/internal/ext/pinport/store"
	"github.com/Resinat/Resin/internal/state"
	"github.com/golang-migrate/migrate/v4"
	migratesqlite "github.com/golang-migrate/migrate/v4/database/sqlite"
	"github.com/golang-migrate/migrate/v4/source/iofs"
)

const (
	migrationsTable = "ext_pinport_schema_migrations"
	schemaObjects   = `SELECT COUNT(*) FROM sqlite_master WHERE
		(type = 'table' AND name = 'ext_pinned_ports') OR
		(type = 'index' AND name = 'ext_pinned_ports_ip')`
)

func TestMigrateCreatesPinnedPortsTable(t *testing.T) {
	db := newStoreDB(t)
	assertVersion(t, db)
	if got := readInt(t, db, schemaObjects); got != 2 {
		t.Fatalf("table and index count = %d, want 2", got)
	}
	var indexedColumn string
	err := db.QueryRow(`SELECT name FROM pragma_index_info('ext_pinned_ports_ip')`).Scan(&indexedColumn)
	requireNoError(t, err)
	if indexedColumn != "ip" {
		t.Fatalf("indexed column = %q, want ip", indexedColumn)
	}
	_, err = db.Exec(`INSERT INTO ext_pinned_ports (id, port, ip, created_at_ns, updated_at_ns)
		VALUES ('defaults', 20001, '192.0.2.1', 1, 2)`)
	requireNoError(t, err)
	got, err := store.Get(t.Context(), db, "defaults")
	requireNoError(t, err)
	want := testRow("defaults", 20001, "192.0.2.1")
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("default row = %+v, want %+v", got, want)
	}
	if got := readInt(t, db, `SELECT COUNT(*) FROM ext_pinned_ports
		WHERE preferred_node_hash IS NULL AND last_switched_at_ns IS NULL AND switch_history_json = '[]'`); got != 1 {
		t.Fatal("SQL defaults for nullable columns or switch history do not match")
	}
}

func TestMigrateIdempotent(t *testing.T) {
	db := newStoreDB(t)
	ctx := t.Context()
	want := testRow("preserved", 20001, "192.0.2.1")
	requireNoError(t, store.Insert(ctx, db, want))
	schema := readInt(t, db, "PRAGMA schema_version")
	changes := readInt(t, db, "SELECT total_changes()")

	requireNoError(t, store.Migrate(db))
	assertVersion(t, db)
	if got := readInt(t, db, "PRAGMA schema_version"); got != schema {
		t.Fatalf("schema_version = %d, want %d", got, schema)
	}
	if got := readInt(t, db, "SELECT total_changes()"); got != changes {
		t.Fatalf("total_changes() = %d, want %d", got, changes)
	}
	got, err := store.Get(ctx, db, want.ID)
	requireNoError(t, err)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("row after rerun = %+v, want %+v", got, want)
	}
}

func TestStoreCRUD(t *testing.T) {
	for _, mode := range []string{"db", "tx"} {
		t.Run(mode, func(t *testing.T) {
			db := newStoreDB(t)
			ctx := t.Context()
			first := testRow("first", 20001, "192.0.2.1")
			second := testRow("second", 20002, "192.0.2.2")
			third := testRow("third", 20003, "192.0.2.1")
			third.PreferredNodeHash = "preferred"
			third.LastSwitchedAtNS = new(int64(3))
			third.SwitchHistory = []store.SwitchEvent{{FromIP: "192.0.2.3", ToIP: third.IP.String(), AtNS: 3}}

			exercise := func(q store.Querier) error {
				for _, row := range []store.Row{third, second, first} {
					requireNoError(t, store.Insert(ctx, q, row))
				}
				byID, err := store.Get(ctx, q, third.ID)
				requireNoError(t, err)
				byPort, err := store.GetByPort(ctx, q, third.Port)
				requireNoError(t, err)
				if !reflect.DeepEqual(byID, third) || !reflect.DeepEqual(byPort, third) {
					t.Fatalf("found by ID %+v and by port %+v, want %+v", byID, byPort, third)
				}
				rows, err := store.List(ctx, q)
				requireNoError(t, err)
				if !reflect.DeepEqual(rows, []store.Row{first, second, third}) {
					t.Fatalf("list = %+v, want first, second, third in port order", rows)
				}
				rows, err = store.ListByIP(ctx, q, first.IP)
				requireNoError(t, err)
				if !reflect.DeepEqual(rows, []store.Row{first, third}) {
					t.Fatalf("list by IP = %+v, want first and third", rows)
				}
				ports, err := store.UsedPorts(ctx, q, second.Port, third.Port)
				requireNoError(t, err)
				if !slices.Equal(ports, []int{second.Port, third.Port}) {
					t.Fatalf("used ports = %v, want [%d %d]", ports, second.Port, third.Port)
				}

				requireNoError(t, store.SetEnabled(ctx, q, first.ID, false))
				requireNoError(t, store.SetLabel(ctx, q, first.ID, "renamed"))
				requireNoError(t, store.SetForceShared(ctx, q, first.ID, true))
				got, err := store.Get(ctx, q, first.ID)
				requireNoError(t, err)
				if got.Enabled || got.Label != "renamed" || !got.ForceShared || got.UpdatedAtNS <= first.UpdatedAtNS {
					t.Fatalf("updated row = %+v", got)
				}
				requireNoError(t, store.Delete(ctx, q, first.ID))
				_, err = store.Get(ctx, q, first.ID)
				assertNotFound(t, err)
				_, err = store.GetByPort(ctx, q, first.Port)
				assertNotFound(t, err)
				assertNotFound(t, store.SetEnabled(ctx, q, first.ID, true))
				assertNotFound(t, store.SetLabel(ctx, q, first.ID, "missing"))
				assertNotFound(t, store.SetForceShared(ctx, q, first.ID, false))
				assertNotFound(t, store.Delete(ctx, q, first.ID))
				return nil
			}
			if mode == "tx" {
				requireNoError(t, store.WithTx(ctx, db, exercise))
			} else {
				requireNoError(t, exercise(db))
			}
			rows, err := store.List(ctx, db)
			requireNoError(t, err)
			if !reflect.DeepEqual(rows, []store.Row{second, third}) {
				t.Fatalf("persisted rows = %+v, want second and third", rows)
			}
		})
	}
}

func TestStoreUniquePort(t *testing.T) {
	db := newStoreDB(t)
	ctx := t.Context()
	row := testRow("first", 20001, "192.0.2.1")
	requireNoError(t, store.Insert(ctx, db, row))
	duplicatePort := testRow("second", row.Port, "192.0.2.2")
	if err := store.Insert(ctx, db, duplicatePort); !errors.Is(err, store.ErrPortTaken) {
		t.Fatalf("duplicate port error = %v, want ErrPortTaken", err)
	}
	duplicateID := testRow(row.ID, 20002, "192.0.2.2")
	if err := store.Insert(ctx, db, duplicateID); err == nil || errors.Is(err, store.ErrPortTaken) {
		t.Fatalf("duplicate ID error = %v, want a primary key error", err)
	}
	rows, err := store.List(ctx, db)
	requireNoError(t, err)
	if !reflect.DeepEqual(rows, []store.Row{row}) {
		t.Fatalf("rows after duplicates = %+v, want %+v", rows, row)
	}
}

func TestStoreWithTxRollback(t *testing.T) {
	db := newStoreDB(t)
	ctx := t.Context()
	row := testRow("rolled-back", 20001, "192.0.2.1")
	failure := errors.New("transaction failed")
	err := store.WithTx(ctx, db, func(q store.Querier) error {
		requireNoError(t, store.Insert(ctx, q, row))
		return failure
	})
	if !errors.Is(err, failure) {
		t.Fatalf("transaction error = %v, want %v", err, failure)
	}
	_, err = store.Get(ctx, db, row.ID)
	assertNotFound(t, err)

	func() {
		defer func() {
			if got := recover(); got != failure {
				t.Fatalf("transaction panic = %v, want %v", got, failure)
			}
		}()
		_ = store.WithTx(ctx, db, func(q store.Querier) error {
			requireNoError(t, store.Insert(ctx, q, row))
			panic(failure)
		})
	}()
	_, err = store.Get(ctx, db, row.ID)
	assertNotFound(t, err)
}

func TestStoreUpdatePreferredGuardedByIP(t *testing.T) {
	db := newStoreDB(t)
	ctx := t.Context()
	row := testRow("guarded", 20001, "192.0.2.1")
	row.PreferredNodeHash = "original"
	requireNoError(t, store.Insert(ctx, db, row))
	otherIP := netip.MustParseAddr("192.0.2.2")
	updated, err := store.UpdatePreferred(ctx, db, row.ID, otherIP, "stale")
	requireNoError(t, err)
	got, err := store.Get(ctx, db, row.ID)
	requireNoError(t, err)
	if updated || !reflect.DeepEqual(got, row) {
		t.Fatalf("mismatched update = %t, row = %+v, want unchanged row %+v", updated, got, row)
	}
	for _, hash := range []string{"new", ""} {
		updated, err := store.UpdatePreferred(ctx, db, row.ID, row.IP, hash)
		requireNoError(t, err)
		got, err := store.Get(ctx, db, row.ID)
		requireNoError(t, err)
		if !updated || got.PreferredNodeHash != hash {
			t.Fatalf("matched update = %t, hash = %q, want true and %q", updated, got.PreferredNodeHash, hash)
		}
	}
	if got := readInt(t, db, `SELECT preferred_node_hash IS NULL FROM ext_pinned_ports WHERE id = ?`, row.ID); got != 1 {
		t.Fatal("empty preferred node hash was not stored as NULL")
	}
	_, err = store.UpdatePreferred(ctx, db, "missing", row.IP, "")
	assertNotFound(t, err)
}

func TestStoreSwitchHistory(t *testing.T) {
	db := newStoreDB(t)
	ctx := t.Context()
	row := testRow("switched", 20001, "192.0.2.1")
	row.PreferredNodeHash = "old-node"
	requireNoError(t, store.Insert(ctx, db, row))

	var events []store.SwitchEvent
	fromIP := row.IP
	for i := 2; i <= 26; i++ {
		toIP := netip.MustParseAddr(fmt.Sprintf("192.0.2.%d", i))
		event := store.SwitchEvent{FromIP: fromIP.String(), ToIP: toIP.String(), AtNS: int64(i) + 100}
		requireNoError(t, store.Switch(ctx, db, row.ID, toIP, event))
		events = append(events, event)
		fromIP = toIP
	}
	got, err := store.Get(ctx, db, row.ID)
	requireNoError(t, err)
	lastEvent := events[len(events)-1]
	if got.IP != fromIP || got.Port != row.Port || got.PreferredNodeHash != "" ||
		got.LastSwitchedAtNS == nil || *got.LastSwitchedAtNS != lastEvent.AtNS || got.UpdatedAtNS != lastEvent.AtNS {
		t.Fatalf("switched row = %+v, want IP %s and switch time %d", got, fromIP, lastEvent.AtNS)
	}
	if want := events[len(events)-20:]; !slices.Equal(got.SwitchHistory, want) {
		t.Fatalf("switch history = %+v, want %+v", got.SwitchHistory, want)
	}
	if got := readInt(t, db, `SELECT COUNT(*) FROM ext_pinned_ports WHERE id = ? AND preferred_node_hash IS NULL`, row.ID); got != 1 {
		t.Fatal("switch did not clear the preferred node hash to NULL")
	}
	assertNotFound(t, store.Switch(ctx, db, "missing", fromIP, lastEvent))
}

func TestMigrateDownDropsTableAndIndex(t *testing.T) {
	db := newStoreDB(t)
	src, err := iofs.New(migrations.FS, ".")
	requireNoError(t, err)
	driver, err := migratesqlite.WithInstance(db, &migratesqlite.Config{MigrationsTable: migrationsTable})
	requireNoError(t, err)
	migrator, err := migrate.NewWithInstance("iofs", src, "sqlite", driver)
	requireNoError(t, err)
	requireNoError(t, migrator.Down())
	if got := readInt(t, db, schemaObjects); got != 0 {
		t.Fatalf("table and index count after down = %d, want 0", got)
	}
	requireNoError(t, store.Migrate(db))
	assertVersion(t, db)
	if got := readInt(t, db, schemaObjects); got != 2 {
		t.Fatalf("table and index count after reapplying up = %d, want 2", got)
	}
}

func newStoreDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := state.OpenDB(filepath.Join(t.TempDir(), "state.db"))
	requireNoError(t, err)
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	requireNoError(t, store.Migrate(db))
	return db
}

func testRow(id string, port int, ip string) store.Row {
	return store.Row{
		ID: id, Port: port, IP: netip.MustParseAddr(ip), Enabled: true,
		CreatedAtNS: 1, UpdatedAtNS: 2, SwitchHistory: []store.SwitchEvent{},
	}
}

func assertVersion(t *testing.T, db *sql.DB) {
	t.Helper()
	var version int
	var dirty bool
	requireNoError(t, db.QueryRow(`SELECT version, dirty FROM `+migrationsTable).Scan(&version, &dirty))
	if version != 1 || dirty {
		t.Fatalf("migration version = %d with dirty = %t, want version 1 and clean", version, dirty)
	}
}

func readInt(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var got int
	requireNoError(t, db.QueryRow(query, args...).Scan(&got))
	return got
}

func requireNoError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func assertNotFound(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("error = %v, want ErrNotFound", err)
	}
}
