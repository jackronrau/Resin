package source

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"

	"github.com/Resinat/Resin/internal/ext/extconfig"
)

type proxycheck struct{ provider }

// NewProxycheck returns the proxycheck.io v2 risk and network metadata source.
func NewProxycheck() Source {
	return &proxycheck{provider{
		name: extconfig.SourceProxycheck, category: CategoryRisk, limiter: NewLimiter(1, 1),
	}}
}

func (s *proxycheck) Query(ctx context.Context, f Fetcher, ip netip.Addr) (Result, error) {
	address := ip.String()
	body, err := f.Get(ctx, "https://proxycheck.io/v2/"+address+"?vpn=1&asn=1&risk=1", nil)
	if err != nil {
		return Result{}, fmt.Errorf("%s: %w", s.Name(), err)
	}
	var response map[string]json.RawMessage
	if err := json.Unmarshal(body, &response); err != nil {
		return Result{}, fmt.Errorf("%s: decode response: %w", s.Name(), err)
	}
	var status string
	if err := json.Unmarshal(response["status"], &status); err != nil {
		return Result{}, fmt.Errorf("%s: decode status: %w", s.Name(), err)
	}
	if status != "ok" {
		return Result{}, fmt.Errorf("%s: status %q", s.Name(), status)
	}
	entry := response[address]
	if len(entry) == 0 || string(entry) == "null" {
		return Result{}, fmt.Errorf("%s: missing result for %s", s.Name(), address)
	}

	var data struct {
		Risk         *float64 `json:"risk"`
		Type         string   `json:"type"`
		Proxy        string   `json:"proxy"`
		ASN          string   `json:"asn"`
		Provider     string   `json:"provider"`
		Organisation string   `json:"organisation"`
		ISOCode      string   `json:"isocode"`
	}
	if err := json.Unmarshal(entry, &data); err != nil {
		return Result{}, fmt.Errorf("%s: decode IP result: %w", s.Name(), err)
	}
	result := Result{
		Source:  s.Name(),
		RawRisk: data.Risk,
		Usage:   proxycheckUsage(data.Type),
		ASN:     parseASN(data.ASN),
		ASOrg:   firstNonempty(data.Provider, data.Organisation),
		Country: firstNonempty(strings.ToLower(data.ISOCode)),
		Raw:     body,
	}
	switch strings.ToLower(strings.TrimSpace(data.Proxy)) {
	case "yes":
		result.ProxyFlag = new(true)
	case "no":
		result.ProxyFlag = new(false)
	}
	return result, nil
}

func proxycheckUsage(value string) *string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "mobile", "wireless":
		return new("mobile")
	case "hosting", "hosting provider":
		return new("hosting")
	case "residential":
		return new("residential")
	case "business":
		return new("business")
	default:
		return nil
	}
}
