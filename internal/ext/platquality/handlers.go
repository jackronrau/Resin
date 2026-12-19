package platquality

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/Resinat/Resin/internal/api"
	"github.com/Resinat/Resin/internal/ext/extapi"
)

const (
	route            = "/api/v1/ext/platform-quality-rules"
	maxRuleBodyBytes = 64 << 10 // defense-in-depth per-handler cap alongside api.RequestBodyLimitMiddleware
)

// Register installs the platform quality rule endpoints on the extension API registry.
func Register(registry *extapi.Registry, svc *Service) {
	h := handlers{svc: svc}
	registry.Register(func(mux *http.ServeMux) {
		mux.HandleFunc("GET "+route, h.list)
		mux.HandleFunc("GET "+route+"/{platform_id}", h.get)
		mux.HandleFunc("PUT "+route+"/{platform_id}", h.put)
		mux.HandleFunc("DELETE "+route+"/{platform_id}", h.delete)
	})
}

type handlers struct {
	svc *Service
}

type listResponse struct {
	Items []RuleView `json:"items"`
}

type upsertRequest struct {
	MinScore         *int     `json:"min_score"`
	AllowedUsages    []string `json:"allowed_usages"`
	MaxBlacklistHits *int     `json:"max_blacklist_hits"`
	RequireNative    bool     `json:"require_native"`
	AllowUnchecked   *bool    `json:"allow_unchecked"`
}

func (h handlers) list(w http.ResponseWriter, _ *http.Request) {
	api.WriteJSON(w, http.StatusOK, listResponse{Items: h.svc.ListRules()})
}

func (h handlers) get(w http.ResponseWriter, r *http.Request) {
	platformID := strings.TrimSpace(r.PathValue("platform_id"))
	if platformID == "" {
		api.WriteError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "platform_id is required")
		return
	}
	view, err := h.svc.GetRule(platformID)
	if err != nil {
		if errors.Is(err, ErrRuleNotFound) {
			api.WriteError(w, http.StatusNotFound, "NOT_FOUND", err.Error())
			return
		}
		api.WriteError(w, http.StatusInternalServerError, "INTERNAL", err.Error())
		return
	}
	api.WriteJSON(w, http.StatusOK, view)
}

func (h handlers) put(w http.ResponseWriter, r *http.Request) {
	platformID := strings.TrimSpace(r.PathValue("platform_id"))
	if platformID == "" {
		api.WriteError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "platform_id is required")
		return
	}
	if r.Body == nil {
		api.WriteError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "request body is required")
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRuleBodyBytes))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			api.WriteError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE",
				fmt.Sprintf("request body too large (max %d bytes)", maxErr.Limit))
			return
		}
		api.WriteError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "failed to read request body")
		return
	}

	var req *upsertRequest
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		api.WriteError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "invalid JSON body: "+err.Error())
		return
	}
	if req == nil {
		api.WriteError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "request body must be a JSON object")
		return
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		api.WriteError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "request body must contain a single JSON object")
		return
	}

	allowUnchecked := true
	if req.AllowUnchecked != nil {
		allowUnchecked = *req.AllowUnchecked
	}
	rule := Rule{
		PlatformID:       platformID,
		MinScore:         req.MinScore,
		AllowedUsages:    req.AllowedUsages,
		MaxBlacklistHits: req.MaxBlacklistHits,
		RequireNative:    req.RequireNative,
		AllowUnchecked:   allowUnchecked,
	}

	view, err := h.svc.UpsertRule(platformID, rule)
	if err != nil {
		if errors.Is(err, ErrPlatformNotFound) {
			api.WriteError(w, http.StatusNotFound, "NOT_FOUND", err.Error())
			return
		}
		if errors.Is(err, ErrInvalidRule) {
			api.WriteError(w, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error())
			return
		}
		api.WriteError(w, http.StatusInternalServerError, "INTERNAL", "failed to persist platform quality rule")
		return
	}
	api.WriteJSON(w, http.StatusOK, view)
}

func (h handlers) delete(w http.ResponseWriter, r *http.Request) {
	platformID := strings.TrimSpace(r.PathValue("platform_id"))
	if platformID == "" {
		api.WriteError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "platform_id is required")
		return
	}
	if err := h.svc.DeleteRule(platformID); err != nil {
		if errors.Is(err, ErrRuleNotFound) {
			api.WriteError(w, http.StatusNotFound, "NOT_FOUND", err.Error())
			return
		}
		api.WriteError(w, http.StatusInternalServerError, "INTERNAL", "failed to delete platform quality rule")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
