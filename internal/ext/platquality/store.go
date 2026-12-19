package platquality

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"

	"github.com/Resinat/Resin/internal/ext/extstate"
	"github.com/Resinat/Resin/internal/ext/platquality/migrations"
)

const migrationsTable = "ext_platquality_schema_migrations"

// Migrate applies the platform quality rules schema migrations to state.db.
func Migrate(db *sql.DB) error {
	return extstate.Migrate(db, migrations.FS, ".", migrationsTable)
}

// Store persists platform IP-quality rules in state.db and reads initial IP quality rows.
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

// Get returns the rule for platformID, or sql.ErrNoRows if none is stored.
func (s *Store) Get(platformID string) (Rule, error) {
	row := s.db.QueryRow(`
		SELECT platform_id, min_score, allowed_usages_json, max_blacklist_hits,
		       require_native, allow_unchecked, updated_at_ns
		FROM ext_platform_quality_rules
		WHERE platform_id = ?`, platformID)
	return scanRule(row)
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

// LoadQualitySnapshots loads all existing ext_ip_quality rows into a compact in-memory map.
// If ext_ip_quality does not exist yet (e.g. isolated tests), returns an empty map without error.
func (s *Store) LoadQualitySnapshots() (map[netip.Addr]QualitySnapshot, error) {
	out := make(map[netip.Addr]QualitySnapshot)
	rows, err := s.db.Query(`
		SELECT ip, status, score, usage, is_native, blacklist_hits
		FROM ext_ip_quality`)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return out, nil
		}
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var (
			rawIP         string
			status        string
			score         sql.NullInt64
			usage         sql.NullString
			isNative      sql.NullInt64
			blacklistHits sql.NullInt64
		)
		if err := rows.Scan(&rawIP, &status, &score, &usage, &isNative, &blacklistHits); err != nil {
			return nil, err
		}
		addr, err := netip.ParseAddr(strings.TrimSpace(rawIP))
		if err != nil {
			continue
		}
		snap := QualitySnapshot{Status: status}
		if score.Valid {
			snap.HasScore = true
			snap.Score = int(score.Int64)
		}
		if usage.Valid {
			snap.Usage = strings.ToLower(strings.TrimSpace(usage.String))
		}
		if isNative.Valid {
			snap.HasNative = true
			snap.IsNative = isNative.Int64 != 0
		}
		if blacklistHits.Valid {
			snap.HasBlacklistHits = true
			snap.BlacklistHits = int(blacklistHits.Int64)
		}
		out[addr.Unmap()] = snap
	}
	return out, rows.Err()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanRule(scanner rowScanner) (Rule, error) {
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

// IsNotFound reports whether err represents a missing row.
func IsNotFound(err error) bool {
	return errors.Is(err, sql.ErrNoRows)
}
