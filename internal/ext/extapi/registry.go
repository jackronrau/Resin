package extapi

import "net/http"

// Registry collects installers for extension routes.
type Registry struct {
	installers []func(*http.ServeMux)
}

// Register adds an installer to the registry.
func (r *Registry) Register(fn func(mux *http.ServeMux)) {
	r.installers = append(r.installers, fn)
}

// Install calls the installers in registration order.
func (r *Registry) Install(mux *http.ServeMux) {
	for _, install := range r.installers {
		install(mux)
	}
}
