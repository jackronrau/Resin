// Package store persists IP quality records in state.db.
package store

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/Resinat/Resin/internal/ext/extstate"
	"github.com/Resinat/Resin/internal/ext/ipquality/migrations"
)

const (
	StatusPending             = "pending"
	StatusOK                  = "ok"
	StatusInsufficientSources = "insufficient_sources"
	StatusFailed              = "failed"
)

const recordColumns = `ip, status, score, usage, usage_disputed, is_native, country, asn,
	as_org, blacklist_hits, source_count, risk_scores_json, raw_json, checked_at_ns, updated_at_ns`

// Migrate applies the IP quality migrations to the caller's state.db.
func Migrate(db *sql.DB) error {
	return extstate.Migrate(db, migrations.FS, ".", "ext_ipquality_schema_migrations")
}

type RiskScore struct {
	Source string  `json:"source"`
	Value  float64 `json:"value"`
}

type Record struct {
	IP            string
	Status        string
	Score         *int
	Usage         *string
	UsageDisputed bool
	IsNative      *bool
	Country       *string
	ASN           *int
	ASOrg         *string
	BlacklistHits *int
	SourceCount   int
	RiskScores    []RiskScore
	Raw           map[string]json.RawMessage
	CheckedAtNS   int64
	UpdatedAtNS   int64
}

type Summary struct {
	Score  *int
	Usage  *string
	Native *bool
}

type Store struct {
	db *sql.DB
}

// New uses a caller-owned database after Migrate has been applied.
func New(db *sql.DB) *Store {
	return &Store{db: db}
}

// Get returns sql.ErrNoRows when ip has no record.
func (s *Store) Get(ip string) (*Record, error) {
	return scanRecord(s.db.QueryRow(`SELECT `+recordColumns+` FROM ext_ip_quality WHERE ip = ?`, ip))
}

func (s *Store) Has(ip string) (bool, error) {
	var exists bool
	err := s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM ext_ip_quality WHERE ip = ?)`, ip).Scan(&exists)
	return exists, err
}

// MissingIPs returns IPs without a row, in input order.
func (s *Store) MissingIPs(ips []string) ([]string, error) {
	missing := []string{}
	if len(ips) == 0 {
		return missing, nil
	}
	rows, err := s.db.Query(`
		SELECT requested.value FROM json_each(?) AS requested
		WHERE NOT EXISTS (SELECT 1 FROM ext_ip_quality WHERE ip = requested.value)
		ORDER BY requested.key`, stringArrayJSON(ips))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var ip string
		if err := rows.Scan(&ip); err != nil {
			return nil, err
		}
		missing = append(missing, ip)
	}
	return missing, rows.Err()
}

// Upsert writes a complete record, replacing the previous row for its IP.
func (s *Store) Upsert(record Record) error {
	riskScores := record.RiskScores
	if riskScores == nil {
		riskScores = []RiskScore{}
	}
	riskJSON, err := json.Marshal(riskScores)
	if err != nil {
		return fmt.Errorf("encode risk scores for %s: %w", record.IP, err)
	}
	rawJSON, err := marshalRaw(record.Raw)
	if err != nil {
		return fmt.Errorf("encode raw responses for %s: %w", record.IP, err)
	}
	_, err = s.db.Exec(`INSERT INTO ext_ip_quality (`+recordColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (ip) DO UPDATE SET
			status = excluded.status,
			score = excluded.score,
			usage = excluded.usage,
			usage_disputed = excluded.usage_disputed,
			is_native = excluded.is_native,
			country = excluded.country,
			asn = excluded.asn,
			as_org = excluded.as_org,
			blacklist_hits = excluded.blacklist_hits,
			source_count = excluded.source_count,
			risk_scores_json = excluded.risk_scores_json,
			raw_json = excluded.raw_json,
			checked_at_ns = excluded.checked_at_ns,
			updated_at_ns = excluded.updated_at_ns`,
		record.IP, record.Status, record.Score, record.Usage, record.UsageDisputed, record.IsNative,
		record.Country, record.ASN, record.ASOrg, record.BlacklistHits, record.SourceCount,
		string(riskJSON), string(rawJSON), record.CheckedAtNS, record.UpdatedAtNS)
	return err
}

func (s *Store) Summaries(ips []string) (map[string]Summary, error) {
	summaries := make(map[string]Summary)
	if len(ips) == 0 {
		return summaries, nil
	}
	rows, err := s.db.Query(`SELECT ip, score, usage, is_native FROM ext_ip_quality
		WHERE ip IN (SELECT value FROM json_each(?))`, stringArrayJSON(ips))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var ip string
		var summary Summary
		if err := rows.Scan(&ip, &summary.Score, &summary.Usage, &summary.Native); err != nil {
			return nil, err
		}
		summaries[ip] = summary
	}
	return summaries, rows.Err()
}

func (s *Store) Stats() (map[string]int, error) {
	stats := map[string]int{
		StatusPending: 0, StatusOK: 0, StatusInsufficientSources: 0, StatusFailed: 0,
	}
	rows, err := s.db.Query(`SELECT status, COUNT(*) FROM ext_ip_quality GROUP BY status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var count int
		if err := rows.Scan(&status, &count); err != nil {
			return nil, err
		}
		stats[status] = count
	}
	return stats, rows.Err()
}

func scanRecord(row interface{ Scan(...any) error }) (*Record, error) {
	var record Record
	var riskJSON, rawJSON []byte
	if err := row.Scan(&record.IP, &record.Status, &record.Score, &record.Usage, &record.UsageDisputed,
		&record.IsNative, &record.Country, &record.ASN, &record.ASOrg, &record.BlacklistHits,
		&record.SourceCount, &riskJSON, &rawJSON, &record.CheckedAtNS, &record.UpdatedAtNS); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(riskJSON, &record.RiskScores); err != nil {
		return nil, fmt.Errorf("decode risk scores for %s: %w", record.IP, err)
	}
	if err := json.Unmarshal(rawJSON, &record.Raw); err != nil {
		return nil, fmt.Errorf("decode raw responses for %s: %w", record.IP, err)
	}
	return &record, nil
}

// A JSON array lets SQLite consume any number of values through one parameter.
func stringArrayJSON(values []string) string {
	encoded, _ := json.Marshal(values) // Marshaling a slice of strings always succeeds.
	return string(encoded)
}
