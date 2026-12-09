package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Resinat/Resin/internal/config"
	"github.com/Resinat/Resin/internal/netutil"
	"github.com/Resinat/Resin/internal/node"
	"github.com/Resinat/Resin/internal/outbound"
	"github.com/Resinat/Resin/internal/probe"
	"github.com/Resinat/Resin/internal/subscription"
	"github.com/sagernet/sing-box/adapter"
	M "github.com/sagernet/sing/common/metadata"
)

type ExistingSnapshot struct {
	Hashes   []string       `json:"hashes"`
	IPCounts map[string]int `json:"ip_counts"`
}

type Candidate struct {
	Hash       string
	Tag        string
	Source     string
	RawOptions json.RawMessage
}

type VerifiedNode struct {
	Candidate
	EgressIP   string
	Loc        string
	TraceMs    int64
	GstaticMs  int64
	TotalMs    int64
	IsResid    bool
}

type HarvestReport struct {
	Feeds              []string          `json:"feeds"`
	RawParsed          int               `json:"raw_parsed"`
	SkippedExisting    int               `json:"skipped_existing"`
	SkippedDupOrBad    int               `json:"skipped_dup_or_bad"`
	UniqueCandidates   int               `json:"unique_candidates"`
	BuildFailed        int64             `json:"build_failed"`
	TraceFailed        int64             `json:"trace_failed"`
	GstaticFailed      int64             `json:"gstatic_failed"`
	SlowDropped        int64             `json:"slow_dropped"`
	VerifiedTotal      int               `json:"verified_total"`
	SelectedTotal      int               `json:"selected_total"`
	BrandNewEgressIPs  int               `json:"brand_new_egress_ips"`
	SelectedUniqueIPs  int               `json:"selected_unique_ips"`
	BySource           map[string]int    `json:"by_source"`
	TopRegions         map[string]int    `json:"top_regions"`
	DurationSec        float64           `json:"duration_sec"`
}

var (
	residRe = regexp.MustCompile(`(?i)原生|家宽|住宅|residential|hinet|chunghwa|telefonica|astra`)
	dummyServers = map[string]bool{
		"": true, "0.0.0.0": true, "127.0.0.1": true, "localhost": true,
		"1.1.1.1": true, "2.2.2.2": true, "8.8.8.8": true, "example.com": true,
	}
)

func closeOutbound(ob adapter.Outbound) {
	if ob == nil {
		return
	}
	if c, ok := ob.(io.Closer); ok {
		_ = c.Close()
	}
}

func buildSafely(b *outbound.SingboxBuilder, raw json.RawMessage) (ob adapter.Outbound, err error) {
	defer func() {
		if r := recover(); r != nil {
			closeOutbound(ob)
			ob = nil
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return b.Build(raw)
}

func checkGstatic204(ctx context.Context, ob adapter.Outbound) (time.Duration, error) {
	tr := &http.Transport{
		DialContext: func(dctx context.Context, network, addr string) (net.Conn, error) {
			return ob.DialContext(dctx, network, M.ParseSocksaddr(addr))
		},
		TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS12},
		DisableKeepAlives: true,
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.gstatic.com/generate_204", nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "Resin/1.0")
	t0 := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	lat := time.Since(t0)
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		return lat, fmt.Errorf("http %d", resp.StatusCode)
	}
	return lat, nil
}

func injectTag(raw json.RawMessage, tag string) (json.RawMessage, error) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	m["tag"] = tag
	return json.Marshal(m)
}

