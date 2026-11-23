package checkservice

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func noWait(ctx context.Context, _ time.Duration) error { return ctx.Err() }

func recordRetryWaits(client *Client, jitter float64) *[]time.Duration {
	var waits []time.Duration
	client.jitter = func() float64 { return jitter }
	client.SetRetrySleep(func(ctx context.Context, delay time.Duration) error {
		waits = append(waits, delay)
		return ctx.Err()
	})
	return &waits
}

func checkSequence(t *testing.T, statuses []int, retryAfter string) *httptest.Server {
	t.Helper()
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		index := int(hits.Add(1)) - 1
		if index >= len(statuses) {
			t.Errorf("unexpected request %d", index+1)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		status := statuses[index]
		w.Header().Set("Retry-After", retryAfter)
		w.WriteHeader(status)
		if status == http.StatusOK {
			io.WriteString(w, `{"ok":true}`)
		}
	}))
	t.Cleanup(func() {
		server.Close()
		if got := int(hits.Load()); got != len(statuses) {
			t.Errorf("hits = %d; want %d", got, len(statuses))
		}
	})
	return server
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

type cancelOnBodyRead struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (body cancelOnBodyRead) Read(buf []byte) (int, error) {
	n, err := body.ReadCloser.Read(buf)
	body.cancel()
	return n, err
}
