package pinportapi

import (
	"net/netip"
	"strings"

	"github.com/Resinat/Resin/internal/ext/extconfig"
	"github.com/Resinat/Resin/internal/ext/ipquality/store"
	"github.com/Resinat/Resin/internal/ext/pinport"
)

// Deps supplies the service and optional data sources for the pinned-port API.
type Deps struct {
	Service *pinport.Service
	Config  interface{ Snapshot() *extconfig.Config }
	Quality QualityReader
	// GeoCountry looks up an IP's country. An absent callback or result gives an empty string.
	GeoCountry func(netip.Addr) string
	Candidates CandidateSource
	ProxyToken func() string
}

func (d Deps) country(ip netip.Addr) string {
	if d.GeoCountry == nil {
		return ""
	}
	return strings.ToLower(d.GeoCountry(ip))
}

// QualityReader returns the stored summaries for the given IP strings.
type QualityReader interface {
	Summaries(ips []string) (map[string]Quality, error)
}

// Quality is the IP quality summary included in a pinned-port response.
type Quality struct {
	Score  *int    `json:"score"`
	Usage  *string `json:"usage"`
	Native *bool   `json:"native"`
}

// CandidateSource provides the egress IPs available for new or switched bindings.
type CandidateSource interface {
	EgressIPs() []Candidate
}

// Candidate describes one egress IP and its healthy node count.
type Candidate struct {
	IP           netip.Addr
	HealthyNodes int
}

type qualityStore struct{ store *store.Store }

// QualityFromStore adapts the IP quality store. A nil store disables quality lookups.
func QualityFromStore(s *store.Store) QualityReader {
	if s == nil {
		return nil
	}
	return qualityStore{store: s}
}

func (s qualityStore) Summaries(ips []string) (map[string]Quality, error) {
	summaries, err := s.store.Summaries(ips)
	if err != nil {
		return nil, err
	}
	quality := make(map[string]Quality, len(summaries))
	for ip, summary := range summaries {
		quality[ip] = Quality(summary)
	}
	return quality, nil
}
