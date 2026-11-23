package checkservice

import (
	"encoding/json"
	"maps"
	"math"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

const maxRawBytes = 64 * 1024

// Result holds the IP quality fields derived from a check response.
type Result struct {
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
	Sources       []SourceStatus
	Summary       ResultSummary
	Raw           json.RawMessage
}

// SourceStatus records the outcome for one provider.
type SourceStatus struct {
	Source string `json:"source"`
	OK     bool   `json:"ok"`
	Status int    `json:"status"`
	MS     int    `json:"ms"`
	Via    string `json:"via"`
	Error  string `json:"error"`
}

// ResultSummary preserves the service's risk, trust, and verdict details.
type ResultSummary struct {
	Risk       *float64 `json:"risk"`
	RiskLevel  *string  `json:"risk_level"`
	RiskSource *string  `json:"risk_source"`
	Trust      *float64 `json:"trust"`
	Verdict    *string  `json:"verdict"`
}

// Map derives IP quality fields from the summary and records each source outcome.
func Map(resp Response, raw json.RawMessage) Result {
	summary := resp.Summary
	usage, disputed := mapUsage(summary.NetworkType, summary.Flags)
	result := Result{
		Status:        "insufficient_sources",
		Usage:         usage,
		UsageDisputed: disputed,
		IsNative:      summary.Flags.Native,
		ASN:           summary.ASN,
		ASOrg:         summary.ASOrg,
		BlacklistHits: countBlacklistHits(summary.Flags),
		Sources:       make([]SourceStatus, 0, len(resp.Sources)),
		Summary: ResultSummary{
			Risk:       summary.Risk,
			RiskLevel:  summary.RiskLevel,
			RiskSource: summary.RiskSource,
			Trust:      summary.Trust,
			Verdict:    summary.Verdict,
		},
		Raw: TruncateRaw(raw),
	}
	if score := mapScore(summary); score != nil {
		result.Status = "ok"
		result.Score = score
	}
	if country := strings.ToLower(summary.CountryCode); country != "" {
		result.Country = &country
	}
	for _, name := range slices.Sorted(maps.Keys(resp.Sources)) {
		source := resp.Sources[name]
		if source.OK {
			result.SourceCount++
		}
		result.Sources = append(result.Sources, SourceStatus{
			Source: name,
			OK:     source.OK,
			Status: source.Status,
			MS:     source.MS,
			Via:    source.Via,
			Error:  source.Error,
		})
	}
	return result
}

func mapScore(summary Summary) *int {
	unrounded := summary.Trust
	if summary.Risk != nil {
		riskScore := 100 - *summary.Risk
		unrounded = &riskScore
	}
	if unrounded == nil {
		return nil
	}
	score := int(min(100, max(0, math.Round(*unrounded))))
	return &score
}

func mapUsage(networkType string, flags Flags) (*string, bool) {
	networkType = strings.ToLower(strings.TrimSpace(networkType))
	datacenter := flagIs(flags.Datacenter, true)
	residential := flagIs(flags.Residential, true)
	mobile := flagIs(flags.Mobile, true)

	var fallback *string
	disputed := datacenter && residential
	switch networkType {
	case "datacenter":
		disputed = disputed || flagIs(flags.Datacenter, false) || residential || mobile
	case "residential":
		disputed = disputed || flagIs(flags.Residential, false) || datacenter || mobile
	case "mobile":
		disputed = disputed || flagIs(flags.Mobile, false) || datacenter || residential
		fallback = new("business")
	case "business", "education", "government", "isp":
		disputed = disputed || datacenter || residential || mobile
		fallback = new("business")
	}
	switch {
	case mobile:
		return new("mobile"), disputed
	case networkType == "datacenter" || datacenter:
		return new("hosting"), disputed
	case networkType == "residential" || residential:
		return new("residential"), disputed
	default:
		return fallback, disputed
	}
}

func flagIs(flag *bool, value bool) bool {
	return flag != nil && *flag == value
}

func countBlacklistHits(flags Flags) *int {
	var present bool
	hits := 0
	for _, flag := range []*bool{flags.Proxy, flags.VPN, flags.Tor, flags.Abuser} {
		if flag == nil {
			continue
		}
		present = true
		if *flag {
			hits++
		}
	}
	if !present {
		return nil
	}
	return &hits
}

// TruncateRaw keeps oversized responses as a JSON preview within the storage cap.
func TruncateRaw(raw json.RawMessage) json.RawMessage {
	if len(raw) <= maxRawBytes {
		return raw
	}
	const header = `{"truncated":true,"prefix":`
	const available = maxRawBytes - len(header) - len("}")
	encodePrefix := func(end int) []byte {
		for end > 0 && !utf8.RuneStart(raw[end]) {
			end--
		}
		encoded, _ := json.Marshal(string(raw[:end])) // Marshaling a string always succeeds.
		return encoded
	}
	firstTooLong := sort.Search(available+1, func(end int) bool {
		return len(encodePrefix(end)) > available
	})
	preview := append([]byte(header), encodePrefix(firstTooLong-1)...)
	return append(preview, '}')
}
