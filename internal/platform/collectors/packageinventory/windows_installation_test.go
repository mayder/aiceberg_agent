package packageinventory

import (
	"encoding/binary"
	"errors"
	"strings"
	"testing"

	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
)

func TestDecodeInventoryRegistryStringPreservesOnlyValidMetadata(t *testing.T) {
	for _, tc := range []struct {
		name  string
		units []uint16
		want  string
		valid bool
	}{
		{"missing", nil, "", true},
		{"unterminated", []uint16{'1', '.', '2'}, "1.2", true},
		{"supplementary", []uint16{0xd83d, 0xdee0, 0, 0}, "🛠", true},
		{"literal replacement", []uint16{0xfffd}, "�", true},
		{"embedded terminator", []uint16{'1', 0, '2', 0}, "", false},
		{"lone low surrogate", []uint16{0xdfff}, "", false},
		{"lone high surrogate", []uint16{0xd800, 0}, "", false},
		{"invalid pair", []uint16{0xd800, '1'}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var raw []byte
			for _, unit := range tc.units {
				raw = binary.LittleEndian.AppendUint16(raw, unit)
			}
			got, err := decodeInventoryRegistryString(raw)
			if got != tc.want || (tc.valid && err != nil) || (!tc.valid && !errors.Is(err, securityinventory.ErrInvalidItem)) {
				t.Fatalf("decoded %q, err=%v", got, err)
			}
		})
	}
	if _, err := decodeInventoryRegistryString([]byte{1}); !errors.Is(err, securityinventory.ErrInvalidItem) {
		t.Fatalf("accepted a truncated UTF-16 code unit: %v", err)
	}
}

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
	for _, version := range []string{"1\n2", strings.Repeat("a", 256)} {
		if _, ok := registryInstallation("64", "key", "Name", version, ""); ok {
			t.Fatalf("accepted invalid version %q", version)
		}
	}
}

func TestRegistryInstallationPreservesPresenceWithoutDisplayVersion(t *testing.T) {
	unversioned, ok := registryInstallation("64", "{Key}", "Program", "", "Vendor")
	versioned, valid := registryInstallation("64", "{Key}", "Program", "1.0", "Vendor")
	if !ok || !valid || unversioned.NativeVersion != "" || unversioned.InstallationID != versioned.InstallationID {
		t.Fatalf("registry entry without a version lost its identity or gained version evidence: %+v", unversioned)
	}
}
