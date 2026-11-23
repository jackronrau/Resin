package recommend

import (
	"net/netip"
	"slices"
	"testing"
)

func TestRankUnoccupiedBeforeHigherScoredOccupied(t *testing.T) {
	occupied := Candidate{IP: netip.MustParseAddr("192.0.2.1"), Country: "us", HealthyNodes: 1, Occupied: true, Score: new(95)}
	available := Candidate{IP: netip.MustParseAddr("192.0.2.2"), Country: "us", HealthyNodes: 1, Score: new(40)}

	got := Rank(Origin{Country: "us"}, []Candidate{occupied, available}, true, 0)
	assertRankIPs(t, got, "192.0.2.2", "192.0.2.1")
}

func TestRankExcludesOccupiedByDefault(t *testing.T) {
	candidates := []Candidate{
		{IP: netip.MustParseAddr("192.0.2.1"), Occupied: true},
		{IP: netip.MustParseAddr("192.0.2.2")},
		{IP: netip.MustParseAddr("2001:db8::1")},
		{},
	}
	assertRankIPs(t, Rank(Origin{}, candidates, false, 0), "192.0.2.2")
}

func TestRankWithoutQualityData(t *testing.T) {
	origin := Origin{Country: "us"}
	candidates := []Candidate{
		{IP: netip.MustParseAddr("192.0.2.1"), Country: "ca", HealthyNodes: 1},
		{IP: netip.MustParseAddr("192.0.2.2"), Country: "us"},
		{IP: netip.MustParseAddr("192.0.2.3"), Country: "us", HealthyNodes: 1, Occupied: true},
		{IP: netip.MustParseAddr("192.0.2.10"), Country: "us", HealthyNodes: 2},
		{IP: netip.MustParseAddr("192.0.2.4"), Country: "us", HealthyNodes: 1},
	}
	assertRankIPs(t, Rank(origin, candidates, true, -1),
		"192.0.2.4", "192.0.2.10", "192.0.2.3", "192.0.2.2", "192.0.2.1")

	candidates[3].Score = new(0)
	assertRankIPs(t, Rank(origin, candidates, true, 2), "192.0.2.10", "192.0.2.4")
}

func TestRankKeyOrder(t *testing.T) {
	origin := Origin{IP: netip.MustParseAddr("192.0.2.3"), Country: "us", Usage: "residential"}
	tests := []struct {
		name   string
		first  Candidate
		second Candidate
	}{
		{
			name:   "country beats health",
			first:  Candidate{Country: "us"},
			second: Candidate{Country: "ca", HealthyNodes: 1},
		},
		{
			name:   "health beats occupancy",
			first:  Candidate{HealthyNodes: 1, Occupied: true},
			second: Candidate{},
		},
		{
			name:   "score beats usage",
			first:  Candidate{Score: new(90), Usage: "hosting"},
			second: Candidate{Score: new(80), Usage: "residential"},
		},
		{
			name:   "usage breaks score ties before IP",
			first:  Candidate{Score: new(80), Usage: "residential"},
			second: Candidate{Score: new(80), Usage: "hosting"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.first.IP = netip.MustParseAddr("192.0.2.2")
			tt.second.IP = netip.MustParseAddr("192.0.2.1")
			original := Candidate{IP: origin.IP, Country: origin.Country, Usage: origin.Usage, HealthyNodes: 1, Score: new(100)}
			got := Rank(origin, []Candidate{tt.second, original, tt.first}, true, 0)
			assertRankIPs(t, got, "192.0.2.2", "192.0.2.1")
			for _, ranked := range got {
				if ranked.SameCountry != (ranked.Country == origin.Country) || ranked.SameUsage != (ranked.Usage == origin.Usage) {
					t.Errorf("wrong match flags for %+v", ranked)
				}
			}
		})
	}

	t.Run("empty origin fields and stable ties", func(t *testing.T) {
		ip := netip.MustParseAddr("192.0.2.1")
		candidates := []Candidate{
			{IP: ip, Country: "us", Usage: "hosting", HealthyNodes: 1},
			{IP: ip, HealthyNodes: 2},
		}
		got := Rank(Origin{}, candidates, false, 0)
		assertRankIPs(t, got, "192.0.2.1", "192.0.2.1")
		for i, ranked := range got {
			if ranked.Candidate != candidates[i] || ranked.SameCountry || ranked.SameUsage {
				t.Errorf("unexpected entry at index %d: %+v", i, ranked)
			}
		}
	})
}

func TestSelectForBatchFilters(t *testing.T) {
	base := Candidate{Country: "us", HealthyNodes: 1, Score: new(90), Usage: "residential", Native: new(false)}
	candidates := []Candidate{
		{IP: netip.MustParseAddr("192.0.2.11"), Country: "US", HealthyNodes: 1, Score: new(90), Usage: "residential", Native: new(false)},
		{IP: netip.MustParseAddr("192.0.2.12"), Country: "us", HealthyNodes: 1, Score: new(95), Usage: "residential", Native: new(false)},
	}
	for i, change := range []func(*Candidate){
		func(c *Candidate) { c.Country = "ca" },
		func(c *Candidate) { c.Usage = "hosting" },
		func(c *Candidate) { c.Usage = "" },
		func(c *Candidate) { c.Score = new(89) },
		func(c *Candidate) { c.Score = nil },
		func(c *Candidate) { c.Native = new(true) },
		func(c *Candidate) { c.Native = nil },
		func(c *Candidate) { c.HealthyNodes = 0 },
		func(c *Candidate) { c.Occupied = true },
		func(c *Candidate) { c.IP = netip.MustParseAddr("2001:db8::1") },
	} {
		candidate := base
		candidate.IP = netip.AddrFrom4([4]byte{192, 0, 2, byte(i)})
		change(&candidate)
		candidates = append(candidates, candidate)
	}
	base.IP = netip.MustParseAddr("192.0.2.10")
	candidates = append(candidates, base)
	allFilters := BatchFilter{Country: "uS", Usage: "residential", MinScore: new(90), Native: new(false), Count: 20}
	limited := allFilters
	limited.Count = 2

	tests := []struct {
		name   string
		filter BatchFilter
		want   []string
	}{
		{"all filters", allFilters, []string{"192.0.2.12", "192.0.2.10", "192.0.2.11"}},
		{"count limit", limited, []string{"192.0.2.12", "192.0.2.10"}},
		{
			name:   "no quality filters",
			filter: BatchFilter{Count: 20},
			want: []string{
				"192.0.2.12", "192.0.2.0", "192.0.2.1", "192.0.2.2", "192.0.2.5",
				"192.0.2.6", "192.0.2.10", "192.0.2.11", "192.0.2.3", "192.0.2.4",
			},
		},
		{"zero count", BatchFilter{}, nil},
		{"negative count", BatchFilter{Count: -1}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var ips []string
			for _, candidate := range SelectForBatch(candidates, tt.filter) {
				ips = append(ips, candidate.IP.String())
			}
			if !slices.Equal(ips, tt.want) {
				t.Fatalf("selected IPs = %v, want %v", ips, tt.want)
			}
		})
	}
}

func assertRankIPs(t *testing.T, ranked []Ranked, want ...string) {
	t.Helper()
	var ips []string
	for _, entry := range ranked {
		ips = append(ips, entry.IP.String())
	}
	if !slices.Equal(ips, want) {
		t.Fatalf("ranked IPs = %v, want %v", ips, want)
	}
}
