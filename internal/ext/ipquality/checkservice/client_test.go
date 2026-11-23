package checkservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientCheckSuccess(t *testing.T) {
	tests := []struct {
		ip       string
		rawQuery string
	}{
		{ip: "8.8.8.8", rawQuery: "ip=8.8.8.8"},
		{ip: "2001:db8::1", rawQuery: "ip=2001%3Adb8%3A%3A1"},
	}
	for _, tt := range tests {
		t.Run(tt.ip, func(t *testing.T) {
			raw := readSample(t, "check_ip_8.8.8.8")
			if tt.ip != "8.8.8.8" {
				raw = []byte(strings.Replace(string(raw), `"ip":"8.8.8.8"`, `"ip":"`+tt.ip+`"`, 1))
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/api/check" || r.URL.RawQuery != tt.rawQuery {
					t.Errorf("request = %s %s; want GET /api/check?%s", r.Method, r.URL.RequestURI(), tt.rawQuery)
				}
				w.Write(raw)
			}))
			defer server.Close()

			client := New(server.URL+"/api/?include=risk", time.Second, server.Client())
			resp, gotRaw, err := client.Check(t.Context(), netip.MustParseAddr(tt.ip))
			if err != nil {
				t.Fatal(err)
			}
			if resp.Schema != "v2" || !resp.OK || !resp.Complete || resp.IP != tt.ip {
				t.Errorf("schema=%q, ok=%t, complete=%t, ip=%q", resp.Schema, resp.OK, resp.Complete, resp.IP)
			}
			if !slices.Equal(resp.Requested, []string{"ipsuper", "ippure", "net_coffee"}) {
				t.Errorf("requested = %v", resp.Requested)
			}
			if got := resp.Sources["ippure"].Data; len(got) == 0 || !json.Valid(got) || got[0] != '{' {
				t.Errorf("ippure data = %s; want a raw JSON object", got)
			}
			if string(gotRaw) != string(raw) {
				t.Error("returned raw response differs from the response body")
			}
		})
	}
}

func TestClientCheckTolerantResponses(t *testing.T) {
	tests := []struct {
		name  string
		ip    string
		body  string
		check func(*testing.T, Response, json.RawMessage)
	}{
		{
			name: "source error object",
			ip:   "1.162.12.90",
			body: string(readSample(t, "check_error_object")),
			check: func(t *testing.T, resp Response, raw json.RawMessage) {
				const wantError = "UPSTREAM_INVALID_RESPONSE"
				if source := resp.Sources["ippure"]; source.OK || source.Error != wantError {
					t.Errorf("decoded ippure ok=%t, error=%q; want false, %q", source.OK, source.Error, wantError)
				}
				result := Map(resp, raw)
				if result.Status != "ok" || result.Score == nil || *result.Score != 99 {
					t.Errorf("mapped status=%q, score=%v; want ok, 99", result.Status, result.Score)
				}
				if risk, trust := result.Summary.Risk, result.Summary.Trust; risk == nil || *risk != 1 || trust == nil || *trust != 99 {
					t.Errorf("mapped summary = %+v; want risk 1 and trust 99", result.Summary)
				}
				if result.Usage == nil || *result.Usage != "residential" || result.SourceCount != 2 {
					t.Errorf("mapped usage=%v, source count=%d; want residential, 2", result.Usage, result.SourceCount)
				}
				index := slices.IndexFunc(result.Sources, func(source SourceStatus) bool { return source.Source == "ippure" })
				if index == -1 || result.Sources[index].Error != wantError {
					t.Errorf("mapped sources = %+v; want ippure error %q", result.Sources, wantError)
				}
			},
		},
		{
			name: "wrong summary field type",
			ip:   "8.8.8.8",
			body: `{"ok":true,"summary":{"risk":"79"}}`,
			check: func(t *testing.T, resp Response, _ json.RawMessage) {
				if resp.Summary.Risk != nil {
					t.Errorf("risk = %v; want nil", *resp.Summary.Risk)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.RequestURI() != "/check?ip="+tt.ip {
					t.Errorf("request = %s %s; want GET /check?ip=%s", r.Method, r.URL.RequestURI(), tt.ip)
				}
				fmt.Fprint(w, tt.body)
			}))
			defer server.Close()

			client := New(server.URL, time.Second, server.Client())
			resp, raw, err := client.Check(t.Context(), netip.MustParseAddr(tt.ip))
			if err != nil {
				t.Fatal(err)
			}
			if !resp.OK || resp.Complete || string(raw) != tt.body {
				t.Errorf("ok=%t, complete=%t, raw matches=%t; want true, false, true", resp.OK, resp.Complete, string(raw) == tt.body)
			}
			tt.check(t, resp, raw)
		})
	}
}

