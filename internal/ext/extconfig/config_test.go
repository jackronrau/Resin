package extconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/config"
)

func TestDefaultJSONGolden(t *testing.T) {
	want, err := os.ReadFile("testdata/default.json")
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.MarshalIndent(Default(), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, bytes.TrimSpace(want)) {
		t.Fatalf("default JSON =\n%s\nwant:\n%s", got, want)
	}

}

func TestFailedRetryInterval(t *testing.T) {
	if got := Default().IPQualityFailedRetryInterval.Std(); got != 15*time.Minute {
		t.Fatalf("default failed retry interval = %s, want 15m", got)
	}
	for _, tc := range []struct {
		interval time.Duration
		valid    bool
	}{
		{59 * time.Second, false},
		{time.Minute, true},
		{24 * time.Hour, true},
		{24*time.Hour + time.Nanosecond, false},
	} {
		t.Run(tc.interval.String(), func(t *testing.T) {
			cfg := Default()
			cfg.IPQualityFailedRetryInterval = config.Duration(tc.interval)
			err := Validate(cfg)
			if tc.valid {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			want := ValidationError{Field: "ipquality_failed_retry_interval", Message: "must be between 1m and 24h"}
			var validation *ValidationError
			if !errors.As(err, &validation) || *validation != want {
				t.Fatalf("error = %v, want %v", err, &want)
			}
		})
	}
}

func TestValidate(t *testing.T) {
	for _, host := range []string{"", "localhost", "proxy-1.example.com.", "192.0.2.1", "2001:db8::1"} {
		t.Run("valid host "+host, func(t *testing.T) {
			cfg := Default()
			cfg.PublicHost = host
			if err := Validate(cfg); err != nil {
				t.Fatal(err)
			}
		})
	}
	for _, host := range []string{
		"https://example.com", "example.com/path", "example.com:80", "192.0.2.1:80",
		"[2001:db8::1]:80", "[2001:db8::1]", "fe80::1%eth0", " example.com",
		"exa\tmple.com", "example..com", "-example.com", "example-.com", strings.Repeat("a", 64),
	} {
		t.Run("invalid host "+host, func(t *testing.T) {
			cfg := Default()
			cfg.PublicHost = host
			requireValidationError(t, Validate(cfg), "public_host")
		})
	}

	for _, tc := range []struct {
		name       string
		start, end int
		field      string
	}{
		{"lowest", 1, 1, ""},
		{"highest", 65535, 65535, ""},
		{"start too low", 0, 20000, "pinport_port_start"},
		{"start too high", 65536, 65535, "pinport_port_start"},
		{"end too low", 1, 0, "pinport_port_end"},
		{"end too high", 1, 65536, "pinport_port_end"},
		{"reversed", 4001, 4000, "pinport_port_end"},
	} {
		t.Run("ports "+tc.name, func(t *testing.T) {
			cfg := Default()
			cfg.PinportPortStart, cfg.PinportPortEnd = tc.start, tc.end
			checkValidation(t, cfg, tc.field)
		})
	}

	for _, interval := range []time.Duration{10*time.Second - 1, 10 * time.Second, 24 * time.Hour, 24*time.Hour + 1} {
		t.Run("probe interval "+interval.String(), func(t *testing.T) {
			cfg := Default()
			cfg.PinportEgressProbeInterval = config.Duration(interval)
			field := ""
			if interval < 10*time.Second || interval > 24*time.Hour {
				field = "pinport_egress_probe_interval"
			}
			checkValidation(t, cfg, field)
		})
	}

	t.Run("allowlist normalization", func(t *testing.T) {
		cfg := Default()
		cfg.PinportClientAllowlist = []string{"192.0.2.7", "192.0.2.19/24", "2001:0DB8::1", "2001:db8:1::42/48"}
		want := []string{"192.0.2.7/32", "192.0.2.0/24", "2001:db8::1/128", "2001:db8:1::/48"}
		for range 2 {
			if err := Validate(cfg); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(cfg.PinportClientAllowlist, want) {
				t.Fatalf("normalized allowlist = %v, want %v", cfg.PinportClientAllowlist, want)
			}
		}
	})
	for _, entry := range []string{"", "localhost", "192.0.2.1/33", "2001:db8::1/129", "fe80::1%eth0", " 192.0.2.1"} {
		t.Run("invalid allowlist entry "+entry, func(t *testing.T) {
			cfg := Default()
			cfg.PinportClientAllowlist = []string{"192.0.2.1/32", entry}
			requireValidationError(t, Validate(cfg), "pinport_client_allowlist[1]")
		})
	}

	for _, tc := range []struct {
		workers int
		field   string
	}{{0, "ipquality_workers"}, {1, ""}, {64, ""}, {65, "ipquality_workers"}} {
		cfg := Default()
		cfg.IPQualityWorkers = tc.workers
		checkValidation(t, cfg, tc.field)
	}

	for _, tc := range []struct {
		interval time.Duration
		field    string
	}{{-time.Second, "ipquality_reconcile_interval"}, {0, "ipquality_reconcile_interval"}, {time.Minute, ""}} {
		cfg := Default()
		cfg.IPQualityReconcileInterval = config.Duration(tc.interval)
		checkValidation(t, cfg, tc.field)
	}

	for _, tc := range []struct{ raw, want string }{
		{"http://127.0.0.1:4000/checks///", "http://127.0.0.1:4000/checks"},
		{"https://example.test/", "https://example.test"},
		{"https://[::1]:4000", "https://[::1]:4000"},
		{"", ""}, {"/relative", ""}, {"//example.test", ""}, {"http:///path", ""},
		{"ftp://example.test", ""}, {"https://example.test/?", ""},
		{"https://example.test/?q=1", ""}, {"https://example.test/#", ""},
		{"https://example.test/#fragment", ""}, {"https://:4000", ""},
	} {
		t.Run("service URL "+tc.raw, func(t *testing.T) {
			cfg := Default()
			cfg.IPQualityServiceURL = tc.raw
			if tc.want == "" {
				requireValidationError(t, Validate(cfg), "ipquality_service_url")
			} else if err := Validate(cfg); err != nil || cfg.IPQualityServiceURL != tc.want {
				t.Fatalf("URL = %q, err = %v, want %q", cfg.IPQualityServiceURL, err, tc.want)
			}
		})
	}
	for _, tc := range []struct {
		timeout time.Duration
		field   string
	}{
		{time.Second - 1, "ipquality_service_timeout"}, {time.Second, ""},
		{5 * time.Minute, ""}, {5*time.Minute + 1, "ipquality_service_timeout"},
	} {
		cfg := Default()
		cfg.IPQualityServiceTimeout = config.Duration(tc.timeout)
		checkValidation(t, cfg, tc.field)
	}
}

func TestApplyPatch(t *testing.T) {
	cur := Default()
	cur.PublicHost = "old.example"
	cur.PinportClientAllowlist = []string{"192.0.2.1/32"}
	before := cur.Clone()
	got, err := ApplyPatch(cur, []byte(`{
		"public_host": "",
		"pinport_exclude_from_pool": false,
		"ipquality_workers": 7,
		"ipquality_reconcile_interval": "15s",
		"ipquality_service_url": "http://example.test/ip",
		"ipquality_service_timeout": "45s"
	}`))
	if err != nil {
		t.Fatal(err)
	}
	want := before.Clone()
	want.PublicHost = ""
	want.PinportExcludeFromPool = false
	want.IPQualityWorkers = 7
	want.IPQualityServiceURL = "http://example.test/ip"
	want.IPQualityServiceTimeout = config.Duration(45 * time.Second)
	want.IPQualityReconcileInterval = config.Duration(15 * time.Second)
	requireConfig(t, got, want)
	got.PinportClientAllowlist[0] = "changed"
	requireConfig(t, cur, before)

	empty, err := ApplyPatch(cur, []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	requireConfig(t, empty, before)
	cleared, err := ApplyPatch(cur, []byte(`{"pinport_client_allowlist":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	if cleared.PinportClientAllowlist == nil || len(cleared.PinportClientAllowlist) != 0 {
		t.Fatalf("cleared allowlist = %#v, want a non-nil empty slice", cleared.PinportClientAllowlist)
	}

	for _, tc := range []struct{ raw, field string }{
		{`{"ipquality_sources":{}}`, "ipquality_sources"},
		{`{"ipquality_service_url":null}`, "ipquality_service_url"},
		{`{"ipquality_service_timeout":null}`, "ipquality_service_timeout"},
		{`{"ipquality_service_timeout":30}`, "ipquality_service_timeout"},
		{`{"unknown":true}`, "unknown"},
		{`{"PUBLIC_HOST":"example.com"}`, "PUBLIC_HOST"},
		{`{"ipquality_workers":null}`, "ipquality_workers"},
		{`{"public_host":null}`, "public_host"},
		{`{"pinport_exclude_from_pool":null}`, "pinport_exclude_from_pool"},
		{`{"pinport_egress_probe_interval":null}`, "pinport_egress_probe_interval"},
		{`{"pinport_client_allowlist":null}`, "pinport_client_allowlist"},
		{`{"pinport_client_allowlist":[null]}`, "pinport_client_allowlist[0]"},
		{`{"ipquality_workers":"7"}`, "ipquality_workers"},
		{`{"pinport_port_start":1.5}`, "pinport_port_start"},
		{`{"public_host":42}`, "public_host"},
		{`{"pinport_exclude_from_pool":0}`, "pinport_exclude_from_pool"},
		{`{"pinport_client_allowlist":"192.0.2.1/32"}`, "pinport_client_allowlist"},
		{`{"pinport_client_allowlist":[123]}`, "pinport_client_allowlist[0]"},
		{`{"pinport_egress_probe_interval":"invalid"}`, "pinport_egress_probe_interval"},
		{`null`, ""},
		{`[]`, ""},
		{`false`, ""},
		{`"text"`, ""},
		{`42`, ""},
		{``, ""},
		{`{`, ""},
		{`{} {}`, ""},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			_, err := ApplyPatch(cur, []byte(tc.raw))
			requireValidationError(t, err, tc.field)
			requireConfig(t, cur, before)
		})
	}
}

func checkValidation(t *testing.T, cfg *Config, field string) {
	t.Helper()
	if err := Validate(cfg); field != "" {
		requireValidationError(t, err, field)
	} else if err != nil {
		t.Fatal(err)
	}
}

func requireValidationError(t *testing.T, err error, field string) {
	t.Helper()
	var validation *ValidationError
	if !errors.As(err, &validation) || validation.Field != field || validation.Message == "" {
		t.Fatalf("error = %v, want ValidationError for %q with a message", err, field)
	}
}

func requireConfig(t *testing.T, got, want *Config) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("configuration = %+v, want %+v", got, want)
	}
}
