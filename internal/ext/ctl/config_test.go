package ctl

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestCtlConfigGet(t *testing.T) {
	const body = `{
  "ipquality_workers": 4, "ipquality_service_url": "https://check.example",
  "ipquality_service_timeout": "30s", "ipquality_failed_retry_interval": "15m0s",
  "metadata": { "display": { "label": "Resin" } }, "unset": null
}
`
	for _, tc := range []struct {
		name       string
		args       []string
		status     int
		stdout     string
		stderr     string
		tableLines []string
	}{
		{name: "table", tableLines: []string{"KEY VALUE", "ipquality_failed_retry_interval 15m0s", "ipquality_service_timeout 30s", "ipquality_service_url https://check.example", "ipquality_workers 4", `metadata {"display":{"label":"Resin"}}`, "unset -"}},
		{name: "raw", args: []string{"--json"}, stdout: body},
		{name: "one key", args: []string{"ipquality_service_url"}, stdout: "https://check.example\n"},
		{name: "failed retry interval", args: []string{"ipquality_failed_retry_interval"}, stdout: "15m0s\n"},
		{name: "dotted key", args: []string{"metadata.display.label"}, stdout: "Resin\n"},
		{name: "raw key", args: []string{"metadata", "--json"}, stdout: `{ "display": { "label": "Resin" } }`},
		{name: "raw string key", args: []string{"--json", "ipquality_service_timeout"}, stdout: `"30s"`},
		{name: "unknown key", args: []string{"missing"}, status: 1, stderr: "error: unknown config key \"missing\"\n"},
		{name: "unknown dotted key", args: []string{"ipquality_workers.extra"}, status: 1, stderr: "error: unknown config key \"ipquality_workers.extra\"\n"},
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
	const response = `{"ipquality_service_timeout":"45s","ipquality_workers":6}`
	const expectedPatch = `{"ipquality_workers":6,"ipquality_service_timeout":"45s","pinport_exclude_from_pool":false,"ipquality_service_url":"https://check.example","pinport_client_allowlist":["127.0.0.1/32"],"metadata":{"display":{"label":"Resin","scale":1.5}},"number":9007199254740993,"string":"false","equation":"a=b"}`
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
			args := []string{"--server", server, "--token", "t", "config", "set", "ipquality_workers=6"}
			if tc.raw {
				args = append(args, "--json")
			}
			args = append(args, "ipquality_service_timeout=45s", "ipquality_service_url=https://check.example", "pinport_exclude_from_pool=false",
				`pinport_client_allowlist=["127.0.0.1/32"]`, "metadata.display.label=Resin", "metadata.display.scale=1.5",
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
				requireTable(t, stdout, []string{"KEY VALUE", "ipquality_service_timeout 45s", "ipquality_workers 6"})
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
