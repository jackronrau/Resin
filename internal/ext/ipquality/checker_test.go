package ipquality

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/Resinat/Resin/internal/ext/extconfig"
	"github.com/Resinat/Resin/internal/ext/ipquality/scoring"
	"github.com/Resinat/Resin/internal/ext/ipquality/source"
	"github.com/Resinat/Resin/internal/ext/ipquality/store"
	"github.com/Resinat/Resin/internal/node"
)

var changedIP = netip.MustParseAddr("192.0.2.99")

func TestEgressMismatchDiscarded(t *testing.T) {
	view := &fakeView{}
	hash := node.Hash{1}
	view.put(hash, testIP, true, true)
	probes := make(chan node.Hash, 1)
	var queries atomic.Int32
	s, records := newTestService(t, view, func(opts *Options) {
		opts.TriggerEgressProbe = func(hash node.Hash) { probes <- hash }
		opts.FetcherFactory = func(Node) source.Fetcher { return traceOnly(changedIP) }
		opts.Sources = []source.Source{
			fakeSource{name: extconfig.SourceProxycheck,
				query: func(context.Context, source.Fetcher, netip.Addr) (source.Result, error) {
					queries.Add(1)
					return source.Result{}, nil
				}},
		}
	})
	must(t, s.OnEgressIPChanged(hash, testIP))
	s.Start(context.Background())
	if got := await(t, probes); got != hash {
		t.Fatalf("probed node = %v, want %v", got, hash)
	}
	settled(t, s, 0)
	missing(t, records, testIP)
	if queries.Load() != 0 {
		t.Fatal("queried a provider before verifying egress")
	}
}

func TestEgressChangeDuringCheckDiscarded(t *testing.T) {
	for _, tc := range []struct {
		name          string
		traceChanges  bool
		reportChanges bool
	}{
		{name: "outbound changed before topology", traceChanges: true},
		{name: "topology no longer reports the chosen node", reportChanges: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			view := &fakeView{}
			hash := node.Hash{1}
			view.put(hash, testIP, true, true)
			view.put(node.Hash{2}, testIP, true, true)
			started, release := make(chan struct{}), make(chan struct{})
			siblingFinished := make(chan struct{})
			probes := make(chan node.Hash, 1)
			var traces atomic.Int32
			s, records := newTestService(t, view, func(opts *Options) {
				opts.TriggerEgressProbe = func(hash node.Hash) { probes <- hash }
				opts.FetcherFactory = func(n Node) source.Fetcher {
					return fetchFunc(func(_ context.Context, url string, _ http.Header) ([]byte, error) {
						if url != traceURL || n.Hash != hash {
							return nil, fmt.Errorf("unexpected fetch %s through %v", url, n.Hash)
						}
						if traces.Add(1) == 2 && tc.traceChanges {
							return traceBody(changedIP), nil
						}
						return traceBody(testIP), nil
					})
				}
				opts.Sources[0] = fakeSource{name: extconfig.SourceProxycheck,
					query: func(ctx context.Context, _ source.Fetcher, _ netip.Addr) (source.Result, error) {
						close(started)
						select {
						case <-release:
							return source.Result{RawRisk: new(75.0)}, nil
						case <-ctx.Done():
							return source.Result{}, ctx.Err()
						}
					},
				}
				opts.Sources[1] = fakeSource{name: extconfig.SourceScamalytics,
					query: func(context.Context, source.Fetcher, netip.Addr) (source.Result, error) {
						close(siblingFinished)
						return source.Result{RawRisk: new(55.0)}, nil
					},
				}
			})
			must(t, s.OnEgressIPChanged(hash, testIP))
			s.Start(context.Background())
			await(t, started)
			await(t, siblingFinished)
			if traces.Load() != 1 {
				t.Fatal("expected exactly one trace before starting the providers")
			}
			if tc.reportChanges {
				view.put(hash, changedIP, true, true)
			}
			close(release)
			if got := await(t, probes); got != hash {
				t.Fatalf("probed node = %v, want %v", got, hash)
			}
			settled(t, s, 0)
			missing(t, records, testIP)
			if traces.Load() != 2 {
				t.Fatalf("trace calls = %d, want 2", traces.Load())
			}
		})
	}
}

