package ctl

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

const (
	ipTestPath    = "/api/v1/ext/ip-quality"
	ipTestAddress = "192.0.2.1"
	ipTestList    = `{
  "items": [
    {"ip":"192.0.2.1","status":"ok","score":70,"usage":"residential","usage_disputed":true,
     "is_native":false,"country":"us","asn":64502,"as_org":"Example ISP","blacklist_hits":0,
     "source_count":3,"checked_at_ns":10,"updated_at_ns":11},
    {"ip":"192.0.2.2","status":"pending","score":null,"usage":null,"usage_disputed":false,
     "is_native":null,"country":null,"asn":null,"as_org":null,"blacklist_hits":null,
     "source_count":0,"checked_at_ns":0,"updated_at_ns":12}
  ],
  "total": 9, "limit": 2, "offset": 0
}`
)

var ipTestListRows = []string{
	"ip status score usage is_native country asn as_org blacklist_hits source_count checked_at_ns",
	"192.0.2.1 ok 70 residential* false us 64502 Example ISP 0 3 10",
	"192.0.2.2 pending - - - - - - - 0 0",
	"total: 9",
}

func TestCtlIPList(t *testing.T) {
	checkIPOutput(t, recordedRequest{method: http.MethodGet, path: ipTestPath},
		ipTestList, ipTestListRows, "list")
}

func TestCtlIPListFlags(t *testing.T) {
	t.Run("all filters", func(t *testing.T) {
		query := url.Values{
			"min_score": {"0"}, "max_score": {"90"}, "usage": {"mobile, hosting"},
			"native": {"true"}, "country": {"US"}, "asn": {"64502"}, "status": {"ok"},
			"sort_by": {"checked_at"}, "sort_order": {"desc"}, "limit": {"2"}, "offset": {"0"},
		}
		checkIPOutput(t, recordedRequest{method: http.MethodGet, path: ipTestPath, query: query.Encode()},
			ipTestList, ipTestListRows, "list", "--min-score", "0", "--max-score=90", "--usage", "mobile, hosting",
			"--native", "--country", "US", "--asn", "64502", "--status", "ok",
			"--sort", "checked_at", "--order", "desc", "--limit", "2", "--offset", "0")
	})
	t.Run("non-native only", func(t *testing.T) {
		checkIPOutput(t, recordedRequest{method: http.MethodGet, path: ipTestPath, query: "native=false"},
			ipTestList, ipTestListRows, "list", "--non-native")
	})
}

func TestCtlIPShow(t *testing.T) {
	const body = `{
  "ip":"192.0.2.1","status":"ok","score":70,"usage":"residential","usage_disputed":true,
  "is_native":true,"country":"us","asn":64502,"as_org":null,"blacklist_hits":0,"source_count":3,
  "checked_at_ns":10,"updated_at_ns":11,
  "sources":[{"source":"ippure","ok":true,"status":200,"ms":23,"error":null},
             {"source":"ipsuper","ok":false,"status":503,"ms":5,"error":"unavailable"}],
  "check_summary":{"risk":30,"risk_level":"medium","risk_source":"ippure","trust":null,"verdict":"residential"},
  "raw":{"ok":true}
}
`
	checkIPOutput(t, recordedRequest{method: http.MethodGet, path: ipTestPath + "/" + ipTestAddress},
		body, []string{
			"field value", "ip 192.0.2.1", "status ok", "score 70", "usage residential",
			"is_native true", "country us", "asn 64502", "as_org -", "blacklist_hits 0",
			"source_count 3", "checked_at_ns 10", "usage_disputed true", "updated_at_ns 11",
			"check_summary", "risk 30", "risk_level medium", "risk_source ippure", "trust -", "verdict residential",
			"sources", "source ok status ms error", "ippure true 200 23 -", "ipsuper false 503 5 unavailable",
		}, "show", ipTestAddress)
}

func TestCtlIPRecheck(t *testing.T) {
	for _, tc := range []struct {
		name   string
		args   []string
		stdout string
	}{
		{"table", []string{"recheck", ipTestAddress}, "recheck queued for " + ipTestAddress + "\n"},
		{"json", []string{"recheck", "--json", ipTestAddress}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := recordedRequest{method: http.MethodPost, path: ipTestPath + "/" + ipTestAddress + "/actions/recheck"}
			status, stdout, stderr := runIPRequest(t, request, http.StatusAccepted, "", tc.args...)
			if status != 0 || stdout != tc.stdout || stderr != "" {
				t.Errorf("exit %d, stdout %q, stderr %q", status, stdout, stderr)
			}
		})
	}
}

