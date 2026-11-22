package ipqapi

import (
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Resinat/Resin/internal/api"
	"github.com/Resinat/Resin/internal/ext/ipquality/store"
)

func parseListQuery(r *http.Request) (store.ListQuery, api.Pagination, *bool, error) {
	var filters store.ListQuery
	page, err := api.ParsePagination(r)
	if err != nil {
		return filters, page, nil, err
	}
	sort, err := api.ParseSorting(r, []string{"score", "checked_at", "country", "asn"}, "", "asc")
	if err != nil {
		return filters, page, nil, err
	}
	params, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return filters, page, nil, fmt.Errorf("invalid query parameters: %w", err)
	}
	filters, err = parseFilters(params)
	if err != nil {
		return filters, page, nil, err
	}
	filters.SortBy, filters.SortOrder = sort.SortBy, sort.SortOrder
	filters.Limit, filters.Offset = page.Limit, page.Offset
	pinned, err := parseBoolFilter(params, "has_pinned_port")
	return filters, page, pinned, err
}

func parseFilters(params url.Values) (filters store.ListQuery, err error) {
	if filters.MinScore, err = parseIntFilter(params, "min_score", 0, 100); err != nil {
		return filters, err
	}
	if filters.MaxScore, err = parseIntFilter(params, "max_score", 0, 100); err != nil {
		return filters, err
	}
	if filters.MinScore != nil && filters.MaxScore != nil && *filters.MinScore > *filters.MaxScore {
		return filters, fmt.Errorf("min_score: must be <= max_score")
	}
	for _, values := range params["usage"] {
		for value := range strings.SplitSeq(values, ",") {
			usage := strings.TrimSpace(value)
			switch usage {
			case "mobile", "hosting", "residential", "business":
				filters.Usage = append(filters.Usage, usage)
			default:
				return filters, fmt.Errorf("usage: must be mobile, hosting, residential, or business")
			}
		}
	}
	if filters.Native, err = parseBoolFilter(params, "native"); err != nil {
		return filters, err
	}
	if params.Has("country") {
		country := strings.ToLower(params.Get("country"))
		if len(country) != 2 || country[0] < 'a' || country[0] > 'z' || country[1] < 'a' || country[1] > 'z' {
			return filters, fmt.Errorf("country: must be a two-letter country code")
		}
		filters.Country = country
	}
	if filters.ASN, err = parseIntFilter(params, "asn", 1, math.MaxUint32); err != nil {
		return filters, err
	}
	if params.Has("status") {
		status := params.Get("status")
		switch status {
		case store.StatusPending, store.StatusOK, store.StatusInsufficientSources, store.StatusFailed:
			filters.Status = status
		default:
			return filters, fmt.Errorf("status: must be pending, ok, insufficient_sources, or failed")
		}
	}
	return filters, nil
}

func parseIntFilter(params url.Values, key string, low, high int64) (*int, error) {
	if !params.Has(key) {
		return nil, nil
	}
	value, err := strconv.Atoi(params.Get(key))
	if err != nil || int64(value) < low || int64(value) > high {
		return nil, fmt.Errorf("%s: must be an integer between %d and %d", key, low, high)
	}
	return &value, nil
}

func parseBoolFilter(params url.Values, key string) (*bool, error) {
	if !params.Has(key) {
		return nil, nil
	}
	switch params.Get(key) {
	case "true":
		return new(true), nil
	case "false":
		return new(false), nil
	default:
		return nil, fmt.Errorf("%s: must be true or false", key)
	}
}
