package packageinventory

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestPortablePHPPathsRejectUnapprovedFileAndNamespaceForms(t *testing.T) {
	paths, err := portablePHPPaths(`C:\PHP tools\php8.dll;c:\php tools\PHP8.dll;D:\PHP\php8ts.dll`)
	if err != nil || len(paths) != 2 || paths[0].major != "8" || paths[1].major != "8" {
		t.Fatalf("incorrect local DLL list: %d, %v", len(paths), err)
	}
	for _, path := range []string{`C:php8.dll`, `C:\..\php8.dll`, `\\server\php\php8.dll`, `\\?\C:\php8.dll`,
		`C:\php\payload.exe`, `C:\php\php8.dll:stream`, `C:\php.\php8.dll`, `C:\*\php8.dll`} {
		if _, err := portablePHPPaths(path); !errors.Is(err, errPortablePHPPath) {
			t.Errorf("path %q should be rejected: %v", path, err)
		}
	}
}

func TestPortablePEVersionMustMatchUnambiguousFixedVersion(t *testing.T) {
	const prefix = "\x00X-Powered-By: PHP/"
	for _, value := range []string{prefix + "8.3.36\x00", prefix + "8.3.37\x00" + prefix + "8.3.37RC1\x00"} {
		if _, err := portablePHPEmbeddedVersion(t.Context(), strings.NewReader(value), "8.3.37"); !errors.Is(err, errPortablePHPMetadata) {
			t.Fatalf("ambiguous or mismatched PHP version accepted: %v", err)
		}
	}
	payload := strings.Repeat("x", 65522) + prefix + "8.3.37RC1\x00"
	if version, err := portablePHPEmbeddedVersion(t.Context(), strings.NewReader(payload), "8.3.37"); err != nil || version != "8.3.37RC1" {
		t.Fatalf("version across block boundary was not preserved: %q, %v", version, err)
	}
}

func TestPortablePHPArchiveEngine(t *testing.T) {
	path := os.Getenv("AICEBERG_TEST_PHP_PE_ENGINE")
	expected := os.Getenv("AICEBERG_TEST_PHP_PE_VERSION")
	if path == "" || expected == "" {
		t.Skip("requires an official PHP Windows DLL fixture")
	}
	if len(expected) < 3 {
		t.Fatal("invalid expected PHP version")
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	major, _, _ := strings.Cut(expected, ".")
	wantArch := os.Getenv("AICEBERG_TEST_PHP_PE_ARCH")
	if wantArch == "" {
		wantArch = "amd64"
	}
	version, arch, err := observePortablePHPPE(t.Context(), file, info.Size(), major)
	if err != nil || version != expected || arch != wantArch {
		t.Fatalf("expected official PE version %s and %s, got %q and %q: %v", expected, wantArch, version, arch, err)
	}
	t.Logf("observed PE version %s, %s", version, arch)
}
