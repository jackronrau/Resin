package source

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"
	"sync"

	"github.com/Resinat/Resin/internal/ext/extconfig"
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

type rdap struct{ provider }

type rdapEntity struct {
	VCard    []json.RawMessage `json:"vcardArray"`
	Entities []rdapEntity      `json:"entities"`
}

// NewRDAP returns the RDAP registered-country source.
func NewRDAP() Source {
	return &rdap{provider{
		name: extconfig.SourceRDAP, category: CategoryNative, limiter: NewLimiter(1, 1),
	}}
}

func (s *rdap) Query(ctx context.Context, f Fetcher, ip netip.Addr) (Result, error) {
	body, err := f.Get(ctx, "https://rdap.org/ip/"+ip.String(), nil)
	if err != nil {
		return Result{}, fmt.Errorf("%s: %w", s.Name(), err)
	}

	var data struct {
		Country   string       `json:"country"`
		Entities  []rdapEntity `json:"entities"`
		ErrorCode *int         `json:"errorCode"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return Result{}, fmt.Errorf("%s: decode response: %w", s.Name(), err)
	}
	if data.ErrorCode != nil {
		return Result{}, fmt.Errorf("%s: error code %d", s.Name(), *data.ErrorCode)
	}

	country := rdapCountryCode(data.Country)
	if strings.TrimSpace(data.Country) == "" {
		for _, entity := range data.Entities {
			if country = entity.country(); country != nil {
				break
			}
		}
	}
	return Result{Source: s.Name(), RegisteredCountry: country, Raw: body}, nil
}

func (e rdapEntity) country() *string {
	if len(e.VCard) == 2 {
		var kind string
		var properties [][]json.RawMessage
		if json.Unmarshal(e.VCard[0], &kind) == nil && kind == "vcard" &&
			json.Unmarshal(e.VCard[1], &properties) == nil {
			for _, property := range properties {
				if country := rdapAddressCountry(property); country != nil {
					return country
				}
			}
		}
	}
	for _, entity := range e.Entities {
		if country := entity.country(); country != nil {
			return country
		}
	}
	return nil
}

func rdapAddressCountry(property []json.RawMessage) *string {
	if len(property) != 4 || string(property[0]) != `"adr"` {
		return nil
	}

	// RFC 8605 supplies an alpha-2 code in the address parameters.
	var params struct {
		CC string `json:"cc"`
	}
	if json.Unmarshal(property[1], &params) == nil {
		if country := rdapCountryCode(params.CC); country != nil {
			return country
		}
	}

	// The seventh component of a structured jCard address is the country.
	var address []json.RawMessage
	if json.Unmarshal(property[3], &address) == nil && len(address) >= 7 {
		var country string
		if json.Unmarshal(address[6], &country) == nil {
			return rdapCountryCode(country)
		}
	}
	return nil
}

func rdapCountryCode(value string) *string {
	value = strings.TrimSpace(value)
	switch len(value) {
	case 0:
		return nil
	case 2, 3:
		region, err := language.ParseRegion(value)
		if err == nil && region.IsCountry() && len(region.String()) == 2 {
			return new(strings.ToLower(region.String()))
		}
	}
	return firstNonempty(rdapCountryNames()[strings.ToLower(value)])
}

var rdapCountryNames = sync.OnceValue(func() map[string]string {
	names := make(map[string]string)
	regions := display.English.Regions()
	for _, region := range language.Supported.Regions() {
		code := region.String()
		if len(code) != 2 || !region.IsCountry() || region.ISO3() == "ZZZ" {
			continue
		}
		if name := regions.Name(region); name != "" {
			names[strings.ToLower(name)] = strings.ToLower(code)
		}
	}
	return names
})