func TestClientCheckErrors(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		want    string
		wantErr error
	}{
		{name: "HTTP error", status: http.StatusBadGateway, body: `{"ok":true}`, want: "HTTP status 502"},
		{name: "redirect", status: http.StatusFound, body: `{"ok":true}`, want: "HTTP status 302"},
		{name: "malformed JSON", status: http.StatusOK, body: `{"ok":`, want: "decode GET /check"},
		{name: "trailing JSON", status: http.StatusOK, body: `{"ok":true} {}`, want: "decode GET /check"},
		{name: "top-level array", status: http.StatusOK, body: `[]`, want: "decode GET /check"},
		{name: "top-level string", status: http.StatusOK, body: `"x"`, want: "decode GET /check"},
		{name: "top-level null", status: http.StatusOK, body: `null`, want: "decode GET /check"},
		{name: "wrong summary type", status: http.StatusOK, body: `{"ok":true,"summary":"x"}`, want: "decode GET /check"},
		{name: "summary array", status: http.StatusOK, body: `{"ok":true,"summary":[1]}`, want: "decode GET /check"},
		{name: "ok false", status: http.StatusOK, body: string(readSample(t, "check_not_ok")), wantErr: ErrNotOK},
		{name: "ok missing", status: http.StatusOK, body: `{}`, wantErr: ErrNotOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var hits atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				if r.URL.Path != "/check" {
					t.Errorf("unexpected path %q", r.URL.Path)
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Location", "/redirected")
				w.WriteHeader(tt.status)
				fmt.Fprint(w, tt.body)
			}))
			defer server.Close()

			client := New(server.URL, time.Second, nil)
			client.SetRetrySleep(noWait)
			resp, raw, err := client.Check(t.Context(), netip.MustParseAddr("8.8.8.8"))
			if err == nil || !strings.Contains(err.Error(), tt.want) || errors.Is(err, ErrNotOK) != (tt.wantErr == ErrNotOK) {
				t.Fatalf("Check() error = %v; want %q, sentinel %v", err, tt.want, tt.wantErr)
			}
			if tt.wantErr == ErrNotOK && (resp.OK || string(raw) != tt.body) {
				t.Error("service rejection did not preserve the decoded and original response")
			}
			wantHits, suffix := int32(1), "(after 1 attempt)"
			if tt.status == http.StatusBadGateway {
				wantHits, suffix = 3, "(after 3 attempts)"
			}
			if hits.Load() != wantHits || !strings.HasSuffix(err.Error(), suffix) {
				t.Errorf("hits = %d, error = %v; want %d hits and suffix %q", hits.Load(), err, wantHits, suffix)
			}
		})
	}
}

func TestClientCheckTimeout(t *testing.T) {
	tests := []struct {
		name         string
		flushHeaders bool
	}{
		{name: "waiting for headers"},
		{name: "reading response body", flushHeaders: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var hits atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				if tt.flushHeaders {
					fmt.Fprint(w, `{"ok":`)
					w.(http.Flusher).Flush()
				}
				<-r.Context().Done()
			}))
			defer server.Close()

			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			client := New(server.URL, time.Second, server.Client())
			client.SetConfig(server.URL, 100*time.Millisecond)
			client.SetRetrySleep(noWait)
			_, _, err := client.Check(ctx, netip.MustParseAddr("8.8.8.8"))
			if !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
				t.Fatalf("Check() error = %v, parent context error = %v; want a client timeout", err, ctx.Err())
			}
			if tt.flushHeaders && !strings.Contains(err.Error(), "read GET /check") {
				t.Errorf("timeout error = %v; want a body read failure", err)
			}
			if hits.Load() != 3 || !strings.HasSuffix(err.Error(), "(after 3 attempts)") {
				t.Errorf("hits = %d, error = %v; want 3 attempts", hits.Load(), err)
			}
		})
	}
}

func TestClientCheckTransportError(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		conn.Close()
	}))
	defer server.Close()

	client := New(server.URL, time.Second, server.Client())
	client.SetRetrySleep(noWait)
	if _, _, err := client.Check(t.Context(), netip.MustParseAddr("8.8.8.8")); !errors.Is(err, io.EOF) ||
		!strings.HasSuffix(err.Error(), "(after 3 attempts)") || hits.Load() != 3 {
		t.Fatalf("Check() error = %v, hits = %d; want a transport error after 3 attempts", err, hits.Load())
	}
}

func TestClientCheckRetriesTransientStatus(t *testing.T) {
	for _, status := range []int{http.StatusServiceUnavailable, http.StatusTooManyRequests, http.StatusBadGateway, http.StatusGatewayTimeout} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			server := checkSequence(t, []int{status, status, http.StatusOK}, "")
			client := New(server.URL, time.Second, server.Client())
			waits := recordRetryWaits(client, 1.0)
			resp, _, err := client.Check(t.Context(), netip.MustParseAddr("8.8.8.8"))
			if err != nil || !resp.OK {
				t.Fatalf("Check() = %+v, %v; want success", resp, err)
			}
			want := []time.Duration{2 * time.Second, 5 * time.Second}
			if !slices.Equal(*waits, want) {
				t.Errorf("waits = %v; want %v", *waits, want)
			}
		})
	}
}

