package packageinventory

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
	"github.com/you/aiceberg_agent/internal/platform/collectors/containers"
)

func TestContainerdInventorySocketHandlerRequiresAnExactTask(t *testing.T) {
	instance, _ := containers.ContainerdDPKGInstance("moby", "fixture")
	captures := 0
	handler := containerdInventoryHandler(instance, func(context.Context) (securityinventory.Capture, error) {
		captures++
		return testContainerdInventoryReply(instance), nil
	})
	for _, request := range []*http.Request{
		httptest.NewRequest(http.MethodPost, containerdInventoryRoute+instance, nil),
		httptest.NewRequest(http.MethodGet, containerdInventoryRoute+"other", nil),
		httptest.NewRequest(http.MethodGet, containerdInventoryRoute+instance+"?path=/etc/passwd", nil),
		httptest.NewRequest(http.MethodGet, containerdInventoryRoute+instance, strings.NewReader("unexpected")),
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusForbidden {
			t.Fatalf("unexpected status for %s %s: %d", request.Method, request.URL, response.Code)
		}
	}
	if captures != 0 {
		t.Fatal("an out-of-scope request opened the collector")
	}
}

func TestContainerdInventorySocketExchangesOneAuthorizedCapture(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires a disposable Linux environment with a root-owned helper")
	}
	instance, _ := containers.ContainerdDPKGInstance("moby", "fixture")
	path := filepath.Join(t.TempDir(), "capture.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	authorized := containerdInventoryListener{listener, uint32(os.Geteuid())}
	server := &http.Server{Handler: containerdInventoryHandler(instance, func(context.Context) (securityinventory.Capture, error) {
		return testContainerdInventoryReply(instance), nil
	})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = server.Serve(authorized)
	}()
	t.Cleanup(func() { _ = server.Close(); <-done })
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	items, reason := readContainerdInventorySocket(ctx, path, instance)
	if reason != "" || len(items) != 1 || items[0].NativeName != "fixture" {
		t.Fatalf("scoped inventory not received: %d items, %q", len(items), reason)
	}
	other, _ := containers.ContainerdDPKGInstance("moby", "other")
	if items, reason := readContainerdInventorySocket(ctx, path, other); len(items) != 0 || reason != "permission_denied" {
		t.Fatalf("foreign task returned %d items and reason %q", len(items), reason)
	}
}

func testContainerdInventoryReply(instance string) securityinventory.Capture {
	return securityinventory.Capture{Surface: securityinventory.Surface{Source: "container_inventory", Instance: instance},
		Coverage: "complete", Items: []securityinventory.Item{{InstallationID: strings.Repeat("a", 64),
			Operation: "present", Ecosystem: "dpkg", NativeName: "fixture", NativeVersion: "1.0", Architecture: "arm64"}}}
}
