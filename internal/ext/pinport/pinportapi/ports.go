package pinportapi

import (
	"net/http"
	"net/netip"
	"strings"

	"github.com/Resinat/Resin/internal/api"
	"github.com/Resinat/Resin/internal/ext/pinport"
	"github.com/Resinat/Resin/internal/ext/pinport/store"
)

type portView struct {
	ID                string              `json:"id"`
	Port              int                 `json:"port"`
	IP                string              `json:"ip"`
	Label             string              `json:"label"`
	ForceShared       bool                `json:"force_shared"`
	Enabled           bool                `json:"enabled"`
	PreferredNodeHash string              `json:"preferred_node_hash"`
	CreatedAtNS       int64               `json:"created_at_ns"`
	UpdatedAtNS       int64               `json:"updated_at_ns"`
	LastSwitchedAtNS  *int64              `json:"last_switched_at_ns"`
	SwitchHistory     []store.SwitchEvent `json:"switch_history"`
	Status            string              `json:"status"`
	HealthyNodes      int                 `json:"healthy_nodes"`
	ActiveConnections int64               `json:"active_connections"`
	BytesUp           uint64              `json:"bytes_up"`
	BytesDown         uint64              `json:"bytes_down"`
	ListenError       string              `json:"listen_error,omitempty"`
	Country           string              `json:"country"`
	Quality           *Quality            `json:"quality"`
}

func viewPort(info pinport.PortInfo, country string) portView {
	return portView{
		ID:                info.ID,
		Port:              info.Port,
		IP:                info.IP.String(),
		Label:             info.Label,
		ForceShared:       info.ForceShared,
		Enabled:           info.Enabled,
		PreferredNodeHash: info.PreferredNodeHash,
		CreatedAtNS:       info.CreatedAtNS,
		UpdatedAtNS:       info.UpdatedAtNS,
		LastSwitchedAtNS:  info.LastSwitchedAtNS,
		SwitchHistory:     info.SwitchHistory,
		Status:            info.Status,
		HealthyNodes:      info.HealthyNodes,
		ActiveConnections: info.ActiveConns,
		BytesUp:           info.BytesUp,
		BytesDown:         info.BytesDown,
		ListenError:       info.ListenError,
		Country:           country,
	}
}

func (h handlers) addQuality(ports []portView) error {
	if h.deps.Quality == nil || len(ports) == 0 {
		return nil
	}
	ips := make([]string, 0, len(ports))
	for _, port := range ports {
		ips = append(ips, port.IP)
	}
	summaries, err := h.deps.Quality.Summaries(ips)
	if err != nil {
		return err
	}
	for i := range ports {
		if quality, ok := summaries[ports[i].IP]; ok {
			ports[i].Quality = &quality
		}
	}
	return nil
}

func (h handlers) list(w http.ResponseWriter, r *http.Request) {
	page, err := api.ParsePagination(r)
	if err != nil {
		writeInvalidArgument(w, err.Error())
		return
	}
	query := r.URL.Query()
	status := query.Get("status")
	switch status {
	case "", pinport.StatusActive, pinport.StatusDegraded, pinport.StatusDown, pinport.StatusDisabled:
	default:
		writeInvalidArgument(w, "status: must be active, degraded, down, or disabled")
		return
	}
	country := strings.ToLower(query.Get("country"))
	label := strings.ToLower(query.Get("label"))
	ports, err := h.deps.Service.List(r.Context())
	if err != nil {
		writeServiceError(w, err)
		return
	}
	// Service.List returns bindings in ascending port order.
	items := make([]portView, 0, len(ports))
	for _, port := range ports {
		if status != "" && port.Status != status {
			continue
		}
		if !strings.Contains(strings.ToLower(port.Label), label) {
			continue
		}
		portCountry := h.deps.country(port.IP)
		if country != "" && portCountry != country {
			continue
		}
		items = append(items, viewPort(port, portCountry))
	}
	response := api.PageResponse[portView]{
		Items:  api.PaginateSlice(items, page),
		Total:  len(items),
		Limit:  page.Limit,
		Offset: page.Offset,
	}
	if err := h.addQuality(response.Items); err != nil {
		writeServiceError(w, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, response)
}

type createBody struct {
	IP          string `json:"ip"`
	Port        int    `json:"port"`
	Label       string `json:"label"`
	ForceShared bool   `json:"force_shared"`
}

func (h handlers) create(w http.ResponseWriter, r *http.Request) {
	var body createBody
	if err := api.DecodeBody(r, &body); err != nil {
		writeInvalidArgument(w, err.Error())
		return
	}
	ip, err := netip.ParseAddr(body.IP)
	if err != nil || !ip.Is4() {
		writeInvalidArgument(w, "ip: must be an IPv4 address")
		return
	}
	if err := validateLabel(body.Label); err != nil {
		writeInvalidArgument(w, err.Error())
		return
	}
	port, err := h.deps.Service.Create(r.Context(), pinport.CreateRequest{
		IP: ip, Port: body.Port, Label: body.Label, ForceShared: body.ForceShared,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	// The binding is committed even if its quality metadata is unavailable.
	item, _ := h.enrichPort(port)
	api.WriteJSON(w, http.StatusCreated, item)
}

func (h handlers) get(w http.ResponseWriter, r *http.Request) {
	port, err := h.deps.Service.Get(r.Context(), api.PathParam(r, "id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	item, err := h.enrichPort(port)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, item)
}

type patchBody struct {
	Label       *string `json:"label"`
	Enabled     *bool   `json:"enabled"`
	ForceShared *bool   `json:"force_shared"`
}

func (h handlers) patch(w http.ResponseWriter, r *http.Request) {
	var body patchBody
	if err := api.DecodeBody(r, &body); err != nil {
		writeInvalidArgument(w, err.Error())
		return
	}
	if body.Label == nil && body.Enabled == nil && body.ForceShared == nil {
		writeInvalidArgument(w, "at least one of label, enabled, or force_shared is required")
		return
	}
	if body.Label != nil {
		if err := validateLabel(*body.Label); err != nil {
			writeInvalidArgument(w, err.Error())
			return
		}
	}
	port, err := h.deps.Service.Patch(r.Context(), api.PathParam(r, "id"), pinport.PatchRequest(body))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	// The update is committed even if its quality metadata is unavailable.
	item, _ := h.enrichPort(port)
	api.WriteJSON(w, http.StatusOK, item)
}

func (h handlers) delete(w http.ResponseWriter, r *http.Request) {
	if err := h.deps.Service.Delete(r.Context(), api.PathParam(r, "id")); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handlers) enrichPort(port pinport.PortInfo) (portView, error) {
	items := []portView{viewPort(port, h.deps.country(port.IP))}
	err := h.addQuality(items)
	return items[0], err
}
