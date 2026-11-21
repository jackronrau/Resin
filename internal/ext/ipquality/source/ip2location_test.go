package source

import (
	"strings"
	"testing"
)

func TestIP2LocationParse(t *testing.T) {
	s := NewIP2Location()
	body := sample(t, "ip2location_ok.json")
	assertResult(t, query(t, s, body), Result{
		Source:    "ip2location",
		ProxyFlag: new(false),
		ASN:       new(64512),
		ASOrg:     new("Example Hosting"),
		Country:   new("us"),
		Usage:     new("hosting"),
		Raw:       body,
	})

	body = sample(t, "ip2location_without_usage.json")
	assertResult(t, query(t, s, body), Result{
		Source:    "ip2location",
		ProxyFlag: new(true),
		ASN:       new(64513),
		ASOrg:     new("Example Network"),
		Country:   new("ca"),
		Raw:       body,
	})

	f := &recordingFetcher{body: sample(t, "ip2location_error.json")}
	if _, err := s.Query(t.Context(), f, sampleIP); err == nil || !strings.Contains(err.Error(), "10001") {
		t.Fatalf("Query error = %v, want provider error 10001", err)
	}
}

func TestIP2LocationRequestURL(t *testing.T) {
	f := &recordingFetcher{body: sample(t, "ip2location_ok.json")}
	s := NewIP2Location()
	if _, err := s.Query(t.Context(), f, sampleIP); err != nil {
		t.Fatal(err)
	}
	const want = "https://api.ip2location.io/?ip=192.0.2.42"
	if len(f.requests) != 1 || f.requests[0].url != want {
		t.Fatalf("requests = %v, want one request to %s", f.requests, want)
	}
}

func TestAdditionalSourceLimiters(t *testing.T) {
	ip2Location := NewIP2Location()
	rdap := NewRDAP()
	dnsbl := NewDNSBL(DNSBLOptions{})
	for _, tc := range []struct {
		source   Source
		another  Source
		category Category
	}{
		{ip2Location, NewIP2Location(), CategoryType},
		{rdap, NewRDAP(), CategoryNative},
		{dnsbl, NewDNSBL(DNSBLOptions{}), CategoryRisk},
	} {
		if tc.source.Limiter() == tc.another.Limiter() {
			t.Errorf("%s shares its limiter with another instance", tc.source.Name())
		}
		if tc.source.Category() != tc.category {
			t.Errorf("%s category = %q, want %q", tc.source.Name(), tc.source.Category(), tc.category)
		}
	}
	if ip2Location.Limiter() == rdap.Limiter() || ip2Location.Limiter() == dnsbl.Limiter() || rdap.Limiter() == dnsbl.Limiter() {
		t.Error("sources share a limiter")
	}
	const secondsPerDay = 24 * 60 * 60
	if got := ip2Location.Limiter().limiter.Limit(); got != 1000.0/secondsPerDay {
		t.Errorf("ip2location rate = %v requests/day, want 1000", got*secondsPerDay)
	}
}
