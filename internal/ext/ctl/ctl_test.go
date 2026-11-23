package ctl

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const unauthorizedHint = "hint: set --token or RESIN_ADMIN_TOKEN to the Resin admin token"

type recordedRequest struct {
	method, path, query, body, auth, accept, contentType string
}

func serveResponse(t *testing.T, status int, body string) (string, func() recordedRequest) {
	t.Helper()
	var mu sync.Mutex
	var requests []recordedRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
		}
		mu.Lock()
		requests = append(requests, recordedRequest{
			method:      r.Method,
			path:        r.URL.Path,
			query:       r.URL.RawQuery,
			body:        string(data),
			auth:        r.Header.Get("Authorization"),
			accept:      r.Header.Get("Accept"),
			contentType: r.Header.Get("Content-Type"),
		})
		mu.Unlock()
		w.Header().Set("X-Test-Response", "true")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	return server.URL, func() recordedRequest {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		if len(requests) != 1 {
			t.Fatalf("received %d requests, want 1", len(requests))
		}
		return requests[0]
	}
}

func runCommand(env Env, args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	env.Stdout, env.Stderr = &stdout, &stderr
	status := Run(context.Background(), args, env)
	return status, stdout.String(), stderr.String()
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestCtlCoreDefaults(t *testing.T) {
	env := Env{HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if got := r.URL.String(); got != "http://127.0.0.1:2260/api/v1/ext/config" {
			t.Errorf("request URL = %q", got)
		}
		if got := r.Header.Get("Authorization"); got != "" {
			t.Errorf("unexpected Authorization: %q", got)
		}
		deadline, ok := r.Context().Deadline()
		if left := time.Until(deadline); !ok || left < 29*time.Second || left > 30*time.Second {
			t.Errorf("remaining default timeout = %v, want about 30s", left)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})}}
	status, stdout, stderr := runCommand(env, "config", "get", "--json")
	if status != 0 || stdout != "{}" || stderr != "" {
		t.Fatalf("status %d, stdout %q, stderr %q", status, stdout, stderr)
	}
}

func TestCtlCoreAuthHeader(t *testing.T) {
	server, request := serveResponse(t, http.StatusOK, "{}")
	env := Env{Getenv: func(string) string { return "from-env" }}
	status, _, stderr := runCommand(env, "--server", server+"/", "--token", "explicit", "config", "get")
	if status != 0 || stderr != "" {
		t.Fatalf("status %d, stderr %q", status, stderr)
	}
	want := recordedRequest{method: http.MethodGet, path: configPath, auth: "Bearer explicit", accept: "application/json"}
	if got := request(); got != want {
		t.Errorf("request = %+v, want %+v", got, want)
	}
}

func TestCtlCoreTokenEnv(t *testing.T) {
	for _, tc := range []struct {
		name  string
		flags []string
		auth  string
	}{
		{name: "fallback", auth: "Bearer from-env"},
		{name: "empty override", flags: []string{"--token="}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, request := serveResponse(t, http.StatusOK, "{}")
			env := Env{Getenv: func(key string) string {
				if key != "RESIN_ADMIN_TOKEN" {
					t.Errorf("looked up environment key %q", key)
				}
				return "from-env"
			}}
			args := append(append([]string{"--server", server}, tc.flags...), "config", "get")
			status, _, stderr := runCommand(env, args...)
			if status != 0 || stderr != "" {
				t.Fatalf("status %d, stderr %q", status, stderr)
			}
			if got := request().auth; got != tc.auth {
				t.Errorf("Authorization = %q, want %q", got, tc.auth)
			}
		})
	}
}

func TestCtlCoreTimeout(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer server.Close()
	defer close(release)
	status, stdout, stderr := runCommand(Env{}, "--server", server.URL, "--timeout=200ms", "config", "get")
	if status != 1 || stdout != "" || !strings.Contains(stderr, "deadline exceeded") || !strings.Contains(stderr, server.URL) {
		t.Fatalf("status %d, stdout %q, stderr %q", status, stdout, stderr)
	}
}

func TestCtlCoreErrorEnvelope(t *testing.T) {
	server, _ := serveResponse(t, http.StatusBadRequest, `{"error":{"code":"INVALID_ARGUMENT","message":"invalid setting"}}`)
	status, stdout, stderr := runCommand(Env{}, "--server", server, "config", "get", "--json")
	if status != 1 || stdout != "" || stderr != "error: INVALID_ARGUMENT: invalid setting\n" {
		t.Fatalf("status %d, stdout %q, stderr %q", status, stdout, stderr)
	}
}

