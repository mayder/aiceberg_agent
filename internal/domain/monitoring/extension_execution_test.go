package monitoring

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"slices"
	"testing"

	"github.com/you/aiceberg_agent/internal/domain/monitoring/internal/scriptsandbox"
)

const extensionTestItemKey = "v1:c:3:a:52:check:72:custom:reading"

func TestSignedExtensionRuntimePreviewFixture(t *testing.T) {
	in, out := os.Getenv("AICEBERG_EXTENSION_TEST_REQUEST"), os.Getenv("AICEBERG_EXTENSION_TEST_RESULT")
	if in == "" || out == "" {
		t.Skip("request and result paths are supplied by the Runtime interop test")
	}
	raw, err := os.ReadFile(in)
	if err != nil {
		t.Fatal(err)
	}
	var q ExtensionExecution
	if err := json.Unmarshal(raw, &q); err != nil {
		t.Fatal(err)
	}
	batch, err := RunSignedExtension(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := EncodeRecords(batch, q.Definition, q.DefinitionScope, q.EvaluatedAtMS)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, wire, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestSignedExtensionSDKChecksExplicitForeignTarget(t *testing.T) {
	q, m := extensionExecutionFixture(t, nil)
	m.OS = "linux"
	if m.OS == runtime.GOOS {
		m.OS = "darwin"
	}
	m.Arch = "amd64"
	q.Authority.OS, q.Authority.Arch = m.OS, m.Arch
	pinExtensionExecution(t, &q, m)
	if _, err := RunSignedExtension(t.Context(), q); !errors.Is(err, ErrExtensionIncompatible) {
		t.Fatalf("installed executor accepted a foreign target: %v", err)
	}
	batch, err := CheckSignedExtensionForTarget(t.Context(), q, m.OS, m.Arch)
	if err != nil || len(batch.Records) != 1 || batch.Records[0].ItemKey != extensionTestItemKey {
		t.Fatalf("offline SDK check failed for the signed target: %v", err)
	}
	if _, err := CheckSignedExtensionForTarget(t.Context(), q, m.OS, "arm64"); !errors.Is(err, ErrExtensionIncompatible) {
		t.Fatalf("offline SDK check accepted an architecture outside the authority: %v", err)
	}
	q.Authority.Arch = ""
	if _, err := CheckSignedExtensionForTarget(t.Context(), q, m.OS, "arm64"); !errors.Is(err, ErrExtensionIncompatible) {
		t.Fatalf("offline SDK check accepted an architecture outside the signed manifest: %v", err)
	}
	q.Authority.Revoked = true
	if _, err := CheckSignedExtensionForTarget(t.Context(), q, m.OS, m.Arch); !errors.Is(err, ErrExtensionNotApproved) {
		t.Fatalf("offline SDK check accepted revoked authority: %v", err)
	}
}

func TestSignedExtensionEmitsOnlyScopedTypedRecords(t *testing.T) {
	q, _ := extensionExecutionFixture(t, nil)
	for run := 0; run < 2; run++ {
		batch, err := RunSignedExtension(context.Background(), q)
		if err != nil || batch.Coverage != "partial" || batch.ClientID != 3 || batch.AssetID != 52 ||
			batch.DefinitionRevision != 5 || len(batch.Records) != 1 {
			t.Fatalf("expected scoped records: %+v, %v", batch, err)
		}
		r := batch.Records[0]
		if r.ItemKey != extensionTestItemKey || string(r.Value) != "17" || r.ObservedAtMS != q.EvaluatedAtMS {
			t.Fatalf("unexpected canonical record: %+v", r)
		}
	}
	for _, input := range []string{
		`{"v1:c:3:a:52:check:73:custom:reading":17}`,
		`{"` + extensionTestItemKey + `":"wrong type"}`,
		`{"` + extensionTestItemKey + `":null}`,
		`{"` + extensionTestItemKey + `":17,"client_id":99}`,
	} {
		q.Input = json.RawMessage(input)
		out, err := RunSignedExtension(context.Background(), q)
		if !errors.Is(err, ErrExtensionOutputInvalid) || len(out.Records) != 0 {
			t.Fatalf("unapproved output passed: %v", err)
		}
	}
	q.Input = json.RawMessage(`{"` + extensionTestItemKey + `":17,"` + extensionTestItemKey + `":18}`)
	if _, err := RunSignedExtension(context.Background(), q); !errors.Is(err, ErrExtensionInputInvalid) {
		t.Fatalf("ambiguous input accepted: %v", err)
	}
}

func TestSignedExtensionContainsUntrustedProgramsAndEnforcesBudgets(t *testing.T) {
	t.Run("output bound", func(t *testing.T) {
		q, m := extensionExecutionFixture(t, nil)
		m.Limits.OutputBytes = int64(len(q.Input) - 1)
		pinExtensionExecution(t, &q, m)
		if batch, err := RunSignedExtension(context.Background(), q); !errors.Is(err, scriptsandbox.ErrValueLimit) || batch.Records != nil {
			t.Fatalf("output exceeded its declared budget: %v", err)
		}
	})
	t.Run("import section", func(t *testing.T) {
		q, m := extensionExecutionFixture(t, nil)
		// This inserts a WASM import section immediately after the header.
		q.Artifact = slices.Concat(q.Artifact[:8], []byte{2, 1, 0}, q.Artifact[8:])
		pinExtensionExecution(t, &q, m)
		if _, err := RunSignedExtension(context.Background(), q); !errors.Is(err, scriptsandbox.ErrInvalid) {
			t.Fatalf("import section accepted: %v", err)
		}
	})
	t.Run("trap", func(t *testing.T) {
		q, _ := extensionExecutionFixture(t, extensionModule(t, "sandbox-trap"))
		if _, err := RunSignedExtension(context.Background(), q); !errors.Is(err, scriptsandbox.ErrTrap) {
			t.Fatalf("guest trap was not contained: %v", err)
		}
	})
	t.Run("canceled", func(t *testing.T) {
		q, _ := extensionExecutionFixture(t, nil)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := RunSignedExtension(ctx, q); !errors.Is(err, scriptsandbox.ErrTimeout) {
			t.Fatalf("canceled execution proceeded: %v", err)
		}
	})
}

func TestSignedExtensionCannotRaiseSandboxMemoryLimit(t *testing.T) {
	q, manifest := extensionExecutionFixture(t, nil)
	onePage := []byte{5, 4, 1, 1, 1, 1}
	twoPages := []byte{5, 4, 1, 1, 2, 2}
	if bytes.Count(q.Artifact, onePage) != 1 {
		t.Fatal("expected one memory section with a one-page limit")
	}
	q.Artifact = bytes.Replace(q.Artifact, onePage, twoPages, 1)
	manifest.Limits.MemoryBytes = 2 * scriptsandbox.GuestMemoryBytes
	pinExtensionExecution(t, &q, manifest)
	batch, err := RunSignedExtension(t.Context(), q)
	if !errors.Is(err, scriptsandbox.ErrInvalid) || len(batch.Records) != 0 {
		t.Fatalf("expected sandbox rejection without records: %v", err)
	}
}

func TestSignedExtensionEnforcesExecutionAuthority(t *testing.T) {
	q, m := extensionExecutionFixture(t, nil)
	q.Authority.Revoked = true
	if _, err := RunSignedExtension(context.Background(), q); !errors.Is(err, ErrExtensionNotApproved) {
		t.Fatalf("revoked extension proceeded: %v", err)
	}
	q.Authority.Revoked = false
	q.DefinitionScope.ClientID++
	if _, err := RunSignedExtension(context.Background(), q); !errors.Is(err, ErrExtensionScopeInvalid) {
		t.Fatalf("cross-client definition accepted: %v", err)
	}
	q.DefinitionScope.ClientID--
	m.Capabilities = append(m.Capabilities, "network.read")
	q.Authority.Capabilities = append(q.Authority.Capabilities, "network.read")
	pinExtensionExecution(t, &q, m)
	if _, err := RunSignedExtension(context.Background(), q); !errors.Is(err, ErrExtensionIncompatible) {
		t.Fatalf("executor accepted a capability without a broker: %v", err)
	}
	m.Capabilities = []string{"metrics.emit"}
	m.Limits.MemoryBytes = scriptsandbox.GuestMemoryBytes - 1
	pinExtensionExecution(t, &q, m)
	if _, err := RunSignedExtension(context.Background(), q); !errors.Is(err, ErrExtensionIncompatible) {
		t.Fatalf("executor accepted an insufficient memory budget: %v", err)
	}
}

func extensionExecutionFixture(t *testing.T, artifact []byte) (ExtensionExecution, ExtensionManifest) {
	t.Helper()
	if artifact == nil {
		artifact = extensionModule(t, "sandbox-echo-integer")
	}
	raw, _, _, authority := extensionManifestFixture(t)
	m, err := decodeExtensionManifest(raw)
	if err != nil {
		t.Fatal(err)
	}
	m.OS, m.Arch, m.Capabilities = runtime.GOOS, runtime.GOARCH, []string{"metrics.emit"}
	q := ExtensionExecution{
		Artifact: artifact, Authority: authority, ItemKeys: []string{extensionTestItemKey},
		Input: json.RawMessage(`{"` + extensionTestItemKey + `":17}`), EvaluatedAtMS: 1800000000000,
		DefinitionScope: DefinitionAuthority{ClientID: 3, AssetID: 52, CheckIDs: []int64{72}},
		Definition: Definition{SchemaVersion: 1, Revision: 5, ClientID: 3, AssetID: 52, Items: []ItemDefinition{{
			Key: extensionTestItemKey, CheckID: 72, Metric: "reading", Source: "custom", Kind: "collected",
			ValueType: "integer", Unit: "none", FreshnessSec: 60, HistoryDays: 1, Enabled: true, DependsOn: []string{},
		}}},
	}
	pinExtensionExecution(t, &q, m)
	return q, m
}

func pinExtensionExecution(t *testing.T, q *ExtensionExecution, m ExtensionManifest) {
	t.Helper()
	digest := sha256.Sum256(q.Artifact)
	m.SHA256 = hex.EncodeToString(digest[:])
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	q.Manifest = raw
	q.SignatureHex, q.Authority.ManifestSHA256 = signExtensionFixture(raw, key)
}

func extensionModule(t *testing.T, name string) []byte {
	t.Helper()
	c := scriptCase(t, name)
	var p PipelineDefinition
	if err := json.Unmarshal([]byte(c.Wire), &p); err != nil {
		t.Fatal(err)
	}
	var arg struct {
		Module string `json:"module"`
	}
	if err := json.Unmarshal(p.Steps[0].Argument, &arg); err != nil {
		t.Fatal(err)
	}
	raw, err := base64.StdEncoding.DecodeString(arg.Module)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
