package export_test

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Resinat/Resin/internal/ext/pinport/export"
)

var update = flag.Bool("update", false, "regenerate export golden files")

func lookupFormat(t *testing.T, name string) export.Format {
	t.Helper()
	format, ok := export.Default().Lookup(name)
	if !ok {
		t.Fatalf("format %q is not registered", name)
	}
	return format
}

func render(t *testing.T, name string, entries []export.Entry, p export.Params) []byte {
	t.Helper()
	body, err := lookupFormat(t, name).Render(entries, p)
	if err != nil {
		t.Fatalf("render %s: %v", name, err)
	}
	return body
}

func checkGolden(t *testing.T, name string) {
	t.Helper()
	entries := []export.Entry{
		{ID: "port-a", Port: 4001, Label: "Office West", IP: "192.0.2.10", Country: "us"},
		{ID: "port-b", Port: 4002, IP: "192.0.2.20", Country: "jp"},
	}
	body := render(t, name, entries, export.Params{Host: "proxy.example.test", Token: "tok3n"})
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if len(body) == 0 {
			t.Fatal("cannot update golden file with an empty export")
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(want) == 0 {
		t.Fatalf("golden file %s is empty", path)
	}
	if !bytes.Equal(body, want) {
		t.Fatalf("render %s\ngot:\n%s\nwant:\n%s", name, body, want)
	}
}

func TestExportGoldenURI(t *testing.T) {
	checkGolden(t, "uri")
}

func TestExportGoldenHPUP(t *testing.T) {
	checkGolden(t, "hpup")
}

func TestExportGoldenUPAHP(t *testing.T) {
	checkGolden(t, "upahp")
}

func TestExportGoldenCSV(t *testing.T) {
	checkGolden(t, "csv")
}

func TestExportGoldenJSON(t *testing.T) {
	checkGolden(t, "json")
}

func TestExportGoldenBitBrowser(t *testing.T) {
	checkGolden(t, "bitbrowser")
}

func TestExportEmptyTokenOmitsPassword(t *testing.T) {
	entries := []export.Entry{{ID: "port-a", Port: 4001, Label: "user", IP: "192.0.2.10", Country: "us"}}
	p := export.Params{Host: "proxy.example.test"}
	tests := []struct {
		name string
		want string
	}{
		{"uri", "socks5://user@proxy.example.test:4001\n"},
		{"hpup", "proxy.example.test:4001:user\n"},
		{"upahp", "user@proxy.example.test:4001\n"},
		{"bitbrowser", "proxy.example.test:4001:user\n"},
		{"csv", "label,host,port,user,pass,ip,country,timezone\nuser,proxy.example.test,4001,user,,192.0.2.10,us,\n"},
		{"json", `[
  {
    "id": "port-a",
    "label": "user",
    "host": "proxy.example.test",
    "port": 4001,
    "user": "user",
    "ip": "192.0.2.10",
    "country": "us"
  }
]
`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := string(render(t, tt.name, entries, p)); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func requireFieldError(t *testing.T, err error, entry export.Entry, field string) {
	t.Helper()
	var got *export.FieldError
	if !errors.As(err, &got) {
		t.Fatalf("got %v, want *export.FieldError", err)
	}
	if got.ID != entry.ID || got.Port != entry.Port || got.Field != field || got.Reason == "" {
		t.Fatalf("got %+v, want ID %q, port %d, field %q and a reason", *got, entry.ID, entry.Port, field)
	}
	for _, part := range []string{entry.ID, strconv.Itoa(entry.Port), field} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error %q does not name %q", err, part)
		}
	}
}

func TestExportRejectsColonInLabel(t *testing.T) {
	entries := []export.Entry{
		{ID: "port-a", Port: 4001, Label: "valid"},
		{ID: "port-b", Port: 4002, Label: "office:west"},
	}
	for _, name := range []string{"bitbrowser", "hpup", "upahp"} {
		t.Run(name, func(t *testing.T) {
			body, err := lookupFormat(t, name).Render(entries, export.Params{Host: "proxy.example.test", Token: "tok3n"})
			requireFieldError(t, err, entries[1], "label")
			if len(body) != 0 {
				t.Fatalf("render returned a partial export %q", body)
			}
		})
	}
}

func TestExportRejectsNewlineInLabel(t *testing.T) {
	p := export.Params{Host: "proxy.example.test", Token: "tok3n"}
	for _, name := range []string{"bitbrowser", "hpup", "upahp"} {
		t.Run(name, func(t *testing.T) {
			for _, label := range []string{"office\nwest", "office\rwest"} {
				entry := export.Entry{ID: "port-a", Port: 4001, Label: label}
				_, err := lookupFormat(t, name).Render([]export.Entry{entry}, p)
				requireFieldError(t, err, entry, "label")
			}
		})
	}
}

func TestExportCredentialDelimiters(t *testing.T) {
	entry := export.Entry{ID: "port-a", Port: 4001, Label: "office"}
	for _, name := range []string{"bitbrowser", "hpup", "upahp"} {
		t.Run(name, func(t *testing.T) {
			for _, token := range []string{"a:b", "a\rb", "a\nb"} {
				_, err := lookupFormat(t, name).Render([]export.Entry{entry}, export.Params{Host: "proxy.example.test", Token: token})
				requireFieldError(t, err, entry, "password")
			}
		})
	}

	t.Run("upahp_at_sign", func(t *testing.T) {
		format := lookupFormat(t, "upahp")
		p := export.Params{Host: "proxy.example.test", Token: "a@b"}
		_, err := format.Render([]export.Entry{entry}, p)
		requireFieldError(t, err, entry, "password")

		labeled := entry
		labeled.Label = "office@west"
		p.Token = ""
		_, err = format.Render([]export.Entry{labeled}, p)
		requireFieldError(t, err, labeled, "label")
	})

	t.Run("uri_escapes_credentials", func(t *testing.T) {
		labeled := entry
		labeled.Label = "office:west@hq\n"
		p := export.Params{Host: "proxy.example.test", Token: "a:b@c\r"}
		got := string(render(t, "uri", []export.Entry{labeled}, p))
		want := "socks5://office%3Awest%40hq%0A:a%3Ab%40c%0D@proxy.example.test:4001\n"
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})
}

func TestExportRegistryNames(t *testing.T) {
	want := []string{"bitbrowser", "csv", "hpup", "json", "upahp", "uri"}
	if got := export.Default().Names(); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestExportRegistryRejectsDuplicateName(t *testing.T) {
	var registry export.Registry
	registry.Register(export.Format{Name: "example"})
	defer func() {
		if recover() == nil {
			t.Error("duplicate registration did not panic")
		}
	}()
	registry.Register(export.Format{Name: "example"})
}

func TestExportCountriesHeader(t *testing.T) {
	entries := []export.Entry{
		{Port: 4003, Country: "us"},
		{Port: 4001},
		{Port: 4002, Country: "jp"},
	}
	const want = "4003=us,4001=,4002=jp"
	if got := export.CountriesHeader(entries); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	p := export.Params{Host: "proxy.example.test", Token: "tok3n"}
	for _, name := range []string{"bitbrowser", "hpup", "upahp", "uri"} {
		t.Run(name, func(t *testing.T) {
			body := string(render(t, name, entries, p))
			for _, country := range []string{"us", "jp"} {
				if strings.Contains(body, country) {
					t.Errorf("connection strings contain country %q: %q", country, body)
				}
			}
		})
	}
}

func TestExportIPv6Host(t *testing.T) {
	entries := []export.Entry{
		{ID: "port-a", Port: 4001, Label: "user"},
		{ID: "port-b", Port: 4002, Label: "other"},
	}
	p := export.Params{Host: "2001:db8::1", Token: "pass"}

	for _, tt := range []struct{ name, want string }{
		{"uri", "socks5://user:pass@[2001:db8::1]:4001\nsocks5://other:pass@[2001:db8::1]:4002\n"},
		{"upahp", "user:pass@[2001:db8::1]:4001\nother:pass@[2001:db8::1]:4002\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := string(render(t, tt.name, entries, p)); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
	t.Run("csv", func(t *testing.T) {
		records, err := csv.NewReader(bytes.NewReader(render(t, "csv", entries, p))).ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		if len(records) != len(entries)+1 || len(records[0]) != 8 || records[0][1] != "host" {
			t.Fatalf("unexpected CSV records: %v", records)
		}
		for _, record := range records[1:] {
			if got := record[1]; got != p.Host {
				t.Errorf("host %q, want %q", got, p.Host)
			}
		}
	})
	t.Run("json", func(t *testing.T) {
		var records []struct {
			Host string `json:"host"`
		}
		if err := json.Unmarshal(render(t, "json", entries, p), &records); err != nil {
			t.Fatal(err)
		}
		if len(records) != len(entries) {
			t.Fatalf("got %d records, want %d", len(records), len(entries))
		}
		for _, record := range records {
			if record.Host != p.Host {
				t.Errorf("host %q, want %q", record.Host, p.Host)
			}
		}
	})
	for _, name := range []string{"hpup", "bitbrowser"} {
		t.Run(name, func(t *testing.T) {
			_, err := lookupFormat(t, name).Render(entries, p)
			requireFieldError(t, err, entries[0], "host")
		})
	}
}
