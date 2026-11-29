package packageinventory

import (
	"errors"
	"strings"
	"testing"
)

func TestDPKGNativeVersionsArchitectureAndInstalledSAPIs(t *testing.T) {
	result, err := parseDPKG("php8.4-fpm\tamd64\t2:8.4.20-1+deb13u1\tinstalled\tphp8.4\t2:8.4.20-1+deb13u1\n" +
		"php8.3-fpm\tarm64\t8.3.29~rc1-1\tinstalled\tphp8.3\t8.3.29~rc1-1\n" +
		"php8.4-cli\tamd64\t8.4.20-1+b1\tinstalled\tphp8.4\t8.4.20-1\n" +
		"libapache2-mod-php8.4\tamd64\t8.4.20-1\tinstalled\tphp8.4\t8.4.20-1\n" +
		"php8.2-fpm\tamd64\t8.2.30-1\tconfig-files\t\t\n")
	if err != nil || result.partial || len(result.items) != 4 {
		t.Fatalf("expected four installed packages: %+v %v", result, err)
	}
	byName := map[string]string{"php8.4-fpm": "fpm", "php8.3-fpm": "fpm", "php8.4-cli": "cli", "libapache2-mod-php8.4": "apache"}
	for _, item := range result.items {
		if item.SAPI != byName[item.NativeName] || !item.ValidForBaseline() {
			t.Fatalf("unexpected installed SAPI: %+v", item)
		}
		if item.NativeName == "php8.4-fpm" && (item.NativeVersion != "2:8.4.20-1+deb13u1" || item.Architecture != "amd64" || item.Product != "deb-src:php8.4") {
			t.Fatalf("native dpkg identity not preserved: %+v", item)
		}
		if item.NativeName == "php8.4-cli" && (item.NativeVersion != "8.4.20-1+b1" || item.Product != "") {
			t.Fatalf("different source EVR inherited a source alias: %+v", item)
		}
	}
}

func TestRPMUpdateKeepsIdentityAndInstallOnlyPackagesUseDistinctSlots(t *testing.T) {
	before, err := parseRPM("php84-php-fpm\t1\t8.4.20\t2.el9\tx86_64\tExample\n")
	if err != nil || len(before.items) != 1 || before.items[0].SAPI != "fpm" {
		t.Fatalf("expected versioned FPM package: %+v %v", before, err)
	}
	after, err := parseRPM("php84-php-fpm\t1\t8.4.27\t2.el9\tx86_64\tExample\n" +
		"kernel-core\t0\t5.14.0\t1.el9\tx86_64\tExample\n" +
		"kernel-core\t0\t5.14.0\t2.el9\tx86_64\tExample\n" +
		"gpg-pubkey\t0\t1\t2\t(none)\t(none)\n")
	if err != nil || after.partial || len(after.items) != 3 {
		t.Fatalf("expected parallel kernel packages: %+v %v", after, err)
	}
	seen := make(map[string]bool)
	for _, item := range after.items {
		if seen[item.InstallationID] {
			t.Fatal("collision between parallel installations")
		}
		seen[item.InstallationID] = true
		if item.NativeName == "php84-php-fpm" && (item.InstallationID != before.items[0].InstallationID ||
			item.NativeVersion != "1:8.4.27-2.el9" || item.Vendor != "Example") {
			t.Fatalf("unexpected native update: %+v", item)
		}
	}
}

func TestRPMOracleUEKParallelVersionsKeepCompleteCoverage(t *testing.T) {
	names := []string{"kernel-uek", "kernel-uek-core", "kernel-uek-modules", "kernel-uek-modules-core",
		"kernel-uek-modules-desktop", "kernel-uek-modules-extra-netfilter", "kernel-uek-modules-usb", "kernel-uek-modules-wireless"}
	var input strings.Builder
	for _, name := range names {
		input.WriteString(name + "\t0\t6.12.0\t103.40.4.2.el9uek\tx86_64\tOracle\n")
		input.WriteString(name + "\t0\t6.12.0\t104.43.4.2.el9uek\tx86_64\tOracle\n")
	}
	observed, err := parseRPM(input.String())
	if err != nil || observed.partial || len(observed.items) != 2*len(names) {
		t.Fatalf("parallel UEK packages lost: count=%d partial=%v err=%v", len(observed.items), observed.partial, err)
	}
}

func TestAmbiguityAndInterruptedRecordsDoNotClaimCompleteCoverage(t *testing.T) {
	ambiguous, err := parseRPM("php-fpm\t0\t8.4.20\t1.el9\tx86_64\tExample\n" +
		"php-fpm\t0\t8.4.27\t2.el9\tx86_64\tExample\n" +
		"php-cli\t0\t8.4.27\t2.el9\tx86_64\tExample\n")
	if err != nil || !ambiguous.partial || len(ambiguous.items) != 1 || ambiguous.items[0].NativeName != "php-cli" {
		t.Fatalf("ambiguous installs must stay unknown: %+v %v", ambiguous, err)
	}
	interrupted, err := parseDPKG("php8.4-fpm\tamd64\t8.4.20-1\thalf-configured\t\t\n")
	if err != nil || !interrupted.partial || len(interrupted.items) != 0 {
		t.Fatalf("interrupted package transaction must stay partial: %+v %v", interrupted, err)
	}
	if _, err := parseDPKG("php8.4-fpm\tamd64\t8.4.20-1\tinstalled"); !errors.Is(err, errInvalidRow) {
		t.Fatalf("incomplete native output accepted: %v", err)
	}
	tooMany := strings.Repeat("old-php-fpm\tamd64\t8.4.20-1\tconfig-files\t\t\n", 32001)
	if _, err := parseDPKG(tooMany); !errors.Is(err, errTooManyRows) {
		t.Fatalf("row budget exceeded without truncation error: %v", err)
	}
}
