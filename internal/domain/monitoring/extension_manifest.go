package monitoring

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
)

const (
	ExtensionManifestContract = "monitoring.extension-manifest.v1"
	MaxExtensionManifestBytes = 8192
	MaxExtensionArtifactBytes = 8 << 20
)

var (
	ErrExtensionManifestInvalid = errors.New("monitoring_extension_manifest_invalid")
	ErrExtensionNotApproved     = errors.New("monitoring_extension_not_approved")
	ErrExtensionIncompatible    = errors.New("monitoring_extension_incompatible")
	ErrExtensionArtifactInvalid = errors.New("monitoring_extension_artifact_invalid")
	extensionSegment            = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
)

type ExtensionManifest struct {
	Contract      string                `json:"contract"`
	SchemaVersion int                   `json:"schema_version"`
	ClientID      int64                 `json:"client_id"`
	ID            string                `json:"id"`
	PublisherID   string                `json:"publisher_id"`
	Revision      int64                 `json:"revision"`
	SDKVersion    int                   `json:"sdk_version"`
	OS            string                `json:"os"`
	Arch          string                `json:"arch"`
	KeyID         string                `json:"key_id"`
	SHA256        string                `json:"artifact_sha256"`
	Capabilities  []string              `json:"capabilities"`
	Dependencies  []ExtensionDependency `json:"dependencies"`
	Limits        ExtensionLimits       `json:"limits"`
}

type ExtensionDependency struct {
	ID       string `json:"id"`
	Revision int64  `json:"revision"`
}

type ExtensionLimits struct {
	WallMS      int64 `json:"wall_ms"`
	CPUMS       int64 `json:"cpu_ms"`
	MemoryBytes int64 `json:"memory_bytes"`
	OutputBytes int64 `json:"output_bytes"`
}

// ExtensionAuthority comes from an independent tenant approval and the local
// runtime environment. ActiveDependencies contains only current, approved
// dependencies in that tenant. Revoked covers either the approval or its key.
type ExtensionAuthority struct {
	ClientID           int64
	ID                 string
	PublisherID        string
	Revision           int64
	ManifestSHA256     string
	SDKVersion         int
	OS                 string
	Arch               string
	KeyID              string
	PublicKey          ed25519.PublicKey
	Capabilities       []string
	ActiveDependencies map[string]int64
	Revoked            bool
}

// VerifyExtensionManifest checks the signed metadata and exact artifact bytes.
func VerifyExtensionManifest(raw, artifact []byte, signatureHex string, a ExtensionAuthority) (ExtensionManifest, error) {
	const maxSignatureHex = ed25519.SignatureSize * 2
	if len(a.PublicKey) != ed25519.PublicKeySize || len(signatureHex) != maxSignatureHex ||
		len(raw) == 0 || len(raw) > MaxExtensionManifestBytes || a.Revoked {
		return ExtensionManifest{}, ErrExtensionNotApproved
	}
	digest := sha256.Sum256(raw)
	digestHex := hex.EncodeToString(digest[:])
	sig, err := hex.DecodeString(signatureHex)
	if err != nil || hex.EncodeToString(sig) != signatureHex || digestHex != a.ManifestSHA256 ||
		!ed25519.Verify(a.PublicKey, []byte(ExtensionManifestContract+"\n"+digestHex+"\n"), sig) {
		return ExtensionManifest{}, ErrExtensionNotApproved
	}
	m, err := decodeExtensionManifest(raw)
	if err != nil {
		return ExtensionManifest{}, err
	}
	if m.ClientID != a.ClientID || m.ID != a.ID || m.PublisherID != a.PublisherID ||
		m.Revision != a.Revision || m.KeyID != a.KeyID {
		return ExtensionManifest{}, ErrExtensionNotApproved
	}
	if m.SDKVersion != a.SDKVersion || m.OS != a.OS || m.Arch != a.Arch || !extensionPermissions(m, a) {
		return ExtensionManifest{}, ErrExtensionIncompatible
	}
	if len(artifact) == 0 || len(artifact) > MaxExtensionArtifactBytes {
		return ExtensionManifest{}, ErrExtensionArtifactInvalid
	}
	artifactDigest := sha256.Sum256(artifact)
	if hex.EncodeToString(artifactDigest[:]) != m.SHA256 {
		return ExtensionManifest{}, ErrExtensionArtifactInvalid
	}
	return m, nil
}

