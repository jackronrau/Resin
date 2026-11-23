package extconfig

import (
	"fmt"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

// ValidationError identifies an invalid configuration field or patch body.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string {
	if e.Field == "" {
		return e.Message
	}
	return e.Field + ": " + e.Message
}

// Validate normalizes the allowlist and service URL in place and checks configuration bounds.
func Validate(c *Config) error {
	if c == nil {
		return &ValidationError{Message: "configuration is required"}
	}
	if err := normalizeAllowlist(c); err != nil {
		return err
	}
	if c.PublicHost != "" && !validHost(c.PublicHost) {
		return &ValidationError{Field: "public_host", Message: "must be a bare hostname or IP literal"}
	}
	if c.PinportPortStart < 1 || c.PinportPortStart > 65535 {
		return &ValidationError{Field: "pinport_port_start", Message: "must be between 1 and 65535"}
	}
	if c.PinportPortEnd < 1 || c.PinportPortEnd > 65535 {
		return &ValidationError{Field: "pinport_port_end", Message: "must be between 1 and 65535"}
	}
	if c.PinportPortStart > c.PinportPortEnd {
		return &ValidationError{Field: "pinport_port_end", Message: "must be greater than or equal to pinport_port_start"}
	}
	if interval := c.PinportEgressProbeInterval.Std(); interval < 10*time.Second || interval > 24*time.Hour {
		return &ValidationError{Field: "pinport_egress_probe_interval", Message: "must be between 10s and 24h"}
	}
	if c.IPQualityWorkers < 1 || c.IPQualityWorkers > 64 {
		return &ValidationError{Field: "ipquality_workers", Message: "must be between 1 and 64"}
	}
	if c.IPQualityReconcileInterval.Std() <= 0 {
		return &ValidationError{Field: "ipquality_reconcile_interval", Message: "must be greater than 0s"}
	}
	if interval := c.IPQualityFailedRetryInterval.Std(); interval < time.Minute || interval > 24*time.Hour {
		return &ValidationError{Field: "ipquality_failed_retry_interval", Message: "must be between 1m and 24h"}
	}
	serviceURL, err := url.Parse(c.IPQualityServiceURL)
	if err != nil || (serviceURL.Scheme != "http" && serviceURL.Scheme != "https") ||
		serviceURL.Hostname() == "" || strings.ContainsAny(c.IPQualityServiceURL, "?#") {
		return &ValidationError{Field: "ipquality_service_url", Message: "must be an absolute HTTP or HTTPS URL with a host and without a query or fragment"}
	}
	c.IPQualityServiceURL = strings.TrimRight(c.IPQualityServiceURL, "/")
	if timeout := c.IPQualityServiceTimeout.Std(); timeout < time.Second || timeout > 5*time.Minute {
		return &ValidationError{Field: "ipquality_service_timeout", Message: "must be between 1s and 5m"}
	}
	return nil
}

func normalizeAllowlist(c *Config) error {
	normalized := make([]string, len(c.PinportClientAllowlist))
	for i, value := range c.PinportClientAllowlist {
		if prefix, err := netip.ParsePrefix(value); err == nil {
			normalized[i] = prefix.Masked().String()
			continue
		}
		if addr, err := netip.ParseAddr(value); err == nil && addr.Zone() == "" {
			normalized[i] = netip.PrefixFrom(addr, addr.BitLen()).String()
			continue
		}
		return &ValidationError{
			Field:   fmt.Sprintf("pinport_client_allowlist[%d]", i),
			Message: "must be a CIDR prefix or IP address",
		}
	}
	c.PinportClientAllowlist = normalized
	return nil
}

func validHost(host string) bool {
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.Zone() == ""
	}
	host = strings.TrimSuffix(host, ".")
	if len(host) > 253 {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, ch := range label {
			if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-') {
				return false
			}
		}
	}
	return true
}
