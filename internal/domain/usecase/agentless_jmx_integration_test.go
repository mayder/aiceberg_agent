package usecase

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	local "github.com/you/aiceberg_agent/internal/data/local/agentless"
	"github.com/you/aiceberg_agent/internal/data/remote"
	"github.com/you/aiceberg_agent/internal/data/repositories"
	"github.com/you/aiceberg_agent/internal/domain/entities"
	"github.com/you/aiceberg_agent/internal/domain/monitoring"
)

func TestJMXProbeHUBRedeliversSameReceiptAfterReopen(t *testing.T) {
	address := os.Getenv("AICEBERG_JMX_PROBE_FIXTURE_ADDRESS")
	if address == "" {
		t.Skip("run scripts/check-jmx-collector.py to start the JDK fixture")
	}
	job := jmxHubFixtureJob(t, address)
	var pulls, deliveries atomic.Int32
	receipts := make(chan json.RawMessage, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveJMXHubFixture(t, w, r, job, &pulls, &deliveries, receipts)
	}))
	t.Cleanup(server.Close)
	cfg := config.Config{APIBaseURL: server.URL, AgentMode: "hub", AgentID: 49, AgentClientID: 3}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	path := filepath.Join(t.TempDir(), "jmx-outbox.db")
	queue := jmxHubFixtureQueue(t, path)
	hub := NewAgentlessHub(cfg, testLogger{}, remote.NewAgentlessHubClient(cfg), repositories.NewAgentlessOutboxRepository(queue), nil, nil)
	var pending *AgentlessPendingDeliveryError
	request := AgentlessCommandRequest{CommandID: job.CommandID, CorrelationID: job.CorrelationID, CheckIDs: []int{job.CheckID}}
	if err := hub.CollectCommand(ctx, request); !errors.As(err, &pending) {
		t.Fatalf("receiver failure did not preserve a pending delivery: %v", err)
	}
	if n, _ := queue.Len(); n != 1 {
		t.Fatalf("expected one durable observation, got %d", n)
	}
	if err := queue.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := jmxHubFixtureQueue(t, path)
	hub = NewAgentlessHub(cfg, testLogger{}, remote.NewAgentlessHubClient(cfg), repositories.NewAgentlessOutboxRepository(reopened), nil, nil)
	if err := hub.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if n, _ := reopened.Len(); n != 0 || pulls.Load() != 1 || deliveries.Load() != 2 || len(receipts) != 2 {
		t.Fatalf("unexpected recovery: queued=%d pulls=%d deliveries=%d receipts=%d", n, pulls.Load(), deliveries.Load(), len(receipts))
	}
	first, second := <-receipts, <-receipts
	if !reflect.DeepEqual(jmxReceiptWithoutAttemptTime(t, first), jmxReceiptWithoutAttemptTime(t, second)) {
		t.Fatal("receipt changed after reopening the queue")
	}
	verifyJMXHubFixtureReceipt(t, first, job)
}

func jmxReceiptWithoutAttemptTime(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var payload map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil {
		t.Fatal(err)
	}
	timing, ok := payload["delivery_timing"].(map[string]any)
	if !ok || timing["hub_send_started_at"] == nil {
		t.Fatal("JMX delivery lacks attempt timing")
	}
	delete(timing, "hub_send_started_at")
	return payload
}

func jmxHubFixtureJob(t *testing.T, address string) entities.AgentlessJob {
	t.Helper()
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	const ref = "jmx_probe_profile:22"
	return entities.AgentlessJob{
		Tipo: "jmx", ClienteID: 3, AtivoID: 52, CheckID: 72, BaseIntervalSec: 60,
		CommandID: "fixture-jmx-command", CorrelationID: "fixture-jmx-correlation",
		Endpoint: &entities.AgentlessEndpoint{Tipo: "ip", ID: 17, Endereco: host, Porta: &port},
		Config: entities.AgentlessConfig{"credential_ref": ref, "metrics": []map[string]string{
			{"id": "heap", "preset": "heap_used_bytes"},
			{"id": "heap_max", "preset": "heap_max_bytes"},
			{"id": "uptime", "preset": "uptime_ms"},
			{"id": "threads", "preset": "live_threads"},
			{"id": "daemons", "preset": "daemon_threads"},
			{"id": "classes", "preset": "loaded_classes"},
		}},
		ProbePolicy: &monitoring.ProbePolicy{
			Contract: monitoring.ProbePolicyContract, BudgetMS: 6000, FreshnessSec: 180, CredentialRef: ref,
		},
	}
}

func serveJMXHubFixture(t *testing.T, w http.ResponseWriter, r *http.Request, job entities.AgentlessJob,
	pulls, deliveries *atomic.Int32, receipts chan<- json.RawMessage) {
	switch r.URL.Path {
	case "/v1/hub-agentless/jobs":
		pulls.Add(1)
		query := r.URL.Query()
		if capability, scoped := query.Get("jmx_probe_capability"), query.Get("command_id") == job.CommandID; capability != "jmx-probe-v1" || !scoped {
			t.Errorf("unexpected JMX announcement: capability=%q command_scoped=%t", capability, scoped)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "jobs": []entities.AgentlessJob{job}})
	case "/v1/hub-agentless/observations":
		var batch struct {
			Observations []json.RawMessage `json:"observations"`
		}
		if err := json.NewDecoder(r.Body).Decode(&batch); err != nil || len(batch.Observations) != 1 {
			t.Error("expected a single JMX observation")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		select {
		case receipts <- batch.Observations[0]:
		default:
			t.Error("JMX receipt delivered more than twice")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if deliveries.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"status":"ok","saved":1}`))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func verifyJMXHubFixtureReceipt(t *testing.T, raw json.RawMessage, job entities.AgentlessJob) {
	t.Helper()
	var obs struct {
		DedupeKey     string            `json:"dedupe_key"`
		CheckID       int               `json:"check_id"`
		CommandID     string            `json:"command_id"`
		CorrelationID string            `json:"correlation_id"`
		Status        string            `json:"status"`
		Code          string            `json:"code"`
		Samples       *monitoring.Batch `json:"monitoring_samples_v1"`
	}
	if err := json.Unmarshal(raw, &obs); err != nil {
		t.Fatal(err)
	}
	batch := obs.Samples
	scope := monitoring.Scope{ClientID: int64(job.ClienteID), AssetID: int64(job.AtivoID), CheckID: int64(job.CheckID)}
	if obs.DedupeKey == "" || obs.CheckID != job.CheckID || obs.CommandID != job.CommandID || obs.CorrelationID != job.CorrelationID ||
		obs.Status != "ok" || batch == nil || len(batch.Samples) != 6 || batch.Source != "agentless_jmx" ||
		batch.Scope != scope {
		t.Fatalf("unexpected JMX receipt: status=%q code=%q", obs.Status, obs.Code)
	}
	for _, sample := range batch.Samples {
		if sample.Value == nil || *sample.Value <= 0 || sample.State != "ok" || sample.Gap != "" {
			t.Fatalf("unexpected JMX sample: %+v", sample)
		}
	}
	for _, secret := range []string{"fixture-jmx-password", "fixture-observer", "BEGIN CERTIFICATE"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatal("private JMX profile leaked into the delivered receipt")
		}
	}
}

func jmxHubFixtureQueue(t *testing.T, path string) *local.BoltStore {
	t.Helper()
	queue, err := local.NewBoltStore(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = queue.Close() })
	return queue
}
