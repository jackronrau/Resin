package ctl

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

const (
	testPortPath = "/api/v1/ext/pinned-ports"
	testPortItem = testPortPath + "/binding-1"
	testPortBody = `{
  "id": "binding-1", "port": 4012, "status": "active", "ip": "192.0.2.12", "country": "us",
  "label": "Work Profile", "force_shared": true, "enabled": true, "preferred_node_hash": "node-7",
  "created_at_ns": 1700000000000000001, "updated_at_ns": 1700000000000000003,
  "last_switched_at_ns": 1700000000000000003,
  "switch_history": [
    {"from_ip": "192.0.2.10", "to_ip": "192.0.2.11", "at_ns": 1700000000000000002},
    {"from_ip": "192.0.2.11", "to_ip": "192.0.2.12", "at_ns": 1700000000000000003}
  ],
  "healthy_nodes": 2, "active_connections": 3, "bytes_up": 9007199254740993, "bytes_down": 456,
  "quality": {"score": 92, "usage": "residential", "native": true}
}` + "\n"
	testPortHeader = "ID PORT STATUS IP COUNTRY SCORE USAGE NATIVE HEALTHY CONNS UP DOWN LABEL"
	testPortRow    = "binding-1 4012 active 192.0.2.12 us 92 residential true 2 3 9007199254740993 456 Work Profile"
)

func TestCtlPortList(t *testing.T) {
	t.Run("filters", func(t *testing.T) {
		body := "{\n \"items\": [" + testPortBody + "], \"total\": 7, \"limit\": 5, \"offset\": 0\n}"
		exchange := portExchange{
			method: http.MethodGet, path: testPortPath, status: http.StatusOK, response: body,
			query: "country=US&label=Work+%26+Home&limit=5&offset=0&status=active",
		}
		checkPortOutputModes(t, []string{"list", "--status", "active", "--country", "US", "--label", "Work & Home", "--limit", "5", "--offset", "0"},
			exchange, []string{testPortHeader, testPortRow, "total: 7"})
	})
	t.Run("no filters", func(t *testing.T) {
		checkPortOutputModes(t, []string{"list"}, portExchange{
			method: http.MethodGet, path: testPortPath, status: http.StatusOK,
			response: `{"items":[],"total":0,"limit":100,"offset":0}`,
		}, []string{testPortHeader, "total: 0"})
	})
}

func TestCtlPortCreate(t *testing.T) {
	t.Run("specified port", func(t *testing.T) {
		checkPortOutputModes(t, []string{"create", "--ip", "192.0.2.12", "--port", "4012", "--label", "Work Profile", "--force-shared"}, portExchange{
			method: http.MethodPost, path: testPortPath, status: http.StatusCreated, response: testPortBody,
			body: `{"ip":"192.0.2.12","port":4012,"label":"Work Profile","force_shared":true}`,
		}, []string{testPortHeader, testPortRow})
	})
	t.Run("automatic port", func(t *testing.T) {
		body := `{"id":"binding-2","port":4013,"status":"down","ip":"192.0.2.13","country":"ca","label":"","quality":null,"listen_error":"address already in use"}`
		checkPortOutputModes(t, []string{"create", "--ip=192.0.2.13"}, portExchange{
			method: http.MethodPost, path: testPortPath, status: http.StatusCreated, response: body,
			body: `{"ip":"192.0.2.13","label":"","force_shared":false}`,
		}, []string{testPortHeader + " LISTEN_ERROR", "binding-2 4013 down 192.0.2.13 ca - - - 0 0 0 0 address already in use"})
	})
}

