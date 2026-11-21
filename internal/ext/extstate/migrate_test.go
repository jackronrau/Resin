package extstate_test

import (
	"database/sql"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Resinat/Resin/internal/ext/extstate"
	"github.com/Resinat/Resin/internal/state"
)

func TestMigrateExt_V10StateDB(t *testing.T) {
	db := newStateDB(t)
	before := readSchema(t, db)

	if err := extstate.MigrateExt(db); err != nil {
		t.Fatal(err)
	}
	assertVersion(t, db, "schema_migrations", 10)
	assertVersion(t, db, extstate.ExtMigrationsTable, 1)
	assertTable(t, db, "ext_config")

	after := slices.DeleteFunc(readSchema(t, db), func(entry schemaEntry) bool {
		switch entry.name {
		case "ext_config", extstate.ExtMigrationsTable:
			return entry.kind == "table"
		case "sqlite_autoindex_ext_config_1", "sqlite_autoindex_ext_schema_migrations_1":
			return entry.kind == "index" && "sqlite_autoindex_"+entry.table+"_1" == entry.name
		default:
			return false
		}
	})
	assertSchema(t, before, after)
}

func TestMigrateExt_Idempotent(t *testing.T) {
	db := newStateDB(t)
	if err := extstate.MigrateExt(db); err != nil {
		t.Fatal(err)
	}
	assertVersion(t, db, "schema_migrations", 10)
	assertVersion(t, db, extstate.ExtMigrationsTable, 1)
	before := readSchema(t, db)

	for _, rerun := range []struct {
		name    string
		migrate func(*sql.DB) error
	}{
		{"extension", extstate.MigrateExt},
		{"upstream", state.MigrateStateDB},
		{"extension after upstream", extstate.MigrateExt},
	} {
		t.Run(rerun.name, func(t *testing.T) {
			if err := rerun.migrate(db); err != nil {
				t.Fatal(err)
			}
			assertVersion(t, db, "schema_migrations", 10)
			assertVersion(t, db, extstate.ExtMigrationsTable, 1)
			assertSchema(t, before, readSchema(t, db))
		})
	}
}

func TestMigrate_TwoTablesBothOrders(t *testing.T) {
	const dir = "migrations"
	a := fstest.MapFS{
		dir + "/000001_a_first.up.sql":  {Data: []byte("CREATE TABLE a_first (id INTEGER PRIMARY KEY);")},
		dir + "/000002_a_second.up.sql": {Data: []byte("CREATE TABLE a_second (id INTEGER PRIMARY KEY);")},
	}
	b := fstest.MapFS{
		dir + "/000001_b_first.up.sql":  {Data: []byte("CREATE TABLE b_first (id INTEGER PRIMARY KEY);")},
		dir + "/000002_b_second.up.sql": {Data: []byte("CREATE TABLE b_second (id INTEGER PRIMARY KEY);")},
	}
	const (
		aTable = "ext_a_schema_migrations"
		bTable = "ext_b_schema_migrations"
	)
	for _, order := range []struct {
		name        string
		first       fstest.MapFS
		firstTable  string
		second      fstest.MapFS
		secondTable string
	}{
		{"A_then_B", a, aTable, b, bTable},
		{"B_then_A", b, bTable, a, aTable},
	} {
		t.Run(order.name, func(t *testing.T) {
			db := newStateDB(t)
			assertVersion(t, db, "schema_migrations", 10)

			if err := extstate.Migrate(db, order.first, dir, order.firstTable); err != nil {
				t.Fatal(err)
			}
			assertVersion(t, db, order.firstTable, 2)
			assertVersion(t, db, "schema_migrations", 10)
			firstSchema := readSchema(t, db)

			if err := extstate.Migrate(db, order.second, dir, order.secondTable); err != nil {
				t.Fatal(err)
			}
			assertVersion(t, db, aTable, 2)
			assertVersion(t, db, bTable, 2)
			assertVersion(t, db, "schema_migrations", 10)
			for _, table := range []string{"a_first", "a_second", "b_first", "b_second"} {
				assertTable(t, db, table)
			}
			bothSchemas := readSchema(t, db)
			for _, entry := range firstSchema {
				if !slices.Contains(bothSchemas, entry) {
					t.Errorf("%s migration altered schema entry %+v", order.secondTable, entry)
				}
			}

			if err := extstate.Migrate(db, a, dir, aTable); err != nil {
				t.Fatal(err)
			}
			assertVersion(t, db, aTable, 2)
			assertVersion(t, db, bTable, 2)
			assertVersion(t, db, "schema_migrations", 10)
			assertSchema(t, bothSchemas, readSchema(t, db))
		})
	}
}

func TestMigrate_InvalidInput(t *testing.T) {
	db := newStateDB(t)
	before := readSchema(t, db)

	const dir = "migrations"
	files := fstest.MapFS{
		dir + "/000011_unexpected.up.sql": {Data: []byte("CREATE TABLE unexpected (id INTEGER PRIMARY KEY);")},
	}
	for _, tc := range []struct {
		name    string
		db      *sql.DB
		dir     string
		table   string
		wantErr string
	}{
		{"nil db", nil, dir, extstate.ExtMigrationsTable, "nil db"},
		{"empty dir", db, "", extstate.ExtMigrationsTable, "empty migrations directory"},
		{"bad table name", db, dir, "bad-table", "invalid version table name"},
		{"empty table name", db, dir, "", "invalid version table name"},
		{"upstream table", db, dir, "schema_migrations", "reserved for upstream"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := extstate.Migrate(tc.db, files, tc.dir, tc.table)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) ||
				!strings.Contains(err.Error(), strconv.Quote(tc.table)) {
				t.Fatalf("Migrate returned %v, want an error for %q containing %q", err, tc.table, tc.wantErr)
			}
		})
	}
	assertVersion(t, db, "schema_migrations", 10)
	assertSchema(t, before, readSchema(t, db))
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
	if err := state.MigrateStateDB(db); err != nil {
		t.Fatal(err)
	}
	return db
}

func assertVersion(t *testing.T, db *sql.DB, table string, want int) {
	t.Helper()
	var version int
	var dirty bool
	if err := db.QueryRow("SELECT version, dirty FROM "+table).Scan(&version, &dirty); err != nil {
		t.Fatalf("read %s: %v", table, err)
	}
	if version != want || dirty {
		t.Fatalf("%s has version=%d dirty=%t, want version=%d dirty=false", table, version, dirty, want)
	}
}

func assertTable(t *testing.T, db *sql.DB, table string) {
	t.Helper()
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?", table).Scan(&count); err != nil {
		t.Fatalf("look up table %s: %v", table, err)
	}
	if count != 1 {
		t.Fatalf("table %s is missing", table)
	}
}

type schemaEntry struct {
	kind, name, table string
	ddl               sql.NullString
}

func readSchema(t *testing.T, db *sql.DB) []schemaEntry {
	t.Helper()
	rows, err := db.Query("SELECT type, name, tbl_name, sql FROM sqlite_master ORDER BY type, name")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	var schema []schemaEntry
	for rows.Next() {
		var entry schemaEntry
		if err := rows.Scan(&entry.kind, &entry.name, &entry.table, &entry.ddl); err != nil {
			t.Fatal(err)
		}
		schema = append(schema, entry)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return schema
}

func assertSchema(t *testing.T, want, got []schemaEntry) {
	t.Helper()
	if !slices.Equal(want, got) {
		t.Fatalf("sqlite_master changed\nwant: %+v\n got: %+v", want, got)
	}
}
