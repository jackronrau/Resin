package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const ctlMainHelperEnv = "RESIN_TEST_CTL_MAIN_SERVER"

func TestCtlMainEntry(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		httpCode int
		body     string
		exitCode int
		stdout   string
		stderr   string
	}{
		{name: "success", httpCode: http.StatusOK, body: `{"ipquality_workers":4}`, stdout: "ipquality_workers"},
		{
			name: "unauthorized", httpCode: http.StatusUnauthorized,
			body:     `{"error":{"code":"UNAUTHORIZED","message":"invalid token"}}`,
			exitCode: 1, stderr: "hint: set --token or RESIN_ADMIN_TOKEN to the Resin admin token",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := make(chan struct{}, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/api/v1/ext/config" || r.Header.Get("Authorization") != "Bearer t" {
					t.Errorf("request = %s %s, Authorization %q", r.Method, r.URL, r.Header.Get("Authorization"))
				}
				select {
				case requests <- struct{}{}:
				default:
					t.Error("unexpected additional request")
				}
				w.WriteHeader(tc.httpCode)
				io.WriteString(w, tc.body)
			}))
			defer server.Close()

			dir := t.TempDir()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, executable, "-test.run=^TestCtlMainHelper$")
			cmd.Dir = dir
			cmd.Env = []string{
				"PATH=/usr/bin:/bin",
				"HOME=" + dir,
				ctlMainHelperEnv + "=" + server.URL,
				"RESIN_STATE_DIR=" + filepath.Join(dir, "state"),
				"RESIN_CACHE_DIR=" + filepath.Join(dir, "cache"),
				"RESIN_LOG_DIR=" + filepath.Join(dir, "log"),
				// If the CLI dispatch is missing, configuration fails before daemon startup.
				"RESIN_PORT=invalid",
			}
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			exitCode := 0
			if err := cmd.Run(); err != nil {
				var exitErr *exec.ExitError
				if ctx.Err() != nil || !errors.As(err, &exitErr) {
					t.Fatalf("run CLI subprocess: %v (context: %v)", err, ctx.Err())
				}
				exitCode = exitErr.ExitCode()
			}
			if exitCode != tc.exitCode {
				t.Fatalf("exit code %d, want %d, stdout %q, stderr %q", exitCode, tc.exitCode, &stdout, &stderr)
			}
			select {
			case <-requests:
			default:
				t.Error("server received no request")
			}
			if tc.stdout == "" && stdout.Len() != 0 || !strings.Contains(stdout.String(), tc.stdout) {
				t.Errorf("stdout = %q, want %q", &stdout, tc.stdout)
			}
			if tc.stderr == "" && stderr.Len() != 0 || !strings.Contains(stderr.String(), tc.stderr) {
				t.Errorf("stderr = %q, want %q", &stderr, tc.stderr)
			}
		})
	}
}

func TestCtlMainHelper(t *testing.T) {
	server := os.Getenv(ctlMainHelperEnv)
	if server == "" {
		return
	}
	os.Args = []string{"resin", "ctl", "--server", server, "--token", "t", "config", "get"}
	main()
}
