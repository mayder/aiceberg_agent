package securityinventory

import (
	"errors"
	"testing"
	"time"
)

func TestCoverageAndRejectedDeltasRequireACompleteBaselineWithoutErasingAcceptedView(t *testing.T) {
	surface := fixtureHeader().Surface
	state := ProducerState{Binding: Binding{Scope: Scope{1, 2, 3}, Source: surface.Source, Instance: surface.Instance, Generation: 7}}
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	stage := func(capture Capture, refresh bool) Header {
		t.Helper()
		staged, err := state.Stage(capture, "security-test-collection", refresh)
		if err != nil || !staged || !state.Valid() {
			t.Fatalf("could not stage capture: %v", err)
		}
		return state.Pending[0].Header
	}
	initial := Capture{Surface: surface, CapturedAt: now, Coverage: "complete", Items: []Item{fixtureItem(1)}}
	baseline := stage(initial, false)
	if err := state.Resolve(baseline, "apply"); err != nil {
		t.Fatal(err)
	}
	if staged, err := state.Stage(initial, "security-test-unchanged", false); staged || err != nil {
		t.Fatalf("unchanged capture should not consume a revision: %t %v", staged, err)
	}
	partial := initial
	partial.CapturedAt = now.Add(time.Minute)
	partial.Coverage, partial.Reason, partial.Items = "unavailable", "timed_out", nil
	coverage := stage(partial, false)
	if err := state.Resolve(coverage, "coverage_only"); err != nil || len(state.Accepted.Items) != 1 ||
		state.Accepted.Revision != baseline.Revision {
		t.Fatalf("coverage changed the accepted presence: %v", err)
	}
	initial.CapturedAt = now.Add(2 * time.Minute)
	recovered := stage(initial, false)
	if recovered.Kind != "baseline" || recovered.Revision != 3 || recovered.BaseRevision != 0 {
		t.Fatalf("a consumed coverage revision must force baseline: %+v", recovered)
	}
	if err := state.Resolve(recovered, "duplicate"); err != nil {
		t.Fatal(err)
	}
	initial.CapturedAt = now.Add(3 * time.Minute)
	refresh := stage(initial, true)
	if refresh.Kind != "delta" || refresh.BaseRevision != 3 || len(state.Pending[0].Items) != 0 {
		t.Fatalf("unchanged presence should refresh with a compact delta: %+v", refresh)
	}
	if err := state.Resolve(refresh, "baseline_required"); err != nil {
		t.Fatal(err)
	}
	initial.CapturedAt = now.Add(4 * time.Minute)
	if got := stage(initial, false); got.Kind != "baseline" || got.Revision != 5 {
		t.Fatalf("rejected base must be repaired by a newer baseline: %+v", got)
	}
}

func TestProducerReconciliationKeepsPendingOnConflictingGeneration(t *testing.T) {
	surface := fixtureHeader().Surface
	state := ProducerState{Binding: Binding{Scope: Scope{1, 2, 3}, Source: surface.Source, Instance: surface.Instance, Generation: 1}}
	capture := Capture{Surface: surface, CapturedAt: time.Now().UTC(), Coverage: "complete", Items: []Item{fixtureItem(1)}}
	if _, err := state.Stage(capture, "fixture-collection-001", false); err != nil {
		t.Fatal(err)
	}
	header := state.Pending[0].Header
	older := header
	older.CollectionID = "another-collection"
	if err := state.Resolve(older, "apply"); !errors.Is(err, ErrStaleReceipt) || state.Accepted != nil {
		t.Fatalf("stale reply changed state: %v", err)
	}
	if err := state.Resolve(header, "superseded"); err != nil || !state.Reconcile || len(state.Pending) != 1 {
		t.Fatalf("superseded revision must require trusted reconciliation: %v", err)
	}
	if changed, err := state.Stage(capture, "fixture-collection-002", false); changed || !errors.Is(err, ErrReconcile) {
		t.Fatalf("new attempt guessed a remote revision: %v", err)
	}
}

func TestSecurityInventoryOversizeBecomesCoverageWithoutRemoval(t *testing.T) {
	surface := fixtureHeader().Surface
	state := ProducerState{Binding: Binding{Scope: Scope{1, 2, 3}, Source: surface.Source, Instance: surface.Instance, Generation: 1}}
	capture := Capture{Surface: surface, CapturedAt: time.Now().UTC(), Coverage: "complete", Items: make([]Item, MaxPageItems*MaxPages+1)}
	changed, err := state.Stage(capture, "fixture-collection-size", false)
	if !changed || err != nil || len(state.Pending) != 1 {
		t.Fatalf("oversize did not yield bounded evidence: %v", err)
	}
	page := state.Pending[0]
	if page.Kind != "baseline" || page.Coverage != "unavailable" || page.Reason != "truncated" || len(page.Items) != 0 {
		t.Fatal("oversize was incorrectly projected as presence")
	}
}
