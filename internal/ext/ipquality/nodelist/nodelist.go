// Package nodelist adds IP quality summaries to the management API node list.
package nodelist

import (
	"net/http"

	"github.com/Resinat/Resin/internal/api"
	"github.com/Resinat/Resin/internal/ext/ipquality/store"
	"github.com/Resinat/Resin/internal/service"
)

// QualitySource returns the summaries available for a batch of egress IPs.
type QualitySource interface {
	Summaries(ips []string) (map[string]store.Summary, error)
}

// Extension implements the optional node list hook.
type Extension struct {
	source QualitySource
}

var (
	_ QualitySource         = (*store.Store)(nil)
	_ api.NodeListExtension = (*Extension)(nil)
)

// New creates an extension for registration with api.SetNodeListExtension.
func New(source QualitySource) *Extension {
	return &Extension{source: source}
}

type nodeSummary struct {
	service.NodeSummary
	QualityScore  *int    `json:"quality_score"`
	QualityUsage  *string `json:"quality_usage"`
	QualityNative *bool   `json:"quality_native"`
}

type pageResponse struct {
	api.PageResponse[nodeSummary]
	UniqueEgressIPs        int `json:"unique_egress_ips"`
	UniqueHealthyEgressIPs int `json:"unique_healthy_egress_ips"`
}

// ServeNodeList filters and sorts nodes using quality data before paginating.
func (e *Extension) ServeNodeList(w http.ResponseWriter, r *http.Request, nodes []service.NodeSummary, upstreamSort func([]service.NodeSummary, string, string)) bool {
	query, err := parseQuery(r)
	if err != nil {
		api.WriteError(w, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error())
		return true
	}

	seen := make(map[string]struct{})
	var ips []string
	for _, n := range nodes {
		if _, ok := seen[n.EgressIP]; n.EgressIP != "" && !ok {
			seen[n.EgressIP] = struct{}{}
			ips = append(ips, n.EgressIP)
		}
	}
	summaries, err := e.source.Summaries(ips)
	if err != nil {
		api.WriteError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
		return true
	}

	matches := nodes[:0]
	clear(seen)
	healthy := make(map[string]struct{})
	for _, n := range nodes {
		if !query.matches(summaries[n.EgressIP]) {
			continue
		}
		matches = append(matches, n)
		if n.EgressIP != "" {
			seen[n.EgressIP] = struct{}{}
			if n.IsHealthyAndEnabled() {
				healthy[n.EgressIP] = struct{}{}
			}
		}
	}
	if !sortByQuality(matches, summaries, query.sorting) {
		upstreamSort(matches, query.sorting.SortBy, query.sorting.SortOrder)
	}

	page := api.PaginateSlice(matches, query.pagination)
	items := make([]nodeSummary, 0, len(page))
	for _, n := range page {
		summary := summaries[n.EgressIP]
		items = append(items, nodeSummary{
			NodeSummary:   n,
			QualityScore:  summary.Score,
			QualityUsage:  summary.Usage,
			QualityNative: summary.Native,
		})
	}
	api.WriteJSON(w, http.StatusOK, pageResponse{
		PageResponse: api.PageResponse[nodeSummary]{
			Items:  items,
			Total:  len(matches),
			Limit:  query.pagination.Limit,
			Offset: query.pagination.Offset,
		},
		UniqueEgressIPs:        len(seen),
		UniqueHealthyEgressIPs: len(healthy),
	})
	return true
}
