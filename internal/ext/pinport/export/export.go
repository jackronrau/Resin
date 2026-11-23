// Package export renders connection details for pinned SOCKS5 ports.
package export

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Entry describes a pinned port and its exit IP.
type Entry struct {
	ID      string
	Port    int
	Label   string
	IP      string
	Country string
}

func (e Entry) username() string {
	if e.Label == "" {
		return "port-" + strconv.Itoa(e.Port)
	}
	return e.Label
}

// Params supplies the bare public host and optional proxy token.
type Params struct {
	Host  string
	Token string
}

// Format describes an export format and its renderer.
type Format struct {
	Name        string
	ContentType string
	Description string
	Render      func(entries []Entry, p Params) ([]byte, error)
}

// Registry holds export formats by name. Its zero value is ready to use.
type Registry struct {
	formats map[string]Format
}

// Register adds a format and panics if its name is already registered.
func (r *Registry) Register(f Format) {
	if _, exists := r.formats[f.Name]; exists {
		panic(fmt.Sprintf("export format %q is already registered", f.Name))
	}
	if r.formats == nil {
		r.formats = make(map[string]Format)
	}
	r.formats[f.Name] = f
}

// Lookup returns the format registered under name.
func (r *Registry) Lookup(name string) (Format, bool) {
	f, ok := r.formats[name]
	return f, ok
}

// Names returns the registered format names in sorted order.
func (r *Registry) Names() []string {
	return slices.Sorted(maps.Keys(r.formats))
}

// Default returns a new registry with all built-in formats.
func Default() *Registry {
	const plain = "text/plain; charset=utf-8"
	const omit = " The password is omitted when the token is empty."
	const webrtc = " These ports do not support UDP. Set WebRTC in BitBrowser to Replace or Disable."
	r := &Registry{}
	r.Register(Format{"uri", plain, "SOCKS5 URLs." + omit + webrtc, renderURI})
	r.Register(Format{"hpup", plain, "Host and port followed by credentials." + omit + webrtc, renderHPUP})
	r.Register(Format{"upahp", plain, "Credentials followed by host and port." + omit + webrtc, renderUPAHP})
	r.Register(Format{"csv", "text/csv; charset=utf-8", "CSV with an empty pass column when the token is empty." + webrtc, renderCSV})
	r.Register(Format{"json", "application/json", "JSON array of pinned ports." + omit + webrtc, renderJSON})
	r.Register(Format{"bitbrowser", plain, "BitBrowser bulk import lines." + omit + webrtc, renderHPUP})
	return r
}

// FieldError identifies a field that the selected format cannot represent.
type FieldError struct {
	ID     string
	Port   int
	Field  string
	Reason string
}

func (e *FieldError) Error() string {
	return fmt.Sprintf("pinned port %q (%d) has an unrepresentable %s field (%s)", e.ID, e.Port, e.Field, e.Reason)
}

// CountriesHeader returns the value for X-Resin-Export-Countries in entry order.
func CountriesHeader(entries []Entry) string {
	values := make([]string, 0, len(entries))
	for _, entry := range entries {
		values = append(values, strconv.Itoa(entry.Port)+"="+entry.Country)
	}
	return strings.Join(values, ",")
}
