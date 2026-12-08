//go:build darwin || linux

package remote

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/you/aiceberg_agent/internal/domain/browserjourney"
)

func TestAgentlessHubAdvertisesBrowserOnlyWhenRunnerResponds(t *testing.T) {
	dir, err := os.MkdirTemp("", "aiceberg-br-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "run.sock")
	t.Setenv("AICEBERG_BROWSER_RUNNER_SOCKET", socket)
	query := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query <- r.URL.Query().Get("browser_probe_capability")
		_, _ = w.Write([]byte(`{"status":"ok","count":0,"jobs":[]}`))
	}))
	defer server.Close()
	client := NewAgentlessHubClient(agentlessIdentityTestConfig(server.URL))
	check := func(want string) {
		t.Helper()
		if _, err := client.FetchJobs(t.Context(), 1, true, 60); err != nil {
			t.Fatal(err)
		}
		if got := <-query; got != want {
			t.Fatalf("browser capability %q, want %q", got, want)
		}
	}
	check("")
	listener := listenBrowserFixture(t, socket)
	check("")
	listener.SetUnlinkOnClose(false)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	check("")
	if err := os.Remove(socket); err != nil {
		t.Fatal(err)
	}
	listener = listenBrowserFixture(t, socket)
	mux := http.NewServeMux()
	mux.HandleFunc(browserjourney.RunPath, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.ContentLength != 0 {
			t.Error("readiness attempted to start a journey")
		}
		w.WriteHeader(http.StatusBadRequest)
	})
	runner := &http.Server{Handler: mux}
	t.Cleanup(func() { _ = runner.Close() })
	go func() { _ = runner.Serve(listener) }()
	check("browser-probe-v1")
}

func listenBrowserFixture(t *testing.T, socket string) *net.UnixListener {
	t.Helper()
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	if err := os.Chmod(socket, 0o660); err != nil {
		t.Fatal(err)
	}
	return listener
}
