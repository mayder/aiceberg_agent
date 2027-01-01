package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/data/remote"
	"github.com/you/aiceberg_agent/internal/data/repositories"
	"github.com/you/aiceberg_agent/internal/domain/entities"
)

func TestAgentlessHubSustainedLoadAndRecovery(t *testing.T) {
	if os.Getenv("AICEBERG_AGENTLESS_SUSTAINED_TEST") != "1" {
		t.Skip("set AICEBERG_AGENTLESS_SUSTAINED_TEST=1 to run the paced loopback workload")
	}
	for _, workers := range []int{agentlessBatchWorkers, agentlessMaxRoutineWorkers} {
		t.Run(fmt.Sprintf("workers_%d", workers), func(t *testing.T) { runSustainedHubLoad(t, workers) })
	}
}

func runSustainedHubLoad(t *testing.T, workers int) {
	t.Helper()
	const batchSize, steadyWaves, outageWaves, resumeWaves = 100, 5, 8, 10
	const countLimit = batchSize * outageWaves
	probes := &localHubLoadProbes{waveSize: workers, firstWave: make(chan struct{}), activeByClient: map[int]int{}, calls: map[int]int{}}
	receiver := &sustainedLoadReceiver{accepted: make(map[int]string)}
	mux := http.NewServeMux()
	mux.HandleFunc("/probe/", probes.serve)
	mux.HandleFunc("/v1/hub-agentless/observations", receiver.serve)
	server := httptest.NewServer(mux)
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	started := time.Now()
	cfg := config.Config{APIBaseURL: server.URL, AgentlessFlushBatch: batchSize, AgentlessDeliveryPriority: true, AgentlessRespectDueAt: true, AgentlessRoutineWorkers: workers}
	path := filepath.Join(t.TempDir(), "agentless-sustained.db")
	queue := openLocalHubLoadQueue(t, path)
	newHub := func() *AgentlessHub {
		return NewAgentlessHub(cfg, testLogger{}, remote.NewAgentlessHubClient(cfg), repositories.NewAgentlessOutboxRepository(queue), nil, nil)
	}
	hub := newHub()
	nextID := 1
	collect := func() {
		t.Helper()
		select {
		case <-tick.C:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		jobs := make([]entities.AgentlessJob, 0, batchSize)
		for id := nextID; id < nextID+batchSize; id++ {
			client := (id-1)%(workers+1) + 1
			jobs = append(jobs, entities.AgentlessJob{ClienteID: client, AtivoID: id, CheckID: id, Tipo: "http",
				Endpoint: &entities.AgentlessEndpoint{ID: id, Tipo: "url", Endereco: fmt.Sprintf("%s/probe/%d/%d", server.URL, client, id)}})
		}
		hub.setTargets(jobs)
		hub.targetsExpireAt = time.Now().Add(time.Minute)
		if err := hub.PollAndRun(ctx); err != nil {
			t.Fatal(err)
		}
	}
	checkQueue := func(want int) AgentlessOutboxSnapshot {
		t.Helper()
		state, err := hub.OutboxRuntimeSnapshot()
		if err != nil || state.CountLimit != countLimit || state.PendingItems != want || state.AdmissionHeadroom != countLimit-want || (state.PendingBytes == 0) != (want == 0) {
			t.Fatalf("expected %d pending with count-bound admission: %+v, err=%v", want, state, err)
		}
		return state
	}
	flush := func(expectUnavailable bool) {
		t.Helper()
		err := hub.Flush(ctx)
		var delivery *remote.AgentlessDeliveryError
		if expectUnavailable {
			if !errors.As(err, &delivery) || delivery.HTTPStatus != http.StatusServiceUnavailable {
				t.Fatalf("expected HTTP 503: %v", err)
			}
		} else if err != nil {
			t.Fatal(err)
		}
	}
	steady := func(waves int) {
		for range waves {
			collect()
			nextID += batchSize
			checkQueue(batchSize)
			flush(false)
			checkQueue(0)
		}
	}
	steady(steadyWaves)
	receiver.setFailure(true, false)
	for wave := 1; wave <= outageWaves; wave++ {
		collect()
		nextID += batchSize
		flush(true)
		checkQueue(wave * batchSize)
	}
	full := checkQueue(countLimit)
	collect() // Same IDs will be eligible again after admission resumes.
	checkQueue(countLimit)
	probes.mu.Lock()
	blocked := probes.calls[nextID] == 0 && len(probes.calls) == nextID-1
	probes.mu.Unlock()
	if !blocked {
		t.Fatal("the full queue admitted a new check")
	}
	if err := queue.Close(); err != nil {
		t.Fatal(err)
	}
	queue = openLocalHubLoadQueue(t, path)
	hub = newHub()
	if reopened := checkQueue(countLimit); reopened != full {
		t.Fatalf("outbox state changed on reopen: before=%+v after=%+v", full, reopened)
	}

	receiver.setFailure(false, true)
	flush(true) // The receiver accepted a batch, but its confirmation was lost.
	checkQueue(countLimit)
	drainStarted := time.Now()
	flush(false)
	checkQueue(0)
	drain := time.Since(drainStarted)
	steady(resumeWaves + 1)

	want := nextID - 1
	receiver.assertDelivery(t, want, batchSize)
	probes.mu.Lock()
	defer probes.mu.Unlock()
	if probes.peak != workers || probes.clientOverlap || len(probes.calls) != want {
		t.Fatalf("unexpected collection load: concurrency=%d client-overlap=%t checks=%d", probes.peak, probes.clientOverlap, len(probes.calls))
	}
	for id := 1; id <= want; id++ {
		if probes.calls[id] != 1 {
			t.Fatalf("check %d ran %d times", id, probes.calls[id])
		}
	}
	t.Logf("%d checks/unique receipts in %s, peak %d probes, queue peak %d items/%d bytes, replayed %d keys, drain %s", want, time.Since(started), probes.peak, full.PendingItems, full.PendingBytes, batchSize, drain)
}

type sustainedLoadReceiver struct {
	mu             sync.Mutex
	unavailable    bool
	loseNextAck    bool
	replays        int
	invalidReceipt bool
	accepted       map[int]string
}

func (r *sustainedLoadReceiver) setFailure(unavailable, loseNextAck bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.unavailable, r.loseNextAck = unavailable, loseNextAck
}

func (r *sustainedLoadReceiver) serve(w http.ResponseWriter, req *http.Request) {
	var batch struct {
		Observations []struct {
			CheckID int    `json:"check_id"`
			Key     string `json:"dedupe_key"`
			Status  string `json:"status"`
		} `json:"observations"`
	}
	if err := json.NewDecoder(req.Body).Decode(&batch); err != nil || len(batch.Observations) != 100 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.unavailable {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	for _, item := range batch.Observations {
		r.invalidReceipt = r.invalidReceipt || item.Key == "" || item.Status != "ok"
		if key, seen := r.accepted[item.CheckID]; seen {
			r.invalidReceipt = r.invalidReceipt || key != item.Key
			r.replays++
			continue
		}
		r.accepted[item.CheckID] = item.Key
	}
	if r.loseNextAck {
		r.loseNextAck = false
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	_, _ = fmt.Fprintf(w, `{"status":"ok","saved":%d}`, len(batch.Observations))
}

func (r *sustainedLoadReceiver) assertDelivery(t *testing.T, want, replays int) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.invalidReceipt || len(r.accepted) != want || r.replays != replays {
		t.Fatalf("unexpected receiver state: unique=%d replayed=%d invalid=%t", len(r.accepted), r.replays, r.invalidReceipt)
	}
	keys := make(map[string]bool, want)
	for id := 1; id <= want; id++ {
		key := r.accepted[id]
		if key == "" || keys[key] {
			t.Fatalf("check %d is missing or shares a delivery key", id)
		}
		keys[key] = true
	}
}
