package pinportapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/api"
	"github.com/Resinat/Resin/internal/config"
	qualitystore "github.com/Resinat/Resin/internal/ext/ipquality/store"
	"github.com/Resinat/Resin/internal/ext/pinport"
	"github.com/Resinat/Resin/internal/service"
)

func TestPinnedPortsAuth(t *testing.T) {
	f := newFixture(t)
	port := createPort(t, f.mux(), `{"ip":"192.0.2.1"}`)
	restore := api.SetExtensionRoutes(f.registry().Install)
	defer restore()
	const token = "test-admin-token"
	const bodyLimit = 1024
	var runtimeCfg atomic.Pointer[config.RuntimeConfig]
	runtimeCfg.Store(config.NewDefaultRuntimeConfig())
	handler := api.NewServer(0, token, service.SystemInfo{}, &runtimeCfg,
		&config.EnvConfig{APIMaxBodyBytes: bodyLimit}, nil, bodyLimit, nil, nil).Handler()

	itemPath := route + "/" + port.ID
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{http.MethodGet, route, "", http.StatusOK},
		{http.MethodPost, route, `{"ip":"192.0.2.2"}`, http.StatusCreated},
		{http.MethodGet, itemPath, "", http.StatusOK},
		{http.MethodPatch, itemPath, `{"label":"admin update"}`, http.StatusOK},
		{http.MethodDelete, itemPath, "", http.StatusNoContent},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			for _, badToken := range []string{"", "wrong"} {
				rec := request(handler, tc.method, tc.path, badToken, tc.body)
				assertAPIError(t, rec, http.StatusUnauthorized, "UNAUTHORIZED", "")
			}
			requireStatus(t, request(handler, tc.method, tc.path, token, tc.body), tc.status)
		})
	}
}

func TestPinnedPortsCreateValidation(t *testing.T) {
	handler := newFixture(t).mux()
	for _, tc := range []struct{ name, body, message string }{
		{"missing ip", `{}`, "ip"},
		{"invalid ip", `{"ip":"invalid"}`, "ip"},
		{"IPv6", `{"ip":"2001:db8::1"}`, "IPv4"},
		{"IPv4-mapped IPv6", `{"ip":"::ffff:192.0.2.1"}`, "IPv4"},
		{"negative port", `{"ip":"192.0.2.1","port":-1}`, "port"},
		{"port above 65535", `{"ip":"192.0.2.1","port":65536}`, "port"},
		{"unknown field", `{"ip":"192.0.2.1","extra":true}`, `unknown field "extra"`},
		{"enabled field", `{"ip":"192.0.2.1","enabled":false}`, `unknown field "enabled"`},
		{"control in label", `{"ip":"192.0.2.1","label":"first\nsecond"}`, "control"},
		{"129-rune label", fmt.Sprintf(`{"ip":"192.0.2.1","label":%q}`, strings.Repeat("界", 129)), "128"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := request(handler, http.MethodPost, route, "", tc.body)
			assertAPIError(t, rec, http.StatusBadRequest, "INVALID_ARGUMENT", tc.message)
		})
	}
	port := createPort(t, handler, `{"ip":"192.0.2.1"}`)
	if !port.Enabled || port.IP != firstIP || port.Port == 0 {
		t.Fatalf("created port = %+v, want an enabled port for %s", port, firstIP)
	}
	rec := request(handler, http.MethodPost, route, "", `{"ip":"192.0.2.1"}`)
	assertAPIError(t, rec, http.StatusConflict, "CONFLICT", "IP")
	shared := createPort(t, handler, `{"ip":"192.0.2.1","force_shared":true}`)
	if shared.IP != port.IP || shared.Port == port.Port || !shared.ForceShared {
		t.Fatalf("shared port = %+v, want another port for %s", shared, port.IP)
	}
	rec = request(handler, http.MethodPost, route, "", fmt.Sprintf(`{"ip":"192.0.2.2","port":%d}`, port.Port))
	assertAPIError(t, rec, http.StatusConflict, "CONFLICT", "port")
}

