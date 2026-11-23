package ctl

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestCtlAllCommands(t *testing.T) {
	const (
		token      = "all-commands-token"
		ipRoute    = "/api/v1/ext/ip-quality"
		ipItem     = ipRoute + "/192.0.2.12"
		portRoute  = "/api/v1/ext/pinned-ports"
		portItem   = portRoute + "/binding-1"
		configURL  = "/api/v1/ext/config"
		configJSON = `{"ipquality_service_url":"https://check.example","ipquality_service_timeout":"45s"}`
	)
	var mu sync.Mutex
	var requests []recordedRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
		}
		mu.Lock()
		requests = append(requests, recordedRequest{
			method: r.Method, path: r.URL.Path, query: r.URL.RawQuery,
			auth: r.Header.Get("Authorization"), body: string(body),
		})
		mu.Unlock()

		switch {
		case r.URL.Path == ipItem+"/actions/recheck":
			w.WriteHeader(http.StatusAccepted)
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == portRoute && r.Method == http.MethodGet:
			io.WriteString(w, `{"items":[{"id":"binding-1","port":4012}]}`)
		case r.URL.Path == portRoute || r.URL.Path == portRoute+"/batch":
			w.WriteHeader(http.StatusCreated)
			io.WriteString(w, `{"items":[],"id":"binding-1","port":4012}`)
		case r.URL.Path == portRoute+"/export":
			io.WriteString(w, "proxy.example.com:4012:Work:proxy-token\n")
		case r.URL.Path == configURL:
			io.WriteString(w, configJSON)
		default:
			io.WriteString(w, `{}`)
		}
	}))
	defer server.Close()

	portLookup := recordedRequest{method: http.MethodGet, path: portRoute, query: "limit=100000"}
	for _, tc := range []struct {
		args []string
		want []recordedRequest
	}{
		{[]string{"ip", "list", "--min-score", "80", "--usage", "residential,mobile", "--native", "--country", "us", "--sort", "score", "--order", "desc", "--limit", "10"},
			[]recordedRequest{{method: http.MethodGet, path: ipRoute, query: "country=us&limit=10&min_score=80&native=true&sort_by=score&sort_order=desc&usage=residential%2Cmobile"}}},
		{[]string{"ip", "show", "192.0.2.12"}, []recordedRequest{{method: http.MethodGet, path: ipItem}}},
		{[]string{"ip", "recheck", "192.0.2.12"}, []recordedRequest{{method: http.MethodPost, path: ipItem + "/actions/recheck"}}},
		{[]string{"ip", "stats"}, []recordedRequest{{method: http.MethodGet, path: ipRoute + "/stats"}}},
		{[]string{"port", "list", "--status", "active", "--limit", "5"},
			[]recordedRequest{{method: http.MethodGet, path: portRoute, query: "limit=5&status=active"}}},
		{[]string{"port", "create", "--ip", "192.0.2.12", "--label", "Work"},
			[]recordedRequest{{method: http.MethodPost, path: portRoute, body: `{"ip":"192.0.2.12","label":"Work","force_shared":false}`}}},
		{[]string{"port", "batch", "--count", "2", "--country", "us"},
			[]recordedRequest{{method: http.MethodPost, path: portRoute + "/batch", body: `{"count":2,"country":"us"}`}}},
		{[]string{"port", "show", "binding-1"}, []recordedRequest{{method: http.MethodGet, path: portItem}}},
		{[]string{"port", "delete", "binding-1", "--yes"}, []recordedRequest{{method: http.MethodDelete, path: portItem}}},
		{[]string{"port", "enable", "binding-1"}, []recordedRequest{{method: http.MethodPatch, path: portItem, body: `{"enabled":true}`}}},
		{[]string{"port", "disable", "binding-1"}, []recordedRequest{{method: http.MethodPatch, path: portItem, body: `{"enabled":false}`}}},
		{[]string{"port", "label", "binding-1", "Work"}, []recordedRequest{{method: http.MethodPatch, path: portItem, body: `{"label":"Work"}`}}},
		{[]string{"port", "recommend", "4012", "--limit", "3"},
			[]recordedRequest{portLookup, {method: http.MethodGet, path: portItem + "/recommendations", query: "limit=3"}}},
		{[]string{"port", "switch", "4012", "--to", "192.0.2.13"},
			[]recordedRequest{portLookup, {method: http.MethodPost, path: portItem + "/actions/switch", body: `{"to_ip":"192.0.2.13"}`}}},
		{[]string{"port", "export", "--ids", "binding-1"},
			[]recordedRequest{{method: http.MethodGet, path: portRoute + "/export", query: "format=bitbrowser&ids=binding-1"}}},
		{[]string{"config", "get", "ipquality_service_url"}, []recordedRequest{{method: http.MethodGet, path: configURL}}},
		{[]string{"config", "set", "ipquality_service_timeout=45s"},
			[]recordedRequest{{method: http.MethodPatch, path: configURL, body: `{"ipquality_service_timeout":"45s"}`}}},
		{[]string{"config", "set", "ipquality_failed_retry_interval=30m"},
			[]recordedRequest{{method: http.MethodPatch, path: configURL, body: `{"ipquality_failed_retry_interval":"30m"}`}}},
	} {
		t.Run(strings.Join(tc.args[:2], "/"), func(t *testing.T) {
			args := append([]string{"--server", server.URL, "--token", token}, tc.args...)
			exit, stdout, stderr := runCommand(Env{HTTPClient: server.Client()}, args...)
			if exit != 0 || strings.Contains(stderr, "not implemented") {
				t.Errorf("exit = %d, stdout = %q, stderr = %q, want exit 0 without a stub message", exit, stdout, stderr)
			}

			mu.Lock()
			got := requests
			requests = nil
			mu.Unlock()
			if len(got) != len(tc.want) {
				t.Fatalf("received %d requests, want %d: %+v", len(got), len(tc.want), got)
			}
			for i, want := range tc.want {
				request := got[i]
				want.auth = "Bearer " + token
				if want.body != "" {
					requireJSONEqual(t, request.body, want.body)
					request.body, want.body = "", ""
				}
				if request != want {
					t.Errorf("request %d = %+v, want %+v", i+1, request, want)
				}
			}
		})
	}
}
