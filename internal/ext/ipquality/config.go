package ipquality

import (
	"context"
	"net/netip"
	"sync"

	"github.com/Resinat/Resin/internal/ext/extconfig"
	"github.com/Resinat/Resin/internal/ext/ipquality/source"
	"golang.org/x/time/rate"
)

// ApplyConfig updates the live worker target and the configured source settings.
// Workers above the new target finish their current check before retiring.
func (s *Service) ApplyConfig(cfg *extconfig.Config) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, provider := range s.sources {
		if settings, ok := cfg.IPQualitySources[provider.Name()]; ok {
			provider.configure(settings)
		}
	}
	if cfg.IPQualityWorkers > 0 {
		s.workers = cfg.IPQualityWorkers
	}
	s.resizeWorkers()
	s.ready.Broadcast()
}

// SourceStats reports effective availability, including provider-level disablement.
type SourceStats struct {
	Enabled             bool `json:"enabled"`
	ConsecutiveFailures int  `json:"consecutive_failures"`
}

type sourceState struct {
	source.Source
	mu         sync.Mutex
	enabled    bool
	failures   int
	generation uint64
}

func (s *sourceState) configure(cfg extconfig.SourceConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if cfg.Enabled != s.enabled {
		s.enabled = cfg.Enabled
		s.generation++
		if cfg.Enabled {
			s.failures = 0
			if provider, ok := s.Source.(interface{ Reset() }); ok {
				provider.Reset()
			}
		}
	}
	if limiter := s.Limiter(); limiter != nil {
		limit := rate.Inf
		if interval := cfg.MinInterval.Std(); interval > 0 {
			limit = rate.Every(interval)
		}
		limiter.SetLimit(limit, 1)
	}
}

func (s *sourceState) available() bool {
	provider, reportsDisabled := s.Source.(interface{ Disabled() bool })
	return s.enabled && (!reportsDisabled || !provider.Disabled())
}

func (s *sourceState) stats() SourceStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return SourceStats{Enabled: s.available(), ConsecutiveFailures: s.failures}
}

type sourceQuery struct {
	result    source.Result
	err       error
	attempted bool
}

func (s *sourceState) query(ctx context.Context, fetcher source.Fetcher, ip netip.Addr) sourceQuery {
	s.mu.Lock()
	enabled, generation := s.available(), s.generation
	s.mu.Unlock()
	if !enabled || ctx.Err() != nil {
		return sourceQuery{}
	}

	var err error
	if limiter := s.Limiter(); limiter != nil {
		err = limiter.Wait(ctx)
	}
	s.mu.Lock()
	enabled = generation == s.generation && s.available()
	s.mu.Unlock()
	if !enabled || ctx.Err() != nil {
		return sourceQuery{}
	}

	var result source.Result
	if err == nil {
		result, err = s.Query(ctx, fetcher, ip)
		result.Source = s.Name()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if generation == s.generation && ctx.Err() == nil {
		if err != nil {
			s.failures++
		} else if s.available() {
			s.failures = 0
		}
	}
	return sourceQuery{result: result, err: err, attempted: true}
}