func TestPinnedPortsLabelWithSpaces(t *testing.T) {
	handler := newFixture(t).mux()
	label := "  My browser profile " + strings.Repeat("界", 107)
	port := createPort(t, handler, fmt.Sprintf(`{"ip":"192.0.2.1","label":%q}`, label))
	rec := request(handler, http.MethodGet, route+"/"+port.ID, "", "")
	if got := decode[portView](t, rec, http.StatusOK).Label; got != label {
		t.Fatalf("GET label = %q, want %q", got, label)
	}
	rec = request(handler, http.MethodPatch, route+"/"+port.ID, "", `{"label":"  a different profile  "}`)
	if got := decode[portView](t, rec, http.StatusOK).Label; got != "  a different profile  " {
		t.Fatalf("PATCH label = %q, want the exact input including spaces", got)
	}
}

func TestPinnedPortsListFilters(t *testing.T) {
	f := newFixture(t)
	handler := f.mux()
	fourth := createPort(t, handler, fmt.Sprintf(`{"ip":"192.0.2.4","port":%d,"label":"Offline"}`, f.startPort+3))
	first := createPort(t, handler, `{"ip":"192.0.2.1","label":"Main Profile"}`)
	second := createPort(t, handler, `{"ip":"192.0.2.2","label":"Backup Profile"}`)
	third := createPort(t, handler, `{"ip":"192.0.2.3","label":"Spare"}`)
	requireStatus(t, request(handler, http.MethodPatch, route+"/"+third.ID, "", `{"enabled":false}`), http.StatusOK)

	for _, tc := range []struct {
		query string
		ids   []string
		total int
	}{
		{"", []string{first.ID, second.ID, third.ID, fourth.ID}, 4},
		{"?status=active", []string{first.ID}, 1},
		{"?status=degraded", []string{second.ID}, 1},
		{"?status=down", []string{fourth.ID}, 1},
		{"?status=disabled", []string{third.ID}, 1},
		{"?country=US", []string{first.ID, third.ID}, 2},
		{"?label=profile", []string{first.ID, second.ID}, 2},
		{"?label=" + url.QueryEscape("Main Profile") + "&country=us&status=active", []string{first.ID}, 1},
		{"?country=us&limit=1&offset=1", []string{third.ID}, 2},
		{"?country=us&offset=10", []string{}, 2},
	} {
		t.Run(tc.query, func(t *testing.T) {
			page := listPorts(t, handler, tc.query)
			ids := make([]string, 0, len(page.Items))
			for _, port := range page.Items {
				ids = append(ids, port.ID)
			}
			if page.Items == nil || !reflect.DeepEqual(ids, tc.ids) || page.Total != tc.total {
				t.Fatalf("page = %+v, want ids %v and total %d", page, tc.ids, tc.total)
			}
			if strings.Contains(tc.query, "limit=1") && (page.Limit != 1 || page.Offset != 1) {
				t.Fatalf("page = %+v, want limit and offset 1", page)
			}
		})
	}
	for _, query := range []string{"status=invalid", "limit=-1", "offset=wrong"} {
		rec := request(handler, http.MethodGet, route+"?"+query, "", "")
		assertAPIError(t, rec, http.StatusBadRequest, "INVALID_ARGUMENT", "")
	}
}

