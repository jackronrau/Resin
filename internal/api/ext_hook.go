package api

import (
	"net/http"
	"sync"
)

var extensionRoutes struct {
	mu sync.Mutex
	fn func(authed *http.ServeMux)
}

// SetExtensionRoutes sets the route installer for future servers and returns a
// function that restores the previous installer.
func SetExtensionRoutes(fn func(authed *http.ServeMux)) (restore func()) {
	extensionRoutes.mu.Lock()
	previous := extensionRoutes.fn
	extensionRoutes.fn = fn
	extensionRoutes.mu.Unlock()

	return func() {
		extensionRoutes.mu.Lock()
		extensionRoutes.fn = previous
		extensionRoutes.mu.Unlock()
	}
}

func applyExtensionRoutes(authed *http.ServeMux) {
	extensionRoutes.mu.Lock()
	fn := extensionRoutes.fn
	extensionRoutes.mu.Unlock()

	if fn != nil {
		fn(authed)
	}
}
