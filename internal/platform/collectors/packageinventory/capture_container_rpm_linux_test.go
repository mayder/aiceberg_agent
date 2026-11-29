package packageinventory

import (
	"encoding/base64"
	"encoding/hex"
	"os"
	"strconv"
	"testing"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
	"github.com/you/aiceberg_agent/internal/platform/collectors/containers"
)

func TestNativeDockerRPMInventory(t *testing.T) {
	socket := os.Getenv("AICEBERG_TEST_DOCKER_RPM_SOCKET")
	id := os.Getenv("AICEBERG_TEST_DOCKER_RPM_ID")
	count := os.Getenv("AICEBERG_TEST_DOCKER_RPM_COUNT")
	if socket == "" || id == "" || count == "" {
		t.Skip("requires an authorized Docker fixture with a SQLite RPM database and a local RPM utility")
	}
	rawID, err := hex.DecodeString(id)
	if err != nil || len(rawID) != 32 {
		t.Fatal("invalid fixture identity")
	}
	instance := "docker-rpm." + base64.RawURLEncoding.EncodeToString(rawID)
	verifyNativeContainerRPMInventory(t, instance, count, func() (securityinventory.Capture, error) {
		return CaptureLinuxDockerRPM(t.Context(), socket, instance)
	})
}

func TestNativeContainerdRPMInventory(t *testing.T) {
	socket := os.Getenv("AICEBERG_TEST_CONTAINERD_RPM_SOCKET")
	namespace := os.Getenv("AICEBERG_TEST_CONTAINERD_RPM_NAMESPACE")
	id := os.Getenv("AICEBERG_TEST_CONTAINERD_RPM_TASK")
	count := os.Getenv("AICEBERG_TEST_CONTAINERD_RPM_COUNT")
	if socket == "" || namespace == "" || id == "" || count == "" {
		t.Skip("requires an authorized containerd task with a SQLite RPM database and a local RPM utility")
	}
	instance, ok := containers.ContainerdRPMInstance(namespace, id)
	if !ok {
		t.Fatal("invalid fixture identity")
	}
	cfg := config.Config{ContainerCtrPath: "ctr", ContainerContainerdSocket: socket, ContainerContainerdNamespace: namespace}
	verifyNativeContainerRPMInventory(t, instance, count, func() (securityinventory.Capture, error) {
		return CaptureLinuxContainerdRPM(t.Context(), cfg, instance)
	})
}

func verifyNativeContainerRPMInventory(t *testing.T, instance, count string, captureRPM func() (securityinventory.Capture, error)) {
	t.Helper()
	want, err := strconv.Atoi(count)
	if err != nil || want < 1 {
		t.Fatal("invalid expected RPM count")
	}
	t.Setenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY", "true")
	t.Setenv("AICEBERG_AGENT_CONTAINER_SECURITY_INVENTORY_ENABLED", "true")
	scratch := t.TempDir()
	t.Setenv("TMPDIR", scratch)
	capture, err := captureRPM()
	if err != nil || capture.Coverage != "complete" || capture.Surface.Instance != instance || len(capture.Items) != want {
		t.Fatalf("coverage %q, reason %q, packages %d (want %d), error %v", capture.Coverage, capture.Reason, len(capture.Items), want, err)
	}
	for _, item := range capture.Items {
		if item.Ecosystem != "rpm" || !item.ValidForBaseline() {
			t.Fatal("invalid native RPM item")
		}
	}
	left, err := os.ReadDir(scratch)
	if err != nil || len(left) != 0 {
		t.Fatalf("temporary database was not removed: entries %d, error %v", len(left), err)
	}
	t.Logf("%d RPMs matched the native query", want)
}
