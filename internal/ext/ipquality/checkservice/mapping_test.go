package checkservice

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func readSample(t *testing.T, name string) json.RawMessage {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestMapSamples(t *testing.T) {
	tests := []struct {
		name     string
		ok       bool
		complete bool
		want     Result
	}{
		{
			name:     "check_ip_8.8.8.8",
			ok:       true,
			complete: true,
			want: Result{
				Status: "ok", Score: new(21), Usage: new("hosting"), IsNative: new(true),
				Country: new("us"), ASN: new(15169), ASOrg: new("Google LLC"), BlacklistHits: new(0),
				SourceCount: 3,
				Sources: []SourceStatus{
					{Source: "ippure", OK: true, Status: 200, MS: 293, Via: "direct"},
					{Source: "ipsuper", OK: true, Status: 200, MS: 3632, Via: "kookeey-socks5"},
					{Source: "net_coffee", OK: true, Status: 200, MS: 2825, Via: "kookeey-socks5"},
				},
				Summary: ResultSummary{
					Risk: new(79.0), Trust: new(63.0), RiskLevel: new("critical"),
					RiskSource: new("ippure"), Verdict: new("公共 DNS 任播"),
				},
			},
		},
		{
			name:     "ippure_ip_8.8.8.8",
			ok:       true,
			complete: true,
			want: Result{
				Status: "ok", Score: new(21), Usage: new("hosting"),
				Country: new("us"), ASN: new(15169), ASOrg: new("Google LLC"),
				SourceCount: 1,
				Sources:     []SourceStatus{{Source: "ippure", OK: true, Status: 200, MS: 263, Via: "direct"}},
				Summary:     ResultSummary{Risk: new(79.0), RiskLevel: new("critical"), RiskSource: new("ippure")},
			},
		},
		{
			name:     "ipsuper_ip_8.8.8.8",
			ok:       true,
			complete: true,
			want: Result{
				Status: "insufficient_sources", IsNative: new(true),
				Country: new("us"), ASN: new(15169), ASOrg: new("Google LLC"),
				SourceCount: 1,
				Sources:     []SourceStatus{{Source: "ipsuper", OK: true, Status: 200, MS: 4004, Via: "kookeey-socks5"}},
			},
		},
		{
			name: "health",
			ok:   true,
			want: Result{Status: "insufficient_sources", Sources: []SourceStatus{}},
		},
		{
			name: "check_incomplete",
			ok:   true,
			want: Result{
				Status: "ok", Score: new(67), Usage: new("residential"), IsNative: new(false),
				Country: new("gb"), BlacklistHits: new(0), SourceCount: 1,
				Sources: []SourceStatus{{Source: "ippure", OK: true, Status: 200, MS: 17, Via: "direct"}},
				Summary: ResultSummary{Risk: new(33.5), RiskLevel: new("medium"), RiskSource: new("ippure")},
			},
		},
		{
			name: "check_not_ok",
			want: Result{Status: "insufficient_sources", Sources: []SourceStatus{}},
		},
		{
			name:     "check_partial_failure",
			ok:       true,
			complete: true,
			want: Result{
				Status: "ok", Score: new(87), Usage: new("hosting"), UsageDisputed: true,
				BlacklistHits: new(1), SourceCount: 1,
				Sources: []SourceStatus{
					{Source: "ippure", OK: true, Status: 200, MS: 19, Via: "direct"},
					{Source: "ipsuper", OK: false, Status: 502, MS: 37, Via: "proxy", Error: "bad gateway"},
				},
				Summary: ResultSummary{Risk: new(12.6), RiskSource: new("ippure")},
			},
		},
		{
			name:     "check_trust_only",
			ok:       true,
			complete: true,
			want: Result{
				Status: "ok", Score: new(73), Usage: new("business"), IsNative: new(true), SourceCount: 1,
				Sources: []SourceStatus{{Source: "ipsuper", OK: true, Status: 200, MS: 22, Via: "direct"}},
				Summary: ResultSummary{Trust: new(72.5), Verdict: new("trusted connection")},
			},
		},
		{
			name:     "check_no_score",
			ok:       true,
			complete: true,
			want: Result{
				Status: "insufficient_sources", IsNative: new(false), Country: new("ca"),
				ASN: new(64496), ASOrg: new("Example network"), BlacklistHits: new(0), SourceCount: 1,
				Sources: []SourceStatus{{Source: "ipsuper", OK: true, Status: 200, MS: 42, Via: "direct"}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw := readSample(t, tt.name)
			var resp Response
			if err := json.Unmarshal(raw, &resp); err != nil {
				t.Fatal(err)
			}
			if resp.OK != tt.ok || resp.Complete != tt.complete {
				t.Fatalf("decoded ok=%t, complete=%t; want %t, %t", resp.OK, resp.Complete, tt.ok, tt.complete)
			}
			got := Map(resp, raw)
			if string(got.Raw) != string(raw) {
				t.Error("mapped raw response differs from the fixture")
			}
			got.Raw = nil
			if !reflect.DeepEqual(got, tt.want) {
				gotJSON, _ := json.Marshal(got)
				wantJSON, _ := json.Marshal(tt.want)
				t.Errorf("Map() = %s; want %s", gotJSON, wantJSON)
			}
		})
	}
}

func TestMapUsage(t *testing.T) {
	tests := []struct {
		name        string
		networkType string
		flags       Flags
		usage       string
		disputed    bool
	}{
		{name: "empty"},
		{name: "unknown", networkType: "unknown"},
		{name: "unrecognized", networkType: "foo"},
		{name: "unknown with false flags", networkType: "unknown", flags: Flags{Datacenter: new(false), Residential: new(false), Mobile: new(false)}},
		{name: "datacenter with null flags", networkType: " \tDATACENTER ", usage: "hosting"},
		{name: "residential with null flags", networkType: " RESIDENTIAL\n", usage: "residential"},
		{name: "mobile with null flags", networkType: "mobile", usage: "business"},
		{name: "business with null flags", networkType: " BUSINESS ", usage: "business"},
		{name: "education", networkType: "education", usage: "business"},
		{name: "government", networkType: "government", usage: "business"},
		{name: "isp", networkType: "isp", usage: "business"},
		{name: "datacenter flag", networkType: "foo", flags: Flags{Datacenter: new(true)}, usage: "hosting"},
		{name: "residential flag", flags: Flags{Residential: new(true)}, usage: "residential"},
		{name: "mobile flag", flags: Flags{Mobile: new(true)}, usage: "mobile"},
		{name: "all flags true", flags: Flags{Mobile: new(true), Datacenter: new(true), Residential: new(true)}, usage: "mobile", disputed: true},
		{name: "datacenter and residential flags", flags: Flags{Datacenter: new(true), Residential: new(true)}, usage: "hosting", disputed: true},
		{name: "mobile and hosting flags with unknown type", flags: Flags{Mobile: new(true), Datacenter: new(true)}, usage: "mobile"},
		{name: "datacenter matching flag", networkType: "datacenter", flags: Flags{Datacenter: new(true)}, usage: "hosting"},
		{name: "datacenter false flag", networkType: "datacenter", flags: Flags{Datacenter: new(false)}, usage: "hosting", disputed: true},
		{name: "datacenter with residential flag", networkType: "datacenter", flags: Flags{Residential: new(true)}, usage: "hosting", disputed: true},
		{name: "datacenter with mobile flag", networkType: "datacenter", flags: Flags{Mobile: new(true)}, usage: "mobile", disputed: true},
		{name: "residential matching flag", networkType: "residential", flags: Flags{Residential: new(true)}, usage: "residential"},
		{name: "residential false flag", networkType: "residential", flags: Flags{Residential: new(false)}, usage: "residential", disputed: true},
		{name: "residential with datacenter flag", networkType: "residential", flags: Flags{Datacenter: new(true)}, usage: "hosting", disputed: true},
		{name: "residential with mobile flag", networkType: "residential", flags: Flags{Mobile: new(true)}, usage: "mobile", disputed: true},
		{name: "mobile matching flag", networkType: "mobile", flags: Flags{Mobile: new(true)}, usage: "mobile"},
		{name: "mobile false flag", networkType: "mobile", flags: Flags{Mobile: new(false)}, usage: "business", disputed: true},
		{name: "mobile with datacenter flag", networkType: " MoBiLe ", flags: Flags{Datacenter: new(true)}, usage: "hosting", disputed: true},
		{name: "mobile with residential flag", networkType: "mobile", flags: Flags{Residential: new(true)}, usage: "residential", disputed: true},
		{name: "business with datacenter flag", networkType: "business", flags: Flags{Datacenter: new(true)}, usage: "hosting", disputed: true},
		{name: "education with residential flag", networkType: "education", flags: Flags{Residential: new(true)}, usage: "residential", disputed: true},
		{name: "government with mobile flag", networkType: "government", flags: Flags{Mobile: new(true)}, usage: "mobile", disputed: true},
		{name: "isp with mobile flag", networkType: "isp", flags: Flags{Mobile: new(true)}, usage: "mobile", disputed: true},
		{name: "isp with false flags", networkType: "isp", flags: Flags{Datacenter: new(false), Residential: new(false), Mobile: new(false)}, usage: "business"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Map(Response{Summary: Summary{NetworkType: tt.networkType, Flags: tt.flags}}, nil)
			var wantUsage *string
			if tt.usage != "" {
				wantUsage = new(tt.usage)
			}
			if !reflect.DeepEqual(got.Usage, wantUsage) || got.UsageDisputed != tt.disputed {
				usage, _ := json.Marshal(got.Usage)
				t.Errorf("usage = %s, disputed = %t; want usage %q, disputed %t", usage, got.UsageDisputed, tt.usage, tt.disputed)
			}
		})
	}
}

func TestMapScore(t *testing.T) {
	tests := []struct {
		name       string
		risk       *float64
		trust      *float64
		wantScore  *int
		wantStatus string
	}{
		{name: "missing", wantStatus: "insufficient_sources"},
		{name: "risk wins", risk: new(0.0), trust: new(30.0), wantScore: new(100), wantStatus: "ok"},
		{name: "invert and round down", risk: new(20.51), wantScore: new(79), wantStatus: "ok"},
		{name: "invert and round half up", risk: new(20.5), wantScore: new(80), wantStatus: "ok"},
		{name: "risk clamps low", risk: new(110.0), wantScore: new(0), wantStatus: "ok"},
		{name: "risk clamps high", risk: new(-9.0), wantScore: new(100), wantStatus: "ok"},
		{name: "trust zero", trust: new(0.0), wantScore: new(0), wantStatus: "ok"},
		{name: "trust rounds down", trust: new(45.49), wantScore: new(45), wantStatus: "ok"},
		{name: "trust rounds half up", trust: new(45.5), wantScore: new(46), wantStatus: "ok"},
		{name: "trust clamps low", trust: new(-10.0), wantScore: new(0), wantStatus: "ok"},
		{name: "trust clamps high", trust: new(1e100), wantScore: new(100), wantStatus: "ok"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Map(Response{Summary: Summary{Risk: tt.risk, Trust: tt.trust}}, nil)
			if !reflect.DeepEqual(got.Score, tt.wantScore) || got.Status != tt.wantStatus {
				score, _ := json.Marshal(got.Score)
				want, _ := json.Marshal(tt.wantScore)
				t.Errorf("score = %s, status = %q; want %s, %q", score, got.Status, want, tt.wantStatus)
			}
		})
	}
}

