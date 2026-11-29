package packageinventory

import (
	"os"
	"testing"
)

func TestNativeWindowsPortablePHP(t *testing.T) {
	path := os.Getenv("AICEBERG_TEST_PHP_PE_ENGINE")
	expected := os.Getenv("AICEBERG_TEST_PHP_PE_VERSION")
	if path == "" || expected == "" {
		t.Skip("requires an authorized local Windows PHP engine DLL fixture")
	}
	t.Setenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY", "true")
	t.Setenv("AICEBERG_AGENT_WINDOWS_PORTABLE_PHP_PATHS", path)
	capture, err := CaptureWindowsPortablePHP(t.Context())
	if err != nil || capture.Coverage != "complete" || capture.Surface.Instance != phpPortableInstance || len(capture.Items) != 1 {
		t.Fatalf("native PHP capture failed: coverage=%q reason=%q err=%v", capture.Coverage, capture.Reason, err)
	}
	item := capture.Items[0]
	if !item.ValidForBaseline() || item.NativeVersion != expected || item.SAPI != "" || item.Architecture != "amd64" {
		t.Fatal("native metadata differs from the portable engine fixture")
	}
}
