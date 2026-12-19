package store

import (
	"database/sql"
	"net/netip"
	"slices"
	"strings"
)

// ValidUsages lists the supported IP usage classifications in canonical sort/display order.
var ValidUsages = []string{"mobile", "hosting", "residential", "business"}

// IsValidUsage reports whether u is one of the canonical ValidUsages values.
func IsValidUsage(u string) bool {
	return slices.Contains(ValidUsages, u)
}

// QualitySnapshot is the compact in-memory projection of an ext_ip_quality row
// used by hot-path routing filters without touching SQLite.
type QualitySnapshot struct {
	Status           string
	HasScore         bool
	Score            int
	Usage            string
	HasNative        bool
	IsNative         bool
	HasBlacklistHits bool
	BlacklistHits    int
}

// SnapshotFromRecord converts a persisted IP quality record into a compact snapshot.
func SnapshotFromRecord(rec Record) QualitySnapshot {
	snap := QualitySnapshot{Status: rec.Status}
	if rec.Score != nil {
		snap.HasScore = true
		snap.Score = *rec.Score
	}
	if rec.Usage != nil {
		snap.Usage = strings.ToLower(strings.TrimSpace(*rec.Usage))
	}
	if rec.IsNative != nil {
		snap.HasNative = true
		snap.IsNative = *rec.IsNative
	}
	if rec.BlacklistHits != nil {
		snap.HasBlacklistHits = true
		snap.BlacklistHits = *rec.BlacklistHits
	}
	return snap
}

// LoadQualitySnapshots loads all ext_ip_quality rows into a compact in-memory map keyed by unmapped IP.
func (s *Store) LoadQualitySnapshots() (map[netip.Addr]QualitySnapshot, error) {
	out := make(map[netip.Addr]QualitySnapshot)
	rows, err := s.db.Query(`
		SELECT ip, status, score, usage, is_native, blacklist_hits
		FROM ext_ip_quality`)
	if err != nil {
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
