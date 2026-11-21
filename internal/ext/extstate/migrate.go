// Package extstate manages extension migrations in state.db.
//
// Each extension module owns its migration directory, version table, and
// numbering sequence. R1 extstate uses ext_schema_migrations, R2 ipquality
// uses ext_ipquality_schema_migrations, and R4 pinport uses
// ext_pinport_schema_migrations. Each starts at 000001 and must never share
// its numbering sequence with another module.
package extstate

import (
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"

	"github.com/Resinat/Resin/internal/state"
	"github.com/golang-migrate/migrate/v4"
	migratesqlite "github.com/golang-migrate/migrate/v4/database/sqlite"
	"github.com/golang-migrate/migrate/v4/source/iofs"
)

// ExtMigrationsTable tracks the migrations owned by extstate.
const ExtMigrationsTable = "ext_schema_migrations"

//go:embed migrations/*.sql
var migrationsFS embed.FS

var migrationTableName = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

// Migrate applies an extension's migrations using its version table.
// The caller retains ownership of db.
func Migrate(db *sql.DB, fsys fs.FS, dir, table string) error {
	switch {
	case db == nil:
		return fmt.Errorf("migrate %q: nil db", table)
	case dir == "":
		return fmt.Errorf("migrate %q: empty migrations directory", table)
	case !migrationTableName.MatchString(table):
		return fmt.Errorf("migrate %q: invalid version table name", table)
	case table == "schema_migrations":
		return fmt.Errorf("migrate %q: version table reserved for upstream", table)
	}

	src, err := iofs.New(fsys, dir)
	if err != nil {
		return fmt.Errorf("migrate %q: init source: %w", table, err)
	}

	drv, err := migratesqlite.WithInstance(db, &migratesqlite.Config{MigrationsTable: table})
	if err != nil {
		return fmt.Errorf("migrate %q: init db driver: %w", table, err)
	}

	m, err := migrate.NewWithInstance("iofs", src, "sqlite", drv)
	if err != nil {
		return fmt.Errorf("migrate %q: init migrator: %w", table, err)
	}

	// Closing the migrator would close the caller's database.
	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("migrate %q: up: %w", table, err)
	}
	return nil
}

// MigrateExt applies the migrations embedded in extstate.
func MigrateExt(db *sql.DB) error {
	return Migrate(db, migrationsFS, "migrations", ExtMigrationsTable)
}

// Open opens state.db and applies the extstate migrations.
func Open(stateDir string) (*sql.DB, error) {
	db, err := state.OpenDB(filepath.Join(stateDir, "state.db"))
	if err != nil {
		return nil, err
	}
	if err := MigrateExt(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}