func TestClientCheckRetryJitter(t *testing.T) {
	for _, tt := range []struct {
		jitter float64
		waits  []time.Duration
	}{
		{0.8, []time.Duration{1600 * time.Millisecond, 4 * time.Second}},
		{1.2, []time.Duration{2400 * time.Millisecond, 6 * time.Second}},
	} {
		t.Run(fmt.Sprint(tt.jitter), func(t *testing.T) {
			server := checkSequence(t, []int{503, 503, 200}, "")
			client := New(server.URL, time.Second, server.Client())
			waits := recordRetryWaits(client, tt.jitter)
			if _, _, err := client.Check(t.Context(), netip.MustParseAddr("8.8.8.8")); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(*waits, tt.waits) {
				t.Errorf("waits = %v; want %v", *waits, tt.waits)
			}
		})
	}

	client := New("", 0, nil)
	for range 10000 {
		if got := client.jitter(); !(got >= 0.8 && got <= 1.2) {
			t.Fatalf("default jitter = %v; want a value in [0.8, 1.2]", got)
		}
	}
}

func TestClientCheckRetryExhausted(t *testing.T) {
	for _, tt := range []struct {
		name, body, suffix string
	}{
		{"body", "error code: 1102", ": error code: 1102"},
		{"sanitized and limited", " \terror\x00code:\n" + strings.Repeat("x", 50) + "discarded", ": error code: " + strings.Repeat("x", 50)},
		{"empty after sanitizing", "\x00\r\n\t ", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var hits atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
				w.WriteHeader(http.StatusServiceUnavailable)
				io.WriteString(w, tt.body)
			}))
			defer server.Close()
			client := New(server.URL, time.Second, server.Client())
			client.SetRetrySleep(noWait)
			_, _, err := client.Check(t.Context(), netip.MustParseAddr("8.8.8.8"))
			want := "GET /check: HTTP status 503" + tt.suffix + " (after 3 attempts)"
			if err == nil || err.Error() != want || hits.Load() != 3 {
				t.Errorf("error = %v, hits = %d; want %q and 3 hits", err, hits.Load(), want)
			}
		})
	}
}

func TestClientCheckRetryAfter(t *testing.T) {
	for _, tt := range []struct {
		status int
		header string
		wait   time.Duration
	}{
		{503, "10", 10 * time.Second},
		{503, "120", 30 * time.Second},
		{429, "10", 10 * time.Second},
		{429, "1", 2 * time.Second},
		{503, "1", 2 * time.Second},
		{502, "10", 2 * time.Second},
		{504, "10", 2 * time.Second},
		{503, "999999999999999999999", 30 * time.Second},
		{503, "-10", 2 * time.Second},
		{503, "Wed, 21 Oct 2015 07:28:00 GMT", 2 * time.Second},
	} {
		t.Run(fmt.Sprintf("%d/%s", tt.status, tt.header), func(t *testing.T) {
			server := checkSequence(t, []int{tt.status, http.StatusOK}, tt.header)
			client := New(server.URL, time.Second, server.Client())
			waits := recordRetryWaits(client, 1.0)
			if _, _, err := client.Check(t.Context(), netip.MustParseAddr("8.8.8.8")); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(*waits, []time.Duration{tt.wait}) {
				t.Errorf("waits = %v; want [%v]", *waits, tt.wait)
			}
		})
	}
}

func TestClientCheckNoRetry(t *testing.T) {
	for _, tt := range []struct {
		name, body, message string
		status              int
		shortBody           bool
		cause               error
	}{
		{name: "bad request", status: 400, message: "HTTP status 400"},
		{name: "internal server error", status: 500, message: "HTTP status 500"},
		{name: "decode error", status: 200, body: `{"ok":`, message: "decode GET /check"},
		{name: "ok false", status: 200, body: `{"ok":false}`, message: ErrNotOK.Error(), cause: ErrNotOK},
		{name: "body read error", status: 200, body: `{"ok":`, shortBody: true, message: "read GET /check", cause: io.ErrUnexpectedEOF},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var hits atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
				if tt.shortBody {
					w.Header().Set("Content-Length", "100")
				}
				w.WriteHeader(tt.status)
				io.WriteString(w, tt.body)
			}))
			defer server.Close()
			client := New(server.URL, time.Second, server.Client())
			waits := recordRetryWaits(client, 1.0)
			resp, raw, err := client.Check(t.Context(), netip.MustParseAddr("8.8.8.8"))
			if err == nil || !strings.Contains(err.Error(), tt.message) || !strings.HasSuffix(err.Error(), "(after 1 attempt)") ||
				(tt.cause != nil && !errors.Is(err, tt.cause)) || hits.Load() != 1 || len(*waits) != 0 {
				t.Fatalf("error = %v, hits = %d, waits = %v; want %q after one attempt without waiting", err, hits.Load(), *waits, tt.message)
			}
			if tt.cause == ErrNotOK && (resp.OK || string(raw) != tt.body) {
				t.Errorf("response = %+v, raw = %q; want a decoded rejection and its raw body", resp, raw)
			}
		})
	}
}

