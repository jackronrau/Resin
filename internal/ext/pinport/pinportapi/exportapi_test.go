package pinportapi

import (
	"encoding/csv"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Resinat/Resin/internal/api"
	"github.com/Resinat/Resin/internal/ext/extconfig"
	"github.com/Resinat/Resin/internal/ext/pinport"
	"github.com/Resinat/Resin/internal/ext/pinport/export"
)

const (
	exportHost  = "proxy.example.com"
	exportToken = "test-proxy-token"
	plainText   = "text/plain; charset=utf-8"
)

func TestPinnedPortsExportFormats(t *testing.T) {
	f := newExportFixture(t, exportHost, exportToken)
	handler := f.mux()
	second := createPort(t, handler, fmt.Sprintf(`{"ip":"192.0.2.2","label":"Canada","port":%d}`, f.startPort+1))
	first := createPort(t, handler, `{"ip":"192.0.2.1","label":"Work Profile"}`)
	ports := []portView{first, second}
	contentTypes := map[string]string{
		"uri": plainText, "hpup": plainText, "upahp": plainText, "bitbrowser": plainText,
		"csv": "text/csv; charset=utf-8", "json": "application/json",
	}
	names := export.Default().Names()
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			path := route + "/export?format=" + name
			rec := request(handler, http.MethodGet, path, "", "")
			requireStatus(t, rec, http.StatusOK)
			if got := rec.Header().Get("Content-Type"); got != contentTypes[name] {
				t.Fatalf("Content-Type = %q, want %q", got, contentTypes[name])
			}
			countries := fmt.Sprintf("%d=us,%d=ca", first.Port, second.Port)
			if got := rec.Header().Get("X-Resin-Export-Countries"); got != countries {
				t.Fatalf("X-Resin-Export-Countries = %q, want %q", got, countries)
			}
			assertExportBody(t, rec, name, ports)

			// Requested IDs may arrive in any order.
			reversed := request(handler, http.MethodGet, path+"&ids="+second.ID+","+first.ID, "", "")
			requireStatus(t, reversed, http.StatusOK)
			if reversed.Body.String() != rec.Body.String() || reversed.Header().Get("X-Resin-Export-Countries") != countries {
				t.Fatalf("export with reversed IDs = %s, headers = %v", reversed.Body, reversed.Header())
			}
		})
	}

	path := route + "/export?format=uri&ids="
	rec := request(handler, http.MethodGet, path+second.ID, "", "")
	requireStatus(t, rec, http.StatusOK)
	assertExportBody(t, rec, "uri", []portView{second})
	if got, want := rec.Header().Get("X-Resin-Export-Countries"), fmt.Sprintf("%d=ca", second.Port); got != want {
		t.Fatalf("filtered X-Resin-Export-Countries = %q, want %q", got, want)
	}
	rec = request(handler, http.MethodGet, path+first.ID+",missing", "", "")
	assertAPIError(t, rec, http.StatusNotFound, "NOT_FOUND", "missing")
	for _, query := range []string{"", "?format=unknown"} {
		rec = request(handler, http.MethodGet, route+"/export"+query, "", "")
		assertAPIError(t, rec, http.StatusBadRequest, "INVALID_ARGUMENT", strings.Join(names, ", "))
	}
}

func assertExportBody(t *testing.T, rec *httptest.ResponseRecorder, format string, ports []portView) {
	t.Helper()
	switch format {
	case "csv":
		rows, err := csv.NewReader(strings.NewReader(rec.Body.String())).ReadAll()
		requireOK(t, err)
		header := []string{"label", "host", "port", "user", "pass", "ip", "country", "timezone"}
		if len(rows) != len(ports)+1 || !slices.Equal(rows[0], header) {
			t.Fatalf("CSV rows = %q, want header %q and %d data rows", rows, header, len(ports))
		}
		for i, port := range ports {
			want := []string{port.Label, exportHost, strconv.Itoa(port.Port), port.Label, exportToken, port.IP, port.Country, ""}
			if got := rows[i+1]; !slices.Equal(got, want) {
				t.Fatalf("CSV row %d = %q, want %q", i, got, want)
			}
		}
	case "json":
		type row struct {
			ID       string `json:"id"`
			Label    string `json:"label"`
			Host     string `json:"host"`
			Port     int    `json:"port"`
			User     string `json:"user"`
			Password string `json:"password"`
			IP       string `json:"ip"`
			Country  string `json:"country"`
		}
		rows := decode[[]row](t, rec, http.StatusOK)
		if len(rows) != len(ports) {
			t.Fatalf("JSON rows = %+v, want %d", rows, len(ports))
		}
		for i, port := range ports {
			want := row{port.ID, port.Label, exportHost, port.Port, port.Label, exportToken, port.IP, port.Country}
			if got := rows[i]; got != want {
				t.Fatalf("JSON row %d = %+v, want %+v", i, got, want)
			}
		}
	default:
		lines := strings.Split(strings.TrimSuffix(rec.Body.String(), "\n"), "\n")
		if len(lines) != len(ports) {
			t.Fatalf("%s lines = %q, want %d", format, lines, len(ports))
		}
		for i, port := range ports {
			assertExportLine(t, format, lines[i], port)
		}
	}
}

