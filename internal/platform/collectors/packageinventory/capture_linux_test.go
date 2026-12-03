package packageinventory

import (
	"context"
	"encoding/json"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
)

func TestLinuxCapturePreservesLocalAndSignedOptIn(t *testing.T) {
	for _, tc := range []struct {
		local  string
		signed bool
	}{{"false", true}, {"true", false}} {
		t.Setenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY", tc.local)
		capture, err := CaptureLinux(t.Context(), "dpkg", tc.signed)
		if err != nil || capture.Coverage != "unavailable" || capture.Reason != "disabled_by_policy" || len(capture.Items) != 0 {
			t.Fatalf("unexpected capture with policy %+v: %+v %v", tc, capture, err)
		}
	}
}

func TestLinuxCaptureRefusesAlternateDPKGRoot(t *testing.T) {
	t.Setenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY", "true")
	t.Setenv("DPKG_ROOT", "/non-host-root")
	capture, err := CaptureLinux(t.Context(), "dpkg", true)
	if err != nil || capture.Coverage != "unavailable" || capture.Reason != "unsupported" || len(capture.Items) != 0 {
		t.Fatalf("alternate package database must stay outside host coverage: %+v %v", capture, err)
	}
}

func TestLinuxNativePackageCapture(t *testing.T) {
	source := os.Getenv("AICEBERG_SECURITY_INVENTORY_NATIVE_FIXTURE")
	if source == "" {
		t.Skip("requires a disposable Linux package-manager environment")
	}
	t.Setenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY", "true")
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	capture, err := CaptureLinux(t.Context(), source, true)
	duration := time.Since(start)
	runtime.ReadMemStats(&after)
	if err != nil || capture.Coverage != "complete" || len(capture.Items) == 0 {
		t.Fatalf("native query could not prove complete presence: source=%s coverage=%s reason=%s count=%d err=%v",
			source, capture.Coverage, capture.Reason, len(capture.Items), err)
	}
	if source == "dpkg" {
		found := false
		for _, item := range capture.Items {
			found = found || item.NativeName == "libc6" && item.Product == "deb-src:glibc"
		}
		if !found {
			t.Fatal("expected the Debian fixture's installed libc6 to identify its glibc source")
		}
	}
	pages, err := securityinventory.BuildPages(securityinventory.Header{
		Kind: "baseline", Scope: securityinventory.Scope{ClientID: 1, AgentID: 1, AssetID: 1},
		Surface: capture.Surface, Generation: 1, Revision: 1, CollectionID: "native-fixture-only",
		CapturedAt: capture.CapturedAt.Format("2006-01-02T15:04:05Z"), Coverage: capture.Coverage,
	}, capture.Items)
	if err != nil {
		t.Fatal(err)
	}
	wire := 0
	for _, page := range pages {
		body, err := json.Marshal(page)
		if err != nil || len(body) > securityinventory.MaxPageBytes {
			t.Fatalf("native inventory page out of bounds: bytes=%d err=%v", len(body), err)
		}
		wire += len(body)
	}
	t.Logf("source=%s packages=%d elapsed=%s allocated_bytes=%d pages=%d json_bytes=%d",
		source, len(capture.Items), duration, after.TotalAlloc-before.TotalAlloc, len(pages), wire)
}

func TestLinuxNativeRPMCaptureRespectsParentDeadline(t *testing.T) {
	if os.Getenv("AICEBERG_SECURITY_INVENTORY_SLOW_RPM_FIXTURE") != "1" {
		t.Skip("requires a disposable Linux RPM environment with a delayed native query")
	}
	t.Setenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY", "true")
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	capture, err := CaptureLinux(ctx, "rpm", true)
	if _, err := os.Stat("/tmp/rpm-query-started"); err != nil {
		t.Fatalf("native RPM query did not start before the deadline: %v", err)
	}
	if err != context.DeadlineExceeded || !capture.CapturedAt.IsZero() || len(capture.Items) != 0 {
		t.Fatalf("expired outer deadline must discard RPM coverage: %+v %v", capture, err)
	}
}

func TestLinuxDockerCaptureRequiresLocalOptIns(t *testing.T) {
	for _, switches := range [][2]string{{"true", "false"}, {"false", "true"}, {"true", "true"}} {
		t.Setenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY", switches[0])
		t.Setenv("AICEBERG_AGENT_CONTAINER_SECURITY_INVENTORY_ENABLED", switches[1])
		capture, err := CaptureLinuxDocker(t.Context(), "not-a-local-socket")
		want := "disabled_by_policy"
		if switches == [2]string{"true", "true"} {
			want = "unsupported"
		}
		if err != nil || capture.Surface.Source != "container_inventory" || capture.Surface.Instance != "docker" ||
			capture.Coverage != "unavailable" || capture.Reason != want || len(capture.Items) != 0 {
			t.Fatalf("unexpected observation for local settings %v: %+v %v", switches, capture, err)
		}
	}
}

func TestLinuxContainerCaptureRejectsCompleteCoverageAfterDeadline(t *testing.T) {
	t.Setenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY", "true")
	t.Setenv("AICEBERG_AGENT_CONTAINER_SECURITY_INVENTORY_ENABLED", "true")
	for _, tc := range []struct {
		name, coverage string
		items          []securityinventory.Item
	}{
		{name: "empty", coverage: "unavailable"},
		{name: "with observations", coverage: "partial", items: []securityinventory.Item{{NativeName: "fixture"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			capture, err := captureLinuxContainer(t.Context(), "docker", 0, func(ctx context.Context) ([]securityinventory.Item, string) {
				if ctx.Err() != context.DeadlineExceeded {
					t.Fatal("expected an elapsed capture budget")
				}
				return tc.items, ""
			})
			if err != nil || capture.Coverage != tc.coverage || capture.Reason != "timed_out" || len(capture.Items) != len(tc.items) {
				t.Fatalf("late observation must not assert complete coverage: coverage=%s reason=%s items=%d err=%v",
					capture.Coverage, capture.Reason, len(capture.Items), err)
			}
		})
	}
}

func TestLinuxContainerdCaptureRequiresNamespaceAgreement(t *testing.T) {
	t.Setenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY", "true")
	t.Setenv("AICEBERG_AGENT_CONTAINER_SECURITY_INVENTORY_ENABLED", "true")
	cfg := config.Config{ContainerContainerdNamespace: "workloads", ContainerContainerdSocket: "not-an-absolute-socket"}
	for _, tc := range []struct{ instance, reason string }{
		{"containerd", "unsupported"},
		{"containerd.foreign", "disabled_by_policy"},
		{"containerd.workloads", "unsupported"},
	} {
		capture, err := CaptureLinuxContainerd(t.Context(), cfg, tc.instance)
		if err != nil || capture.Surface.Instance != tc.instance || capture.Coverage != "unavailable" ||
			capture.Reason != tc.reason || len(capture.Items) != 0 {
			t.Fatalf("unexpected containerd observation for %s: %+v %v", tc.instance, capture, err)
		}
	}
}
