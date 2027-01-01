package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/data/remote"
	"github.com/you/aiceberg_agent/internal/data/repositories"
	"github.com/you/aiceberg_agent/internal/domain/entities"
)

func TestAgentlessRoutineDeliversBeforeSlowProbeCompletes(t *testing.T) {
	for _, priority := range []bool{false, true} {
		t.Run(fmt.Sprintf("priority=%t", priority), func(t *testing.T) {
			testRoutineWithSlowProbe(t, priority, http.StatusOK)
		})
	}
}

func TestAgentlessRoutineOutageRetainsBothObservations(t *testing.T) {
	testRoutineWithSlowProbe(t, true, http.StatusServiceUnavailable)
}

func TestAgentlessRoutineRespectsTickAndConsumesLeaseOnce(t *testing.T) {
	var probes, requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/hub-agentless/observations" {
			requests.Add(1)
			fmt.Fprint(w, `{"status":"ok","saved":1,"failed":0}`)
			return
		}
		probes.Add(1)
	}))
	defer server.Close()
	cfg := config.Config{APIBaseURL: server.URL, AgentlessRespectDueAt: true, AgentlessFlushDuringPoll: true}
	store := openLocalHubLoadQueue(t, filepath.Join(t.TempDir(), "ticks.db"))
	hub := NewAgentlessHub(cfg, testLogger{}, remote.NewAgentlessHubClient(cfg), repositories.NewAgentlessOutboxRepository(store), nil, nil)
	hub.targets = localHubLoadJobs(server.URL, 0)[:1]
	hub.targetsExpireAt = time.Now().Add(time.Minute)
	for _, step := range []struct {
		poll, flush              bool
		wantProbes, wantRequests int32
	}{
		{false, false, 0, 0},
		{true, false, 1, 0},
		{false, true, 1, 1},
		{true, true, 1, 1},
	} {
		collectErr, flushErr := hub.RunRoutine(t.Context(), step.poll, step.flush)
		if collectErr != nil || flushErr != nil || probes.Load() != step.wantProbes || requests.Load() != step.wantRequests {
			t.Fatalf("step=%+v probes=%d sends=%d collect=%v flush=%v", step, probes.Load(), requests.Load(), collectErr, flushErr)
		}
	}
}

func testRoutineWithSlowProbe(t *testing.T, priority bool, status int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	slow := make(chan struct{})
	received := make(chan int, 10)
	mux := http.NewServeMux()
	mux.HandleFunc("/probe/2/22", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-slow:
		case <-ctx.Done():
		}
	})
	mux.HandleFunc("/probe/", func(w http.ResponseWriter, r *http.Request) {})
	mux.HandleFunc("/v1/hub-agentless/observations", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Observations []struct {
				CheckID int `json:"check_id"`
			} `json:"observations"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Observations) != 1 {
			t.Errorf("expected one observation: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		received <- body.Observations[0].CheckID
		w.WriteHeader(status)
		fmt.Fprint(w, `{"status":"ok","saved":1,"failed":0}`)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	cfg := config.Config{APIBaseURL: server.URL, AgentlessRespectDueAt: true,
		AgentlessFlushDuringPoll: true, AgentlessDeliveryPriority: priority}
	store := openLocalHubLoadQueue(t, filepath.Join(t.TempDir(), "routine.db"))
	hub := NewAgentlessHub(cfg, testLogger{}, remote.NewAgentlessHubClient(cfg), repositories.NewAgentlessOutboxRepository(store), nil, nil)
	jobs := localHubLoadJobs(server.URL, 0)
	hub.targets = []entities.AgentlessJob{jobs[0], jobs[21]}
	hub.targetsExpireAt, _ = ctx.Deadline()
	done := make(chan struct{})
	go func() {
		defer close(done)
		collectErr, flushErr := hub.RunRoutine(ctx, true, true)
		if collectErr != nil || (flushErr == nil) != (status == http.StatusOK) {
			t.Errorf("collect=%v flush=%v", collectErr, flushErr)
		}
	}()
	select {
	case id := <-received:
		if id != 1 {
			t.Errorf("first receipt for check %d", id)
		}
	case <-time.After(3 * time.Second):
		t.Error("fast observation waited for the slow probe")
	}
	close(slow)
	<-done
	close(received)
	pending, _ := store.Len()
	if status == http.StatusOK {
		if len(received) != 1 || <-received != 22 || pending != 0 {
			t.Fatal("final drain failed or sent a duplicate")
		}
	} else if len(received) != 0 || pending != 2 {
		t.Fatal("failed delivery retried in the same tick or lost observations")
	}
}

func TestAgentlessRoutineSharesBudgetAcrossDrains(t *testing.T) {
	for _, priority := range []bool{false, true} {
		var requests atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			fmt.Fprint(w, `{"status":"ok","saved":1,"failed":0}`)
		}))
		t.Cleanup(server.Close)
		cfg := config.Config{APIBaseURL: server.URL, AgentlessFlushBatch: 1, AgentlessDeliveryPriority: priority}
		store := openLocalHubLoadQueue(t, filepath.Join(t.TempDir(), "budget.db"))
		hub := NewAgentlessHub(cfg, testLogger{}, remote.NewAgentlessHubClient(cfg), repositories.NewAgentlessOutboxRepository(store), nil, nil)
		remaining := agentlessFlushBatches
		for i := range agentlessFlushBatches + 1 {
			if err := store.Push(entities.AgentlessObservation{ID: fmt.Sprint(i), CheckID: i + 1}); err != nil {
				t.Fatal(err)
			}
			if err := hub.flushLimited(t.Context(), &remaining); err != nil {
				t.Fatal(err)
			}
		}
		if pending, _ := store.Len(); pending != 1 || requests.Load() != agentlessFlushBatches {
			t.Fatalf("priority=%t pending=%d requests=%d", priority, pending, requests.Load())
		}
	}
}
