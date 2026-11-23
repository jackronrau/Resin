package ctl

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	testPortExportPath = testPortPath + "/export"
	testPortExportCSV  = "label,host,port,user,pass,ip,country,timezone\nWork,proxy.example,4012,Work,secret,192.0.2.12,us,\n"
)

func TestCtlPortExport(t *testing.T) {
	t.Run("csv", func(t *testing.T) {
		const token = "export-test-token"
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			const target = testPortExportPath + "?format=csv&ids=binding-1%2Cbinding-2"
			if r.Method != http.MethodGet || r.URL.RequestURI() != target {
				t.Errorf("request = %s %s, want GET %s", r.Method, r.URL.RequestURI(), target)
			}
			if auth := r.Header.Get("Authorization"); auth != "Bearer "+token {
				t.Errorf("Authorization = %q, want Bearer %s", auth, token)
			}
			w.Header().Set("Content-Type", "text/csv")
			w.Header().Set("X-Resin-Export-Countries", "us,ca")
			io.WriteString(w, testPortExportCSV)
		}))
		defer server.Close()

		args := []string{"--server", server.URL, "--token", token, "port", "export", "--format", "csv", "--ids", "binding-1,binding-2"}
		status, stdout, stderr := runCommand(Env{}, args...)
		requirePortResult(t, status, stdout, stderr, 0, testPortExportCSV, "")
		status, stdout, stderr = runCommand(Env{}, append(args, "--show-countries")...)
		requirePortResult(t, status, stdout, stderr, 0, testPortExportCSV, "countries: us,ca\n")
	})
	t.Run("json", func(t *testing.T) {
		const body = "[\n  {\"port\":4012,\"password\":\"secret\"}\n]"
		status, stdout, stderr := runPortTest(t, nil, []string{"export", "--format=json"}, portExchange{
			method: http.MethodGet, path: testPortExportPath, query: "format=json", status: http.StatusOK, response: body,
		})
		requirePortResult(t, status, stdout, stderr, 0, body, "")
	})
}

func TestCtlPortExportDefaultFormat(t *testing.T) {
	t.Run("request", func(t *testing.T) {
		const body = "socks5,proxy.example,4012,Work,secret,Work"
		status, stdout, stderr := runPortTest(t, nil, []string{"export"}, portExchange{
			method: http.MethodGet, path: testPortExportPath, query: "format=bitbrowser", status: http.StatusOK, response: body,
		})
		requirePortResult(t, status, stdout, stderr, 0, body, "")
	})
	t.Run("usage", func(t *testing.T) {
		status, stdout, stderr := runPortTest(t, nil, []string{"export", "--help"})
		if status != 0 || stderr != "" ||
			!strings.Contains(stdout, "--format defaults to bitbrowser.") ||
			!strings.Contains(stdout, "--ids accepts comma-separated pinned port IDs only.") {
			t.Errorf("exit %d, stdout %q, stderr %q, want usage with default format and IDs guidance", status, stdout, stderr)
		}
	})
}

func TestCtlPortExportOutputFile(t *testing.T) {
	for _, name := range []string{"new file", "existing file"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "ports.csv")
			if name == "existing file" {
				if err := os.WriteFile(path, []byte(strings.Repeat("old content", 20)), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(path, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			status, stdout, stderr := runPortTest(t, nil, []string{"export", "--format", "csv", "--output", path}, portExchange{
				method: http.MethodGet, path: testPortExportPath, query: "format=csv", status: http.StatusOK, response: testPortExportCSV,
			})
			requirePortResult(t, status, stdout, stderr, 0, "", "")
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != testPortExportCSV {
				t.Errorf("file content = %q, want %q", data, testPortExportCSV)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if mode := info.Mode().Perm(); mode != 0o600 {
				t.Errorf("file permissions = %04o, want 0600", mode)
			}
		})
	}
}

func TestCtlPortExportErrors(t *testing.T) {
	for _, tc := range []struct {
		name, format, response, stderr string
		status                         int
	}{
		{
			name: "public host missing", format: "bitbrowser", status: http.StatusBadRequest,
			response: `{"error":{"code":"INVALID_ARGUMENT","message":"public_host: must be configured before exporting ports"}}`,
			stderr:   "error: INVALID_ARGUMENT: public_host: must be configured before exporting ports\n",
		},
		{
			name: "unknown format", format: "unknown", status: http.StatusBadRequest,
			response: `{"error":{"code":"INVALID_ARGUMENT","message":"format: must be one of bitbrowser, csv, hpup, json, upahp, uri"}}`,
			stderr:   "error: INVALID_ARGUMENT: format: must be one of bitbrowser, csv, hpup, json, upahp, uri\n",
		},
		{
			name: "unprocessable field", format: "hpup", status: http.StatusUnprocessableEntity,
			response: `{"error":{"code":"UNPROCESSABLE","message":"username contains a colon"}}`,
			stderr:   "error: UNPROCESSABLE: username contains a colon\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "ports.txt")
			status, stdout, stderr := runPortTest(t, nil, []string{"export", "--format", tc.format, "--output", path}, portExchange{
				method: http.MethodGet, path: testPortExportPath, query: "format=" + tc.format, status: tc.status, response: tc.response,
			})
			requirePortResult(t, status, stdout, stderr, 1, "", tc.stderr)
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Errorf("expected no output file, stat error = %v", err)
			}
		})
	}
}
