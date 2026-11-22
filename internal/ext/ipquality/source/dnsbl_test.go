package source

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
)

type dnsblFixtureFetcher struct {
	recordingFetcher
	responses map[string][]byte
}

func (f *dnsblFixtureFetcher) Get(ctx context.Context, endpoint string, header http.Header) ([]byte, error) {
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return nil, err
	}
	name := parsed.Query().Get("name")
	f.body = f.responses[name]
	return f.recordingFetcher.Get(ctx, endpoint, header)
}

func TestDNSBLHitsAndRefused(t *testing.T) {
	hit := sample(t, "doh_hit.json")
	f := &dnsblFixtureFetcher{responses: map[string][]byte{
		"42.2.0.192.zen.spamhaus.org":       sample(t, "doh_spamhaus_refused.json"),
		"42.2.0.192.b.barracudacentral.org": hit,
		"42.2.0.192.bl.spamcop.net":         sample(t, "doh_nxdomain.json"),
		"42.2.0.192.dnsbl.dronebl.org":      hit,
	}}
	s := NewDNSBL(DNSBLOptions{})
	result, err := s.Query(t.Context(), f, sampleIP)
	if err != nil {
		t.Fatal(err)
	}
	if result.BlacklistHits == nil || *result.BlacklistHits != 2 {
		t.Fatalf("result = %+v, want two hit zones", result)
	}
}

func TestDNSBLAllZonesFailedAndAutoDisable(t *testing.T) {
	s := NewDNSBL(DNSBLOptions{Zones: []string{"zen.spamhaus.org", "bl.spamcop.net"}})
	nxdomain := sample(t, "doh_nxdomain.json")
	servfail := sample(t, "doh_servfail.json")
	f := &dnsblFixtureFetcher{responses: map[string][]byte{
		"42.2.0.192.zen.spamhaus.org": sample(t, "doh_spamhaus_refused.json"),
		"42.2.0.192.bl.spamcop.net":   servfail,
	}}

	checkFailure := func() {
		t.Helper()
		result, err := s.Query(t.Context(), f, sampleIP)
		if err == nil || !strings.Contains(err.Error(), "all zones failed") ||
			!strings.Contains(err.Error(), "Spamhaus refused query") ||
			!strings.Contains(err.Error(), "DNS status 2") || result.BlacklistHits != nil {
			t.Fatalf("result = %+v, error = %v, want both zone failures", result, err)
		}
	}

	checkFailure()
	f.responses["42.2.0.192.bl.spamcop.net"] = nxdomain
	result, err := s.Query(t.Context(), f, sampleIP)
	if err != nil || result.BlacklistHits == nil || *result.BlacklistHits != 0 {
		t.Fatalf("result = %+v, error = %v, want zero hits after NXDOMAIN", result, err)
	}

	f.responses["42.2.0.192.bl.spamcop.net"] = servfail
	for attempt := 1; attempt <= dnsblFailureThreshold; attempt++ {
		checkFailure()
		if got := s.Disabled(); got != (attempt == dnsblFailureThreshold) {
			t.Fatalf("Disabled() after %d consecutive failures = %t", attempt, got)
		}
	}

	before := len(f.requests)
	if _, err := s.Query(t.Context(), f, sampleIP); !errors.Is(err, ErrSourceDisabled) {
		t.Fatalf("disabled source returned %v, want %v", err, ErrSourceDisabled)
	}
	if len(f.requests) != before {
		t.Fatal("disabled source sent a DoH request")
	}

	f.responses["42.2.0.192.bl.spamcop.net"] = nxdomain
	s.Reset()
	if _, err := s.Query(t.Context(), f, sampleIP); err != nil || s.Disabled() {
		t.Fatalf("reset source should query successfully, got %v", err)
	}
}

func TestDNSBLReversedQueryURL(t *testing.T) {
	body := sample(t, "doh_nxdomain.json")
	for _, tc := range []struct {
		name    string
		options DNSBLOptions
		urls    []string
	}{
		{
			name: "defaults",
			urls: []string{
				"https://dns.google/resolve?name=42.2.0.192.zen.spamhaus.org&type=A",
				"https://dns.google/resolve?name=42.2.0.192.b.barracudacentral.org&type=A",
				"https://dns.google/resolve?name=42.2.0.192.bl.spamcop.net&type=A",
				"https://dns.google/resolve?name=42.2.0.192.dnsbl.dronebl.org&type=A",
			},
		},
		{
			name: "custom endpoint and zones",
			options: DNSBLOptions{
				Endpoint: "https://resolver.example/dns-query?cd=1",
				Zones:    []string{"blocklist.example"},
			},
			urls: []string{"https://resolver.example/dns-query?cd=1&name=42.2.0.192.blocklist.example&type=A"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &recordingFetcher{body: body}
			if _, err := NewDNSBL(tc.options).Query(t.Context(), f, sampleIP); err != nil {
				t.Fatal(err)
			}
			var urls []string
			for _, request := range f.requests {
				urls = append(urls, request.url)
			}
			if !slices.Equal(urls, tc.urls) {
				t.Fatalf("requests = %v, want %v", urls, tc.urls)
			}
		})
	}
}