func TestPartialSourceFailureInsufficient(t *testing.T) {
	for _, tc := range []struct {
		name   string
		failed int
		status string
	}{
		{name: "one failure", failed: 1, status: store.StatusInsufficientSources},
		{name: "all failed", failed: 3, status: store.StatusFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			view := &fakeView{}
			hash := node.Hash{1}
			view.put(hash, testIP, true, true)
			s, records := newTestService(t, view, func(opts *Options) {
				for i := range tc.failed {
					name := opts.Sources[i].Name()
					opts.Sources[i] = staticSource(name, source.Result{}, errors.New("provider unavailable"))
				}
			})
			must(t, s.OnEgressIPChanged(hash, testIP))
			s.Start(context.Background())
			stats := settled(t, s, 1)
			got, err := records.Get(testIP.String())
			must(t, err)
			if got.Status != tc.status || got.Score != nil || got.SourceCount != 3-tc.failed ||
				stats.StatusCounts[tc.status] != 1 {
				t.Fatalf("record = %+v, stats = %+v", got, stats)
			}
			proxycheck := stats.Sources[extconfig.SourceProxycheck]
			if !proxycheck.Enabled || proxycheck.ConsecutiveFailures != 1 {
				t.Fatalf("proxycheck availability = %+v", proxycheck)
			}
		})
	}
}

func TestSourceResultsMappedToRisk(t *testing.T) {
	for _, tc := range []struct {
		name      string
		sfsSample string
		appears   bool
		frequency float64
	}{
		{name: "listed", sfsSample: "stopforumspam-listed.json", appears: true, frequency: 17},
		{name: "not listed", sfsSample: "stopforumspam-not-listed.json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			samples := map[string]string{
				"https://proxycheck.io/v2/192.0.2.42?vpn=1&asn=1&risk=1": "proxycheck-ok.json",
				"https://scamalytics.com/ip/192.0.2.42":                  "scamalytics.html",
				"https://api.stopforumspam.org/api?ip=192.0.2.42&json":   tc.sfsSample,
			}
			responses := make(map[string][]byte, len(samples)+1)
			responses[traceURL] = traceBody(testIP)
			for url, sample := range samples {
				body, err := os.ReadFile(filepath.Join("source", "testdata", sample))
				must(t, err)
				responses[url] = body
			}
			view := &fakeView{}
			hash := node.Hash{1}
			view.put(hash, testIP, true, true)
			s, records := newTestService(t, view, func(opts *Options) {
				opts.FetcherFactory = func(Node) source.Fetcher {
					return fetchFunc(func(_ context.Context, url string, _ http.Header) ([]byte, error) {
						if body, ok := responses[url]; ok {
							return body, nil
						}
						return nil, fmt.Errorf("no fixture for %s", url)
					})
				}
				opts.Sources = []source.Source{
					source.NewProxycheck(), source.NewScamalytics(), source.NewStopForumSpam(),
					staticSource(extconfig.SourceDNSBL, source.Result{BlacklistHits: new(2)}, nil),
				}
			})
			must(t, s.OnEgressIPChanged(hash, testIP))
			s.Start(context.Background())
			settled(t, s, 1)
			record, err := records.Get(testIP.String())
			must(t, err)
			want := map[string]float64{
				extconfig.SourceProxycheck:    scoring.ProxycheckRisk(0),
				extconfig.SourceScamalytics:   scoring.ScamalyticsRisk(94),
				extconfig.SourceStopForumSpam: scoring.StopForumSpamRisk(tc.appears, tc.frequency),
				extconfig.SourceDNSBL:         scoring.DNSBLRisk(2),
			}
			got := make(map[string]float64, len(record.RiskScores))
			for _, risk := range record.RiskScores {
				got[risk.Source] = risk.Value
			}
			if record.SourceCount != len(want) || !maps.Equal(got, want) {
				t.Fatalf("source_count = %d, risks = %v, want %v", record.SourceCount, got, want)
			}
		})
	}
}
