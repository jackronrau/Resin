package ipquality

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"

	"github.com/Resinat/Resin/internal/ext/ipquality/checkservice"
	"github.com/Resinat/Resin/internal/ext/ipquality/store"
)

func (s *Service) check(ctx context.Context, ip netip.Addr) (bool, error) {
	s.mu.Lock()
	client := s.client
	s.mu.Unlock()

	response, raw, checkErr := client.Check(ctx, ip)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	s.mu.Lock()
	checkedAt := s.opts.Clock.Now().UnixNano()
	if s.client == client {
		s.serviceStats.LastCheckAtNS = checkedAt
		s.serviceStats.LastCheckError = errorMessage(checkErr)
		if checkErr == nil {
			s.serviceStats.ConsecutiveFailures = 0
		} else {
			s.serviceStats.ConsecutiveFailures++
		}
	}
	s.mu.Unlock()

	result := checkservice.Map(response, raw)
	record := store.Record{
		IP: ip.String(), Status: result.Status, Score: result.Score,
		Usage: result.Usage, UsageDisputed: result.UsageDisputed, IsNative: result.IsNative,
		Country: result.Country, ASN: result.ASN, ASOrg: result.ASOrg,
		BlacklistHits: result.BlacklistHits, SourceCount: result.SourceCount,
	}
	previous, err := s.opts.Store.Get(record.IP)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if checkErr != nil {
		if previous != nil {
			record = *previous
		} else {
			record = store.Record{IP: ip.String()}
		}
		record.Status = store.StatusFailed
	} else if previous != nil {
		mergeMetadata(previous, &record)
	}
	record.RiskScores = store.RiskScores{Sources: result.Sources}
	if len(raw) > 0 {
		record.RiskScores.Summary = &result.Summary
	}
	record.Raw = result.Raw
	record.CheckedAtNS, record.UpdatedAtNS = checkedAt, checkedAt
	if err := s.opts.Store.Upsert(record); err != nil {
		return false, err
	}
	s.mu.Lock()
	onUpdated := s.onRecordUpdated
	s.mu.Unlock()
	if onUpdated != nil {
		onUpdated(ip, record)
	}
	return true, checkErr
}

// Merge nullable metadata. UsageDisputed belongs to the selected usage.
func mergeMetadata(old, current *store.Record) {
	if current.Usage == nil {
		current.UsageDisputed = old.UsageDisputed
	}
	keepKnown(&current.Usage, old.Usage)
	keepKnown(&current.IsNative, old.IsNative)
	keepKnown(&current.Country, old.Country)
	keepKnown(&current.ASN, old.ASN)
	keepKnown(&current.ASOrg, old.ASOrg)
	keepKnown(&current.BlacklistHits, old.BlacklistHits)
}

func keepKnown[T any](field **T, previous *T) {
	if *field == nil {
		*field = previous
	}
}

func errorMessage(err error) *string {
	if err == nil {
		return nil
	}
	return new(err.Error())
}
