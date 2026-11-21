package extapi

import (
	"net/http"
	"testing"

	"github.com/Resinat/Resin/internal/api"
)

func TestExtensionRouteHook(t *testing.T) {
	const path = "/api/v1/ext/test-hook"
	t.Run("installed", func(t *testing.T) {
		restore := api.SetExtensionRoutes(func(authed *http.ServeMux) {
			authed.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			})
		})
		defer restore()

		srv := newTestServer(defaultBodyLimit)
		requireAPIError(t, request(srv, http.MethodGet, path, "", ""), http.StatusUnauthorized, "UNAUTHORIZED", "")
		requireAPIError(t, request(srv, http.MethodGet, path, "wrong", ""), http.StatusUnauthorized, "UNAUTHORIZED", "")
		if rec := request(srv, http.MethodGet, path, "tok", ""); rec.Code != http.StatusNoContent {
			t.Errorf("status with admin token = %d, want %d", rec.Code, http.StatusNoContent)
		}
	})

	srv := newTestServer(defaultBodyLimit)
	if rec := request(srv, http.MethodGet, path, "tok", ""); rec.Code != http.StatusNotFound {
		t.Errorf("status after restoring hook = %d, want %d", rec.Code, http.StatusNotFound)
	}
}
