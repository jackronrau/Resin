package extapi

import (
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/Resinat/Resin/internal/api"
	"github.com/Resinat/Resin/internal/ext/extconfig"
)

// RegisterConfig adds the routes for reading and updating extension settings.
func RegisterConfig(r *Registry, m *extconfig.Manager) {
	r.Register(func(mux *http.ServeMux) {
		mux.HandleFunc("GET /api/v1/ext/config", func(w http.ResponseWriter, r *http.Request) {
			api.WriteJSON(w, http.StatusOK, m.Snapshot())
		})
		mux.HandleFunc("PATCH /api/v1/ext/config", func(w http.ResponseWriter, r *http.Request) {
			patchConfig(w, r, m)
		})
	})
}

func patchConfig(w http.ResponseWriter, r *http.Request, m *extconfig.Manager) {
	if r.Body == nil {
		api.WriteError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "request body is required")
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			api.WriteError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE",
				fmt.Sprintf("request body too large (max %d bytes)", maxErr.Limit))
			return
		}
		api.WriteError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "failed to read body")
		return
	}

	cfg, err := m.Patch(body)
	if err != nil {
		// Manager.Patch reports JSON decoding and field errors as ValidationError.
		var invalid *extconfig.ValidationError
		if errors.As(err, &invalid) {
			api.WriteError(w, http.StatusBadRequest, "INVALID_ARGUMENT", invalid.Error())
			return
		}
		api.WriteError(w, http.StatusInternalServerError, "INTERNAL", "failed to persist extension configuration")
		return
	}
	api.WriteJSON(w, http.StatusOK, cfg)
}
