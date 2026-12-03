package packageinventory

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
)

func TestNativeWindowsSecurityInventoryViews(t *testing.T) {
	if os.Getenv("AICEBERG_SECURITY_INVENTORY_NATIVE_FIXTURE") != "windows_registry" {
		t.Skip("requires an authorized x64 Windows fixture with applications in both views")
	}
	t.Setenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY", "true")
	started := time.Now()
	capture, err := CaptureWindows(t.Context(), "windows_registry", true)
	elapsed := time.Since(started)
	if err != nil || capture.Surface.Architecture != "amd64" || capture.Coverage != "complete" {
		t.Fatalf("expected complete x64 capture, got arch=%s coverage=%s reason=%s err=%v",
			capture.Surface.Architecture, capture.Coverage, capture.Reason, err)
	}
	seen := make(map[string]bool, len(capture.Items))
	for _, item := range capture.Items {
		if !item.ValidForBaseline() || seen[item.InstallationID] {
			t.Fatal("capture contains invalid or duplicate installation identity")
		}
		seen[item.InstallationID] = true
	}
	counts := validateNativeRegistryViews(t, seen)
	validateNativeRegistryBudget(t)
	t.Logf("HKLM x64 release=%s, 64-bit=%d, 32-bit=%d, capture=%s", capture.Surface.OSRelease, counts[0], counts[1], elapsed)
}

func validateNativeRegistryBudget(t *testing.T) {
	t.Helper()
	view := inventoryRegistryView{"64", registry.WOW64_64KEY}
	items, visited, err := readInventoryRegistryView(t.Context(), view, 0)
	if !errors.Is(err, errRegistryInventoryLimit) || len(items) != 0 || visited != 0 {
		t.Fatalf("exhausted budget must stop the nonempty native view before enumeration, got %d items, %d visits, %v",
			len(items), visited, err)
	}
	expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	items, visited, err = readInventoryRegistryView(expired, view, windowsInventoryLimit)
	if !errors.Is(err, context.DeadlineExceeded) || len(items) != 0 || visited != 0 {
		t.Fatalf("expired deadline must stop native registry access, got %d items, %d visits, %v", len(items), visited, err)
	}
}

func validateNativeRegistryViews(t *testing.T, seen map[string]bool) [2]int {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), windowsInventoryBudget)
	defer cancel()
	views := []inventoryRegistryView{{"64", registry.WOW64_64KEY}, {"32", registry.WOW64_32KEY}}
	var counts [2]int
	remaining := windowsInventoryLimit
	for i, view := range views {
		items, visited, err := readInventoryRegistryView(ctx, view, remaining)
		remaining -= visited
		if err != nil || len(items) == 0 {
			t.Fatalf("expected qualifying entries in the %s-bit view, got %d items, err=%v", view.name, len(items), err)
		}
		counts[i] = len(items)
		for _, item := range items {
			if !seen[item.InstallationID] {
				t.Fatal("the independent view contains an identity absent from the complete capture")
			}
		}
	}
	if counts[0]+counts[1] != len(seen) {
		t.Fatal("complete capture does not match the independent registry views")
	}
	return counts
}
