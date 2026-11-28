package packageinventory

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
)

func TestPHPRuntimeSnapshotPreservesEvidenceAndRejectsUnsafeInputs(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0750); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	capture := linuxCapture("php_runtime", "host")
	capture.CapturedAt = now.Add(-time.Minute)
	capture.Coverage = "complete"
	capture.Items = []securityinventory.Item{{
		InstallationID: strings.Repeat("a", 64), Operation: "present",
		Ecosystem: "php_runtime", NativeName: "php-fpm", NativeVersion: "8.3.36",
		Architecture: "arm64", SAPI: "fpm",
	}}
	owner := uint32(os.Geteuid())
	if err := writePHPRuntimeSnapshot(dir, capture); err != nil {
		t.Fatal(err)
	}
	got, err := readPHPRuntimeSnapshot(dir, owner, capture.Surface, now)
	if err != nil || got.CapturedAt != capture.CapturedAt || len(got.Items) != 1 || got.Items[0] != capture.Items[0] {
		t.Fatalf("snapshot changed the evidence: %+v, %v", got, err)
	}
	for _, offset := range []time.Duration{-maxPHPRuntimeSnapshotAge - time.Second, time.Second} {
		if _, err := readPHPRuntimeSnapshot(dir, owner, capture.Surface, capture.CapturedAt.Add(-offset)); !errors.Is(err, errPHPRuntimeSnapshot) {
			t.Fatalf("capture outside the time window accepted: %v", err)
		}
	}
	otherSurface := capture.Surface
	otherSurface.Instance = "other"
	if _, err := readPHPRuntimeSnapshot(dir, owner, otherSurface, now); !errors.Is(err, errPHPRuntimeSnapshot) {
		t.Fatalf("different surface accepted: %v", err)
	}
	if _, err := readPHPRuntimeSnapshot(dir, owner+1, capture.Surface, now); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("untrusted owner accepted: %v", err)
	}
	path := filepath.Join(dir, phpRuntimeSnapshotName)
	if err := os.Chmod(path, 0660); err != nil {
		t.Fatal(err)
	}
	if _, err := readPHPRuntimeSnapshot(dir, owner, capture.Surface, now); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("group-writable file accepted: %v", err)
	}
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path+".saved", 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".saved", path); err != nil {
		t.Fatal(err)
	}
	if _, err := readPHPRuntimeSnapshot(dir, owner, capture.Surface, now); err == nil {
		t.Fatal("symlink accepted")
	}
}

func TestPHPRuntimeSnapshotRejectsConflictingEvidence(t *testing.T) {
	now := time.Now()
	capture := linuxCapture("php_runtime", "host")
	capture.Coverage = "complete"
	capture.Reason = "permission_denied"
	if err := validatePHPRuntimeSnapshot(capture, capture.Surface, now); !errors.Is(err, errPHPRuntimeSnapshot) {
		t.Fatalf("complete coverage accepted with a limitation: %v", err)
	}
	capture.Coverage = "partial"
	item := securityinventory.Item{InstallationID: strings.Repeat("b", 64), Operation: "present",
		Ecosystem: "php_runtime", NativeName: "php", NativeVersion: "8.3.36", Architecture: "arm64", SAPI: "cli"}
	capture.Items = []securityinventory.Item{item, item}
	if err := validatePHPRuntimeSnapshot(capture, capture.Surface, now); !errors.Is(err, errPHPRuntimeSnapshot) {
		t.Fatalf("duplicate evidence accepted: %v", err)
	}
	capture.Items = []securityinventory.Item{item}
	if err := validatePHPRuntimeSnapshot(capture, capture.Surface, now); err != nil {
		t.Fatalf("explicit partial coverage rejected: %v", err)
	}
}

func TestPHPRuntimeSnapshotNativeEntrypoint(t *testing.T) {
	if os.Getenv("AICEBERG_TEST_PHP_RUNTIME_LOCAL_SNAPSHOT") != "true" {
		t.Skip("requires the snapshot command and a controlled PHP process")
	}
	if os.Geteuid() == 0 {
		t.Fatal("the snapshot must be consumed by an unprivileged agent")
	}
	t.Setenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY", "true")
	t.Setenv("AICEBERG_AGENT_PHP_RUNTIME_SNAPSHOT", "true")
	capture, err := CaptureLinux(context.Background(), "php_runtime", true)
	if os.Getenv("AICEBERG_TEST_PHP_RUNTIME_SNAPSHOT_MISSING") == "true" {
		if err != nil || capture.Coverage != "unavailable" || len(capture.Items) != 0 {
			t.Fatalf("missing snapshot produced inventory: %+v, %v", capture, err)
		}
		logPHPRuntimeWebPage(t, capture, 1)
		return
	}
	if err != nil || capture.Coverage != "complete" || len(capture.Items) != 1 || capture.Items[0].SAPI != "cli" {
		t.Fatalf("snapshot not collected for the agent: %+v, %v", capture, err)
	}
	logPHPRuntimeWebPage(t, capture, 0)
}

func logPHPRuntimeWebPage(t *testing.T, capture securityinventory.Capture, lastIssued int64) {
	t.Helper()
	if os.Getenv("AICEBERG_TEST_PHP_RUNTIME_WEB_RECEIPT") != "true" {
		return
	}
	producer := securityinventory.ProducerState{
		Binding: securityinventory.Binding{
			Scope:  securityinventory.Scope{ClientID: 3, AgentID: 18, AssetID: 72},
			Source: "php_runtime", Instance: "host", Generation: 1,
		},
		LastIssued: lastIssued,
	}
	if staged, err := producer.Stage(capture, "php-runtime-capture-fixture", true); !staged || err != nil || len(producer.Pending) != 1 {
		t.Fatalf("expected one producer page, staged=%v err=%v", staged, err)
	}
	page, err := json.Marshal(producer.Pending[0])
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("PHP_RUNTIME_WEB_PAGE:%s", page)
}
