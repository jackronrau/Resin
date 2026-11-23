// Package ipqapi serves the IP quality extension on the admin API.
package ipqapi

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"slices"

	"github.com/Resinat/Resin/internal/api"
	"github.com/Resinat/Resin/internal/ext/extapi"
	"github.com/Resinat/Resin/internal/ext/ipquality"
	"github.com/Resinat/Resin/internal/ext/ipquality/checkservice"
	"github.com/Resinat/Resin/internal/ext/ipquality/store"
)

const route = "/api/v1/ext/ip-quality"

// Register adds the IP quality routes to the extension registry. A nil
// pinnedIPChecker treats all IPs as unpinned.
func Register(registry *extapi.Registry, records *store.Store, service *ipquality.Service, pinnedIPChecker func(netip.Addr) bool) {
	h := handlers{records: records, service: service, isPinned: pinnedIPChecker}
	registry.Register(func(mux *http.ServeMux) {
		mux.HandleFunc("GET "+route, h.list)
		mux.HandleFunc("GET "+route+"/stats", h.stats)
		mux.HandleFunc("GET "+route+"/{ip}", h.detail)
		mux.HandleFunc("POST "+route+"/{ip}/actions/recheck", h.recheck)
	})
}

type handlers struct {
	records  *store.Store
	service  *ipquality.Service
	isPinned func(netip.Addr) bool
}

type summary struct {
	IP            string  `json:"ip"`
	Status        string  `json:"status"`
	Score         *int    `json:"score"`
	Usage         *string `json:"usage"`
	UsageDisputed bool    `json:"usage_disputed"`
	IsNative      *bool   `json:"is_native"`
	Country       *string `json:"country"`
	ASN           *int    `json:"asn"`
	ASOrg         *string `json:"as_org"`
	BlacklistHits *int    `json:"blacklist_hits"`
	SourceCount   int     `json:"source_count"`
	CheckedAtNS   int64   `json:"checked_at_ns"`
	UpdatedAtNS   int64   `json:"updated_at_ns"`
}

type detail struct {
	summary
	Sources      []checkservice.SourceStatus `json:"sources"`
	CheckSummary *checkservice.ResultSummary `json:"check_summary"`
	Raw          json.RawMessage             `json:"raw"`
}

func summarize(record store.Record) summary {
	return summary{
		IP: record.IP, Status: record.Status, Score: record.Score, Usage: record.Usage,
		UsageDisputed: record.UsageDisputed, IsNative: record.IsNative, Country: record.Country,
		ASN: record.ASN, ASOrg: record.ASOrg, BlacklistHits: record.BlacklistHits,
		SourceCount: record.SourceCount, CheckedAtNS: record.CheckedAtNS, UpdatedAtNS: record.UpdatedAtNS,
	}
}

func (h handlers) list(w http.ResponseWriter, r *http.Request) {
	query, page, pinned, err := parseListQuery(r)
	if err != nil {
		api.WriteError(w, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error())
		return
	}
	response := api.PageResponse[summary]{Items: []summary{}, Limit: page.Limit, Offset: page.Offset}
	if pinned != nil && h.isPinned == nil && *pinned {
		api.WriteJSON(w, http.StatusOK, response)
		return
	}
	checkPinned := pinned != nil && h.isPinned != nil
	if checkPinned {
		// Apply pinned membership before counting and paging the matching records.
		query.Limit, query.Offset = 0, 0
	}
	rows, total, err := h.records.List(query)
	if err != nil {
		writeInternalError(w)
		return
	}
	if checkPinned {
		rows = slices.DeleteFunc(rows, func(row store.Record) bool {
			ip, _ := netip.ParseAddr(row.IP)
			return (ip.Is4() && h.isPinned(ip)) != *pinned
		})
		total = len(rows)
		rows = api.PaginateSlice(rows, page)
	}
	response.Total = total
	response.Items = make([]summary, 0, len(rows))
	for _, row := range rows {
		response.Items = append(response.Items, summarize(row))
	}
	api.WriteJSON(w, http.StatusOK, response)
}

func (h handlers) detail(w http.ResponseWriter, r *http.Request) {
	ip, ok := parseIP(w, r)
	if !ok {
		return
	}
	record, err := h.records.Get(ip.String())
	switch {
	case errors.Is(err, sql.ErrNoRows):
		api.WriteError(w, http.StatusNotFound, "NOT_FOUND", "IP quality record not found")
	case err != nil:
		writeInternalError(w)
	default:
		api.WriteJSON(w, http.StatusOK, detail{
			summary: summarize(*record), Sources: record.RiskScores.Sources,
			CheckSummary: record.RiskScores.Summary, Raw: record.Raw,
		})
	}
}

func (h handlers) recheck(w http.ResponseWriter, r *http.Request) {
	ip, ok := parseIP(w, r)
	if !ok {
		return
	}
	err := h.service.Recheck(ip)
	switch {
	case errors.Is(err, ipquality.ErrUnknownEgressIP):
		api.WriteError(w, http.StatusNotFound, "NOT_FOUND", "unknown egress IP")
	case err != nil:
		writeInternalError(w)
	default:
		w.WriteHeader(http.StatusAccepted)
	}
}

func (h handlers) stats(w http.ResponseWriter, _ *http.Request) {
	stats, err := h.service.Stats()
	if err != nil {
		writeInternalError(w)
		return
	}
	api.WriteJSON(w, http.StatusOK, struct {
		ipquality.Stats
		QueueLength int `json:"queue_length"`
	}{stats, stats.Queue.High + stats.Queue.Healthy + stats.Queue.Other})
}

func parseIP(w http.ResponseWriter, r *http.Request) (netip.Addr, bool) {
	ip, err := netip.ParseAddr(r.PathValue("ip"))
	if err != nil || !ip.Is4() {
		api.WriteError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "ip: must be an IPv4 address")
		return netip.Addr{}, false
	}
	return ip, true
}

func writeInternalError(w http.ResponseWriter) {
	api.WriteError(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
}
