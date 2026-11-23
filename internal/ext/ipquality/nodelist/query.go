package nodelist

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/Resinat/Resin/internal/api"
	"github.com/Resinat/Resin/internal/ext/ipquality/store"
)

var usageOrder = []string{"mobile", "hosting", "residential", "business"}

type nodeListQuery struct {
	sorting       api.Sorting
	pagination    api.Pagination
	minScore      *int
	maxScore      *int
	usage         []string
	native        *bool
	hasPinnedPort *bool
}

func parseQuery(r *http.Request) (nodeListQuery, error) {
	var query nodeListQuery
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return query, fmt.Errorf("query: invalid encoding")
	}
	query.sorting, err = api.ParseSorting(r,
		[]string{"tag", "created_at", "failure_count", "region", "quality_score", "quality_usage", "quality_native"},
		"tag", "asc")
	if err != nil {
		return query, err
	}
	query.pagination, err = api.ParsePagination(r)
	if err != nil {
		return query, err
	}

	query.minScore, err = parseScore(values, "min_quality_score")
	if err != nil {
		return query, err
	}
	query.maxScore, err = parseScore(values, "max_quality_score")
	if err != nil {
		return query, err
	}
	if query.minScore != nil && query.maxScore != nil && *query.minScore > *query.maxScore {
		return query, fmt.Errorf("min_quality_score: must be <= max_quality_score")
	}
	if values.Has("quality_usage") {
		for usage := range strings.SplitSeq(values.Get("quality_usage"), ",") {
			usage = strings.TrimSpace(usage)
			if !slices.Contains(usageOrder, usage) {
				return query, fmt.Errorf("quality_usage: must be a comma-separated list of %v", usageOrder)
			}
			query.usage = append(query.usage, usage)
		}
	}
	if values.Has("quality_native") {
		native, err := strconv.ParseBool(values.Get("quality_native"))
		if err != nil {
			return query, fmt.Errorf("quality_native: must be true or false")
		}
		query.native = &native
	}
	if values.Has("has_pinned_port") {
		value := values.Get("has_pinned_port")
		if value != "true" && value != "false" {
			return query, fmt.Errorf("has_pinned_port: must be true or false")
		}
		hasPinnedPort := value == "true"
		query.hasPinnedPort = &hasPinnedPort
	}
	return query, nil
}

func parseScore(values url.Values, key string) (*int, error) {
	if !values.Has(key) {
		return nil, nil
	}
	score, err := strconv.Atoi(values.Get(key))
	if err != nil || score < 0 || score > 100 {
		return nil, fmt.Errorf("%s: must be an integer from 0 to 100", key)
	}
	return &score, nil
}

func (q nodeListQuery) matches(s store.Summary, hasPinnedPort bool) bool {
	if q.minScore != nil && (s.Score == nil || *s.Score < *q.minScore) {
		return false
	}
	if q.maxScore != nil && (s.Score == nil || *s.Score > *q.maxScore) {
		return false
	}
	if len(q.usage) > 0 && (s.Usage == nil || !slices.Contains(q.usage, *s.Usage)) {
		return false
	}
	if q.native != nil && (s.Native == nil || *s.Native != *q.native) {
		return false
	}
	return q.hasPinnedPort == nil || *q.hasPinnedPort == hasPinnedPort
}
