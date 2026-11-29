package packageinventory

import (
	"os"
	"testing"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/platform/collectors/containers"
)

func TestNativeContainerdDPKGInventory(t *testing.T) {
	socket := os.Getenv("AICEBERG_TEST_CONTAINERD_DPKG_SOCKET")
	namespace := os.Getenv("AICEBERG_TEST_CONTAINERD_DPKG_NAMESPACE")
	id := os.Getenv("AICEBERG_TEST_CONTAINERD_DPKG_TASK")
	if socket == "" || namespace == "" || id == "" {
		t.Skip("requires a running Debian-based task in an authorized local containerd fixture")
	}
	instance, ok := containers.ContainerdDPKGInstance(namespace, id)
	if !ok {
		t.Fatal("invalid fixture identity")
	}
	t.Setenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY", "true")
	t.Setenv("AICEBERG_AGENT_CONTAINER_SECURITY_INVENTORY_ENABLED", "true")
	cfg := config.Config{ContainerContainerdSocket: socket, ContainerContainerdNamespace: namespace}
	capture, err := CaptureLinuxContainerdDPKG(t.Context(), cfg, instance)
	if err != nil || capture.Coverage != "complete" || capture.Surface.Instance != instance {
		t.Fatalf("coverage %q, reason %q, error %v", capture.Coverage, capture.Reason, err)
	}
	for _, item := range capture.Items {
		if item.Ecosystem == "dpkg" && item.NativeName == "dpkg" && item.NativeVersion != "" {
			t.Logf("%d packages in the task", len(capture.Items))
			return
		}
	}
	t.Fatal("dpkg absent from the package inventory")
}
