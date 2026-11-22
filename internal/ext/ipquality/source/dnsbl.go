package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"github.com/Resinat/Resin/internal/ext/extconfig"
)

const dnsblFailureThreshold = 3

var (
	dnsblLoopback = netip.MustParsePrefix("127.0.0.0/8")
	spamhausError = netip.MustParsePrefix("127.255.255.0/24")
)

// DNSBLOptions configures the DNS-over-HTTPS JSON endpoint and blocklist zones.
// Empty values select Google Public DNS and the default blocklists.
type DNSBLOptions struct {
	Endpoint string
	Zones    []string
}

// DNSBL is the risk source backed by DNS blocklists queried over HTTPS.
type DNSBL struct {
	provider
	endpoint string
	zones    []string
	failures *FailureTracker
}

// NewDNSBL returns a source that disables itself after three consecutive
// queries in which every zone fails.
func NewDNSBL(options DNSBLOptions) *DNSBL {
	if options.Endpoint == "" {
		options.Endpoint = "https://dns.google/resolve"
	}
	if len(options.Zones) == 0 {
		options.Zones = []string{"zen.spamhaus.org", "b.barracudacentral.org", "bl.spamcop.net", "dnsbl.dronebl.org"}
	}
	zones := make([]string, 0, len(options.Zones))
	for _, zone := range options.Zones {
		zone = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(zone), "."))
		if zone != "" && !slices.Contains(zones, zone) {
			zones = append(zones, zone)
		}
	}
	return &DNSBL{
		provider: provider{
			name: extconfig.SourceDNSBL, category: CategoryRisk, limiter: NewLimiter(1, 1),
		},
		endpoint: options.Endpoint,
		zones:    zones,
		failures: NewFailureTracker(dnsblFailureThreshold),
	}
}

// Disabled reports whether this instance has reached its failure threshold.
func (s *DNSBL) Disabled() bool { return s.failures.Disabled() }

// Reset clears the failure state and re-enables the source.
func (s *DNSBL) Reset() { s.failures.Reset() }

// Query checks the address against each zone and counts the zones with a hit.
func (s *DNSBL) Query(ctx context.Context, f Fetcher, ip netip.Addr) (Result, error) {
	if s.Disabled() {
		return Result{}, fmt.Errorf("%s: %w", s.Name(), ErrSourceDisabled)
	}
	ip = ip.Unmap()
	if !ip.Is4() {
		return Result{}, fmt.Errorf("%s: expected an IPv4 address, got %s", s.Name(), ip)
	}
	if len(s.zones) == 0 {
		return Result{}, fmt.Errorf("%s: no zones configured", s.Name())
	}
	endpoint, err := url.Parse(s.endpoint)
	if err != nil {
		return Result{}, fmt.Errorf("%s: parse DoH endpoint: %w", s.Name(), err)
	}

	octets := ip.As4()
	reversed := fmt.Sprintf("%d.%d.%d.%d", octets[3], octets[2], octets[1], octets[0])
	params := endpoint.Query()
	params.Set("type", "A")
	hits := 0
	raw := make(map[string]json.RawMessage, len(s.zones))
	var zoneErrors []error
	for _, zone := range s.zones {
		if err := ctx.Err(); err != nil {
			return Result{}, fmt.Errorf("%s: %w", s.Name(), err)
		}
		params.Set("name", reversed+"."+zone)
		endpoint.RawQuery = params.Encode()
		body, err := f.Get(ctx, endpoint.String(), nil)
		if err == nil {
			if json.Valid(body) {
				raw[zone] = body
			}
			var hit bool
			hit, err = dnsblHit(zone, body)
			if hit {
				hits++
			}
		}
		if err != nil {
			zoneErrors = append(zoneErrors, fmt.Errorf("%s: %w", zone, err))
		}
	}
	if err := ctx.Err(); err != nil {
		return Result{}, fmt.Errorf("%s: %w", s.Name(), err)
	}
	if len(zoneErrors) == len(s.zones) {
		s.failures.RecordFailure()
		return Result{}, fmt.Errorf("%s: all zones failed: %w", s.Name(), errors.Join(zoneErrors...))
	}
	s.failures.RecordSuccess()
	resultRaw, err := json.Marshal(raw)
	if err != nil {
		return Result{}, fmt.Errorf("%s: encode zone responses: %w", s.Name(), err)
	}
	return Result{Source: s.Name(), BlacklistHits: &hits, Raw: resultRaw}, nil
}

func dnsblHit(zone string, body []byte) (bool, error) {
	var data struct {
		Status *int `json:"Status"`
		Answer []struct {
			Type int    `json:"type"`
			Data string `json:"data"`
		} `json:"Answer"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return false, fmt.Errorf("decode DoH response: %w", err)
	}
	if data.Status == nil {
		return false, errors.New("missing DNS status")
	}
	switch *data.Status {
	case 3: // NXDOMAIN
		return false, nil
	case 0: // NOERROR
	default:
		return false, fmt.Errorf("DNS status %d", *data.Status)
	}

	isSpamhaus := zone == "spamhaus.org" || strings.HasSuffix(zone, ".spamhaus.org")
	hit := false
	for _, answer := range data.Answer {
		if answer.Type != 1 { // A
			continue
		}
		address, err := netip.ParseAddr(answer.Data)
		if err != nil || !address.Is4() {
			return false, fmt.Errorf("invalid A answer %q", answer.Data)
		}
		if isSpamhaus && spamhausError.Contains(address) {
			return false, fmt.Errorf("Spamhaus refused query (%s)", address)
		}
		hit = hit || dnsblLoopback.Contains(address)
	}
	return hit, nil
}
