package monitoring

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtensionManifestWebFixture(t *testing.T) {
	root := os.Getenv("AICEBERG_MONITORING_WEB_ROOT")
	if root == "" {
		t.Skip("set AICEBERG_MONITORING_WEB_ROOT for the PHP-signed contract fixture")
	}
	raw, err := os.ReadFile(filepath.Join(root, "docs/contracts/fixtures/monitoring-extension-manifest-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Manifest  string `json:"manifest_wire"`
		Digest    string `json:"manifest_sha256"`
		Artifact  string `json:"artifact_base64"`
		Key       string `json:"public_key_hex"`
		Signature string `json:"signature_hex"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	artifact, err := base64.StdEncoding.Strict().DecodeString(wire.Artifact)
	if err != nil {
		t.Fatal(err)
	}
	key, err := hex.DecodeString(wire.Key)
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, a := extensionManifestFixture(t)
	a.PublicKey, a.ManifestSHA256 = key, wire.Digest
	if m, err := VerifyExtensionManifest([]byte(wire.Manifest), artifact, wire.Signature, a); err != nil || m.ID != a.ID {
		t.Fatalf("rejected PHP-signed manifest: %v", err)
	}
}

func TestExtensionManifestAuthority(t *testing.T) {
	raw, artifact, key, authority := extensionManifestFixture(t)
	sig, digest := signExtensionFixture(raw, key)
	authority.ManifestSHA256 = digest
	manifest, err := VerifyExtensionManifest(raw, artifact, sig, authority)
	if err != nil || manifest.ID != "inspect.exporter" || manifest.Revision != 5 {
		t.Fatalf("expected approved artifact: %v", err)
	}
	for _, tc := range []struct {
		name  string
		edit  func(*ExtensionAuthority)
		error error
	}{
		{"revoked", func(a *ExtensionAuthority) { a.Revoked = true }, ErrExtensionNotApproved},
		{"client", func(a *ExtensionAuthority) { a.ClientID++ }, ErrExtensionNotApproved},
		{"publisher", func(a *ExtensionAuthority) { a.PublisherID = "another" }, ErrExtensionNotApproved},
		{"older revision", func(a *ExtensionAuthority) { a.Revision++ }, ErrExtensionNotApproved},
		{"key rotation", func(a *ExtensionAuthority) { a.KeyID = "signing-2" }, ErrExtensionNotApproved},
		{"sdk", func(a *ExtensionAuthority) { a.SDKVersion++ }, ErrExtensionIncompatible},
		{"os", func(a *ExtensionAuthority) { a.OS = "windows" }, ErrExtensionIncompatible},
		{"arch", func(a *ExtensionAuthority) { a.Arch = "arm64" }, ErrExtensionIncompatible},
		{"capability denied", func(a *ExtensionAuthority) { a.Capabilities = []string{"metrics.emit"} }, ErrExtensionIncompatible},
		{"dependency not active", func(a *ExtensionAuthority) { a.ActiveDependencies = nil }, ErrExtensionIncompatible},
		{"dependency revision", func(a *ExtensionAuthority) { a.ActiveDependencies = map[string]int64{"inspect.parser": 2} }, ErrExtensionIncompatible},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := authority
			tc.edit(&changed)
			if _, err := VerifyExtensionManifest(raw, artifact, sig, changed); !errors.Is(err, tc.error) {
				t.Fatalf("wanted %v, got %v", tc.error, err)
			}
		})
	}
}

func TestExtensionManifestRejectsArtifactAndSignatureSubstitution(t *testing.T) {
	raw, artifact, key, a := extensionManifestFixture(t)
	sig, digest := signExtensionFixture(raw, key)
	a.ManifestSHA256 = digest
	tampered := append(append([]byte(nil), artifact...), 1)
	if _, err := VerifyExtensionManifest(raw, tampered, sig, a); !errors.Is(err, ErrExtensionArtifactInvalid) {
		t.Fatalf("expected artifact hash check, got %v", err)
	}
	changed := append([]byte(" "), raw...)
	alternateSig, alternateDigest := signExtensionFixture(changed, key)
	if _, err := VerifyExtensionManifest(changed, artifact, alternateSig, a); !errors.Is(err, ErrExtensionNotApproved) {
		t.Fatalf("an otherwise valid signed manifest bypassed the approval pin: %v", err)
	}
	a.ManifestSHA256 = alternateDigest
	if _, err := VerifyExtensionManifest(changed, artifact, sig, a); !errors.Is(err, ErrExtensionNotApproved) {
		t.Fatalf("expected Ed25519 verification to reject signature substitution, got %v", err)
	}
}

func TestExtensionManifestRejectsInvalidSignedMetadata(t *testing.T) {
	raw, artifact, key, a := extensionManifestFixture(t)
	for _, tc := range []struct{ name, from, to string }{
		{"unknown field", `"sdk_version":1`, `"sdk_version":1,"command":"/bin/false"`},
		{"duplicate field", `"sdk_version":1`, `"sdk_version":2,"sdk_version":1`},
		{"escaped duplicate", `"revision":3`, `"\u0072evision":2,"revision":3`},
		{"publisher namespace", `"id":"inspect.exporter"`, `"id":"external.exporter"`},
		{"unknown permission", `"network.read"`, `"network.write"`},
		{"repeated permission", `"network.read"`, `"metrics.emit"`},
		{"self dependency", `"inspect.parser"`, `"inspect.exporter"`},
		{"null dependency list", `[{"id":"inspect.parser","revision":3}]`, `null`},
		{"runtime budget", `"wall_ms":1000`, `"wall_ms":30001`},
		{"cpu budget", `"cpu_ms":250`, `"cpu_ms":1001`},
		{"memory budget", `"memory_bytes":2097152`, `"memory_bytes":134217729`},
		{"output budget", `"output_bytes":1024`, `"output_bytes":65537`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := []byte(strings.Replace(string(raw), tc.from, tc.to, 1))
			if string(changed) == string(raw) {
				t.Fatal("mutation did not change manifest")
			}
			sig, digest := signExtensionFixture(changed, key)
			a.ManifestSHA256 = digest
			if _, err := VerifyExtensionManifest(changed, artifact, sig, a); !errors.Is(err, ErrExtensionManifestInvalid) {
				t.Fatalf("wanted validation error, got %v", err)
			}
		})
	}
}

func extensionManifestFixture(t *testing.T) ([]byte, []byte, ed25519.PrivateKey, ExtensionAuthority) {
	t.Helper()
	artifact := []byte("opaque fixture artifact")
	digest := sha256.Sum256(artifact)
	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	m := ExtensionManifest{
		Contract: ExtensionManifestContract, SchemaVersion: 1, ClientID: 3, ID: "inspect.exporter",
		PublisherID: "inspect", Revision: 5, SDKVersion: 1, OS: "linux", Arch: "amd64", KeyID: "signing-1",
		SHA256: hex.EncodeToString(digest[:]), Capabilities: []string{"metrics.emit", "network.read"},
		Dependencies: []ExtensionDependency{{ID: "inspect.parser", Revision: 3}},
		Limits:       ExtensionLimits{WallMS: 1000, CPUMS: 250, MemoryBytes: 2097152, OutputBytes: 1024},
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return raw, artifact, key, ExtensionAuthority{
		ClientID: 3, ID: "inspect.exporter", PublisherID: "inspect", Revision: 5, SDKVersion: 1, OS: "linux", Arch: "amd64",
		KeyID: "signing-1", PublicKey: key.Public().(ed25519.PublicKey), Capabilities: []string{"metrics.emit", "network.read"},
		ActiveDependencies: map[string]int64{"inspect.parser": 3},
	}
}

func signExtensionFixture(raw []byte, key ed25519.PrivateKey) (string, string) {
	digest := sha256.Sum256(raw)
	hash := hex.EncodeToString(digest[:])
	return hex.EncodeToString(ed25519.Sign(key, []byte("monitoring.extension-manifest.v1\n"+hash+"\n"))), hash
}