func TestPinnedPortsListQualityAndStats(t *testing.T) {
	f := newFixture(t)
	handler := f.mux()
	first := createPort(t, handler, `{"ip":"192.0.2.1"}`)
	createPort(t, handler, `{"ip":"192.0.2.2"}`)
	exchangeSOCKS5Data(t, first.Port, f.node)

	var items []portView
	deadline := time.Now().Add(timeout)
	for {
		items = listPorts(t, handler, "").Items
		if len(items) != 2 || items[0].ID != first.ID {
			t.Fatalf("items = %+v, want two ports in port order", items)
		}
		port := items[0]
		if port.ActiveConnections == 1 && port.BytesUp > 0 && port.BytesDown > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("relay stats did not update: %+v", port)
		}
		time.Sleep(10 * time.Millisecond)
	}
	want := f.deps.Quality.(fakeQuality)[firstIP]
	if items[0].Country != "us" || items[0].HealthyNodes != 2 || !reflect.DeepEqual(items[0].Quality, &want) {
		t.Fatalf("first port = %+v, want country us, two healthy nodes and quality %+v", items[0], want)
	}
	rec := request(handler, http.MethodGet, route+"?country=ca", "", "")
	raw := decode[api.PageResponse[map[string]json.RawMessage]](t, rec, http.StatusOK)
	if len(raw.Items) != 1 || string(raw.Items[0]["quality"]) != "null" {
		t.Fatalf("list body = %s, want one item with null quality", rec.Body)
	}

	t.Run("nil readers", func(t *testing.T) {
		withoutMetadata := f
		withoutMetadata.deps.Quality = QualityFromStore(nil)
		withoutMetadata.deps.GeoCountry = nil
		page := listPorts(t, withoutMetadata.mux(), "")
		if page.Items[0].Quality != nil || page.Items[0].Country != "" {
			t.Fatalf("port without metadata sources = %+v", page.Items[0])
		}
	})
	t.Run("store adapter", func(t *testing.T) {
		requireOK(t, qualitystore.Migrate(f.db))
		store := qualitystore.New(f.db)
		requireOK(t, store.Upsert(qualitystore.Record{
			IP: firstIP, Status: qualitystore.StatusOK, Score: want.Score, Usage: want.Usage, IsNative: want.Native,
		}))
		quality, err := QualityFromStore(store).Summaries([]string{firstIP, secondIP})
		requireOK(t, err)
		if !reflect.DeepEqual(quality, map[string]Quality{firstIP: want}) {
			t.Fatalf("store quality = %+v, want the single stored summary", quality)
		}
	})
}

func TestPinnedPortsPatch(t *testing.T) {
	handler := newFixture(t).mux()
	port := createPort(t, handler, `{"ip":"192.0.2.1","label":"original"}`)
	path := route + "/" + port.ID
	rec := request(handler, http.MethodPatch, path, "", `{"label":"updated","enabled":false,"force_shared":true}`)
	updated := decode[portView](t, rec, http.StatusOK)
	if updated.ID != port.ID || updated.Port != port.Port || updated.IP != port.IP ||
		updated.Label != "updated" || updated.Enabled || !updated.ForceShared || updated.Status != pinport.StatusDisabled {
		t.Fatalf("patched port = %+v, original = %+v", updated, port)
	}
	rec = request(handler, http.MethodPatch, path, "", `{"enabled":true}`)
	updated = decode[portView](t, rec, http.StatusOK)
	if !updated.Enabled || !updated.ForceShared || updated.Label != "updated" || updated.Status != pinport.StatusActive {
		t.Fatalf("re-enabled port = %+v", updated)
	}
	rec = request(handler, http.MethodPatch, path, "", `{"label":"","force_shared":false}`)
	updated = decode[portView](t, rec, http.StatusOK)
	if updated.Label != "" || updated.ForceShared || !updated.Enabled {
		t.Fatalf("patched port with explicit zero values = %+v", updated)
	}
	for _, body := range []string{"", `{}`, `{"port":4001}`, `{"label":"bad\u0085label"}`} {
		rec = request(handler, http.MethodPatch, path, "", body)
		assertAPIError(t, rec, http.StatusBadRequest, "INVALID_ARGUMENT", "")
	}
	rec = request(handler, http.MethodPatch, route+"/missing", "", `{"enabled":false}`)
	assertAPIError(t, rec, http.StatusNotFound, "NOT_FOUND", "")
}

func TestPinnedPortsGetDelete(t *testing.T) {
	handler := newFixture(t).mux()
	port := createPort(t, handler, `{"ip":"192.0.2.2","label":"Selected port"}`)
	path := route + "/" + port.ID
	rec := request(handler, http.MethodGet, path, "", "")
	if got := decode[portView](t, rec, http.StatusOK); !reflect.DeepEqual(got, port) {
		t.Fatalf("GET port = %+v, want created port %+v", got, port)
	}
	rec = request(handler, http.MethodDelete, path, "", "")
	requireStatus(t, rec, http.StatusNoContent)
	if rec.Body.Len() != 0 {
		t.Fatalf("DELETE body = %q, want an empty body", rec.Body)
	}
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		rec = request(handler, method, path, "", "")
		assertAPIError(t, rec, http.StatusNotFound, "NOT_FOUND", "")
	}
	if page := listPorts(t, handler, ""); page.Items == nil || len(page.Items) != 0 || page.Total != 0 {
		t.Fatalf("list after deletion = %+v, want an empty page", page)
	}
}
