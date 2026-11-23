package ctl

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestCtlConfigGet(t *testing.T) {
	const body = "{\n  \"workers\": 4, \"hostname\": \"resin.example\", \"unset\": null, \"sources\": { \"dns\": { \"enabled\": true } }\n}\n"
	for _, tc := range []struct {
		name       string
		args       []string
		status     int
		stdout     string
		stderr     string
		tableLines []string
	}{
		{name: "table", tableLines: []string{"KEY VALUE", "hostname resin.example", `sources {"dns":{"enabled":true}}`, "unset -", "workers 4"}},
		{name: "raw", args: []string{"--json"}, stdout: body},
		{name: "one key", args: []string{"hostname"}, stdout: "resin.example\n"},
		{name: "dotted key", args: []string{"sources.dns.enabled"}, stdout: "true\n"},
		{name: "raw key", args: []string{"sources", "--json"}, stdout: `{ "dns": { "enabled": true } }`},
		{name: "raw string key", args: []string{"--json", "hostname"}, stdout: `"resin.example"`},
		{name: "unknown key", args: []string{"missing"}, status: 1, stderr: "error: unknown config key \"missing\"\n"},
		{name: "unknown dotted key", args: []string{"workers.extra"}, status: 1, stderr: "error: unknown config key \"workers.extra\"\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, request := serveResponse(t, http.StatusOK, body)
			args := append([]string{"--server", server, "config", "get"}, tc.args...)
			status, stdout, stderr := runCommand(Env{}, args...)
			if tc.tableLines != nil {
				requireTable(t, stdout, tc.tableLines)
			} else if stdout != tc.stdout {
				t.Errorf("stdout = %q, want %q", stdout, tc.stdout)
			}
			if status != tc.status || stderr != tc.stderr {
				t.Errorf("status %d, stderr %q, want status %d, stderr %q", status, stderr, tc.status, tc.stderr)
			}
			want := recordedRequest{method: http.MethodGet, path: configPath, accept: "application/json"}
			if got := request(); got != want {
				t.Errorf("request = %+v, want %+v", got, want)
			}
		})
	}
}

func TestCtlConfigSet(t *testing.T) {
	const response = `{"hostname":"resin.example","workers":6}`
	const expectedPatch = `{"workers":6,"enabled":false,"hostname":"resin.example","interval":"5m","allowlist":["127.0.0.1/32"],"sources":{"dns":{"enabled":true,"limit":1.5}},"number":9007199254740993,"string":"false","equation":"a=b"}`
	for _, tc := range []struct {
		name     string
		raw      bool
		httpCode int
		body     string
		exitCode int
		stderr   string
	}{
		{name: "table", httpCode: http.StatusOK, body: response},
		{name: "raw", raw: true, httpCode: http.StatusOK, body: response},
		{
			name: "invalid argument", httpCode: http.StatusBadRequest,
			body:     `{"error":{"code":"INVALID_ARGUMENT","message":"workers out of range"}}`,
			exitCode: 1, stderr: "error: INVALID_ARGUMENT: workers out of range\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, request := serveResponse(t, tc.httpCode, tc.body)
			args := []string{"--server", server, "--token", "t", "config", "set", "workers=6"}
			if tc.raw {
				args = append(args, "--json")
			}
			args = append(args, "enabled=false", "hostname=resin.example", "interval=5m",
				`allowlist=["127.0.0.1/32"]`, "sources.dns.enabled=true", "sources.dns.limit=1.5",
				"number=9007199254740993", `string="false"`, "equation=a=b")
			status, stdout, stderr := runCommand(Env{}, args...)
			if status != tc.exitCode || stderr != tc.stderr {
				t.Errorf("status %d, stderr %q, want status %d, stderr %q", status, stderr, tc.exitCode, tc.stderr)
			}
			switch {
			case tc.raw:
				if stdout != tc.body {
					t.Errorf("stdout = %q, want %q", stdout, tc.body)
				}
			case tc.exitCode == 0:
				requireTable(t, stdout, []string{"KEY VALUE", "hostname resin.example", "workers 6"})
			case stdout != "":
				t.Errorf("unexpected stdout %q", stdout)
			}

			got := request()
			requireJSONEqual(t, got.body, expectedPatch)
			got.body = ""
			want := recordedRequest{
				method: http.MethodPatch, path: configPath, auth: "Bearer t",
				accept: "application/json", contentType: "application/json",
			}
			if got != want {
				t.Errorf("request metadata = %+v, want %+v", got, want)
			}
		})
	}
}

func requireTable(t *testing.T, output string, want []string) {
	t.Helper()
	rows := strings.Split(strings.TrimSuffix(output, "\n"), "\n")
	for i, row := range rows {
		rows[i] = strings.Join(strings.Fields(row), " ")
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("table rows = %q, want %q", rows, want)
	}
}

func requireJSONEqual(t *testing.T, got, want string) {
	t.Helper()
	decode := func(raw string) any {
		t.Helper()
		d := json.NewDecoder(strings.NewReader(raw))
		d.UseNumber()
		var value any
		if !json.Valid([]byte(raw)) {
			t.Fatalf("invalid JSON %q", raw)
		}
		if err := d.Decode(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	if !reflect.DeepEqual(decode(got), decode(want)) {
		t.Errorf("JSON = %s, want %s", got, want)
	}
}
