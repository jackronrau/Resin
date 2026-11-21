package store_test

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/Resinat/Resin/internal/ext/extstate"
	"github.com/Resinat/Resin/internal/ext/ipquality/store"
	"github.com/Resinat/Resin/internal/state"
)

const ipQualityMigrationsTable = "ext_ipquality_schema_migrations"

func TestMigrateIdempotent(t *testing.T) {
	db := newStateDB(t)
	migrate(t, db, store.Migrate)
	assertVersion(t, db, ipQualityMigrationsTable, 1)
	assertTable(t, db, "ext_ip_quality")
	for _, column := range []string{"score", "status", "country", "asn", "checked_at_ns"} {
		var indexedColumn string
		err := db.QueryRow(`
			SELECT info.name FROM pragma_index_list('ext_ip_quality') AS idx,
			pragma_index_info(idx.name) AS info WHERE idx.name = ? AND info.seqno = 0`,
			"ext_ip_quality_"+column).Scan(&indexedColumn)
		if err != nil || indexedColumn != column {
			t.Fatalf("index for %s: column = %q, err = %v", column, indexedColumn, err)
		}
	}

	s := store.New(db)
	record := store.Record{IP: "192.0.2.1", Status: store.StatusPending}
	if err := s.Upsert(record); err != nil {
		t.Fatal(err)
	}
	beforeSchema := readInt(t, db, "PRAGMA schema_version")
	beforeChanges := readInt(t, db, "SELECT total_changes()")
	migrate(t, db, store.Migrate)
	assertVersion(t, db, ipQualityMigrationsTable, 1)
	if got := readInt(t, db, "PRAGMA schema_version"); got != beforeSchema {
		t.Fatalf("schema version after rerun = %d, want %d", got, beforeSchema)
	}
	if got := readInt(t, db, "SELECT total_changes()"); got != beforeChanges {
		t.Fatalf("total changes after rerun = %d, want %d", got, beforeChanges)
	}
	if got, err := s.Get(record.IP); err != nil || got.Status != record.Status {
		t.Fatalf("record after rerun = %+v, err = %v", got, err)
	}
}

func TestMigrateCoexistsWithExtstateBothOrders(t *testing.T) {
	for _, tc := range []struct {
		name   string
		first  func(*sql.DB) error
		second func(*sql.DB) error
	}{
		{"extstate_first", extstate.MigrateExt, store.Migrate},
		{"ipquality_first", store.Migrate, extstate.MigrateExt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newStateDB(t)
			migrate(t, db, state.MigrateStateDB)
			migrate(t, db, tc.first)
			migrate(t, db, tc.second)

			assertVersion(t, db, "schema_migrations", 10)
			assertVersion(t, db, extstate.ExtMigrationsTable, 1)
			assertVersion(t, db, ipQualityMigrationsTable, 1)
			assertTable(t, db, "ext_config")
			assertTable(t, db, "ext_ip_quality")
		})
	}
}

func newStateDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := state.OpenDB(filepath.Join(t.TempDir(), "state.db"))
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

func migrate(t *testing.T, db *sql.DB, apply func(*sql.DB) error) {
	t.Helper()
	if err := apply(db); err != nil {
		t.Fatal(err)
	}
}

func assertVersion(t *testing.T, db *sql.DB, table string, want int) {
	t.Helper()
	var version int
	var dirty bool
	if err := db.QueryRow(`SELECT version, dirty FROM `+table).Scan(&version, &dirty); err != nil {
		t.Fatal(err)
	}
	if version != want || dirty {
		t.Fatalf("%s version = %d, dirty = %t, want version %d and clean", table, version, dirty, want)
	}
}

func assertTable(t *testing.T, db *sql.DB, table string) {
	t.Helper()
	if got := readInt(t, db, `SELECT COUNT(*) FROM sqlite_schema WHERE type = 'table' AND name = ?`, table); got != 1 {
		t.Fatalf("table %s missing", table)
	}
}

func readInt(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var value int
	if err := db.QueryRow(query, args...).Scan(&value); err != nil {
		t.Fatal(err)
	}
	return value
}
