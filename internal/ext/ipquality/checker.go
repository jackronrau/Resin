package ipquality

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"slices"
	"strings"
	"sync"

	"github.com/Resinat/Resin/internal/ext/extconfig"
	"github.com/Resinat/Resin/internal/ext/ipquality/scoring"
	"github.com/Resinat/Resin/internal/ext/ipquality/source"
	"github.com/Resinat/Resin/internal/ext/ipquality/store"
	"github.com/Resinat/Resin/internal/node"
)

func (s *Service) check(ctx context.Context, ip netip.Addr) (written bool, err error) {
	for _, candidate := range s.opts.Nodes.NodesForEgressIP(ip) {
		if candidate.usable() {
			if fetcher := s.opts.FetcherFactory(candidate); fetcher != nil {
				return s.checkViaNode(ctx, ip, candidate.Hash, fetcher)
			}
		}
	}
	return false, nil
}

func (s *Service) checkViaNode(ctx context.Context, ip netip.Addr, hash node.Hash, fetcher source.Fetcher) (bool, error) {
	actual, err := traceIP(ctx, fetcher)
	if err != nil {
		return false, fmt.Errorf("initial egress trace: %w", err)
	}
	if actual != ip {
		s.triggerProbe(ctx, hash)
		return false, nil
	}

	record := s.collect(ctx, fetcher, ip)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	previous, err := s.opts.Store.Get(record.IP)
	switch {
	case err == nil:
		mergeMetadata(previous, &record)
	case !errors.Is(err, sql.ErrNoRows):
		return false, err
	}

	// Recheck the same outbound, then read the current topology after the
	// network request. Either observation can invalidate the collected data.
	actual, err = traceIP(ctx, fetcher)
	record.CheckedAtNS = s.opts.Clock.Now().UnixNano()
	record.UpdatedAtNS = record.CheckedAtNS
	sameNode := slices.ContainsFunc(s.opts.Nodes.NodesForEgressIP(ip), func(candidate Node) bool {
		return candidate.Hash == hash
	})
	if !sameNode || (err == nil && actual != ip) {
		s.triggerProbe(ctx, hash)
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("final egress trace: %w", err)
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err := s.opts.Store.Upsert(record); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Service) triggerProbe(ctx context.Context, hash node.Hash) {
	if s.opts.TriggerEgressProbe != nil && ctx.Err() == nil {
		s.opts.TriggerEgressProbe(hash)
	}
}

func (s *Service) collect(ctx context.Context, fetcher source.Fetcher, ip netip.Addr) store.Record {
	queries := make([]sourceQuery, len(s.sources))
	var wg sync.WaitGroup
	for i, provider := range s.sources {
		wg.Go(func() {
			queries[i] = provider.query(ctx, fetcher, ip)
		})
	}
	wg.Wait()

	record := store.Record{
		IP:     ip.String(),
		Status: store.StatusInsufficientSources,
		Raw:    make(map[string]json.RawMessage),
	}
	var (
		risks             []scoring.RiskScore
		votes             []scoring.UsageVote
		failed, success   int
		registeredCountry *string
	)
	for _, query := range queries {
		if !query.attempted {
			continue
		}
		if query.err != nil {
			failed++
			continue
		}
		success++
		result := query.result
		if value, ok := riskFromResult(result); ok {
			risks = append(risks, scoring.RiskScore{Source: result.Source, Value: value})
			record.RiskScores = append(record.RiskScores, store.RiskScore{Source: result.Source, Value: value})
		}
		if result.Usage != nil {
			votes = append(votes, scoring.UsageVote{Source: result.Source, Usage: *result.Usage})
		}
		if len(result.Raw) > 0 {
			record.Raw[result.Source] = result.Raw
		}
		takeFirst(&record.Country, result.Country)
		takeFirst(&record.ASN, result.ASN)
		takeFirst(&record.ASOrg, result.ASOrg)
		takeFirst(&record.BlacklistHits, result.BlacklistHits)
		takeFirst(&registeredCountry, result.RegisteredCountry)
	}
	record.SourceCount = len(risks)
	if score, ok := scoring.SummaryScore(risks); ok {
		record.Score = &score
		record.Status = store.StatusOK
	} else if failed > 0 && success == 0 {
		record.Status = store.StatusFailed
	}
	record.Usage, record.UsageDisputed = scoring.Vote(votes)
	if s.opts.GeoCountry != nil {
		if geo := strings.ToLower(strings.TrimSpace(s.opts.GeoCountry(ip))); geo != "" {
			takeFirst(&record.Country, &geo)
			if registeredCountry != nil && *registeredCountry != "" {
				record.IsNative = new(strings.EqualFold(*registeredCountry, geo))
			}
		}
	}
	return record
}

func takeFirst[T any](field **T, candidate *T) {
	if *field == nil {
		*field = candidate
	}
}

func riskFromResult(result source.Result) (float64, bool) {
	var risk float64
	switch {
	case result.Source == extconfig.SourceProxycheck && result.RawRisk != nil:
		risk = scoring.ProxycheckRisk(*result.RawRisk)
	case result.Source == extconfig.SourceScamalytics && result.RawRisk != nil:
		risk = scoring.ScamalyticsRisk(*result.RawRisk)
	case result.SFSAppears != nil && !*result.SFSAppears:
		risk = scoring.StopForumSpamRisk(false, 0)
	case result.SFSAppears != nil && result.SFSFrequency != nil:
		risk = scoring.StopForumSpamRisk(*result.SFSAppears, *result.SFSFrequency)
	case result.BlacklistHits != nil:
		risk = scoring.DNSBLRisk(*result.BlacklistHits)
	default:
		return 0, false
	}
	return risk, !math.IsNaN(risk) && !math.IsInf(risk, 0)
}

// Merge nullable metadata. Status, score, risk breakdown and timestamps
// describe the latest check. UsageDisputed belongs to the selected usage.
func mergeMetadata(old, current *store.Record) {
	if current.Usage == nil {
		current.UsageDisputed = old.UsageDisputed
	}
	merged := scoring.Merge(qualityMetadata(old), qualityMetadata(current))
	current.Usage, _ = merged["usage"].(*string)
	current.IsNative, _ = merged["is_native"].(*bool)
	current.Country, _ = merged["country"].(*string)
	current.ASN, _ = merged["asn"].(*int)
	current.ASOrg, _ = merged["as_org"].(*string)
	current.BlacklistHits, _ = merged["blacklist_hits"].(*int)
}

func qualityMetadata(record *store.Record) map[string]any {
	fields := make(map[string]any, 6)
	addKnown(fields, "usage", record.Usage)
	addKnown(fields, "is_native", record.IsNative)
	addKnown(fields, "country", record.Country)
	addKnown(fields, "asn", record.ASN)
	addKnown(fields, "as_org", record.ASOrg)
	addKnown(fields, "blacklist_hits", record.BlacklistHits)
	return fields
}

func addKnown[T any](fields map[string]any, name string, value *T) {
	if value != nil {
		fields[name] = value
	}
}
