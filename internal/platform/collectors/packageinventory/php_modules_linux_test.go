package packageinventory

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
	"golang.org/x/sys/unix"
)

func TestPHPModuleMappingAcceptsOnlyKnownExecutableExtensionPaths(t *testing.T) {
	const path = "/usr/local/lib/php/extensions/no-debug-non-zts-20230831/sodium.so"
	const executable = "0000-1111 r-xp 00000000 00:ff 123 "
	module, name, err := parsePHPModuleMapping(executable + path)
	if err != nil || name != "sodium" || module.path != path || module.inode != 123 || module.minor != 255 {
		t.Fatalf("incorrect mapping: %+v, %q, %v", module, name, err)
	}
	for _, line := range []string{executable + "/tmp/sodium.so", strings.Replace(executable, "r-xp", "r--p", 1) + path} {
		if _, name, err := parsePHPModuleMapping(line); name != "" || err != nil {
			t.Fatalf("non-extension mapping accepted: %q, %v", name, err)
		}
	}
	if _, _, err := parsePHPModuleMapping(executable + path + " (deleted)"); !errors.Is(err, errPHPModuleChanged) {
		t.Fatalf("removed file could erase a previous observation: %v", err)
	}
}

func TestPHPRuntimeModuleSnapshotIsIndependent(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0750); err != nil {
		t.Fatal(err)
	}
	runtime := linuxCapture("php_runtime", "host")
	runtime.Coverage = "complete"
	module := linuxCapture("php_runtime", phpModulesInstance)
	module.Coverage = "complete"
	module.Items = []securityinventory.Item{{InstallationID: strings.Repeat("a", 64), Operation: "present",
		Ecosystem: "php_runtime", NativeName: "php-module-opcache", NativeVersion: "sha256:" + strings.Repeat("c", 64),
		Architecture: "arm64", SAPI: "cli"}}
	for _, capture := range []securityinventory.Capture{runtime, module} {
		if err := writePHPRuntimeSnapshot(dir, capture); err != nil {
			t.Fatal(err)
		}
	}
	got, err := readPHPRuntimeSnapshot(dir, uint32(os.Geteuid()), module.Surface, time.Now())
	if err != nil || len(got.Items) != 1 || got.Items[0] != module.Items[0] {
		t.Fatalf("module snapshot unavailable: %v", err)
	}
	got, err = readPHPRuntimeSnapshot(dir, uint32(os.Geteuid()), runtime.Surface, time.Now())
	if err != nil || len(got.Items) != 0 {
		t.Fatalf("runtime snapshot was replaced with modules: %v", err)
	}
	module.Items[0].NativeVersion = "8.3.36"
	if err := validatePHPRuntimeSnapshot(module, module.Surface, time.Now()); !errors.Is(err, errPHPRuntimeSnapshot) {
		t.Fatalf("runtime version accepted as a module fingerprint: %v", err)
	}
}

func TestPHPModuleFingerprintAcceptsLargeModuleWithinBudget(t *testing.T) {
	const size = 8_653_120 // Size of the fileinfo module observed on the installed pilot.
	path := filepath.Join(t.TempDir(), "fileinfo.so")
	header := []byte{0x7f, 'E', 'L', 'F', 2, 1, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 3, 0, 62, 0}
	data := make([]byte, size)
	copy(data, header)
	data[len(data)-1] = 42
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	var stat unix.Stat_t
	if err := unix.Stat(path, &stat); err != nil {
		t.Fatal(err)
	}
	mapping := phpModuleMapping{path: path, inode: stat.Ino, major: unix.Major(stat.Dev), minor: unix.Minor(stat.Dev)}
	scan := phpModuleScan{fileBudget: size, cache: make(map[phpModuleMapping]phpModuleContent)}
	got, err := scan.readModuleContent(t.Context(), mapping)
	want := sha256.Sum256(data)
	if err != nil || got.arch != "amd64" || got.fingerprint != "sha256:"+hex.EncodeToString(want[:]) || scan.fileBudget != 0 {
		t.Fatalf("large module was not captured correctly: content=%+v budget=%d err=%v", got, scan.fileBudget, err)
	}
	scan = phpModuleScan{fileBudget: size - 1}
	if _, err := scan.readModuleContent(t.Context(), mapping); !errors.Is(err, errTooManyRows) {
		t.Fatalf("total budget exceeded: %v", err)
	}
	if err := os.Truncate(path, maxPHPModuleFile+1); err != nil {
		t.Fatal(err)
	}
	scan.fileBudget = maxPHPModulesRead
	if _, err := scan.readModuleContent(t.Context(), mapping); !errors.Is(err, errTooManyRows) {
		t.Fatalf("per-module budget exceeded: %v", err)
	}
}

func TestNativePHPModuleInventory(t *testing.T) {
	expected := os.Getenv("AICEBERG_TEST_PHP_MODULES")
	if expected == "" {
		t.Skip("requires a controlled PHP process with known dynamic modules")
	}
	t.Setenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY", "true")
	t.Setenv("AICEBERG_AGENT_ENABLE_PHP_MODULE_INVENTORY", "true")
	capture, err := CaptureLinuxPHPRuntimeModules(t.Context())
	if err != nil || capture.Coverage != "complete" || capture.Surface.Instance != phpModulesInstance {
		t.Fatalf("capture failed: coverage=%q reason=%q error=%v", capture.Coverage, capture.Reason, err)
	}
	observed := make(map[string]bool)
	for _, item := range capture.Items {
		if !item.ValidForBaseline() || !validPHPModuleSnapshotItem(item) {
			t.Fatal("invalid module item")
		}
		observed[item.SAPI+"="+item.NativeName] = true
	}
	for _, module := range strings.Split(expected, ",") {
		if !observed[module] {
			t.Fatalf("missing dynamic module %s", module)
		}
	}
	t.Logf("observed %d mapped PHP modules through %s", len(observed), capture.Surface.Instance)
}
