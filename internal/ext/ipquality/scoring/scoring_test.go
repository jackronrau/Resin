package scoring_test

import (
	"encoding/json"
	"maps"
	"math"
	"os"
	"reflect"
	"strconv"
	"testing"

	"github.com/Resinat/Resin/internal/ext/ipquality/scoring"
)

type referenceCase[Input, Output any] struct {
	Input    Input  `json:"input"`
	Expected Output `json:"expected"`
}

type mergeInput struct {
	Old map[string]any `json:"old"`
	New map[string]any `json:"new"`
}

type referenceCases struct {
	SummaryScore []referenceCase[[]scoring.RiskScore, *int]  `json:"summary_score"`
	DeriveUsage  []referenceCase[any, *string]               `json:"derive_usage"`
	Merge        []referenceCase[mergeInput, map[string]any] `json:"merge"`
}

func loadCases(t *testing.T) referenceCases {
	t.Helper()
	data, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases referenceCases
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	return cases
}

func risks(values ...any) []scoring.RiskScore {
	scores := make([]scoring.RiskScore, len(values))
	for i, value := range values {
		scores[i] = scoring.RiskScore{Source: "source" + strconv.Itoa(i+1), Value: value}
	}
	return scores
}

func TestRawSummaryScoreMatchesPython(t *testing.T) {
	cases := loadCases(t).SummaryScore
	if len(cases) < 10 {
		t.Fatalf("found %d summary cases, want at least 10", len(cases))
	}
	for i, tc := range cases {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			got, ok := scoring.RawSummaryScore(tc.Input)
			if tc.Expected == nil {
				if ok {
					t.Fatalf("RawSummaryScore(%v) = %d, true, want no score", tc.Input, got)
				}
			} else if !ok || got != *tc.Expected {
				t.Fatalf("RawSummaryScore(%v) = %d, %t, want %d, true", tc.Input, got, ok, *tc.Expected)
			}
		})
	}
	t.Run("nonfinite values", func(t *testing.T) {
		got, ok := scoring.RawSummaryScore(risks(math.NaN(), math.Inf(1), math.Inf(-1), 40))
		if got != 60 || !ok {
			t.Fatalf("RawSummaryScore returned %d, %t, want 60, true", got, ok)
		}
	})
}

func TestSummaryScoreProduction(t *testing.T) {
	tests := []struct {
		name  string
		input []scoring.RiskScore
		score int
		ok    bool
		raw   int
		rawOK bool
	}{
		{name: "empty"},
		{name: "one value", input: risks(40), raw: 60, rawOK: true},
		{name: "two values", input: risks(0, 100), raw: 50, rawOK: true},
		{name: "all invalid", input: risks(true, nil, "30", math.NaN(), math.Inf(1))},
		{name: "two finite values", input: risks(0, math.NaN(), 0, math.Inf(-1)), raw: 100, rawOK: true},
		{
			name:  "excluded source cannot satisfy gate",
			input: append(risks(0, 0), scoring.RiskScore{Source: "dbip", Value: 100}),
			raw:   100, rawOK: true,
		},
		{name: "zero scores", input: risks(0, 0, 0), score: 100, ok: true, raw: 100, rawOK: true},
		{name: "clamp above 100", input: risks(101, 101, 101), score: 0, ok: true, raw: -1, rawOK: true},
		{name: "clamp below 0", input: risks(-1, -1, -1), score: 100, ok: true, raw: 101, rawOK: true},
		{name: "round to three places", input: risks(25.5004, 25.5004, 25.5004), score: 75, ok: true, raw: 74, rawOK: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got, ok := scoring.SummaryScore(tc.input); got != tc.score || ok != tc.ok {
				t.Errorf("SummaryScore returned %d, %t, want %d, %t", got, ok, tc.score, tc.ok)
			}
			if got, ok := scoring.RawSummaryScore(tc.input); got != tc.raw || ok != tc.rawOK {
				t.Errorf("RawSummaryScore returned %d, %t, want %d, %t", got, ok, tc.raw, tc.rawOK)
			}
		})
	}
}

