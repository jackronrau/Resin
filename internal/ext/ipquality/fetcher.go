package ipquality

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/Resinat/Resin/internal/ext/ipquality/source"
	"github.com/Resinat/Resin/internal/netutil"
	"github.com/sagernet/sing-box/adapter"
)

const (
	traceURL        = "https://cloudflare.com/cdn-cgi/trace"
	outboundTimeout = 15 * time.Second
)

// FetcherFactory resolves the outbound-backed fetcher for a current node.
// It returns nil when the outbound is unavailable.
type FetcherFactory func(Node) source.Fetcher

// NewOutboundFetcher adapts a node's outbound to the quality providers.
func NewOutboundFetcher(outbound adapter.Outbound) source.Fetcher {
	if outbound == nil {
		return nil
	}
	return outboundFetcher{outbound: outbound}
}

type outboundFetcher struct{ outbound adapter.Outbound }

func (f outboundFetcher) Get(ctx context.Context, url string, header http.Header) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, outboundTimeout)
	defer cancel()
	result, err := netutil.HTTPGetViaOutbound(ctx, f.outbound, url, netutil.OutboundHTTPOptions{
		RequireStatusOK: true,
		UserAgent:       header.Get("User-Agent"),
	})
	return result.Body, err
}

func traceIP(ctx context.Context, fetcher source.Fetcher) (netip.Addr, error) {
	body, err := fetcher.Get(ctx, traceURL, nil)
	if err != nil {
		return netip.Addr{}, err
	}
	for line := range strings.SplitSeq(string(body), "\n") {
		if value, ok := strings.CutPrefix(line, "ip="); ok {
			ip, err := netip.ParseAddr(strings.TrimSpace(value))
			return ip.Unmap(), err
		}
	}
	return netip.Addr{}, fmt.Errorf("Cloudflare trace has no ip field")
}
