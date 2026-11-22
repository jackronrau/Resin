package extconfig

import (
	"maps"
	"slices"
	"time"

	"github.com/Resinat/Resin/internal/config"
)

const (
	SourceProxycheck    = "proxycheck"
	SourceScamalytics   = "scamalytics"
	SourceStopForumSpam = "stopforumspam"
	SourceDNSBL         = "dnsbl"
	SourceIPAPI         = "ip_api"
	SourceIP2Location   = "ip2location"
	SourceRDAP          = "rdap"

	scamalyticsMinInterval = 10 * time.Second
)

var sourceNames = [...]string{
	SourceProxycheck, SourceScamalytics, SourceStopForumSpam, SourceDNSBL,
	SourceIPAPI, SourceIP2Location, SourceRDAP,
}

// SourceNames returns the supported IP quality source names.
func SourceNames() []string {
	return slices.Clone(sourceNames[:])
}

// Config holds the settings shared by the Resin extensions.
type Config struct {
	PublicHost                 string                  `json:"public_host"`
	PinportPortStart           int                     `json:"pinport_port_start"`
	PinportPortEnd             int                     `json:"pinport_port_end"`
	PinportExcludeFromPool     bool                    `json:"pinport_exclude_from_pool"`
	PinportEgressProbeInterval config.Duration         `json:"pinport_egress_probe_interval"`
	PinportClientAllowlist     []string                `json:"pinport_client_allowlist"`
	IPQualityWorkers           int                     `json:"ipquality_workers"`
	IPQualitySources           map[string]SourceConfig `json:"ipquality_sources"`
	IPQualityReconcileInterval config.Duration         `json:"ipquality_reconcile_interval"`
}

// SourceConfig controls one IP quality source.
type SourceConfig struct {
	Enabled     bool            `json:"enabled"`
	MinInterval config.Duration `json:"min_interval"`
}

// Default returns an independently owned configuration with the default settings.
func Default() *Config {
	sources := make(map[string]SourceConfig, len(sourceNames))
	for _, name := range sourceNames {
		interval := time.Second
		switch name {
		case SourceScamalytics:
			interval = scamalyticsMinInterval
		case SourceIPAPI:
			interval = 1500 * time.Millisecond
		}
		sources[name] = SourceConfig{Enabled: true, MinInterval: config.Duration(interval)}
	}
	return &Config{
		PinportPortStart:           20000,
		PinportPortEnd:             20999,
		PinportExcludeFromPool:     true,
		PinportEgressProbeInterval: config.Duration(5 * time.Minute),
		PinportClientAllowlist:     []string{},
		IPQualityWorkers:           4,
		IPQualitySources:           sources,
		IPQualityReconcileInterval: config.Duration(time.Minute),
	}
}

// Clone deep-copies the configuration.
func (c *Config) Clone() *Config {
	out := *c
	out.PinportClientAllowlist = slices.Clone(c.PinportClientAllowlist)
	out.IPQualitySources = maps.Clone(c.IPQualitySources)
	return &out
}

func (c *Config) fields() map[string]any {
	return map[string]any{
		"public_host":                   &c.PublicHost,
		"pinport_port_start":            &c.PinportPortStart,
		"pinport_port_end":              &c.PinportPortEnd,
		"pinport_exclude_from_pool":     &c.PinportExcludeFromPool,
		"pinport_egress_probe_interval": &c.PinportEgressProbeInterval,
		"pinport_client_allowlist":      &c.PinportClientAllowlist,
		"ipquality_workers":             &c.IPQualityWorkers,
		"ipquality_sources":             &c.IPQualitySources,
		"ipquality_reconcile_interval":  &c.IPQualityReconcileInterval,
	}
}
