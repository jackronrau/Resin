package platquality

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/Resinat/Resin/internal/ext/extstate"
	"github.com/Resinat/Resin/internal/ext/platquality/migrations"
)

const migrationsTable = "ext_platquality_schema_migrations"

// Migrate applies the platform quality rules schema migrations to state.db.
func Migrate(db *sql.DB) error {
	return extstate.Migrate(db, migrations.FS, ".", migrationsTable)
}

// Store persists platform IP-quality rules in ext_platform_quality_rules.
type Store struct {
	db *sql.DB
}

// NewStore wraps a caller-owned state.db handle after Migrate has succeeded.
func NewStore(db *sql.DB) *Store {
	return &Store{db: db}
}

// List returns all persisted platform quality rules ordered by platform_id.
func (s *Store) List() ([]Rule, error) {
	rows, err := s.db.Query(`
		SELECT platform_id, min_score, allowed_usages_json, max_blacklist_hits,
		       require_native, allow_unchecked, updated_at_ns
		FROM ext_platform_quality_rules
		ORDER BY platform_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	rules := make([]Rule, 0)
	for rows.Next() {
		rule, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		rules = append(rules, rule)
	}
	return rules, rows.Err()
}

// Upsert inserts or replaces a platform quality rule.
func (s *Store) Upsert(rule Rule) error {
	usages := rule.AllowedUsages
	if usages == nil {
		usages = []string{}
	}
	usagesJSON, err := json.Marshal(usages)
	if err != nil {
		return fmt.Errorf("encode allowed_usages: %w", err)
	}
	_, err = s.db.Exec(`
		INSERT INTO ext_platform_quality_rules (
			platform_id, min_score, allowed_usages_json, max_blacklist_hits,
			require_native, allow_unchecked, updated_at_ns
		) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(platform_id) DO UPDATE SET
			min_score = excluded.min_score,
			allowed_usages_json = excluded.allowed_usages_json,
			max_blacklist_hits = excluded.max_blacklist_hits,
			require_native = excluded.require_native,
			allow_unchecked = excluded.allow_unchecked,
			updated_at_ns = excluded.updated_at_ns`,
		rule.PlatformID,
		nullableInt(rule.MinScore),
		string(usagesJSON),
		nullableInt(rule.MaxBlacklistHits),
		boolToInt(rule.RequireNative),
		boolToInt(rule.AllowUnchecked),
		rule.UpdatedAtNS,
	)
	return err
}

// Delete removes the rule for platformID and reports whether a row existed.
func (s *Store) Delete(platformID string) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM ext_platform_quality_rules WHERE platform_id = ?`, platformID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func scanRule(scanner interface{ Scan(...any) error }) (Rule, error) {
	var (
		rule          Rule
		minScore      sql.NullInt64
		usagesJSON    string
		maxBL         sql.NullInt64
		requireNative int
		allowUncheck  int
	)
	if err := scanner.Scan(
		&rule.PlatformID,
		&minScore,
		&usagesJSON,
		&maxBL,
		&requireNative,
		&allowUncheck,
		&rule.UpdatedAtNS,
	); err != nil {
		return Rule{}, err
	}
	if minScore.Valid {
		v := int(minScore.Int64)
		rule.MinScore = &v
	}
	if maxBL.Valid {
		v := int(maxBL.Int64)
		rule.MaxBlacklistHits = &v
	}
	if usagesJSON != "" {
		if err := json.Unmarshal([]byte(usagesJSON), &rule.AllowedUsages); err != nil {
			return Rule{}, fmt.Errorf("decode allowed_usages for %s: %w", rule.PlatformID, err)
		}
	}
	if rule.AllowedUsages == nil {
		rule.AllowedUsages = []string{}
	}
	rule.RequireNative = requireNative != 0
	rule.AllowUnchecked = allowUncheck != 0
	return rule, nil
}

func nullableInt(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
