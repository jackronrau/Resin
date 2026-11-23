// Package pinportapi serves pinned-port management routes on Resin's admin API.
package pinportapi

import (
	"net/http"

	"github.com/Resinat/Resin/internal/ext/extapi"
)

const route = "/api/v1/ext/pinned-ports"

type handlers struct{ deps Deps }

// Register adds the pinned-port management routes to the extension registry.
func Register(reg *extapi.Registry, deps Deps) {
	h := handlers{deps: deps}
	reg.Register(func(mux *http.ServeMux) {
		mux.HandleFunc("GET "+route, h.list)
		mux.HandleFunc("POST "+route, h.create)
		// Literal paths such as /export and /batch take precedence over /{id}
		// when registered for the same method.
		mux.HandleFunc("GET "+route+"/{id}", h.get)
		mux.HandleFunc("PATCH "+route+"/{id}", h.patch)
		mux.HandleFunc("DELETE "+route+"/{id}", h.delete)
	})
}
