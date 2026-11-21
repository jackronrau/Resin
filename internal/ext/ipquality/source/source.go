// Package source fetches and parses responses from IP quality providers.
package source

import (
	"context"
	"encoding/json"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
)

// Fetcher performs a GET through the outbound node selected by the caller.
// Production callers only need to pass a User-Agent override in header.
type Fetcher interface {
	Get(ctx context.Context, url string, header http.Header) ([]byte, error)
}

// Category describes a source's primary contribution to IP quality.
type Category string

const (
	CategoryRisk   Category = "risk"   // Fraud score or blocklist signal.
	CategoryType   Category = "type"   // IP usage classification.
	CategoryNative Category = "native" // Registered country for native-IP estimation.
)

// Result contains provider-native inputs to scoring and merging. A nil field
// indicates that the provider supplied no value for it.
type Result struct {
	Source            string
	RawRisk           *float64 // Provider-native fraud or risk score.
	SFSAppears        *bool
	SFSFrequency      *float64
	BlacklistHits     *int
	Usage             *string // mobile, hosting, residential, or business.
	ProxyFlag         *bool
	ASN               *int
	ASOrg             *string
	Country           *string // Lowercase ISO alpha-2 code.
	RegisteredCountry *string // Lowercase ISO alpha-2 code.
	Raw               json.RawMessage
}

// Source queries one IP quality provider. The caller waits on Limiter before
// invoking Query so it can manage scheduling separately from the request.
type Source interface {
	Name() string
	Category() Category
	Limiter() *Limiter
	Query(ctx context.Context, f Fetcher, ip netip.Addr) (Result, error)
}

type provider struct {
	name     string
	category Category
	limiter  *Limiter
}

func (p *provider) Name() string       { return p.name }
func (p *provider) Category() Category { return p.category }
func (p *provider) Limiter() *Limiter  { return p.limiter }

// parseASN accepts an AS number with an optional AS prefix and organization name.
func parseASN(value string) *int {
	fields := strings.Fields(value)
	if len(fields) == 0 {
		return nil
	}
	number := strings.TrimPrefix(strings.ToUpper(fields[0]), "AS")
	asn, err := strconv.Atoi(number)
	if err != nil || asn <= 0 {
		return nil
	}
	return &asn
}

func firstNonempty(values ...string) *string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return &value
		}
	}
	return nil
}