func TestCtlPortBatch(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		body string
	}{
		{"filters", []string{"--country", "us", "--usage", "residential", "--min-score", "0", "--native", "--label-prefix", "Work"}, `{"count":1,"country":"us","usage":"residential","min_score":0,"native":true,"label_prefix":"Work"}`},
		{"no filters", nil, `{"count":1}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkPortOutputModes(t, append([]string{"batch", "--count=1"}, tc.args...), portExchange{
				method: http.MethodPost, path: testPortPath + "/batch", status: http.StatusCreated,
				body: tc.body, response: "{\n  \"items\": [" + testPortBody + "]\n}\n",
			}, []string{testPortHeader, testPortRow})
		})
	}
}

func TestCtlPortShow(t *testing.T) {
	body := strings.Replace(testPortBody, `"quality":`, `"listen_error": "listener offline", "quality":`, 1)
	checkPortOutputModes(t, []string{"show", "binding-1"}, portExchange{
		method: http.MethodGet, path: testPortItem, status: http.StatusOK, response: body,
	}, []string{
		"FIELD VALUE", "id binding-1", "port 4012", "ip 192.0.2.12", "label Work Profile", "force_shared true",
		"enabled true", "preferred_node_hash node-7", "created_at_ns 1700000000000000001", "updated_at_ns 1700000000000000003",
		"last_switched_at_ns 1700000000000000003", "status active", "healthy_nodes 2", "active_connections 3",
		"bytes_up 9007199254740993", "bytes_down 456", "listen_error listener offline", "country us",
		"quality.score 92", "quality.usage residential", "quality.native true", "", "switch_history", "FROM_IP TO_IP AT_NS",
		"192.0.2.10 192.0.2.11 1700000000000000002", "192.0.2.11 192.0.2.12 1700000000000000003",
	})
}

func TestCtlPortResolve(t *testing.T) {
	lookup := portExchange{
		method: http.MethodGet, path: testPortPath, query: "limit=100000", status: http.StatusOK,
		response: `{"items":[{"id":"other","port":4011},{"id":"binding/1 ?#%","port":4012}],"total":2}`,
	}
	t.Run("numeric argument", func(t *testing.T) {
		status, stdout, stderr := runPortTest(t, nil, []string{"show", "04012", "--json"}, lookup, portExchange{
			method: http.MethodGet, path: testPortPath + "/binding%2F1%20%3F%23%25", status: http.StatusOK, response: testPortBody,
		})
		requirePortResult(t, status, stdout, stderr, 0, testPortBody, "")
	})
	t.Run("missing number", func(t *testing.T) {
		status, stdout, stderr := runPortTest(t, nil, []string{"show", "4099"}, lookup)
		requirePortResult(t, status, stdout, stderr, 1, "", "error: NOT_FOUND: no pinned port 4099\n")
	})
	t.Run("escaped ID", func(t *testing.T) {
		status, stdout, stderr := runPortTest(t, nil, []string{"show", "..", "--json"}, portExchange{
			method: http.MethodGet, path: testPortPath + "/%2E%2E", status: http.StatusOK, response: testPortBody,
		})
		requirePortResult(t, status, stdout, stderr, 0, testPortBody, "")
	})
}

func TestCtlPortDelete(t *testing.T) {
	get := portExchange{method: http.MethodGet, path: testPortItem, status: http.StatusOK, response: testPortBody}
	lookup := portExchange{
		method: http.MethodGet, path: testPortPath, query: "limit=100000", status: http.StatusOK,
		response: `{"items":[{"id":"binding-1","port":4012}],"total":1}`,
	}
	deletePort := portExchange{method: http.MethodDelete, path: testPortItem, status: http.StatusNoContent}
	const prompt = "Delete pinned port 4012 (binding-1)? [y/N]\n"
	const deleted = "deleted binding-1\n"
	for _, tc := range []struct {
		name           string
		args           []string
		stdin          string
		exchanges      []portExchange
		exit           int
		stdout, stderr string
	}{
		{"yes flag", []string{"binding-1", "--yes"}, "", []portExchange{deletePort}, 0, deleted, ""},
		{"confirmed ID", []string{"binding-1"}, "y\n", []portExchange{get, deletePort}, 0, deleted, prompt},
		{"confirmed number", []string{"4012"}, " YES \r\n", []portExchange{lookup, deletePort}, 0, deleted, prompt},
		{"declined", []string{"binding-1"}, "n\n", []portExchange{get}, 1, "", prompt},
		{"empty answer", []string{"binding-1"}, "", []portExchange{get}, 1, "", prompt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, stdout, stderr := runPortTest(t, strings.NewReader(tc.stdin), append([]string{"delete"}, tc.args...), tc.exchanges...)
			requirePortResult(t, status, stdout, stderr, tc.exit, tc.stdout, tc.stderr)
		})
	}
}

func TestCtlPortEnableDisable(t *testing.T) {
	t.Run("enable", func(t *testing.T) {
		checkPortOutputModes(t, []string{"enable", "binding-1"}, portExchange{
			method: http.MethodPatch, path: testPortItem, body: `{"enabled":true}`, status: http.StatusOK, response: testPortBody,
		}, []string{testPortHeader, testPortRow})
	})
	t.Run("disable", func(t *testing.T) {
		body := strings.NewReplacer(`"enabled": true`, `"enabled": false`, `"status": "active"`, `"status": "disabled"`).Replace(testPortBody)
		checkPortOutputModes(t, []string{"disable", "binding-1"}, portExchange{
			method: http.MethodPatch, path: testPortItem, body: `{"enabled":false}`, status: http.StatusOK, response: body,
		}, []string{testPortHeader, strings.Replace(testPortRow, " active ", " disabled ", 1)})
	})
}

func TestCtlPortLabel(t *testing.T) {
	t.Run("set label", func(t *testing.T) {
		checkPortOutputModes(t, []string{"label", "binding-1", "Work Profile"}, portExchange{
			method: http.MethodPatch, path: testPortItem, body: `{"label":"Work Profile"}`, status: http.StatusOK, response: testPortBody,
		}, []string{testPortHeader, testPortRow})
	})
	t.Run("clear label", func(t *testing.T) {
		body := strings.Replace(testPortBody, `"label": "Work Profile"`, `"label": ""`, 1)
		checkPortOutputModes(t, []string{"label", "binding-1", ""}, portExchange{
			method: http.MethodPatch, path: testPortItem, body: `{"label":""}`, status: http.StatusOK, response: body,
		}, []string{testPortHeader, strings.TrimSuffix(testPortRow, " Work Profile")})
	})
}

func TestCtlPortErrors(t *testing.T) {
	for _, tc := range []struct {
		name     string
		args     []string
		exchange portExchange
		stderr   string
	}{
		{
			name: "conflict", args: []string{"create", "--ip", "192.0.2.12", "--json"},
			exchange: portExchange{
				method: http.MethodPost, path: testPortPath, body: `{"ip":"192.0.2.12","label":"","force_shared":false}`,
				status: http.StatusConflict, response: `{"error":{"code":"CONFLICT","message":"IP is already pinned"}}`,
			},
			stderr: "error: CONFLICT: IP is already pinned\n",
		},
		{
			name: "invalid argument", args: []string{"batch", "--count=0"},
			exchange: portExchange{
				method: http.MethodPost, path: testPortPath + "/batch", body: `{"count":0}`,
				status: http.StatusBadRequest, response: `{"error":{"code":"INVALID_ARGUMENT","message":"count: must be between 1 and 100"}}`,
			},
			stderr: "error: INVALID_ARGUMENT: count: must be between 1 and 100\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, stdout, stderr := runPortTest(t, nil, tc.args, tc.exchange)
			requirePortResult(t, status, stdout, stderr, 1, "", tc.stderr)
		})
	}
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"missing subcommand", nil}, {"unknown subcommand", []string{"unknown"}}, {"missing IP", []string{"create"}},
		{"missing count", []string{"batch"}}, {"missing show ID", []string{"show"}}, {"missing delete ID", []string{"delete", "--yes"}},
		{"missing enable ID", []string{"enable"}}, {"missing disable ID", []string{"disable"}}, {"missing label text", []string{"label", "binding-1"}},
		{"invalid list limit", []string{"list", "--limit=x"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, stdout, stderr := runPortTest(t, nil, tc.args)
			if status != 2 || stdout != "" || !strings.Contains(stderr, "Usage: resin ctl port") {
				t.Errorf("exit %d, stdout %q, stderr %q, want usage error", status, stdout, stderr)
			}
		})
	}
}

type portExchange struct {
	method, path, query, body string
	status                    int
	response                  string
}

func checkPortOutputModes(t *testing.T, args []string, exchange portExchange, table []string) {
	t.Helper()
	t.Run("table", func(t *testing.T) {
		status, stdout, stderr := runPortTest(t, nil, args, exchange)
		if status != 0 || stderr != "" {
			t.Fatalf("exit %d, stderr %q", status, stderr)
		}
		requireTable(t, stdout, table)
	})
	t.Run("json", func(t *testing.T) {
		status, stdout, stderr := runPortTest(t, nil, append(append([]string{}, args...), "--json"), exchange)
		requirePortResult(t, status, stdout, stderr, 0, exchange.response, "")
	})
}

func runPortTest(t *testing.T, stdin io.Reader, args []string, exchanges ...portExchange) (int, string, string) {
	t.Helper()
	const token = "port-test-token"
	var mu sync.Mutex
	var requests []recordedRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
		}
		request := recordedRequest{
			method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery, body: string(data),
			auth: r.Header.Get("Authorization"), accept: r.Header.Get("Accept"), contentType: r.Header.Get("Content-Type"),
		}
		mu.Lock()
		i := len(requests)
		requests = append(requests, request)
		mu.Unlock()
		if i >= len(exchanges) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(exchanges[i].status)
		io.WriteString(w, exchanges[i].response)
	}))
	defer server.Close()

	status, stdout, stderr := runCommand(Env{Stdin: stdin}, append([]string{"--server", server.URL, "--token", token, "port"}, args...)...)
	mu.Lock()
	defer mu.Unlock()
	if len(requests) != len(exchanges) {
		t.Errorf("got %d requests, want %d: %+v", len(requests), len(exchanges), requests)
	}
	for i, got := range requests {
		if got.auth != "Bearer "+token {
			t.Errorf("request %d Authorization = %q, want Bearer %s", i+1, got.auth, token)
		}
		if i >= len(exchanges) {
			continue
		}
		exchange := exchanges[i]
		want := recordedRequest{
			method: exchange.method, path: exchange.path, query: exchange.query, auth: "Bearer " + token, accept: "application/json",
		}
		if exchange.body != "" {
			want.contentType = "application/json"
			requireJSONEqual(t, got.body, exchange.body)
			got.body = ""
		}
		if got != want {
			t.Errorf("request %d = %+v, want %+v", i+1, got, want)
		}
	}
	return status, stdout, stderr
}

func requirePortResult(t *testing.T, exit int, stdout, stderr string, wantExit int, wantStdout, wantStderr string) {
	t.Helper()
	if exit != wantExit || stdout != wantStdout || stderr != wantStderr {
		t.Errorf("exit %d, stdout %q, stderr %q, want exit %d, stdout %q, stderr %q", exit, stdout, stderr, wantExit, wantStdout, wantStderr)
	}
}
