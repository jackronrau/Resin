// Package recommend ranks replacement IPv4 addresses and selects candidates for
// batch allocation. Rank sorts stably by matching country, presence of healthy
// nodes, lack of occupancy, descending score (missing scores last), matching
// usage, and ascending IP, in that order. Country and usage matches require a
// non-empty origin value. SelectForBatch orders eligible candidates by descending
// score (missing scores last) and ascending IP.
package recommend

import (
	"cmp"
	"net/netip"
	"sort"
	"strings"
)

// Candidate describes an exit IP and its availability and quality data.
type Candidate struct {
	IP           netip.Addr
	Country      string
	HealthyNodes int
	Occupied     bool
	Score        *int
	Usage        string
	Native       *bool
}

// Origin describes the exit IP being replaced.
type Origin struct {
	IP      netip.Addr
	Country string
	Usage   string
}

// Ranked pairs a candidate with its country and usage matches.
type Ranked struct {
	Candidate
	SameCountry bool
	SameUsage   bool
}

// Rank returns replacement candidates, including occupied IPs only if shared
// use is allowed. A positive limit caps the result size.
func Rank(origin Origin, candidates []Candidate, allowShared bool, limit int) []Ranked {
	var ranked []Ranked
	for _, candidate := range candidates {
		if !candidate.IP.Is4() || candidate.IP == origin.IP || (candidate.Occupied && !allowShared) {
			continue
		}
		ranked = append(ranked, Ranked{
			Candidate:   candidate,
			SameCountry: origin.Country != "" && origin.Country == candidate.Country,
			SameUsage:   origin.Usage != "" && origin.Usage == candidate.Usage,
		})
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		a, b := ranked[i], ranked[j]
		if a.SameCountry != b.SameCountry {
			return a.SameCountry
		}
		aHealthy, bHealthy := a.HealthyNodes > 0, b.HealthyNodes > 0
		if aHealthy != bHealthy {
			return aHealthy
		}
		if a.Occupied != b.Occupied {
			return !a.Occupied
		}
		if order := compareScores(a.Score, b.Score); order != 0 {
			return order < 0
		}
		if a.SameUsage != b.SameUsage {
			return a.SameUsage
		}
		return a.IP.Less(b.IP)
	})
	if limit > 0 && limit < len(ranked) {
		return ranked[:limit]
	}
	return ranked
}

// BatchFilter specifies the optional filters and maximum batch size.
type BatchFilter struct {
	Country  string
	Usage    string
	MinScore *int
	Native   *bool
	Count    int
}

// SelectForBatch returns up to Count healthy, unoccupied IPv4 candidates that
// match every set filter. A quality filter requires its corresponding field.
func SelectForBatch(candidates []Candidate, f BatchFilter) []Candidate {
	if f.Count <= 0 {
		return nil
	}
	var selected []Candidate
	for _, candidate := range candidates {
		if !candidate.IP.Is4() || candidate.HealthyNodes <= 0 || candidate.Occupied {
			continue
		}
		if f.Country != "" && !strings.EqualFold(candidate.Country, f.Country) {
			continue
		}
		if f.Usage != "" && candidate.Usage != f.Usage {
			continue
		}
		if f.MinScore != nil && (candidate.Score == nil || *candidate.Score < *f.MinScore) {
			continue
		}
		if f.Native != nil && (candidate.Native == nil || *candidate.Native != *f.Native) {
			continue
		}
		selected = append(selected, candidate)
	}
	sort.SliceStable(selected, func(i, j int) bool {
		a, b := selected[i], selected[j]
		if order := compareScores(a.Score, b.Score); order != 0 {
			return order < 0
		}
		return a.IP.Less(b.IP)
	})
	return selected[:min(f.Count, len(selected))]
}

func compareScores(a, b *int) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	default:
		return cmp.Compare(*b, *a)
	}
}
