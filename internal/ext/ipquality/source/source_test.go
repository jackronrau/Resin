package source

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

var sampleIP = netip.MustParseAddr("192.0.2.42")

type recordedRequest struct {
	url    string
	header http.Header
}

type recordingFetcher struct {
	body     []byte
	err      error
	requests []recordedRequest
}

func (f *recordingFetcher) Get(_ context.Context, url string, header http.Header) ([]byte, error) {
	f.requests = append(f.requests, recordedRequest{url, header.Clone()})
	return f.body, f.err
}

func sample(t *testing.T, filename string) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", filename))
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func query(t *testing.T, s Source, body []byte) Result {
	t.Helper()
	result, err := s.Query(t.Context(), &recordingFetcher{body: body}, sampleIP)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func assertResult(t *testing.T, got, want Result) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.Marshal(got)
		wantJSON, _ := json.Marshal(want)
		t.Fatalf("result = %s\nwant     %s", gotJSON, wantJSON)
	}
}

func TestLimiterPerSource(t *testing.T) {
	now := time.Unix(100, 0)
	for _, tc := range []struct {
		source   Source
		interval time.Duration
	}{
		{NewProxycheck(), time.Second},
		{NewScamalytics(), 10 * time.Second},
		{NewStopForumSpam(), time.Second},
		{NewIPAPI(), 4 * time.Second / 3},
		{NewProxycheck(), time.Second},
		{NewScamalytics(), 10 * time.Second},
	} {
		limiter := tc.source.Limiter().limiter
		if !limiter.AllowN(now, 1) || limiter.AllowN(now, 1) {
			t.Fatalf("%s must have its own token bucket with a burst of one", tc.source.Name())
		}
		reservation := limiter.ReserveN(now, 1)
		if got := reservation.DelayFrom(now); !reservation.OK() || got != tc.interval {
			t.Fatalf("%s next request after %v, want %v", tc.source.Name(), got, tc.interval)
		}
	}

	limiter := NewProxycheck().Limiter()
	limiter.SetLimit(2, 3)
	if got := limiter.limiter.Limit(); got != 2 {
		t.Errorf("updated limit = %v, want 2", got)
	}
	if got := limiter.limiter.Burst(); got != 3 {
		t.Errorf("updated burst = %d, want 3", got)
	}
}

func TestFailureTracker(t *testing.T) {
	tracker := NewFailureTracker(2)
	tracker.RecordFailure()
	if tracker.Disabled() {
		t.Fatal("disabled before reaching threshold")
	}
	tracker.RecordSuccess()
	tracker.RecordFailure()
	if tracker.Disabled() {
		t.Fatal("success did not clear the consecutive failure count")
	}
	tracker.RecordFailure()
	if !tracker.Disabled() {
		t.Fatal("enabled after reaching threshold")
	}
	tracker.RecordSuccess()
	if !tracker.Disabled() {
		t.Fatal("success re-enabled a disabled source")
	}
	tracker.Reset()
	tracker.RecordFailure()
	if tracker.Disabled() {
		t.Fatal("reset did not enable the source and clear its failure count")
	}
}

func TestProxycheckParse(t *testing.T) {
	s := NewProxycheck()
	body := sample(t, "proxycheck-ok.json")
	assertResult(t, query(t, s, body), Result{
		Source:    "proxycheck",
		RawRisk:   new(0.0),
		Usage:     new("mobile"),
		ProxyFlag: new(false),
		ASN:       new(64512),
		ASOrg:     new("Example Wireless"),
		Country:   new("us"),
		Raw:       body,
	})

	f := &recordingFetcher{body: sample(t, "proxycheck-error.json")}
	if _, err := s.Query(t.Context(), f, sampleIP); err == nil {
		t.Fatal("expected an error for status denied")
	}
}

func TestScamalyticsParse(t *testing.T) {
	body := sample(t, "scamalytics.html")
	result := query(t, NewScamalytics(), body)
	var raw struct {
		HTML string `json:"html"`
		Risk string `json:"risk"`
	}
	if err := json.Unmarshal(result.Raw, &raw); err != nil {
		t.Fatal(err)
	}
	if raw.HTML != string(body) || raw.Risk != "very high" {
		t.Fatalf("unexpected raw page or risk label %q", raw.Risk)
	}
	assertResult(t, result, Result{Source: "scamalytics", RawRisk: new(94.0), Raw: result.Raw})
}

