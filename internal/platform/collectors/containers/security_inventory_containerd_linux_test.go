package containers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestContainerdSecurityInventoryRequiresVerifiedPlatformManifest(t *testing.T) {
	config := []byte(`{"architecture":"arm64","os":"linux","config":{"Env":["PRIVATE_VALUE=fixture"]}}`)
	configDigest := inventoryFixtureDigest(config)
	manifest := fmt.Appendf(nil, `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":%q},"layers":[]}`, configDigest)
	digest := inventoryFixtureDigest(manifest)
	reads := 0
	run := func(args ...string) ([]byte, error) {
		switch strings.Join(args, " ") {
		case "tasks list":
			return []byte("TASK PID STATUS\na 1 RUNNING\nb 2 PAUSED\nc 3 RUNNING\nd 4 STOPPED\n"), nil
		case "containers list":
			return fmt.Appendf(nil, "CONTAINER IMAGE RUNTIME\na registry.example/pkg@%[1]s io.containerd.runc.v2\nb registry.example/pkg@%[1]s io.containerd.runc.v2\nc registry.example/pkg:latest io.containerd.runc.v2\nd registry.example/other:latest io.containerd.runc.v2\n", digest), nil
		case "content get " + digest:
			reads++
			return manifest, nil
		case "content get " + configDigest:
			reads++
			return config, nil
		default:
			t.Fatalf("unexpected ctr call: %q", args)
			return nil, nil
		}
	}
	items, reason := observeContainerdInventory(run, "workloads", t.Context())
	if reason != "unsupported" || len(items) != 2 || reads != 2 {
		t.Fatalf("expected two pinned installations and one unsupported image: %s, %d, %d reads", reason, len(items), reads)
	}
	for _, item := range items {
		if item.NativeName != "registry.example/pkg" || item.NativeVersion != digest || item.Architecture != "arm64" {
			t.Fatalf("unexpected image identity: %+v", item)
		}
	}
	if items[0].InstallationID == items[1].InstallationID {
		t.Fatal("two container installations lost their identities")
	}
}

func TestContainerdSecurityInventoryRejectsIndicesAndChangedContent(t *testing.T) {
	index := []byte(`{"schemaVersion":2,"mediaType":"application/vnd.oci.image.index.v1+json","manifests":[]}`)
	for _, digest := range []string{inventoryFixtureDigest(index), "sha256:" + strings.Repeat("a", 64)} {
		calls := 0
		run := func(...string) ([]byte, error) {
			calls++
			return index, nil
		}
		if arch := containerdManifestArchitecture(run, digest); arch != "" || calls != 1 {
			t.Fatalf("index or changed content supplied a platform: %q", arch)
		}
	}
}

func TestContainerdSecurityInventoryRejectsInvalidAndTruncatedListings(t *testing.T) {
	for _, tc := range []struct{ output, reason string }{
		{"TASK PID UNRECOGNIZED\n", "collector_error"},
		{"TASK PID STATUS\na 1 RUNNING\na 2 STOPPED\n", "collector_error"},
		{"TASK PID STATUS\n" + strings.Repeat("a 1 RUNNING\n", containerdInventoryRows+1), "truncated"},
	} {
		run := func(...string) ([]byte, error) { return []byte(tc.output), nil }
		items, reason := observeContainerdInventory(run, "workloads", t.Context())
		if len(items) != 0 || reason != tc.reason {
			t.Fatalf("expected %s, got %s with %d items", tc.reason, reason, len(items))
		}
	}
	var output inventoryCtrOutput
	data := make([]byte, containerdInventoryBytes+1)
	size, err := io.Copy(&output, io.LimitReader(bytes.NewReader(data), int64(len(data))))
	if size != containerdInventoryBytes || err != errContainerdInventoryLimit || !output.truncated ||
		output.buffer.Len() != containerdInventoryBytes {
		t.Fatal("command output exceeded its byte budget")
	}
}

func inventoryFixtureDigest(raw []byte) string {
	digest := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(digest[:])
}

func TestContainerdSecurityInventoryNative(t *testing.T) {
	socket := os.Getenv("AICEBERG_TEST_CONTAINERD_SOCKET")
	digest := os.Getenv("AICEBERG_TEST_CONTAINERD_MANIFEST")
	if socket == "" || digest == "" {
		t.Skip("requires an isolated containerd socket and an active pinned image")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	items, reason := ObserveContainerdInventory(ctx, "ctr", socket, "aiceberg-inventory-fixture")
	if reason != "" || len(items) != 1 {
		t.Fatalf("expected one qualified running image: %d items, coverage reason %q", len(items), reason)
	}
	item := items[0]
	if item.NativeName != "registry.example/aiceberg-inventory-fixture" || item.NativeVersion != digest ||
		item.Architecture != runtime.GOARCH || !item.ValidForBaseline() {
		t.Fatalf("unexpected native image identity: %+v", item)
	}
	t.Logf("platform manifest %s, architecture %s, one active installation", item.NativeVersion, item.Architecture)
}