func TestClientCheckRetryCanceled(t *testing.T) {
	t.Run("backoff", func(t *testing.T) {
		server := checkSequence(t, []int{http.StatusServiceUnavailable}, "")
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		client := New(server.URL, time.Second, server.Client())
		client.jitter = func() float64 { return 1.0 }
		client.SetRetrySleep(func(ctx context.Context, delay time.Duration) error {
			cancel()
			return sleepWithContext(ctx, delay)
		})
		started := time.Now()
		_, _, err := client.Check(ctx, netip.MustParseAddr("8.8.8.8"))
		if !errors.Is(err, context.Canceled) || !strings.HasSuffix(err.Error(), "(after 1 attempt)") || time.Since(started) >= time.Second {
			t.Errorf("Check() took %v and returned %v; want immediate cancellation after one attempt", time.Since(started), err)
		}
	})

	for _, phase := range []string{"headers", "body"} {
		t.Run(phase, func(t *testing.T) {
			var hits atomic.Int32
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				if phase == "body" {
					io.WriteString(w, `{"ok":`)
					w.(http.Flusher).Flush()
				} else {
					cancel()
				}
				<-r.Context().Done()
			}))
			defer server.Close()
			httpClient := *server.Client()
			if phase == "body" {
				transport := httpClient.Transport
				httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
					resp, err := transport.RoundTrip(req)
					if err == nil {
						resp.Body = cancelOnBodyRead{resp.Body, cancel}
					}
					return resp, err
				})
			}
			client := New(server.URL, time.Second, &httpClient)
			waits := recordRetryWaits(client, 1.0)
			_, _, err := client.Check(ctx, netip.MustParseAddr("8.8.8.8"))
			if !errors.Is(err, context.Canceled) || !strings.HasSuffix(err.Error(), "(after 1 attempt)") || hits.Load() != 1 || len(*waits) != 0 {
				t.Errorf("error = %v, hits = %d, waits = %v; want cancellation after one attempt without waiting", err, hits.Load(), *waits)
			}
		})
	}
}

func TestClientHealth(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		body      string
		wantError string
	}{
		{name: "healthy", status: http.StatusOK, body: string(readSample(t, "health"))},
		{name: "HTTP error", status: http.StatusServiceUnavailable, body: `{"ok":true}`, wantError: "HTTP status 503"},
		{name: "ok false", status: http.StatusOK, body: `{"ok":false}`, wantError: ErrNotOK.Error()},
		{name: "ok missing", status: http.StatusOK, body: `{}`, wantError: ErrNotOK.Error()},
		{name: "ok null", status: http.StatusOK, body: `{"ok":null}`, wantError: ErrNotOK.Error()},
		{name: "ok string", status: http.StatusOK, body: `{"ok":"true"}`, wantError: "decode GET /health"},
		{name: "malformed JSON", status: http.StatusOK, body: `{"ok":`, wantError: "decode GET /health"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var hits atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.RequestURI() != "/api/health" {
					t.Errorf("request = %s %s; want GET /api/health", r.Method, r.URL.RequestURI())
				}
				hits.Add(1)
				w.WriteHeader(tt.status)
				fmt.Fprint(w, tt.body)
			}))
			defer server.Close()

			client := New(server.URL+"/old", time.Second, server.Client())
			client.SetConfig(server.URL+"/api/", time.Second)
			waits := recordRetryWaits(client, 1.0)
			result, err := client.Health(t.Context())
			if hits.Load() != 1 || len(*waits) != 0 {
				t.Errorf("Health() hits = %d, waits = %v; want one hit without waiting", hits.Load(), *waits)
			}
			if tt.wantError != "" {
				if result.OK || err == nil || !strings.Contains(err.Error(), tt.wantError) {
					t.Fatalf("Health() = %+v, %v; want unhealthy with error %q", result, err, tt.wantError)
				}
				return
			}
			if err != nil || !result.OK || result.Schema != "v2" || !result.Proxy || result.Colo != "EWR" ||
				!slices.Equal(result.Endpoints, []string{"/ippure", "/net-coffee", "/ipsuper", "/check"}) {
				t.Errorf("Health() = %+v, %v; want decoded healthy response", result, err)
			}
		})
	}
}