func TestCtlCoreUnauthorizedHint(t *testing.T) {
	server, _ := serveResponse(t, http.StatusUnauthorized, `{"error":{"code":"UNAUTHORIZED","message":"invalid token"}}`)
	status, stdout, stderr := runCommand(Env{}, "--server", server, "config", "get")
	if status != 1 || stdout != "" || stderr != "error: UNAUTHORIZED: invalid token\n"+unauthorizedHint+"\n" {
		t.Fatalf("status %d, stdout %q, stderr %q", status, stdout, stderr)
	}
}

func TestCtlCoreHTTPFallback(t *testing.T) {
	const body = "  upstream unavailable\n"
	server, request := serveResponse(t, http.StatusBadGateway, body)
	client := newClient(context.Background(), server, "t", defaultTimeout, nil)
	status, headers, raw, err := client.Do(http.MethodGet, configPath, url.Values{"filter": {"x y", "z"}}, nil)
	if status != http.StatusBadGateway || headers.Get("X-Test-Response") != "true" || string(raw) != body {
		t.Errorf("status %d, headers %v, body %q", status, headers, raw)
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != status || apiErr.Code != "HTTP 502" || apiErr.Message != "upstream unavailable" {
		t.Fatalf("error = %#v, want HTTP 502 with trimmed message", err)
	}
	if got := request().query; got != "filter=x+y&filter=z" {
		t.Errorf("raw query = %q", got)
	}
	var stderr bytes.Buffer
	if code := reportError(&stderr, err); code != 1 || stderr.String() != "error: HTTP 502: upstream unavailable\n" {
		t.Errorf("status %d, stderr %q", code, stderr.String())
	}
}

func TestCtlCoreUsageExit(t *testing.T) {
	noRequests := Env{HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected request: %s %s", r.Method, r.URL)
		return nil, nil
	})}}
	for _, args := range [][]string{
		nil, {"unknown"}, {"config"}, {"config", "unknown"}, {"config", "get", "--unknown"},
		{"config", "get", "a", "b"}, {"config", "set"}, {"config", "set", "missing-value"},
	} {
		status, stdout, stderr := runCommand(noRequests, args...)
		if status != 2 || stdout != "" || !strings.Contains(stderr, "Usage:") {
			t.Errorf("args %v: status %d, stdout %q, stderr %q", args, status, stdout, stderr)
		}
	}
	for _, group := range []string{"ip", "port"} {
		status, stdout, stderr := runCommand(noRequests, group, "list")
		if status != 2 || stdout != "" || stderr != "not implemented\n" {
			t.Errorf("%s: status %d, stdout %q, stderr %q", group, status, stdout, stderr)
		}
	}
	for _, args := range [][]string{{"help"}, {"-h"}, {"config", "get", "-h"}} {
		status, stdout, stderr := runCommand(noRequests, args...)
		if status != 0 || !strings.Contains(stdout, "Usage:") || stderr != "" {
			t.Errorf("args %v: status %d, stdout %q, stderr %q", args, status, stdout, stderr)
		}
	}
}

func TestCtlCoreRawJSONNoNewline(t *testing.T) {
	const body = ` { "number": 1 } `
	server, _ := serveResponse(t, http.StatusOK, body)
	status, stdout, stderr := runCommand(Env{}, "--server", server, "config", "get", "--json")
	if status != 0 || stdout != body || stderr != "" {
		t.Fatalf("status %d, stdout %q, stderr %q", status, stdout, stderr)
	}
}

func TestCtlCoreInterspersedFlags(t *testing.T) {
	flags := flag.NewFlagSet("test", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	number := flags.Int("number", 0, "")
	label := flags.String("label", "", "")
	enabled := flags.Bool("enabled", false, "")
	jsonOutput := flags.Bool("json", true, "")
	args := []string{"--number", "-4", "first", "--enabled", "second", "--label=some text", "--json=false", "-", "--", "--number", "5"}
	if err := parseInterspersed(flags, args); err != nil {
		t.Fatal(err)
	}
	if *number != -4 || *label != "some text" || !*enabled || *jsonOutput {
		t.Errorf("number %d, label %q, enabled %t, json %t", *number, *label, *enabled, *jsonOutput)
	}
	if want := []string{"first", "second", "-", "--number", "5"}; !slices.Equal(flags.Args(), want) {
		t.Errorf("positionals = %q, want %q", flags.Args(), want)
	}
	if err := parseInterspersed(flags, []string{"first", "--label"}); err == nil {
		t.Error("missing flag value succeeded")
	}
}