func TestScamalyticsLayoutChangeDisablesOnlyItself(t *testing.T) {
	s := NewScamalytics()
	f := &recordingFetcher{err: errors.New("transport failed")}
	if _, err := s.Query(t.Context(), f, sampleIP); !errors.Is(err, f.err) || s.Disabled() {
		t.Fatalf("transport failure should leave the source enabled, got %v", err)
	}

	f = &recordingFetcher{body: sample(t, "scamalytics-changed.html")}
	if _, err := s.Query(t.Context(), f, sampleIP); err == nil || !s.Disabled() {
		t.Fatalf("changed layout should disable this source, got %v", err)
	}
	if _, err := s.Query(t.Context(), f, sampleIP); !errors.Is(err, ErrSourceDisabled) {
		t.Fatalf("disabled source returned %v, want %v", err, ErrSourceDisabled)
	}
	if len(f.requests) != 1 {
		t.Fatalf("recorded %d requests, want 1", len(f.requests))
	}

	query(t, NewProxycheck(), sample(t, "proxycheck-ok.json"))
	query(t, NewStopForumSpam(), sample(t, "stopforumspam-listed.json"))
	query(t, NewIPAPI(), sample(t, "ip-api-ok.json"))
	body := sample(t, "scamalytics.html")
	query(t, NewScamalytics(), body)
	s.Reset()
	query(t, s, body)
}

func TestStopForumSpamParse(t *testing.T) {
	s := NewStopForumSpam()
	for _, tc := range []struct {
		file      string
		appears   bool
		frequency float64
	}{
		{"stopforumspam-listed.json", true, 17},
		{"stopforumspam-not-listed.json", false, 0},
	} {
		t.Run(tc.file, func(t *testing.T) {
			body := sample(t, tc.file)
			assertResult(t, query(t, s, body), Result{
				Source:       "stopforumspam",
				SFSAppears:   &tc.appears,
				SFSFrequency: &tc.frequency,
				Raw:          body,
			})
		})
	}

	f := &recordingFetcher{body: []byte(`{"success":0,"error":"Invalid IP address"}`)}
	if _, err := s.Query(t.Context(), f, sampleIP); err == nil {
		t.Fatal("expected an error for success=0")
	}
}

func TestIPAPIParse(t *testing.T) {
	s := NewIPAPI()
	body := sample(t, "ip-api-ok.json")
	assertResult(t, query(t, s, body), Result{
		Source:    "ip_api",
		Usage:     new("hosting"),
		ProxyFlag: new(false),
		ASN:       new(64513),
		ASOrg:     new("EXAMPLE-NET"),
		Country:   new("de"),
		Raw:       body,
	})

	body = bytes.Replace(body, []byte(`"mobile": false`), []byte(`"mobile": true`), 1)
	if got := query(t, s, body).Usage; got == nil || *got != "mobile" {
		t.Fatalf("mobile should take precedence over hosting, got %v", got)
	}
	body = []byte(`{"status":"success","mobile":false,"hosting":false}`)
	assertResult(t, query(t, s, body), Result{Source: "ip_api", Raw: body})

	f := &recordingFetcher{body: sample(t, "ip-api-fail.json")}
	if _, err := s.Query(t.Context(), f, sampleIP); err == nil {
		t.Fatal("expected an error for status fail")
	}
}

func TestSourceRequestURLs(t *testing.T) {
	for _, tc := range []struct {
		source   Source
		category Category
		file     string
		url      string
	}{
		{NewProxycheck(), CategoryRisk, "proxycheck-ok.json", "https://proxycheck.io/v2/192.0.2.42?vpn=1&asn=1&risk=1"},
		{NewScamalytics(), CategoryRisk, "scamalytics.html", "https://scamalytics.com/ip/192.0.2.42"},
		{NewStopForumSpam(), CategoryRisk, "stopforumspam-not-listed.json", "https://api.stopforumspam.org/api?ip=192.0.2.42&json"},
		{NewIPAPI(), CategoryType, "ip-api-ok.json", "http://ip-api.com/json/192.0.2.42?fields=status,query,countryCode,isp,org,as,asname,mobile,proxy,hosting"},
	} {
		t.Run(tc.source.Name(), func(t *testing.T) {
			f := &recordingFetcher{body: sample(t, tc.file)}
			if _, err := tc.source.Query(t.Context(), f, sampleIP); err != nil {
				t.Fatal(err)
			}
			if got := tc.source.Category(); got != tc.category {
				t.Errorf("category = %q, want %q", got, tc.category)
			}
			if len(f.requests) != 1 || f.requests[0].url != tc.url {
				t.Fatalf("requests = %v, want one request to %s", f.requests, tc.url)
			}
			header := f.requests[0].header
			if tc.source.Name() == "scamalytics" {
				if len(header) != 1 || !strings.HasPrefix(header.Get("User-Agent"), "Mozilla/5.0 ") {
					t.Errorf("Scamalytics headers = %v, want only a browser User-Agent", header)
				}
			} else if len(header) != 0 {
				t.Errorf("headers = %v, want empty headers", header)
			}
		})
	}
}
