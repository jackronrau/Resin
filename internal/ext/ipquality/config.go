package ipquality

import (
	"time"

	"github.com/Resinat/Resin/internal/ext/extconfig"
	"github.com/Resinat/Resin/internal/ext/ipquality/checkservice"
)

// ApplyConfig updates the worker target, connection settings, and failed retry interval.
// Workers above the new target finish their current check before retiring.
func (s *Service) ApplyConfig(cfg *extconfig.Config) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.configureClient(cfg.IPQualityServiceURL, cfg.IPQualityServiceTimeout.Std())
	s.failedRetryInterval = cfg.IPQualityFailedRetryInterval.Std()
	if cfg.IPQualityWorkers > 0 {
		s.workers = cfg.IPQualityWorkers
	}
	s.resizeWorkers()
	s.ready.Broadcast()
}

// configureClient is called with the service mutex held once workers are running.
func (s *Service) configureClient(url string, timeout time.Duration) {
	if s.client == nil || s.serviceStats.URL != url {
		s.serviceStats = ServiceStats{URL: url}
		s.client = checkservice.New(url, timeout, s.opts.HTTPClient)
	} else {
		s.client.SetConfig(url, timeout)
	}
	s.client.SetRetrySleep(s.opts.RetrySleep)
}
