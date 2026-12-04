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
	handler := containerdInventoryHandler(map[string]string{containerdInventoryRoute + instance: instance}, func(context.Context, string) (securityinventory.Capture, error) {
		captures++
		return testContainerdInventoryReply(instance), nil
	})
	for _, request := range []*http.Request{
		httptest.NewRequest(http.MethodPost, containerdInventoryRoute+instance, nil),
		httptest.NewRequest(http.MethodGet, containerdInventoryRoute+"other", nil),
		httptest.NewRequest(http.MethodGet, containerdInventoryRoute+instance+"?path=/etc/passwd", nil),
		httptest.NewRequest(http.MethodGet, containerdInventoryRoute+instance+"?", nil),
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

func TestContainerdInventorySocketSerializesAcrossTasks(t *testing.T) {
	dpkg, _ := containers.ContainerdDPKGInstance("moby", "fixture-dpkg")
	rpm, _ := containers.ContainerdRPMInstance("moby", "fixture-rpm")
	routes := map[string]string{containerdInventoryRoute + dpkg: dpkg, containerdInventoryRoute + rpm: rpm}
	started := make(chan struct{})
	release := make(chan struct{})
	first := make(chan int, 1)
	handler := containerdInventoryHandler(routes, func(_ context.Context, instance string) (securityinventory.Capture, error) {
		if instance == dpkg {
			close(started)
			<-release
		}
		return testContainerdInventoryReply(instance), nil
	})
	record := func(instance string) int {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, containerdInventoryRoute+instance, nil))
		return response.Code
	}
	go func() { first <- record(dpkg) }()
	<-started
	duringCapture := record(rpm)
	close(release)
	if duringCapture != http.StatusTooManyRequests || <-first != http.StatusOK {
		t.Fatalf("concurrent capture was not rejected with 429: %d", duringCapture)
	}
	if afterCapture := record(rpm); afterCapture != http.StatusOK {
		t.Fatalf("RPM capture did not resume after dpkg: %d", afterCapture)
	}
}

func TestContainerdInventorySocketExchangesOnlyAuthorizedCaptures(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires a disposable Linux environment with a root-owned helper")
	}
	dpkg, _ := containers.ContainerdDPKGInstance("moby", "fixture-dpkg")
	rpm, _ := containers.ContainerdRPMInstance("moby", "fixture-rpm")
	routes := map[string]string{containerdInventoryRoute + dpkg: dpkg, containerdInventoryRoute + rpm: rpm}
	path := filepath.Join(t.TempDir(), "capture.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	authorized := containerdInventoryListener{listener, uint32(os.Geteuid())}
	server := &http.Server{Handler: containerdInventoryHandler(routes, func(_ context.Context, instance string) (securityinventory.Capture, error) {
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
	for instance, ecosystem := range map[string]string{dpkg: "dpkg", rpm: "rpm"} {
		items, reason := readContainerdInventorySocket(ctx, path, instance)
		if reason != "" || len(items) != 1 || items[0].Ecosystem != ecosystem {
			t.Fatalf("scoped %s inventory not received: %d items, %q", ecosystem, len(items), reason)
		}
	}
	other, _ := containers.ContainerdDPKGInstance("moby", "other")
	if items, reason := readContainerdInventorySocket(ctx, path, other); len(items) != 0 || reason != "permission_denied" {
		t.Fatalf("foreign task returned %d items and reason %q", len(items), reason)
	}
	wrongEcosystem, _ := containers.ContainerdRPMInstance("moby", "fixture-dpkg")
	if items, reason := readContainerdInventorySocket(ctx, path, wrongEcosystem); len(items) != 0 || reason != "permission_denied" {
		t.Fatalf("unapproved ecosystem returned %d items and reason %q", len(items), reason)
	}
}

func testContainerdInventoryReply(instance string) securityinventory.Capture {
	ecosystem, version := "rpm", "0:1.0-1"
	if containers.IsContainerdDPKGInstance(instance) {
		ecosystem, version = "dpkg", "1.0"
	}
	return securityinventory.Capture{Surface: securityinventory.Surface{Source: "container_inventory", Instance: instance},
		Coverage: "complete", Items: []securityinventory.Item{{InstallationID: strings.Repeat("a", 64),
			Operation: "present", Ecosystem: ecosystem, NativeName: "fixture", NativeVersion: version, Architecture: "arm64"}}}
}
