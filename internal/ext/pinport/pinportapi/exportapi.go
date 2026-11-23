package pinportapi

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/Resinat/Resin/internal/api"
	"github.com/Resinat/Resin/internal/ext/pinport"
	"github.com/Resinat/Resin/internal/ext/pinport/export"
)

func (h handlers) exportPorts(w http.ResponseWriter, r *http.Request) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeInvalidArgument(w, err.Error())
		return
	}
	registry := export.Default()
	format, ok := registry.Lookup(query.Get("format"))
	if !ok {
		writeInvalidArgument(w, "format: must be one of "+strings.Join(registry.Names(), ", "))
		return
	}
	var params export.Params
	if h.deps.Config != nil {
		if cfg := h.deps.Config.Snapshot(); cfg != nil {
			params.Host = cfg.PublicHost
		}
	}
	if params.Host == "" {
		writeInvalidArgument(w, "public_host: must be configured before exporting ports")
		return
	}

	var ids []string
	requested := make(map[string]bool)
	if query.Has("ids") {
		ids = strings.Split(query.Get("ids"), ",")
		for _, id := range ids {
			requested[id] = false
		}
	}
	ports, err := h.deps.Service.List(r.Context())
	if err != nil {
		writeServiceError(w, err)
		return
	}
	// Service.List returns bindings in ascending port order.
	entries := make([]export.Entry, 0, len(ports))
	for _, port := range ports {
		if ids != nil {
			if _, ok := requested[port.ID]; !ok {
				continue
			}
			requested[port.ID] = true
		}
		entries = append(entries, export.Entry{
			ID: port.ID, Port: port.Port, Label: port.Label, IP: port.IP.String(), Country: h.deps.country(port.IP),
		})
	}
	for _, id := range ids {
		if !requested[id] {
			writeServiceError(w, fmt.Errorf("%w: %q", pinport.ErrNotFound, id))
			return
		}
	}

	if h.deps.ProxyToken != nil {
		params.Token = h.deps.ProxyToken()
	}
	body, err := format.Render(entries, params)
	if err != nil {
		var fieldErr *export.FieldError
		if errors.As(err, &fieldErr) {
			api.WriteError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE", fieldErr.Error())
			return
		}
		writeServiceError(w, err)
		return
	}
	w.Header().Set("Content-Type", format.ContentType)
	w.Header().Set("X-Resin-Export-Countries", export.CountriesHeader(entries))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