func TestCtlIPStats(t *testing.T) {
	const body = `{
  "queue": {"high":1,"healthy":2,"other":3}, "queue_length": 6, "in_flight": 4, "completed": 9007199254740993,
  "status_counts": {"pending":2,"ok":10,"insufficient_sources":3,"failed":1},
  "service": {"url":"https://check.example","healthy":true,"last_health_at_ns":12,"last_health_error":null,
              "consecutive_failures":4,"last_check_at_ns":15,"last_check_error":"unavailable"}
}`
	for _, tc := range []struct {
		name   string
		health string
		want   string
	}{
		{name: "healthy", health: "true", want: "normal"},
		{name: "unhealthy", health: "false", want: "abnormal"},
		{name: "unknown", health: "null", want: "-"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := strings.Replace(body, `"healthy":true`, `"healthy":`+tc.health, 1)
			checkIPOutput(t, recordedRequest{method: http.MethodGet, path: ipTestPath + "/stats"},
				response, []string{
					"field value", "queue.high 1", "queue.healthy 2", "queue.other 3", "queue_length 6",
					"in_flight 4", "completed 9007199254740993", "status_counts", "status count",
					"failed 1", "insufficient_sources 3", "ok 10", "pending 2",
					"service", "url https://check.example", "healthy " + tc.want, "last_health_at_ns 12", "last_health_error -",
					"consecutive_failures 4", "last_check_at_ns 15", "last_check_error unavailable",
				}, "stats")
		})
	}
}

func TestCtlIPErrors(t *testing.T) {
	for _, tc := range []struct {
		name    string
		args    []string
		request recordedRequest
		status  int
		body    string
		stderr  string
	}{
		{
			name:    "missing record",
			args:    []string{"show", ipTestAddress},
			request: recordedRequest{method: http.MethodGet, path: ipTestPath + "/" + ipTestAddress},
			status:  http.StatusNotFound,
			body:    `{"error":{"code":"NOT_FOUND","message":"IP quality record not found"}}`,
			stderr:  "error: NOT_FOUND: IP quality record not found\n",
		},
		{
			name:    "invalid address",
			args:    []string{"recheck", "not/an?ip#"},
			request: recordedRequest{method: http.MethodPost, path: ipTestPath + "/not/an?ip#/actions/recheck"},
			status:  http.StatusBadRequest,
			body:    `{"error":{"code":"INVALID_ARGUMENT","message":"ip: must be an IPv4 address"}}`,
			stderr:  "error: INVALID_ARGUMENT: ip: must be an IPv4 address\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, raw := range []bool{false, true} {
				args := tc.args
				if raw {
					args = append(args, "--json")
				}
				status, stdout, stderr := runIPRequest(t, tc.request, tc.status, tc.body, args...)
				if status != 1 || stdout != "" || stderr != tc.stderr {
					t.Errorf("json %t: exit %d, stdout %q, stderr %q", raw, status, stdout, stderr)
				}
			}
		})
	}

	noRequests := Env{HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		return nil, http.ErrNotSupported
	})}}
	for _, tc := range []struct {
		args    []string
		message string
	}{
		{[]string{"list", "--native", "--non-native"}, "--native and --non-native cannot be used together"},
		{[]string{"show"}, "ip show requires one IP argument"},
		{[]string{"recheck"}, "ip recheck requires one IP argument"},
	} {
		args := append([]string{"--server", "http://unused.invalid", "--token", "test-admin-token", "ip"}, tc.args...)
		status, stdout, stderr := runCommand(noRequests, args...)
		if status != 2 || stdout != "" || !strings.Contains(stderr, tc.message) || !strings.Contains(stderr, "Usage:") {
			t.Errorf("args %v: exit %d, stdout %q, stderr %q", tc.args, status, stdout, stderr)
		}
	}
}

func checkIPOutput(t *testing.T, request recordedRequest, body string, rows []string, args ...string) {
	t.Helper()
	t.Run("table", func(t *testing.T) {
		status, stdout, stderr := runIPRequest(t, request, http.StatusOK, body, args...)
		if status != 0 || stderr != "" {
			t.Errorf("exit %d, stderr %q", status, stderr)
		}
		requireTable(t, stdout, rows)
	})
	t.Run("json", func(t *testing.T) {
		status, stdout, stderr := runIPRequest(t, request, http.StatusOK, body, append(args, "--json")...)
		if status != 0 || stdout != body || stderr != "" {
			t.Errorf("exit %d, stdout %q, stderr %q", status, stdout, stderr)
		}
	})
}

func runIPRequest(t *testing.T, want recordedRequest, status int, response string, args ...string) (int, string, string) {
	t.Helper()
	server, request := serveResponse(t, status, response)
	const token = "test-admin-token"
	want.auth = "Bearer " + token
	want.accept = "application/json"
	code, stdout, stderr := runCommand(Env{}, append([]string{"--server", server, "--token", token, "ip"}, args...)...)
	if got := request(); got != want {
		t.Errorf("request = %+v, want %+v", got, want)
	}
	return code, stdout, stderr
}