func main() {
	feedsFlag := flag.String("feeds", strings.Join([]string{
		"https://raw.githubusercontent.com/SoliSpirit/v2ray-configs/main/all_configs.txt",
		"https://raw.githubusercontent.com/mahdibland/SSAggregator/master/sub/sub_merge_yaml.yml",
		"https://subf.vnetgo.dpdns.org/",
		"https://raw.githubusercontent.com/anaer/Sub/refs/heads/main/clash.yaml",
	}, ","), "comma-separated feed URLs")
	existingPath := flag.String("existing", "", "path to existing Resin snapshot JSON")
	outPayload := flag.String("out-payload", "/tmp/verified_megapool_outbounds.json", "output sing-box outbounds JSON")
	outReport := flag.String("out-report", "/tmp/verified_megapool_report.json", "output report JSON")
	workers := flag.Int("workers", 256, "concurrent sing-box probe workers")
	traceTimeout := flag.Duration("trace-timeout", 6*time.Second, "cloudflare trace timeout")
	gstaticTimeout := flag.Duration("gstatic-timeout", 5*time.Second, "gstatic 204 timeout")
	maxLatencyMs := flag.Int64("max-latency-ms", 2500, "max acceptable latency in ms")
	maxPerIP := flag.Int("max-per-ip", 2, "max total healthy nodes per egress IP (existing + new)")
	flag.Parse()

	tStart := time.Now()

	existingHashes := make(map[string]bool)
	existingIPCounts := make(map[string]int)
	if *existingPath != "" {
		b, err := os.ReadFile(*existingPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "read existing snapshot: %v\n", err)
			os.Exit(1)
		}
		var snap ExistingSnapshot
		if err := json.Unmarshal(b, &snap); err != nil {
			fmt.Fprintf(os.Stderr, "parse existing snapshot: %v\n", err)
			os.Exit(1)
		}
		for _, h := range snap.Hashes {
			existingHashes[h] = true
		}
		if snap.IPCounts != nil {
			existingIPCounts = snap.IPCounts
		}
	}
	fmt.Printf("Loaded existing Resin state: %d hashes, %d healthy egress IPs\n", len(existingHashes), len(existingIPCounts))

	feeds := []string{}
	for _, f := range strings.Split(*feedsFlag, ",") {
		f = strings.TrimSpace(f)
		if f != "" {
			feeds = append(feeds, f)
		}
	}

	// Fetch and parse all feeds
	httpClient := &http.Client{Timeout: 30 * time.Second}
	seenHash := make(map[string]bool)
	candidates := make([]Candidate, 0, 8192)
	rawParsed := 0
	skippedExisting := 0
	skippedDupOrBad := 0

	for _, feedURL := range feeds {
		req, _ := http.NewRequest(http.MethodGet, feedURL, nil)
		req.Header.Set("User-Agent", "ClashMeta/1.18.0")
		resp, err := httpClient.Do(req)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[WARN] fetch %s: %v\n", feedURL, err)
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 25*1024*1024))
		resp.Body.Close()
		if err != nil || resp.StatusCode != 200 {
			fmt.Fprintf(os.Stderr, "[WARN] bad response %s: status=%d err=%v\n", feedURL, resp.StatusCode, err)
			continue
		}
		parsed, err := subscription.ParseGeneralSubscription(body)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[WARN] parse %s: %v\n", feedURL, err)
			continue
		}
		rawParsed += len(parsed)
		addedFromFeed := 0
		for _, pn := range parsed {
			var meta struct {
				Server string `json:"server"`
				Detour string `json:"detour"`
			}
			_ = json.Unmarshal(pn.RawOptions, &meta)
			if meta.Detour != "" || dummyServers[strings.ToLower(strings.TrimSpace(meta.Server))] {
				skippedDupOrBad++
				continue
			}
			h := node.HashFromRawOptions(pn.RawOptions).Hex()
			if existingHashes[h] {
				skippedExisting++
				continue
			}
			if seenHash[h] {
				skippedDupOrBad++
				continue
			}
			seenHash[h] = true
			candidates = append(candidates, Candidate{
				Hash:       h,
				Tag:        strings.TrimSpace(pn.Tag),
				Source:     feedURL,
				RawOptions: pn.RawOptions,
			})
			addedFromFeed++
		}
		fmt.Printf("[FEED] %s -> parsed=%d, new_unique=%d\n", feedURL, len(parsed), addedFromFeed)
	}

	fmt.Printf("Total raw=%d, skipped_existing=%d, skipped_dup_or_bad=%d, probing=%d candidates with %d workers...\n",
		rawParsed, skippedExisting, skippedDupOrBad, len(candidates), *workers)

	builder, err := outbound.NewSingboxBuilderWithConfig(outbound.SingboxBuilderConfig{
		DNSUpstreams: config.DefaultNodeDNSUpstreams(),
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "init singbox builder: %v\n", err)
		os.Exit(1)
	}
	defer builder.Close()

	var (
		buildFailed   atomic.Int64
		traceFailed   atomic.Int64
		gstaticFailed atomic.Int64
		slowDropped   atomic.Int64
		doneCount     atomic.Int64
		verifiedMu    sync.Mutex
		verified      []VerifiedNode
	)

	ch := make(chan Candidate, *workers*2)
	var wg sync.WaitGroup
	for i := 0; i < *workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for c := range ch {
				ob, err := buildSafely(builder, c.RawOptions)
				if err != nil {
					buildFailed.Add(1)
					doneCount.Add(1)
					continue
				}
				// Stage 1: Cloudflare trace (real egress IP + TLS connectivity)
				tctx, cancel := context.WithTimeout(context.Background(), *traceTimeout)
				res, err := netutil.HTTPGetViaOutbound(tctx, ob, "https://cloudflare.com/cdn-cgi/trace", netutil.OutboundHTTPOptions{
					RequireStatusOK: true,
				})
				cancel()
				if err != nil {
					closeOutbound(ob)
					traceFailed.Add(1)
					doneCount.Add(1)
					continue
				}
				ipAddr, locPtr, err := probe.ParseCloudflareTrace(res.Body)
				if err != nil || !ipAddr.IsValid() {
					closeOutbound(ob)
					traceFailed.Add(1)
					doneCount.Add(1)
					continue
				}
				traceMs := res.Latency.Milliseconds()
				if traceMs <= 0 {
					traceMs = 1
				}
				if traceMs > *maxLatencyMs {
					closeOutbound(ob)
					slowDropped.Add(1)
					doneCount.Add(1)
					continue
				}

				// Stage 2: gstatic 204 verification (matches Resin's own latency probe!)
				gctx, gcancel := context.WithTimeout(context.Background(), *gstaticTimeout)
				glat, gerr := checkGstatic204(gctx, ob)
				gcancel()
				closeOutbound(ob)
				if gerr != nil {
					gstaticFailed.Add(1)
					doneCount.Add(1)
					continue
				}
				gms := glat.Milliseconds()
				if gms > *maxLatencyMs {
					slowDropped.Add(1)
					doneCount.Add(1)
					continue
				}
				loc := ""
				if locPtr != nil {
					loc = strings.ToUpper(*locPtr)
				}
				vn := VerifiedNode{
					Candidate: c,
					EgressIP:  ipAddr.String(),
					Loc:       loc,
					TraceMs:   traceMs,
					GstaticMs: gms,
					TotalMs:   traceMs + gms,
					IsResid:   residRe.MatchString(c.Tag),
				}
				verifiedMu.Lock()
				verified = append(verified, vn)
				verifiedMu.Unlock()
				doneCount.Add(1)
			}
		}()
	}

	// Progress printer
	stopProg := make(chan struct{})
	go func() {
		tk := time.NewTicker(10 * time.Second)
		defer tk.Stop()
		for {
			select {
			case <-stopProg:
				return
			case <-tk.C:
				verifiedMu.Lock()
				vc := len(verified)
				verifiedMu.Unlock()
				fmt.Printf("  [progress %4.0fs] done=%d/%d verified=%d buildFail=%d traceFail=%d gstaticFail=%d slow=%d\n",
					time.Since(tStart).Seconds(), doneCount.Load(), len(candidates), vc,
					buildFailed.Load(), traceFailed.Load(), gstaticFailed.Load(), slowDropped.Load())
			}
		}
	}()

	for _, c := range candidates {
		ch <- c
	}
	close(ch)
	wg.Wait()
	close(stopProg)

	// Per-IP deduplication & brand-new IP selection
	byIP := make(map[string][]VerifiedNode)
	for _, vn := range verified {
		byIP[vn.EgressIP] = append(byIP[vn.EgressIP], vn)
	}

	selected := make([]VerifiedNode, 0, len(byIP)*2)
	brandNewIPs := 0
	selectedIPs := make(map[string]bool)
	bySource := make(map[string]int)
	topRegions := make(map[string]int)

	for ip, group := range byIP {
		sort.Slice(group, func(i, j int) bool {
			if group[i].IsResid != group[j].IsResid {
				return group[i].IsResid
			}
			return group[i].TotalMs < group[j].TotalMs
		})
		existCnt := existingIPCounts[ip]
		anyResid := false
		for _, g := range group {
			if g.IsResid {
				anyResid = true
				break
			}
		}
		capForIP := *maxPerIP
		if anyResid && capForIP < 4 {
			capForIP = 4
		}
		allow := capForIP - existCnt
		if allow <= 0 {
			continue
		}
		if allow > len(group) {
			allow = len(group)
		}
		if existCnt == 0 {
			brandNewIPs++
		}
		selectedIPs[ip] = true
		for i := 0; i < allow; i++ {
			vn := group[i]
			selected = append(selected, vn)
			bySource[vn.Source]++
			rg := vn.Loc
			if rg == "" {
				rg = "UNK"
			}
			topRegions[rg]++
		}
	}

	// Sort selected cleanly: brand-new IPs first, then latency
	sort.Slice(selected, func(i, j int) bool {
		ni := existingIPCounts[selected[i].EgressIP] == 0
		nj := existingIPCounts[selected[j].EgressIP] == 0
		if ni != nj {
			return ni
		}
		return selected[i].TotalMs < selected[j].TotalMs
	})

	// Build sing-box JSON outbounds array with clean tags
	outbounds := make([]json.RawMessage, 0, len(selected))
	for idx, vn := range selected {
		tag := vn.Tag
		if tag == "" || len(tag) > 80 {
			tag = fmt.Sprintf("H-%s-%04d", vn.Loc, idx+1)
		} else if vn.Loc != "" && !strings.Contains(strings.ToUpper(tag), vn.Loc) {
			tag = fmt.Sprintf("[%s] %s", vn.Loc, tag)
		}
		rawWithTag, err := injectTag(vn.RawOptions, tag)
		if err != nil {
			continue
		}
		outbounds = append(outbounds, rawWithTag)
	}

	payloadObj := map[string]any{"outbounds": outbounds}
	payloadBytes, err := json.Marshal(payloadObj)
	if err != nil {
		fmt.Fprintf(os.Stderr, "marshal outbounds: %v\n", err)
		os.Exit(1)
	}
	// Self-verify round-trip with Resin's exact parser!
	rtNodes, rtErr := subscription.ParseGeneralSubscription(payloadBytes)
	if rtErr != nil || len(rtNodes) != len(outbounds) {
		fmt.Fprintf(os.Stderr, "WARN roundtrip mismatch: got=%d want=%d err=%v\n", len(rtNodes), len(outbounds), rtErr)
	}
	if err := os.WriteFile(*outPayload, payloadBytes, 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "write payload: %v\n", err)
		os.Exit(1)
	}

	report := HarvestReport{
		Feeds:             feeds,
		RawParsed:         rawParsed,
		SkippedExisting:   skippedExisting,
		SkippedDupOrBad:   skippedDupOrBad,
		UniqueCandidates:  len(candidates),
		BuildFailed:       buildFailed.Load(),
		TraceFailed:       traceFailed.Load(),
		GstaticFailed:     gstaticFailed.Load(),
		SlowDropped:       slowDropped.Load(),
		VerifiedTotal:     len(verified),
		SelectedTotal:     len(outbounds),
		BrandNewEgressIPs: brandNewIPs,
		SelectedUniqueIPs: len(selectedIPs),
		BySource:          bySource,
		TopRegions:        topRegions,
		DurationSec:       time.Since(tStart).Seconds(),
	}
	repBytes, _ := json.MarshalIndent(report, "", "  ")
	_ = os.WriteFile(*outReport, repBytes, 0o644)
	fmt.Printf("\n=== HARVEST COMPLETE (%.1fs) ===\n%s\n", report.DurationSec, string(repBytes))
}