func decodeExtensionManifest(raw []byte) (ExtensionManifest, error) {
	var m ExtensionManifest
	if !recordJSONValid(raw) || !extensionManifestShape(raw) || json.Unmarshal(raw, &m) != nil ||
		m.Contract != ExtensionManifestContract || m.SchemaVersion != 1 ||
		!definitionInteger(m.ClientID, 1, 9007199254740991) ||
		!definitionInteger(m.Revision, 1, 9007199254740991) ||
		m.SDKVersion < 1 || m.SDKVersion > 65535 ||
		!extensionSegment.MatchString(m.PublisherID) || !extensionSegment.MatchString(m.KeyID) ||
		!extensionID(m.ID) || !strings.HasPrefix(m.ID, m.PublisherID+".") ||
		!slices.Contains([]string{"linux", "darwin", "windows"}, m.OS) ||
		!slices.Contains([]string{"amd64", "arm64"}, m.Arch) ||
		!validExtensionLimits(m.Limits) {
		return ExtensionManifest{}, ErrExtensionManifestInvalid
	}
	sum, err := hex.DecodeString(m.SHA256)
	if err != nil || len(sum) != sha256.Size || hex.EncodeToString(sum) != m.SHA256 ||
		!validExtensionPermissions(m) {
		return ExtensionManifest{}, ErrExtensionManifestInvalid
	}
	return m, nil
}

func extensionManifestShape(raw []byte) bool {
	object, ok := configurationObject(raw, "contract", "schema_version", "client_id", "id", "publisher_id",
		"revision", "sdk_version", "os", "arch", "key_id", "artifact_sha256", "capabilities", "dependencies", "limits")
	if !ok {
		return false
	}
	if _, ok = configurationObject(object["limits"], "wall_ms", "cpu_ms", "memory_bytes", "output_bytes"); !ok {
		return false
	}
	var deps []json.RawMessage
	if json.Unmarshal(object["dependencies"], &deps) != nil || deps == nil || len(deps) > 16 {
		return false
	}
	for _, dep := range deps {
		if _, ok = configurationObject(dep, "id", "revision"); !ok {
			return false
		}
	}
	return true
}

func extensionID(id string) bool {
	publisher, name, found := strings.Cut(id, ".")
	return found && extensionSegment.MatchString(publisher) && extensionSegment.MatchString(name)
}

func validExtensionLimits(l ExtensionLimits) bool {
	return definitionInteger(l.WallMS, 1, 30_000) && definitionInteger(l.CPUMS, 1, l.WallMS) &&
		definitionInteger(l.MemoryBytes, 1, 128<<20) && definitionInteger(l.OutputBytes, 1, 64<<10)
}

func validExtensionPermissions(m ExtensionManifest) bool {
	seen := map[string]bool{}
	for _, capability := range m.Capabilities {
		if !slices.Contains([]string{"metrics.emit", "network.read", "filesystem.read"}, capability) || seen[capability] {
			return false
		}
		seen[capability] = true
	}
	if !seen["metrics.emit"] {
		return false
	}
	clear(seen)
	for _, dep := range m.Dependencies {
		if !extensionID(dep.ID) || dep.ID == m.ID || seen[dep.ID] || !definitionInteger(dep.Revision, 1, 9007199254740991) {
			return false
		}
		seen[dep.ID] = true
	}
	return true
}

func extensionPermissions(m ExtensionManifest, a ExtensionAuthority) bool {
	for _, capability := range m.Capabilities {
		if !slices.Contains(a.Capabilities, capability) {
			return false
		}
	}
	for _, dep := range m.Dependencies {
		if a.ActiveDependencies[dep.ID] != dep.Revision {
			return false
		}
	}
	return true
}
