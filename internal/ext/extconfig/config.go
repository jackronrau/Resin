package extconfig

import (
	"slices"
	"time"

	"github.com/Resinat/Resin/internal/config"
)

// Config holds the settings shared by the Resin extensions.
type Config struct {
	PublicHost                   string          `json:"public_host"`
	PinportPortStart             int             `json:"pinport_port_start"`
	PinportPortEnd               int             `json:"pinport_port_end"`
	PinportExcludeFromPool       bool            `json:"pinport_exclude_from_pool"`
	PinportEgressProbeInterval   config.Duration `json:"pinport_egress_probe_interval"`
	PinportClientAllowlist       []string        `json:"pinport_client_allowlist"`
	IPQualityWorkers             int             `json:"ipquality_workers"`
	IPQualityServiceURL          string          `json:"ipquality_service_url"`
	IPQualityServiceTimeout      config.Duration `json:"ipquality_service_timeout"`
	IPQualityReconcileInterval   config.Duration `json:"ipquality_reconcile_interval"`
	IPQualityFailedRetryInterval config.Duration `json:"ipquality_failed_retry_interval"`
}

// Default returns an independently owned configuration with the default settings.
func Default() *Config {
	return &Config{
		PinportPortStart:             20000,
		PinportPortEnd:               20999,
		PinportExcludeFromPool:       true,
		PinportEgressProbeInterval:   config.Duration(5 * time.Minute),
		PinportClientAllowlist:       []string{},
		IPQualityWorkers:             4,
		IPQualityServiceURL:          "https://ipc.dokit.lol",
		IPQualityServiceTimeout:      config.Duration(30 * time.Second),
		IPQualityReconcileInterval:   config.Duration(time.Minute),
		IPQualityFailedRetryInterval: config.Duration(15 * time.Minute),
	}
}

// Clone deep-copies the configuration.
func (c *Config) Clone() *Config {
	out := *c
	out.PinportClientAllowlist = slices.Clone(c.PinportClientAllowlist)
	return &out
}

func (c *Config) fields() map[string]any {
	return map[string]any{
		"public_host":                     &c.PublicHost,
		"pinport_port_start":              &c.PinportPortStart,
		"pinport_port_end":                &c.PinportPortEnd,
		"pinport_exclude_from_pool":       &c.PinportExcludeFromPool,
		"pinport_egress_probe_interval":   &c.PinportEgressProbeInterval,
		"pinport_client_allowlist":        &c.PinportClientAllowlist,
		"ipquality_workers":               &c.IPQualityWorkers,
		"ipquality_service_url":           &c.IPQualityServiceURL,
		"ipquality_service_timeout":       &c.IPQualityServiceTimeout,
		"ipquality_reconcile_interval":    &c.IPQualityReconcileInterval,
		"ipquality_failed_retry_interval": &c.IPQualityFailedRetryInterval,
	}
}