func TestRiskMappings(t *testing.T) {
	if got := scoring.ProxycheckRisk(85.75); got != 85.75 {
		t.Errorf("ProxycheckRisk(85.75) = %g, want 85.75", got)
	}
	if got := scoring.ScamalyticsRisk(42.25); got != 42.25 {
		t.Errorf("ScamalyticsRisk(42.25) = %g, want 42.25", got)
	}
	for _, tc := range []struct {
		appears   bool
		frequency float64
		want      float64
	}{
		{false, 100, 0},
		{true, 0, 20},
		{true, 7, 50},
		{true, math.MaxFloat64, 100},
	} {
		if got := scoring.StopForumSpamRisk(tc.appears, tc.frequency); got != tc.want {
			t.Errorf("StopForumSpamRisk(%t, %g) = %g, want %g", tc.appears, tc.frequency, got, tc.want)
		}
	}
	for _, tc := range []struct {
		hits int
		want float64
	}{
		{0, 0},
		{2, 70},
		{3, 100},
		{math.MaxInt, 100},
	} {
		if got := scoring.DNSBLRisk(tc.hits); got != tc.want {
			t.Errorf("DNSBLRisk(%d) = %g, want %g", tc.hits, got, tc.want)
		}
	}
}

func TestUsageVote(t *testing.T) {
	tests := []struct {
		name     string
		usages   []string
		want     string
		disputed bool
	}{
		{name: "no votes"},
		{name: "all unknown", usages: []string{"", "unknown", "other"}},
		{name: "agreement with unknowns", usages: []string{"business", "", "business", "unknown"}, want: "business"},
		{name: "residential beats business", usages: []string{"business", "residential"}, want: "residential", disputed: true},
		{name: "hosting beats residential", usages: []string{"hosting", "residential"}, want: "hosting", disputed: true},
		{name: "mobile beats hosting", usages: []string{"hosting", "mobile", "hosting"}, want: "mobile", disputed: true},
		{name: "precedence over count", usages: []string{"mobile", "business", "business", "business"}, want: "mobile", disputed: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			votes := make([]scoring.UsageVote, len(tc.usages))
			for i, usage := range tc.usages {
				votes[i] = scoring.UsageVote{Source: strconv.Itoa(i), Usage: usage}
			}
			got, disputed := scoring.Vote(votes)
			var want *string
			if tc.want != "" {
				want = &tc.want
			}
			requireUsage(t, got, want)
			if disputed != tc.disputed {
				t.Errorf("Vote(%v) disputed = %t, want %t", votes, disputed, tc.disputed)
			}
		})
	}
}

func TestDeriveUsageMatchesPython(t *testing.T) {
	cases := loadCases(t).DeriveUsage
	if len(cases) < 6 {
		t.Fatalf("found %d usage cases, want at least 6", len(cases))
	}
	for i, tc := range cases {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			requireUsage(t, scoring.DeriveUsage(tc.Input), tc.Expected)
		})
	}
}

func requireUsage(t *testing.T, got, want *string) {
	t.Helper()
	switch {
	case want == nil && got != nil:
		t.Errorf("usage = %q, want nil", *got)
	case want != nil && got == nil:
		t.Errorf("usage = nil, want %q", *want)
	case want != nil && got != nil && *got != *want:
		t.Errorf("usage = %q, want %q", *got, *want)
	}
}

func TestMergeMatchesPython(t *testing.T) {
	cases := loadCases(t).Merge
	if len(cases) < 4 {
		t.Fatalf("found %d merge cases, want at least 4", len(cases))
	}
	for i, tc := range cases {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			old, new := maps.Clone(tc.Input.Old), maps.Clone(tc.Input.New)
			got := scoring.Merge(tc.Input.Old, tc.Input.New)
			if !reflect.DeepEqual(got, tc.Expected) {
				t.Fatalf("Merge(%v, %v) = %v, want %v", old, new, got, tc.Expected)
			}
			got["result_only"] = true
			if !reflect.DeepEqual(tc.Input.Old, old) || !reflect.DeepEqual(tc.Input.New, new) {
				t.Error("Merge changed an input or returned an input map")
			}
		})
	}
}
