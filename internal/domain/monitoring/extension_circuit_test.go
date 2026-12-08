package monitoring

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/you/aiceberg_agent/internal/domain/monitoring/internal/scriptsandbox"
)

func TestExtensionExecutorStopsRepeatedTrapsWithoutSkippingAuthority(t *testing.T) {
	q, _ := extensionExecutionFixture(t, extensionModule(t, "sandbox-trap"))
	var e ExtensionExecutor
	for range extensionCircuitFailures {
		if _, err := e.Run(t.Context(), q); !errors.Is(err, scriptsandbox.ErrTrap) {
			t.Fatalf("expected a contained trap, got %v", err)
		}
	}
	if _, err := e.Run(t.Context(), q); !errors.Is(err, ErrExtensionCircuitOpen) {
		t.Fatalf("extension ran again after repeated traps: %v", err)
	}
	q.Authority.Revoked = true
	if _, err := e.Run(t.Context(), q); !errors.Is(err, ErrExtensionNotApproved) {
		t.Fatalf("open circuit bypassed authority: %v", err)
	}
	q, manifest := extensionExecutionFixture(t, nil)
	manifest.Revision++
	q.Authority.Revision = manifest.Revision
	pinExtensionExecution(t, &q, manifest)
	if batch, err := e.Run(t.Context(), q); err != nil || len(batch.Records) != 1 {
		t.Fatalf("different approved revision was blocked: %v", err)
	}
}

func TestExtensionExecutorStopsRepeatedSandboxAdmissionFailures(t *testing.T) {
	q, manifest := extensionExecutionFixture(t, nil)
	q.Artifact = slices.Concat(q.Artifact[:8], []byte{2, 1, 0}, q.Artifact[8:])
	pinExtensionExecution(t, &q, manifest)
	assertExtensionFailureCircuit(t, q, scriptsandbox.ErrInvalid)
}

func TestExtensionExecutorStopsRepeatedOutputFailures(t *testing.T) {
	t.Run("unapproved value", func(t *testing.T) {
		q, _ := extensionExecutionFixture(t, nil)
		q.Input = json.RawMessage(`{"` + extensionTestItemKey + `":"wrong type"}`)
		assertExtensionFailureCircuit(t, q, ErrExtensionOutputInvalid)
	})
	t.Run("over budget", func(t *testing.T) {
		q, manifest := extensionExecutionFixture(t, nil)
		manifest.Limits.OutputBytes = int64(len(q.Input) - 1)
		pinExtensionExecution(t, &q, manifest)
		assertExtensionFailureCircuit(t, q, scriptsandbox.ErrValueLimit)
	})
}

func assertExtensionFailureCircuit(t *testing.T, q ExtensionExecution, cause error) {
	t.Helper()
	var executor ExtensionExecutor
	for range extensionCircuitFailures {
		if _, err := executor.Run(t.Context(), q); !errors.Is(err, cause) {
			t.Fatalf("expected contained execution failure, got %v", err)
		}
	}
	if _, err := executor.Run(t.Context(), q); !errors.Is(err, ErrExtensionCircuitOpen) {
		t.Fatalf("extension ran after repeated execution failures: %v", err)
	}
}

func TestExtensionCircuitExpiresAndBoundsMemory(t *testing.T) {
	now := time.Unix(1800000000, 0)
	var e ExtensionExecutor
	key := extensionCircuitKey{manifest: "revision", asset: 1}
	e.record(key, now, scriptsandbox.ErrTrap)
	e.record(key, now, nil)
	e.record(key, now, scriptsandbox.ErrBusy)
	for i := range extensionCircuitFailures {
		if e.open(key, now) {
			t.Fatalf("circuit opened after %d consecutive execution failures", i)
		}
		e.record(key, now, scriptsandbox.ErrTimeout)
	}
	if !e.open(key, now) || e.open(extensionCircuitKey{manifest: key.manifest, asset: 2}, now) {
		t.Fatal("circuit did not isolate failures by asset")
	}
	for i := range maxExtensionCircuits + 1 {
		e.record(extensionCircuitKey{manifest: strconv.Itoa(i), asset: 1}, now, scriptsandbox.ErrTrap)
	}
	if len(e.circuits) != maxExtensionCircuits {
		t.Fatal("unexpected tracking capacity")
	}
	now = now.Add(extensionCircuitWindow)
	if e.open(key, now) {
		t.Fatal("expired circuit still blocked a new attempt")
	}
	e.record(key, now, scriptsandbox.ErrTrap)
	e.record(extensionCircuitKey{manifest: "another", asset: 1}, now, scriptsandbox.ErrTrap)
	if len(e.circuits) != 2 {
		t.Fatal("expired entries did not free space for other revisions")
	}
}
