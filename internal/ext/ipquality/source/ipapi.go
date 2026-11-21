package source

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"

	"github.com/Resinat/Resin/internal/ext/extconfig"
)

type ipAPI struct{ provider }

// NewIPAPI returns the ip-api usage and network metadata source with a rate of
// 45 requests per minute.
func NewIPAPI() Source {
	return &ipAPI{provider{
		name: extconfig.SourceIPAPI, category: CategoryType, limiter: NewLimiter(45.0/60, 1),
	}}
}

func (s *ipAPI) Query(ctx context.Context, f Fetcher, ip netip.Addr) (Result, error) {
	url := "http://ip-api.com/json/" + ip.String() +
		"?fields=status,query,countryCode,isp,org,as,asname,mobile,proxy,hosting"
	body, err := f.Get(ctx, url, nil)
	if err != nil {
		return Result{}, fmt.Errorf("%s: %w", s.Name(), err)
	}
	var data struct {
		Status      string `json:"status"`
		CountryCode string `json:"countryCode"`
		ISP         string `json:"isp"`
		Org         string `json:"org"`
		AS          string `json:"as"`
		ASName      string `json:"asname"`
		Mobile      bool   `json:"mobile"`
		Proxy       *bool  `json:"proxy"`
		Hosting     bool   `json:"hosting"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return Result{}, fmt.Errorf("%s: decode response: %w", s.Name(), err)
	}
	if data.Status != "success" {
		return Result{}, fmt.Errorf("%s: status %q", s.Name(), data.Status)
	}
	result := Result{
		Source:    s.Name(),
		ProxyFlag: data.Proxy,
		ASN:       parseASN(data.AS),
		ASOrg:     firstNonempty(data.ASName, data.Org, data.ISP),
		Country:   firstNonempty(strings.ToLower(data.CountryCode)),
		Raw:       body,
	}
	switch {
	case data.Mobile:
		result.Usage = new("mobile")
	case data.Hosting:
		result.Usage = new("hosting")
	}
	return result, nil
}
