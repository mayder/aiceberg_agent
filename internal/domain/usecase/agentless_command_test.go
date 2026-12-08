package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/you/aiceberg_agent/internal/common/config"
	local "github.com/you/aiceberg_agent/internal/data/local/agentless"
	"github.com/you/aiceberg_agent/internal/data/remote"
	"github.com/you/aiceberg_agent/internal/data/repositories"
	"github.com/you/aiceberg_agent/internal/domain/entities"
)

func TestCollectCommandDoesNotEnterRoutineTargetsOrDisk(t *testing.T) {
	var deliveries atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/v1/hub-agentless/jobs":
			if req.URL.Query().Get("command_id") != "manual-now" {
				t.Error("missing explicit command scope")
			}
			_, _ = w.Write([]byte(`{"status":"ok","jobs":[
				{"check_id":17,"tipo":"fixture"},
				{"check_id":72,"tipo":"fixture","command_id":"manual-old"},
				{"check_id":72,"tipo":"fixture","command_id":"manual-now","correlation_id":"wrong"},
				{"check_id":91,"tipo":"fixture","command_id":"manual-now","correlation_id":"trace-now"},
				{"check_id":72,"tipo":"fixture","command_id":"manual-now","correlation_id":"trace-now"},
				{"check_id":72,"tipo":"fixture","command_id":"manual-now","correlation_id":"trace-now"}
			]}`))
		case "/v1/hub-agentless/observations":
			var batch struct {
				Observations []struct {
					CheckID   int    `json:"check_id"`
					CommandID string `json:"command_id"`
				} `json:"observations"`
			}
			if err := json.NewDecoder(req.Body).Decode(&batch); err != nil || len(batch.Observations) != 1 ||
				batch.Observations[0].CheckID != 72 || batch.Observations[0].CommandID != "manual-now" {
				t.Error("manual observation did not reach its command")
			}
			deliveries.Add(1)
			_, _ = w.Write([]byte(`{"status":"ok","saved":1}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	store := local.NewTargetsStore(filepath.Join(t.TempDir(), "targets.json"))
	previous := []entities.AgentlessJob{{CheckID: 17, Tipo: "fixture"}, {CheckID: 91, Tipo: "fixture", CommandID: "manual-old"}}
	if err := store.Save(previous); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{APIBaseURL: server.URL}
	outbox := local.NewMemStore()
	uc := NewAgentlessHub(cfg, testLogger{}, remote.NewAgentlessHubClient(cfg), repositories.NewAgentlessOutboxRepository(outbox), nil, store)
	ctx := context.Background()
	if err := uc.CollectCommand(ctx, AgentlessCommandRequest{CommandID: "manual-now", CorrelationID: "trace-now", CheckIDs: []int{72}}); err != nil {
		t.Fatal(err)
	}
	if err := uc.CollectCommand(ctx, AgentlessCommandRequest{CommandID: "manual-now", CorrelationID: "trace-now", CheckIDs: []int{73}}); err == nil {
		t.Fatal("manual command succeeded without an eligible check")
	}
	if err := uc.PollAndRun(ctx); err != nil {
		t.Fatal(err)
	}
	jobs, err := store.Load()
	if err != nil || len(jobs) != 2 || jobs[0].CheckID != 17 || jobs[1].CommandID != "manual-old" {
		t.Fatal("manual run rewrote the routine target cache")
	}
	queued, err := outbox.Peek(4)
	if err != nil || len(queued) != 1 || queued[0].CheckID != 17 || queued[0].CommandID != "" || deliveries.Load() != 1 {
		t.Fatal("routine reused a current or historical manual command")
	}
}

func TestCollectCommandRetriesQueuedObservationWithoutCollectingAgain(t *testing.T) {
	for _, candidate := range []struct{ name, response string }{
		{"service_error", `{"status":"ok","saved":0,"failed":1,"failure_class":"service"}`},
		{"incomplete_acknowledgement", `{"status":"ok","saved":`},
		{"missing_saved_count", `{"status":"ok"}`},
		{"null_saved_count", `{"status":"ok","saved":null}`},
		{"trailing_response", `{"status":"ok","saved":1}{"status":"failed"}`},
	} {
		t.Run(candidate.name, func(t *testing.T) {
			verifyCommandDeliveryRetry(t, candidate.response)
		})
	}
}

func verifyCommandDeliveryRetry(t *testing.T, firstResponse string) {
	t.Helper()
	var pulls, deliveries atomic.Int32
	var firstKey atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/v1/hub-agentless/jobs":
			pulls.Add(1)
			_, _ = w.Write([]byte(`{"status":"ok","jobs":[{"check_id":72,"tipo":"fixture","command_id":"manual-now"}]}`))
		case "/v1/hub-agentless/observations":
			var body struct {
				Observations []struct {
					DedupeKey string `json:"dedupe_key"`
				} `json:"observations"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || len(body.Observations) != 1 || body.Observations[0].DedupeKey == "" {
				t.Error("delivery did not send exactly one identifiable observation")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			key := body.Observations[0].DedupeKey
			if deliveries.Add(1) == 1 {
				firstKey.Store(key)
				_, _ = w.Write([]byte(firstResponse))
			} else {
				if firstKey.Load() != key {
					t.Error("delivery retry changed the observation key")
				}
				_, _ = w.Write([]byte(`{"status":"ok","saved":1}`))
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	cfg := config.Config{APIBaseURL: server.URL}
	path := filepath.Join(t.TempDir(), "outbox.db")
	outbox, err := local.NewBoltStore(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = outbox.Close() })
	uc := NewAgentlessHub(cfg, testLogger{}, remote.NewAgentlessHubClient(cfg), repositories.NewAgentlessOutboxRepository(outbox), nil, nil)
	ctx := context.Background()
	var pending *AgentlessPendingDeliveryError
	if err := uc.CollectCommand(ctx, AgentlessCommandRequest{CommandID: "manual-now", CheckIDs: []int{72}}); !errors.As(err, &pending) {
		t.Fatalf("retryable delivery did not preserve the command: %v", err)
	}
	if queued, _ := outbox.Peek(1); len(queued) != 1 || queued[0].CommandID != "manual-now" {
		t.Fatal("retryable failure removed the pending observation")
	}
	if err := outbox.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := local.NewBoltStore(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	uc = NewAgentlessHub(cfg, testLogger{}, remote.NewAgentlessHubClient(cfg), repositories.NewAgentlessOutboxRepository(reopened), nil, nil)
	if err := uc.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if queued, _ := reopened.Peek(1); len(queued) != 0 || pulls.Load() != 1 || deliveries.Load() != 2 {
		t.Fatal("the retry did not drain exactly one observation from a single collection")
	}
}

func TestCollectCommandTracksItsOwnReceiptAcrossFlushBatches(t *testing.T) {
	for _, tc := range []struct {
		name, routinePrefix string
		wantPending         bool
	}{
		{"earlier_routine_rejected", "a", true},
		{"later_routine_rejected", "z", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, err := local.NewBoltStore(filepath.Join(t.TempDir(), "command.db"), 1)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			if err := store.Push(entities.AgentlessObservation{ID: tc.routinePrefix + "-routine", CheckID: 17}); err != nil {
				t.Fatal(err)
			}
			server, accepted := commandReceiptServer(t)
			defer server.Close()
			cfg := config.Config{APIBaseURL: server.URL, AgentlessFlushBatch: 1}
			hub := NewAgentlessHub(cfg, testLogger{}, remote.NewAgentlessHubClient(cfg), repositories.NewAgentlessOutboxRepository(store), nil, nil)
			err = hub.CollectCommand(context.Background(), AgentlessCommandRequest{CommandID: "manual-now", CheckIDs: []int{72}})
			var pending *AgentlessPendingDeliveryError
			if tc.wantPending && !errors.As(err, &pending) || !tc.wantPending && err != nil {
				t.Fatalf("unexpected result for the command's own receipt: %v", err)
			}
			if accepted.Load() == tc.wantPending {
				t.Fatal("command status did not match receipt delivery")
			}
			queued, err := store.Peek(2)
			if err != nil {
				t.Fatal(err)
			}
			var commandStillQueued bool
			for _, observation := range queued {
				commandStillQueued = commandStillQueued || observation.CommandID == "manual-now"
			}
			if commandStillQueued != tc.wantPending {
				t.Fatal("command status did not match the retained outbox record")
			}
		})
	}
}

func commandReceiptServer(t *testing.T) (*httptest.Server, *atomic.Bool) {
	t.Helper()
	var accepted atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/v1/hub-agentless/jobs" {
			_, _ = w.Write([]byte(`{"status":"ok","jobs":[{"check_id":72,"tipo":"fixture","command_id":"manual-now"}]}`))
			return
		}
		var batch struct {
			Observations []struct {
				CheckID int `json:"check_id"`
			} `json:"observations"`
		}
		if err := json.NewDecoder(request.Body).Decode(&batch); err != nil || len(batch.Observations) != 1 {
			t.Error("expected a single observation in each delivery")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if batch.Observations[0].CheckID == 72 {
			accepted.Store(true)
		} else {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		_, _ = w.Write([]byte(`{"status":"ok","saved":1}`))
	}))
	return server, &accepted
}
