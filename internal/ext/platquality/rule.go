package platquality

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	ipqstore "github.com/Resinat/Resin/internal/ext/ipquality/store"
)

// ErrInvalidRule indicates a platform quality rule failed validation.
var ErrInvalidRule = errors.New("invalid platform quality rule")

var validUsages = []string{"business", "hosting", "mobile", "residential"}

// Rule defines IP-quality admission constraints for a single platform.
// Score follows ext_ip_quality semantics: 0..100 where higher is cleaner (100 - risk).
type Rule struct {
	PlatformID       string   `json:"platform_id"`
	MinScore         *int     `json:"min_score"`
	AllowedUsages    []string `json:"allowed_usages"`
	MaxBlacklistHits *int     `json:"max_blacklist_hits"`
	RequireNative    bool     `json:"require_native"`
	AllowUnchecked   bool     `json:"allow_unchecked"`
	UpdatedAtNS      int64    `json:"updated_at_ns"`
}

// Validate normalizes AllowedUsages and checks field bounds.
func (r *Rule) Validate() error {
	if r.MinScore != nil && (*r.MinScore < 0 || *r.MinScore > 100) {
		return fmt.Errorf("%w: min_score must be between 0 and 100", ErrInvalidRule)
	}
	if r.MaxBlacklistHits != nil && *r.MaxBlacklistHits < 0 {
		return fmt.Errorf("%w: max_blacklist_hits must be >= 0", ErrInvalidRule)
	}
	if len(r.AllowedUsages) == 0 {
		r.AllowedUsages = []string{}
		return nil
	}
	seen := make(map[string]struct{}, len(r.AllowedUsages))
	normalized := make([]string, 0, len(r.AllowedUsages))
	for _, raw := range r.AllowedUsages {
		u := strings.ToLower(strings.TrimSpace(raw))
		if !slices.Contains(validUsages, u) {
			return fmt.Errorf("%w: allowed_usages unsupported value %q (allowed: %v)", ErrInvalidRule, raw, validUsages)
		}
		if _, dup := seen[u]; dup {
			continue
		}
		seen[u] = struct{}{}
		normalized = append(normalized, u)
	}
	slices.Sort(normalized)
	r.AllowedUsages = normalized
	return nil
}

// IsEmpty reports whether the rule places no active restriction on any IP.
func (r Rule) IsEmpty() bool {
	return r.MinScore == nil &&
		len(r.AllowedUsages) == 0 &&
		r.MaxBlacklistHits == nil &&
		!r.RequireNative &&
		r.AllowUnchecked
}

// QualitySnapshot is the compact in-memory projection of an ext_ip_quality row.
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
func SnapshotFromRecord(rec ipqstore.Record) QualitySnapshot {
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

// Match returns true if the IP quality snapshot satisfies the rule.
func (r Rule) Match(q QualitySnapshot, found bool) bool {
	if r.IsEmpty() {
		return true
	}
	if !found || q.Status != ipqstore.StatusOK {
		return r.AllowUnchecked
	}
	if r.MinScore != nil && (!q.HasScore || q.Score < *r.MinScore) {
		return false
	}
	if len(r.AllowedUsages) > 0 && (q.Usage == "" || !slices.Contains(r.AllowedUsages, q.Usage)) {
		return false
	}
	if r.MaxBlacklistHits != nil && (!q.HasBlacklistHits || q.BlacklistHits > *r.MaxBlacklistHits) {
		return false
	}
	if r.RequireNative && (!q.HasNative || !q.IsNative) {
		return false
	}
	return true
}
