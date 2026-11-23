package pinportapi

import (
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"

	"github.com/Resinat/Resin/internal/api"
	"github.com/Resinat/Resin/internal/ext/pinport"
	"github.com/Resinat/Resin/internal/ext/pinport/recommend"
)

type itemsResponse[T any] struct {
	Items []T `json:"items"`
}

type batchBody struct {
	Country     string `json:"country"`
	Usage       string `json:"usage"`
	MinScore    *int   `json:"min_score"`
	Native      *bool  `json:"native"`
	Count       int    `json:"count"`
	LabelPrefix string `json:"label_prefix"`
}

func (h handlers) batch(w http.ResponseWriter, r *http.Request) {
	var body batchBody
	if err := api.DecodeBody(r, &body); err != nil {
		writeInvalidArgument(w, err.Error())
		return
	}
	if body.Count < 1 || body.Count > 100 {
		writeInvalidArgument(w, "count: must be between 1 and 100")
		return
	}
	if body.MinScore != nil && (*body.MinScore < 0 || *body.MinScore > 100) {
		writeInvalidArgument(w, "min_score: must be between 0 and 100")
		return
	}
	if err := validateLabel(body.LabelPrefix); err != nil {
		writeInvalidArgument(w, "label_prefix: "+err.Error())
		return
	}
	requests := make([]pinport.CreateRequest, body.Count)
	for i := range requests {
		label := ""
		if body.LabelPrefix != "" {
			label = body.LabelPrefix + "-" + strconv.Itoa(i+1)
		}
		if err := validateLabel(label); err != nil {
			writeInvalidArgument(w, fmt.Sprintf("label_prefix generates an invalid label for item %d: %v", i+1, err))
			return
		}
		requests[i].Label = label
	}

	ports, err := h.deps.Service.List(r.Context())
	if err != nil {
		writeServiceError(w, err)
		return
	}
	candidates, summaries, err := h.candidates(ports, pinport.PortInfo{})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	selected := recommend.SelectForBatch(candidates, recommend.BatchFilter{
		Country: body.Country, Usage: body.Usage, MinScore: body.MinScore, Native: body.Native, Count: body.Count,
	})
	if len(selected) < body.Count {
		api.WriteError(w, http.StatusConflict, "CONFLICT", fmt.Sprintf("%d candidates matched, %d required", len(selected), body.Count))
		return
	}
	for i, candidate := range selected {
		requests[i].IP = candidate.IP
	}
	created, err := h.deps.Service.CreateMany(r.Context(), requests)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	items := make([]portView, 0, len(created))
	for i, port := range created {
		item := viewPort(port, selected[i].Country)
		if quality, ok := summaries[item.IP]; ok {
			item.Quality = &quality
		}
		items = append(items, item)
	}
	api.WriteJSON(w, http.StatusCreated, itemsResponse[portView]{Items: items})
}

type recommendationView struct {
	IP           string   `json:"ip"`
	Country      string   `json:"country"`
	HealthyNodes int      `json:"healthy_nodes"`
	Occupied     bool     `json:"occupied"`
	SameCountry  bool     `json:"same_country"`
	SameUsage    bool     `json:"same_usage"`
	Quality      *Quality `json:"quality"`
}

func (h handlers) recommendations(w http.ResponseWriter, r *http.Request) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeInvalidArgument(w, err.Error())
		return
	}
	allowShared := false
	if query.Has("force_shared") {
		allowShared, err = strconv.ParseBool(query.Get("force_shared"))
		if err != nil {
			writeInvalidArgument(w, "force_shared: must be true or false")
			return
		}
	}
	limit := 20
	if query.Has("limit") {
		limit, err = strconv.Atoi(query.Get("limit"))
		if err != nil || limit < 1 || limit > 200 {
			writeInvalidArgument(w, "limit: must be an integer between 1 and 200")
			return
		}
	}

	ports, err := h.deps.Service.List(r.Context())
	if err != nil {
		writeServiceError(w, err)
		return
	}
	id := api.PathParam(r, "id")
	index := slices.IndexFunc(ports, func(port pinport.PortInfo) bool { return port.ID == id })
	if index < 0 {
		writeServiceError(w, pinport.ErrNotFound)
		return
	}
	port := ports[index]
	candidates, summaries, err := h.candidates(ports, port)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	origin := recommend.Origin{IP: port.IP, Country: h.deps.country(port.IP)}
	if usage := summaries[port.IP.String()].Usage; usage != nil {
		origin.Usage = *usage
	}
	ranked := recommend.Rank(origin, candidates, allowShared, limit)
	items := make([]recommendationView, 0, len(ranked))
	for _, result := range ranked {
		item := recommendationView{
			IP: result.IP.String(), Country: result.Country, HealthyNodes: result.HealthyNodes,
			Occupied: result.Occupied, SameCountry: result.SameCountry, SameUsage: result.SameUsage,
		}
		if quality, ok := summaries[item.IP]; ok {
			item.Quality = &quality
		}
		items = append(items, item)
	}
	api.WriteJSON(w, http.StatusOK, itemsResponse[recommendationView]{Items: items})
}

func (h handlers) candidates(ports []pinport.PortInfo, origin pinport.PortInfo) ([]recommend.Candidate, map[string]Quality, error) {
	if h.deps.Candidates == nil {
		return nil, nil, nil
	}
	occupied := make(map[netip.Addr]bool, len(ports))
	for _, port := range ports {
		// Disabled bindings still reserve their IP for non-shared use.
		if port.ID != origin.ID {
			occupied[port.IP] = true
		}
	}
	var candidates []recommend.Candidate
	var ips []string
	for _, candidate := range h.deps.Candidates.EgressIPs() {
		if !candidate.IP.Is4() || candidate.IP == origin.IP {
			continue
		}
		candidates = append(candidates, recommend.Candidate{
			IP: candidate.IP, Country: h.deps.country(candidate.IP),
			HealthyNodes: candidate.HealthyNodes, Occupied: occupied[candidate.IP],
		})
		ips = append(ips, candidate.IP.String())
	}
	if h.deps.Quality == nil || len(candidates) == 0 {
		return candidates, nil, nil
	}
	if origin.IP.IsValid() {
		ips = append(ips, origin.IP.String())
	}
	summaries, err := h.deps.Quality.Summaries(ips)
	if err != nil {
		return nil, nil, err
	}
	for i := range candidates {
		quality := summaries[candidates[i].IP.String()]
		candidates[i].Score = quality.Score
		candidates[i].Native = quality.Native
		if quality.Usage != nil {
			candidates[i].Usage = *quality.Usage
		}
	}
	return candidates, summaries, nil
}

func (h handlers) switchIP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ToIP string `json:"to_ip"`
	}
	if err := api.DecodeBody(r, &body); err != nil {
		writeInvalidArgument(w, err.Error())
		return
	}
	ip, err := netip.ParseAddr(body.ToIP)
	if err != nil || !ip.Is4() {
		writeInvalidArgument(w, "to_ip: must be an IPv4 address")
		return
	}
	port, err := h.deps.Service.Switch(r.Context(), api.PathParam(r, "id"), ip)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	// The switch is committed even if its quality metadata is unavailable.
	item, _ := h.enrichPort(port)
	api.WriteJSON(w, http.StatusOK, item)
}
