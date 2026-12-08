package app

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/data/local/agentless"
	"github.com/you/aiceberg_agent/internal/data/repositories"
	"github.com/you/aiceberg_agent/internal/domain/entities"
	"github.com/you/aiceberg_agent/internal/domain/usecase"
)

type evidenceOutbox struct{}

func (evidenceOutbox) Append(entities.Envelope) error             { return nil }
func (evidenceOutbox) ReadBatch(int) ([]entities.Envelope, error) { return nil, nil }
func (evidenceOutbox) Ack([]string) error                         { return nil }
func (evidenceOutbox) Len() (int, int64)                          { return 93, 208000000 }

func TestOutboxRuntimeEvidenceIsReadOnlyAndDoesNotExposeTransportPayload(t *testing.T) {
	repo := evidenceOutbox{}
	flush := usecase.NewFlushOutbox(repo, nil, nil, "Token private", nil)
	evidence := buildOutboxRuntimeEvidence(repo, flush)
	raw, err := json.Marshal(evidence)
	if err != nil {
		t.Fatal(err)
	}
	if evidence["queue_items"] != 93 || evidence["queue_bytes"] != int64(208000000) {
		t.Fatalf("missing queue counters: %s", raw)
	}
	if evidence["last_deferred"] != 0 || evidence["last_read_batch"] != 0 {
		t.Fatal("dispatch counters missing or inconsistent")
	}
	if strings.Contains(string(raw), "private") || strings.Contains(string(raw), "last_error\"") {
		t.Fatalf("raw error or credential exposed: %s", raw)
	}
	for message, want := range map[string]string{"": "none", "ingest response did not acknowledge batch": "ingest_ack_rejected", "HTTP status 401 with password=secret": "http_401", "request timeout with token=secret": "timeout", "private arbitrary body": "other"} {
		if got := outboxErrorKind(message); got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	}
}

func TestAgentlessOutboxRuntimeEvidenceUsesAdmissionWithoutConsumingData(t *testing.T) {
	store, err := agentless.NewBoltStore(filepath.Join(t.TempDir(), "agentless.db"), 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	repo := repositories.NewAgentlessOutboxRepository(store)
	if err := repo.Append(entities.AgentlessObservation{ID: "fixture"}); err != nil {
		t.Fatal(err)
	}
	hub := usecase.NewAgentlessHub(config.Config{}, nil, nil, repo, func() usecase.AgentlessSettings {
		return usecase.AgentlessSettings{FlushBatch: 1}
	}, nil)
	general := evidenceOutbox{}
	flush := usecase.NewFlushOutbox(general, nil, nil, "", nil)
	snapshot := withOutboxRuntimeEvidence(map[string]any{}, general, flush, hub)
	evidence := snapshot["agentless_outbox_runtime"].(map[string]any)
	if evidence["available"] != true || evidence["pending_items"] != 1 || evidence["admission_headroom"] != 7 {
		t.Fatalf("unexpected agentless admission evidence: %+v", evidence)
	}
	_, used := repo.Len()
	if used <= 0 || evidence["pending_bytes"] != used || evidence["byte_limit"] != int64(1<<20) || evidence["count_limit"] != 8 {
		t.Fatalf("incorrect queue byte or count limits: %+v", evidence)
	}
	items, err := repo.ReadBatch(1)
	if err != nil || len(items) != 1 || items[0].ID != "fixture" {
		t.Fatalf("evidence changed pending observations: count=%d err=%v", len(items), err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	snapshot = withOutboxRuntimeEvidence(map[string]any{}, general, flush, hub)
	evidence = snapshot["agentless_outbox_runtime"].(map[string]any)
	if evidence["available"] != false || len(evidence) != 1 {
		t.Fatalf("unavailable outbox was reported as empty: %+v", evidence)
	}
	snapshot = withOutboxRuntimeEvidence(map[string]any{}, general, flush, nil)
	if _, exists := snapshot["agentless_outbox_runtime"]; exists {
		t.Fatal("agentless evidence was reported without a collector")
	}
}
