package source

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"

	"github.com/Resinat/Resin/internal/ext/extconfig"
)

type ip2Location struct{ provider }

// NewIP2Location returns the keyless IP2Location.io source with a rate of
// 1,000 requests per day.
func NewIP2Location() Source {
	return &ip2Location{provider{
		name: extconfig.SourceIP2Location, category: CategoryType,
		limiter: NewLimiter(1000.0/(24*60*60), 1),
	}}
}

func (s *ip2Location) Query(ctx context.Context, f Fetcher, ip netip.Addr) (Result, error) {
	body, err := f.Get(ctx, "https://api.ip2location.io/?ip="+ip.String(), nil)
	if err != nil {
		return Result{}, fmt.Errorf("%s: %w", s.Name(), err)
	}

	var data struct {
		Proxy       *bool           `json:"is_proxy"`
		ASN         json.RawMessage `json:"asn"`
		AS          string          `json:"as"`
		CountryCode string          `json:"country_code"`
		UsageType   string          `json:"usage_type"`
		Error       *struct {
			Code    int    `json:"error_code"`
			Message string `json:"error_message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return Result{}, fmt.Errorf("%s: decode response: %w", s.Name(), err)
	}
	if data.Error != nil {
		return Result{}, fmt.Errorf("%s: error %d: %s", s.Name(), data.Error.Code, data.Error.Message)
	}

	var asn string
	if err := json.Unmarshal(data.ASN, &asn); err != nil {
		asn = string(data.ASN)
	}
	var country *string
	if code := strings.ToLower(strings.TrimSpace(data.CountryCode)); len(code) == 2 {
		country = &code
	}
	return Result{
		Source:    s.Name(),
		ProxyFlag: data.Proxy,
		ASN:       parseASN(asn),
		ASOrg:     firstNonempty(data.AS),
		Country:   country,
		Usage:     ip2LocationUsage(data.UsageType),
		Raw:       body,
	}, nil
}

func ip2LocationUsage(value string) *string {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case "MOB", "ISP/MOB":
		return new("mobile")
	case "DCH", "CDN":
		return new("hosting")
	case "ISP":
		return new("residential")
	case "COM", "ORG", "GOV", "MIL", "EDU", "LIB":
		return new("business")
	default:
		return nil
	}
}
