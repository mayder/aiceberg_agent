package packageinventory

import (
	"strings"
	"testing"
)

func TestRegistryInstallationKeepsIdentityAcrossMetadataChanges(t *testing.T) {
	before, ok := registryInstallation("64", "{Key}", "Program", "1.0", "Vendor")
	after, valid := registryInstallation("64", "{KEY}", "Renamed", "2.0", "New vendor")
	if !ok || !valid || before.InstallationID != after.InstallationID {
		t.Fatalf("registry identity changed with case or metadata: %v %v", before, after)
	}
	for _, identity := range [][2]string{{"32", "{Key}"}, {"64", "{Other}"}} {
		other, valid := registryInstallation(identity[0], identity[1], "Program", "1.0", "Vendor")
		if !valid || before.InstallationID == other.InstallationID {
			t.Fatalf("separate registry entry collapsed: %v", identity)
		}
	}
	if before.Architecture != "unknown" || before.SAPI != "" {
		t.Fatalf("registration inferred binary properties: %v", before)
	}
}

func TestRegistryInstallationRejectsInvalidMetadata(t *testing.T) {
	for _, version := range []string{"", "  ", "1\n2", strings.Repeat("a", 256)} {
		if _, ok := registryInstallation("64", "key", "Name", version, ""); ok {
			t.Fatalf("accepted invalid version %q", version)
		}
	}
}