func TestMapBlacklist(t *testing.T) {
	tests := []struct {
		name  string
		flags Flags
		want  *int
	}{
		{name: "all null"},
		{name: "unrelated flags", flags: Flags{Datacenter: new(true), Warp: new(true)}},
		{name: "one false", flags: Flags{VPN: new(false)}, want: new(0)},
		{name: "all false", flags: Flags{Proxy: new(false), VPN: new(false), Tor: new(false), Abuser: new(false)}, want: new(0)},
		{name: "proxy", flags: Flags{Proxy: new(true)}, want: new(1)},
		{name: "vpn", flags: Flags{VPN: new(true)}, want: new(1)},
		{name: "tor", flags: Flags{Tor: new(true)}, want: new(1)},
		{name: "abuser", flags: Flags{Abuser: new(true)}, want: new(1)},
		{name: "mixed", flags: Flags{Proxy: new(true), VPN: new(false), Abuser: new(true)}, want: new(2)},
		{name: "all true", flags: Flags{Proxy: new(true), VPN: new(true), Tor: new(true), Abuser: new(true)}, want: new(4)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Map(Response{Summary: Summary{Flags: tt.flags}}, nil).BlacklistHits
			if !reflect.DeepEqual(got, tt.want) {
				hits, _ := json.Marshal(got)
				want, _ := json.Marshal(tt.want)
				t.Errorf("blacklist hits = %s; want %s", hits, want)
			}
		})
	}
}

func TestMapRawLimit(t *testing.T) {
	const limit = 64 * 1024
	boundary := json.RawMessage(`"` + strings.Repeat("a", limit-2) + `"`)
	if got := Map(Response{}, boundary).Raw; string(got) != string(boundary) {
		t.Fatalf("a %d-byte raw response was changed", len(boundary))
	}

	raw, err := json.Marshal(strings.Repeat(`中&\"`, limit/4))
	if err != nil {
		t.Fatal(err)
	}
	got := Map(Response{}, raw).Raw
	var preview struct {
		Truncated bool   `json:"truncated"`
		Prefix    string `json:"prefix"`
	}
	if len(got) > limit {
		t.Errorf("preview length = %d; want at most %d", len(got), limit)
	}
	if err := json.Unmarshal(got, &preview); err != nil {
		t.Fatal(err)
	}
	if !preview.Truncated || preview.Prefix == "" || !utf8.ValidString(preview.Prefix) || !strings.HasPrefix(string(raw), preview.Prefix) {
		t.Fatal("preview does not contain a marked UTF-8 prefix of the raw response")
	}
}
