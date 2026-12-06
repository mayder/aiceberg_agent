package sysmetrics

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/you/aiceberg_agent/internal/common/config"
)

func TestCollectReusesRPMPackagesForVulnerabilitySignaturesAndInventory(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY", "true")
	calls := filepath.Join(dir, "rpm-calls")
	t.Setenv("AICEBERG_TEST_RPM_CALLS", calls)
	rpm := `#!/bin/sh
printf 'rpm\n' >> "$AICEBERG_TEST_RPM_CALLS"
printf 'sample-package\t0\t1.0\t1.el9\taarch64\tExample\n'
`
	if err := os.WriteFile(filepath.Join(dir, "rpm"), []byte(rpm), 0700); err != nil {
		t.Fatal(err)
	}
	catalog := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"os":"linux","pkg":"sample-package","op":"=","version":"1.0","cves":["CVE-fixture"]}`)
	}))
	t.Cleanup(catalog.Close)
	cveSigMu.Lock()
	originalCache, originalURL, originalFetch := cveSigCache, cveSigLastURL, cveSigLastFetch
	cveSigMu.Unlock()
	t.Cleanup(func() {
		cveSigMu.Lock()
		cveSigCache, cveSigLastURL, cveSigLastFetch = originalCache, originalURL, originalFetch
		cveSigMu.Unlock()
	})

	collector := New(nil, func() config.CollectPrefs {
		return config.CollectPrefs{Vulns: true, Inventory: true, CVESignaturesURL: catalog.URL}
	}, nil, false)
	body, err := collector.Collect(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var data snapshot
	if err := json.Unmarshal(body, &data); err != nil {
		t.Fatal(err)
	}
	if data.Inventory == nil || len(data.Inventory.LinuxRPMPackages) != 1 ||
		data.Inventory.LinuxRPMPackages[0].Name != "sample-package" {
		t.Fatal("inventory must retain the package from RPM")
	}
	if data.Vulns == nil || !slices.Contains(data.Vulns.CVEs, "CVE-fixture") {
		t.Fatal("the vulnerability signature must match the same RPM package")
	}
	observed, err := os.ReadFile(calls)
	if err != nil || string(observed) != "rpm\n" {
		t.Fatalf("expected one RPM query per snapshot, got %q, %v", observed, err)
	}
}