func assertExportLine(t *testing.T, format, line string, port portView) {
	t.Helper()
	portNumber := strconv.Itoa(port.Port)
	switch format {
	case "uri":
		uri, err := url.Parse(line)
		requireOK(t, err)
		password, hasPassword := uri.User.Password()
		if uri.Scheme != "socks5" || uri.Host != net.JoinHostPort(exportHost, portNumber) ||
			uri.User.Username() != port.Label || !hasPassword || password != exportToken {
			t.Fatalf("URI = %q, want socks5 credentials and address for %+v", line, port)
		}
	case "hpup", "bitbrowser":
		want := []string{exportHost, portNumber, port.Label, exportToken}
		if got := strings.Split(line, ":"); !slices.Equal(got, want) {
			t.Fatalf("%s fields = %q, want %q", format, got, want)
		}
	case "upahp":
		credentials, address, ok := strings.Cut(line, "@")
		if !ok || !slices.Equal(strings.Split(credentials, ":"), []string{port.Label, exportToken}) ||
			!slices.Equal(strings.Split(address, ":"), []string{exportHost, portNumber}) {
			t.Fatalf("upahp line = %q, want credentials and address for %+v", line, port)
		}
	default:
		t.Fatalf("missing export assertions for format %q", format)
	}
}

func TestPinnedPortsExportNoPublicHost(t *testing.T) {
	handler := newFixture(t).mux()
	rec := request(handler, http.MethodGet, route+"/export?format=uri", "", "")
	assertAPIError(t, rec, http.StatusBadRequest, "INVALID_ARGUMENT", "public_host")
}

func TestPinnedPortsExportUnrepresentable(t *testing.T) {
	handler := newExportFixture(t, exportHost, exportToken).mux()
	port := createPort(t, handler, `{"ip":"192.0.2.1","label":"work:profile"}`)
	rec := request(handler, http.MethodGet, route+"/export?format=bitbrowser", "", "")
	assertExportFieldError(t, rec, port.ID, port.Port, "label")
}

func TestPinnedPortsExportUnrepresentableNewline(t *testing.T) {
	f := newExportFixture(t, exportHost, exportToken)
	port, err := f.deps.Service.Create(t.Context(), pinport.CreateRequest{
		IP: netip.MustParseAddr(firstIP), Label: "work\nprofile",
	})
	requireOK(t, err)
	handler := f.mux()
	for _, format := range []string{"bitbrowser", "hpup"} {
		t.Run(format, func(t *testing.T) {
			rec := request(handler, http.MethodGet, route+"/export?format="+format, "", "")
			assertExportFieldError(t, rec, port.ID, port.Port, "label")
		})
	}
}

func TestPinnedPortsExportIPv6Host(t *testing.T) {
	handler := newExportFixture(t, "2001:db8::1", exportToken).mux()
	port := createPort(t, handler, `{"ip":"192.0.2.1","label":"work"}`)
	rec := request(handler, http.MethodGet, route+"/export?format=uri", "", "")
	requireStatus(t, rec, http.StatusOK)
	uri, err := url.Parse(strings.TrimSpace(rec.Body.String()))
	requireOK(t, err)
	if want := fmt.Sprintf("[2001:db8::1]:%d", port.Port); uri.Host != want {
		t.Fatalf("URI host = %q, want %q", uri.Host, want)
	}
	rec = request(handler, http.MethodGet, route+"/export?format=bitbrowser", "", "")
	assertExportFieldError(t, rec, port.ID, port.Port, "host")
}

func TestPinnedPortsExportEmptyToken(t *testing.T) {
	handler := newExportFixture(t, exportHost, "").mux()
	port := createPort(t, handler, `{"ip":"192.0.2.1","label":"work"}`)
	rec := request(handler, http.MethodGet, route+"/export?format=uri", "", "")
	requireStatus(t, rec, http.StatusOK)
	uri, err := url.Parse(strings.TrimSpace(rec.Body.String()))
	requireOK(t, err)
	if password, present := uri.User.Password(); present || uri.User.Username() != port.Label {
		t.Fatalf("URI credentials = %q, unexpected password %q", uri.User, password)
	}
}

func newExportFixture(t *testing.T, host, token string) fixture {
	t.Helper()
	f := newFixture(t)
	cfg := f.deps.Config.(*extconfig.Manager)
	_, err := cfg.Patch(fmt.Appendf(nil, `{"public_host":%q}`, host))
	requireOK(t, err)
	f.deps.ProxyToken = func() string { return token }
	return f
}

func assertExportFieldError(t *testing.T, rec *httptest.ResponseRecorder, id string, port int, field string) {
	t.Helper()
	got := decode[api.ErrorResponse](t, rec, http.StatusUnprocessableEntity).Error
	if got.Code != "UNPROCESSABLE" || !strings.Contains(got.Message, id) ||
		!strings.Contains(got.Message, strconv.Itoa(port)) || !strings.Contains(got.Message, field) {
		t.Fatalf("export error = %+v, want UNPROCESSABLE with id %s, port %d, and field %s", got, id, port, field)
	}
}
