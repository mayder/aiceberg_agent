package monitoring

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"slices"
	"sort"
	"time"

	"github.com/you/aiceberg_agent/internal/domain/monitoring/internal/scriptsandbox"
)

const ExtensionExecutionSDKVersion = 1

type ExtensionSandbox func(context.Context, ExtensionSandboxInput) ([]byte, error)

func NewExtensionExecutor(sandbox ExtensionSandbox) *ExtensionExecutor {
	return &ExtensionExecutor{sandbox: sandbox}
}

var (
	ErrExtensionScopeInvalid  = errors.New("monitoring_extension_scope_invalid")
	ErrExtensionInputInvalid  = errors.New("monitoring_extension_input_invalid")
	ErrExtensionOutputInvalid = errors.New("monitoring_extension_output_invalid")
)

// ExtensionExecution binds an approved extension to input and output scope
// resolved by the caller. The artifact cannot choose what the agent may emit.
type ExtensionExecution struct {
	Manifest        []byte
	Artifact        []byte
	SignatureHex    string
	Authority       ExtensionAuthority
	Definition      Definition
	DefinitionScope DefinitionAuthority
	ItemKeys        []string
	Input           json.RawMessage
	EvaluatedAtMS   int64
}

func RunSignedExtension(ctx context.Context, q ExtensionExecution) (RecordsBatch, error) {
	var executor ExtensionExecutor
	return executor.Run(ctx, q)
}

// CheckSignedExtensionForTarget runs an offline SDK check for an explicit target.
// This validates the platform binding of a portable WASM module, not the host.
func CheckSignedExtensionForTarget(ctx context.Context, q ExtensionExecution, os, arch string) (RecordsBatch, error) {
	if os == "" || arch == "" || (q.Authority.OS != "" && q.Authority.OS != os) ||
		(q.Authority.Arch != "" && q.Authority.Arch != arch) {
		return RecordsBatch{}, ErrExtensionIncompatible
	}
	var executor ExtensionExecutor
	return executor.run(ctx, q, os, arch)
}

// Run verifies authority on every request before consulting the circuit.
// The result contains only inert, scoped records timestamped by the host.
func (e *ExtensionExecutor) Run(ctx context.Context, q ExtensionExecution) (RecordsBatch, error) {
	return e.run(ctx, q, runtime.GOOS, runtime.GOARCH)
}

func (e *ExtensionExecutor) run(ctx context.Context, q ExtensionExecution, os, arch string) (RecordsBatch, error) {
	started := time.Now()
	if ctx == nil || ctx.Err() != nil {
		return RecordsBatch{}, scriptsandbox.ErrTimeout
	}
	if len(q.Artifact) == 0 || len(q.Artifact) > scriptsandbox.MaxModuleBytes {
		return RecordsBatch{}, ErrExtensionArtifactInvalid
	}
	a := q.Authority
	a.OS, a.Arch, a.SDKVersion = os, arch, ExtensionExecutionSDKVersion
	artifact := bytes.Clone(q.Artifact)
	m, err := VerifyExtensionManifest(q.Manifest, artifact, q.SignatureHex, a)
	if err != nil {
		return RecordsBatch{}, err
	}
	deadline := started.Add(time.Duration(m.Limits.WallMS) * time.Millisecond)
	parent := ctx
	ctx, cancel := context.WithDeadline(parent, deadline)
	defer cancel()
	if ctx.Err() != nil {
		return RecordsBatch{}, scriptsandbox.ErrTimeout
	}
	if len(m.Capabilities) != 1 || m.Limits.MemoryBytes < scriptsandbox.GuestMemoryBytes {
		return RecordsBatch{}, ErrExtensionIncompatible
	}
	items, err := extensionExecutionItems(q)
	if err != nil {
		return RecordsBatch{}, err
	}
	if len(q.Input) > scriptsandbox.MaxValueBytes || !recordJSONValid(q.Input) {
		return RecordsBatch{}, ErrExtensionInputInvalid
	}
	key := extensionCircuitKey{manifest: a.ManifestSHA256, asset: q.DefinitionScope.AssetID}
	q.Artifact = artifact
	return e.execute(ctx, parent, key, q, items, m.Limits)
}

func (e *ExtensionExecutor) execute(ctx, parent context.Context, key extensionCircuitKey, q ExtensionExecution,
	items map[string]ItemDefinition, limits ExtensionLimits) (_ RecordsBatch, err error) {
	if e.open(key, time.Now()) {
		return RecordsBatch{}, ErrExtensionCircuitOpen
	}
	defer func() {
		if parent.Err() == nil {
			e.record(key, time.Now(), err)
		}
	}()
	run := e.sandbox
	if run == nil {
		run = RunExtensionSandbox
	}
	out, err := run(ctx, ExtensionSandboxInput{Artifact: q.Artifact, Input: q.Input, CPUMS: limits.CPUMS, OutputBytes: limits.OutputBytes})
	if err != nil {
		return RecordsBatch{}, err
	}
	batch, err := extensionOutput(q, items, out)
	deadline, _ := ctx.Deadline()
	if ctx.Err() != nil || !time.Now().Before(deadline) {
		return RecordsBatch{}, scriptsandbox.ErrTimeout
	}
	return batch, err
}

func extensionExecutionItems(q ExtensionExecution) (map[string]ItemDefinition, error) {
	if q.Authority.ClientID != q.DefinitionScope.ClientID || len(q.ItemKeys) == 0 ||
		len(q.ItemKeys) > MaxDefinitionItems || !definitionInteger(q.EvaluatedAtMS, 1, 253402300799999) ||
		ValidateDefinition(q.Definition, q.DefinitionScope) != nil {
		return nil, ErrExtensionScopeInvalid
	}
	items := make(map[string]ItemDefinition, len(q.ItemKeys))
	for _, item := range q.Definition.Items {
		if item.Enabled && item.Source == "custom" && item.Kind == "collected" && item.ValueType != "event" &&
			slices.Contains(q.ItemKeys, item.Key) {
			items[item.Key] = item
		}
	}
	if len(items) != len(q.ItemKeys) {
		return nil, ErrExtensionScopeInvalid
	}
	return items, nil
}

func extensionOutput(q ExtensionExecution, items map[string]ItemDefinition, raw []byte) (RecordsBatch, error) {
	var values map[string]json.RawMessage
	if !recordJSONValid(raw) || json.Unmarshal(raw, &values) != nil || len(values) == 0 || len(values) > len(items) {
		return RecordsBatch{}, ErrExtensionOutputInvalid
	}
	batch := RecordsBatch{
		Contract: "monitoring.records.v1", SchemaVersion: 1, DefinitionRevision: q.Definition.Revision,
		ClientID: q.DefinitionScope.ClientID, AssetID: q.DefinitionScope.AssetID,
		Coverage: "partial", EvaluatedAtMS: q.EvaluatedAtMS, Records: make([]TypedRecord, 0, len(values)),
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		item, ok := items[key]
		if !ok {
			return RecordsBatch{}, ErrExtensionOutputInvalid
		}
		batch.Records = append(batch.Records, TypedRecord{
			ItemKey: key, ValueType: item.ValueType, Unit: item.Unit, ObservedAtMS: q.EvaluatedAtMS,
			State: "ok", Reason: "none", Value: values[key],
		})
	}
	if err := ValidateRecords(batch, q.Definition, q.DefinitionScope, q.EvaluatedAtMS); err != nil {
		return RecordsBatch{}, ErrExtensionOutputInvalid
	}
	return batch, nil
}
