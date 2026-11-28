package packageinventory

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPHPRuntimeObservesSameHostExecutableInPrivateMountNamespace(t *testing.T) {
	dir := t.TempDir()
	proc := filepath.Join(dir, "process")
	if err := os.MkdirAll(filepath.Join(proc, "ns"), 0700); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "php-fpm8.4")
	data := make([]byte, 32)
	copy(data, "\x7fELF")
	data[5], data[18] = 1, 183
	data = append(data, []byte("\x00X-Powered-By: PHP/8.4.27\x00")...)
	for path, body := range map[string][]byte{
		binary: data, filepath.Join(proc, "ns", "mnt"): nil, filepath.Join(dir, "host-mnt"): nil,
	} {
		if err := os.WriteFile(path, body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(dir, filepath.Join(proc, "root")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(binary, filepath.Join(proc, "exe")); err != nil {
		t.Fatal(err)
	}
	namespace, err := os.Stat(filepath.Join(dir, "host-mnt"))
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	scan := phpRuntimeScan{namespace: namespace, root: root, budget: maxPHPRead, seen: make(map[string][]os.FileInfo)}
	item, err := scan.observe(context.Background(), proc)
	if err != nil || item.SAPI != "fpm" || item.NativeVersion != "8.4.27" {
		t.Fatalf("host FPM in private mount namespace not observed: %+v, %v", item, err)
	}
	if matchesHostPHPExecutable(binary, namespace) {
		t.Fatal("different executable inode was accepted")
	}
}

func TestPHPRuntimeBinaryEvidence(t *testing.T) {
	data := make([]byte, 64*1024-8)
	copy(data, "\x7fELF")
	data[5], data[18] = 1, 62
	data = append(data, []byte("\x00X-Powered-By: PHP/8.3.36-1+deb12u1\x00")...)
	version, arch, digest, err := readPHPRuntime(context.Background(), bytes.NewReader(data))
	want := sha256.Sum256(data)
	if err != nil || version != "8.3.36-1+deb12u1" || arch != "amd64" || digest != hex.EncodeToString(want[:]) {
		t.Fatalf("wrong binary evidence: %q %q %q %v", version, arch, digest, err)
	}
	for _, invalid := range [][]byte{data[:64], append(data, []byte("\x00X-Powered-By: PHP/8.4.27\x00")...)} {
		if _, _, _, err := readPHPRuntime(context.Background(), bytes.NewReader(invalid)); !errors.Is(err, errPHPMissingVersion) {
			t.Fatalf("version accepted without unique evidence: %v", err)
		}
	}
}

func TestPHPRuntimeName(t *testing.T) {
	for base, want := range map[string]string{"php8.3": "cli", "php-fpm8.3": "fpm", "php8.3-cgi": "cgi",
		"php.ini": "", "php-config": "", "libphp.so": "", "apache2": ""} {
		if _, got := phpRuntimeName(base); got != want {
			t.Errorf("%s: got %q, want %q", base, got, want)
		}
	}
}

func TestPHPRuntimeNativeCapture(t *testing.T) {
	expected := os.Getenv("AICEBERG_TEST_PHP_RUNTIME_EXPECTED")
	if expected == "" {
		version := os.Getenv("AICEBERG_TEST_PHP_RUNTIME_VERSION")
		if version == "" {
			t.Skip("start controlled PHP processes and supply their versions")
		}
		expected = "cli=" + version
	}
	t.Setenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY", "true")
	capture, err := CaptureLinux(context.Background(), "php_runtime", true)
	if err != nil || capture.Coverage != "complete" {
		t.Fatalf("capture failed: %v coverage=%q reason=%q", err, capture.Coverage, capture.Reason)
	}
	observed := make(map[string]bool)
	for _, item := range capture.Items {
		if !item.ValidForBaseline() {
			t.Fatalf("invalid runtime observation: %+v", item)
		}
		observed[item.SAPI+"="+item.NativeVersion] = true
	}
	for _, want := range strings.Split(expected, ",") {
		if !observed[want] {
			t.Errorf("expected running PHP %q, observed %v", want, observed)
		}
	}
	t.Logf("qualified %d distinct runtime observations", len(observed))
}
