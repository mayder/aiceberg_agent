package agentless

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/you/aiceberg_agent/internal/domain/entities"
)

// TestCollectorPreviewWireFixture exercises the installed code path against
// the loopback receiver owned by the cross-repository integration test.
func TestCollectorPreviewWireFixture(t *testing.T) {
	expected := os.Getenv("AICEBERG_TEST_COLLECTOR_TCP_PORT")
	if expected == "" {
		t.Skip("cross-repository collector fixture required")
	}
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, (64<<10)+1))
	if err != nil || len(raw) > 64<<10 {
		t.Fatalf("invalid fixture input: %v", err)
	}
	var job entities.AgentlessJob
	if json.Unmarshal(raw, &job) != nil || job.Tipo != "tcp" || job.Endpoint == nil ||
		job.Endpoint.Endereco != "127.0.0.1" || job.Endpoint.Porta == nil ||
		strconv.Itoa(*job.Endpoint.Porta) != expected || job.CollectorPreview == nil {
		t.Fatal("collector fixture must remain on the authorized loopback endpoint")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	receipt := RunJob(ctx, job)
	if receipt.Status != "ok" || receipt.MonitoringSamples != nil || !receipt.IsFinal ||
		receipt.Payload["collector_preview_sample_v1"] == nil {
		t.Fatalf("missing isolated receipt: %s", receipt.Code)
	}
	if err := json.NewEncoder(os.Stdout).Encode(receipt); err != nil {
		t.Fatal(err)
	}
}

func TestCollectorPreviewJMXWireFixture(t *testing.T) {
	expected := os.Getenv("AICEBERG_JMX_PROBE_FIXTURE_ADDRESS")
	if expected == "" {
		t.Skip("cross-repository JMX fixture required")
	}
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, (64<<10)+1))
	if err != nil || len(raw) > 64<<10 {
		t.Fatalf("invalid fixture input: %v", err)
	}
	var job entities.AgentlessJob
	if json.Unmarshal(raw, &job) != nil || job.Tipo != "jmx" || job.Endpoint == nil ||
		job.Endpoint.ID != 17 || job.Endpoint.Endereco != "127.0.0.1" || job.Endpoint.Porta == nil ||
		net.JoinHostPort(job.Endpoint.Endereco, strconv.Itoa(*job.Endpoint.Porta)) != expected || job.CollectorPreview == nil {
		t.Fatal("JMX fixture must use its authorized loopback endpoint")
	}
	receipt := RunJob(t.Context(), job)
	sample, ok := receipt.Payload["collector_preview_sample_v1"].(collectorPreviewSample)
	if !ok || sample.Value <= 0 || receipt.Status != "ok" || receipt.MonitoringSamples != nil || !receipt.IsFinal {
		t.Fatalf("missing isolated JMX receipt: %s", receipt.Code)
	}
	if err := json.NewEncoder(os.Stdout).Encode(receipt); err != nil {
		t.Fatal(err)
	}
}

func TestCollectorPreviewSNMPReceiverFixture(t *testing.T) {
	if os.Getenv("AICEBERG_TEST_COLLECTOR_SNMP_RECEIVER") != "1" {
		t.Skip("cross-repository SNMP receiver fixture required")
	}
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int64
	done := make(chan error, 1)
	go func() { done <- serveCanonicalSNMP(conn, &calls) }()
	fmt.Fprintln(os.Stdout, conn.LocalAddr().(*net.UDPAddr).Port)
	_, readErr := io.Copy(io.Discard, os.Stdin)
	_ = conn.Close()
	if serveErr := <-done; readErr != nil || serveErr != nil || calls.Load() < 2 {
		t.Fatalf("SNMP fixture saw %d OIDs: read=%v serve=%v", calls.Load(), readErr, serveErr)
	}
}

func TestCollectorPreviewSNMPWireFixture(t *testing.T) {
	expected := os.Getenv("AICEBERG_TEST_COLLECTOR_SNMP_PORT")
	if expected == "" {
		t.Skip("cross-repository SNMP collector fixture required")
	}
	var input struct {
		Job        entities.AgentlessJob `json:"job"`
		Credential struct {
			Community string `json:"community"`
		} `json:"credential"`
	}
	decoder := json.NewDecoder(io.LimitReader(os.Stdin, 64<<10))
	if err := decoder.Decode(&input); err != nil {
		t.Fatal("invalid SNMP preview fixture")
	}
	job := input.Job
	if job.Tipo != "snmp" || job.Endpoint == nil || job.Endpoint.Endereco != "127.0.0.1" ||
		job.SNMP == nil || strconv.Itoa(job.SNMP.Port) != expected || job.SNMP.Version != "v1" || job.SNMP.Community != "" ||
		job.CollectorPreview == nil || job.CredentialDelivery != entities.AgentlessCredentialReferenceV1 ||
		input.Credential.Community != "fixture-canonical-private" {
		t.Fatal("SNMP preview fixture lost its loopback scope or credential reference")
	}
	receipt := RunJobWithCredentials(t.Context(), job, nil, func(_ context.Context, scoped entities.AgentlessJob) (*entities.AgentlessSnmpProfile, error) {
		profile := *scoped.SNMP
		profile.Community = input.Credential.Community
		return &profile, nil
	})
	if sample, ok := receipt.Payload["collector_preview_sample_v1"].(collectorPreviewSample); !ok ||
		sample.Value != 17 || receipt.Status != "ok" || receipt.MonitoringSamples != nil || !receipt.IsFinal {
		t.Fatalf("missing selected SNMP sample: %s", receipt.Code)
	}
	if err := json.NewEncoder(os.Stdout).Encode(receipt); err != nil {
		t.Fatal(err)
	}
}

func TestCollectorPreviewUsesRoutineProbeAndReturnsOnlyTheSelectedSample(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := listener.Accept()
		if err == nil {
			_ = conn.Close()
		}
	}()
	job := canonicalTCPJob(listener.Addr().(*net.TCPAddr).Port)
	job.CommandID, job.CorrelationID = "agentless-check-preview", "agentless-check-preview"
	job.CollectorPreview = &entities.CollectorPreviewRequest{ItemKey: "v1:c:3:a:52:check:73:tcp:latency_ms", Unit: "milliseconds"}
	obs := RunJobWithPartials(t.Context(), job, func(entities.AgentlessObservation) { t.Error("preview emitted a partial") })
	<-done
	sample, ok := obs.Payload["collector_preview_sample_v1"].(collectorPreviewSample)
	if !ok || sample.ItemKey != job.CollectorPreview.ItemKey || sample.Unit != job.CollectorPreview.Unit ||
		sample.Value != float64(obs.LatencyMs) || sample.ObservedAtMS != obs.ObservedAt.UnixMilli() ||
		obs.Status != "ok" || obs.MonitoringSamples != nil || !obs.IsFinal || obs.IsPartial ||
		obs.Payload["diagnostic_probe"] != true || len(obs.Payload) != 3 {
		t.Fatalf("invalid preview receipt: %+v", obs)
	}
}

func TestCollectorPreviewSelectsSNMPValueThroughScopedCredentialReference(t *testing.T) {
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int64
	done := make(chan error, 1)
	go func() { done <- serveCanonicalSNMP(conn, &calls) }()
	t.Cleanup(func() {
		_ = conn.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	job := referenceSNMPJob(conn.LocalAddr().(*net.UDPAddr).Port)
	job.CheckID, job.SNMP.Version = 72, "v1"
	job.CommandID, job.CorrelationID = "numeric-preview", "numeric-preview"
	delete(job.Config, "snmp_basic_probe")
	delete(job.Config, "snmp_basic_oid")
	job.Config["groups"], job.Config["exclude_groups"] = []string{"system"}, []string{"system"}
	job.Config["fetch_mode"] = "get_only"
	job.Config["custom_get_oids"] = []any{
		map[string]any{"oid": "1.3.6.1.4.1.99999.1.0", "canonical_key": "cpu_percent", "unit": "percent"},
		map[string]any{"oid": "1.3.6.1.4.1.99999.2.0", "canonical_key": "memory_percent", "unit": "percent"},
	}
	job.CollectorPreview = &entities.CollectorPreviewRequest{ItemKey: "v1:c:3:a:52:check:72:snmp:cpu_percent", Unit: "percent"}
	obs := RunJobWithCredentials(t.Context(), job, nil, func(_ context.Context, scoped entities.AgentlessJob) (*entities.AgentlessSnmpProfile, error) {
		if scoped.CommandID != "numeric-preview" || scoped.SNMP.BindingID != 61 || scoped.ProbePolicy.CredentialRef != "snmp_profile:41" {
			t.Error("credential lookup lost the approved SNMP scope")
		}
		profile := *scoped.SNMP
		profile.Community = "fixture-canonical-private"
		return &profile, nil
	})
	sample, ok := obs.Payload["collector_preview_sample_v1"].(collectorPreviewSample)
	wire, err := json.Marshal(obs.Payload)
	if err != nil || !ok || sample.ItemKey != job.CollectorPreview.ItemKey || sample.Value != 17 || calls.Load() != 2 ||
		obs.Status != "ok" || obs.MonitoringSamples != nil || len(obs.Payload) != 3 ||
		strings.Contains(string(wire), "fixture-canonical-private") || strings.Contains(string(wire), "memory_percent") {
		t.Fatalf("SNMP preview did not return the selected sample alone: code=%q count=%d", obs.Code, calls.Load())
	}
}

func TestCollectorPreviewRejectsIncompatibleAndUnscopedJobsBeforeExecution(t *testing.T) {
	for _, test := range []struct {
		name string
		edit func(*entities.AgentlessJob)
	}{
		{"routine job", func(j *entities.AgentlessJob) { j.CommandID = "" }},
		{"cross-command", func(j *entities.AgentlessJob) { j.CorrelationID = "other" }},
		{"cross-check", func(j *entities.AgentlessJob) { j.CollectorPreview.ItemKey = "v1:c:3:a:52:check:74:tcp:latency_ms" }},
		{"http write", func(j *entities.AgentlessJob) {
			j.Tipo = "http"
			j.CollectorPreview.ItemKey = "v1:c:3:a:52:check:73:http:latency_ms"
			j.Config = entities.AgentlessConfig{"method": "POST"}
		}},
		{"unsupported check", func(j *entities.AgentlessJob) {
			j.Tipo = "discovery_assisted"
			j.CollectorPreview.ItemKey = "v1:c:3:a:52:check:73:discovery_assisted:elapsed_ms"
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			job := canonicalTCPJob(1)
			job.CommandID, job.CorrelationID = "agentless-check-preview", "agentless-check-preview"
			job.CollectorPreview = &entities.CollectorPreviewRequest{ItemKey: "v1:c:3:a:52:check:73:tcp:latency_ms", Unit: "milliseconds"}
			test.edit(&job)
			obs := RunJob(t.Context(), job)
			if obs.Status != "fail" || obs.Code != "collector_preview_scope_invalid" || obs.Payload["diagnostic_probe"] != true ||
				obs.Payload["collector_preview_sample_v1"] != nil || obs.MonitoringSamples != nil {
				t.Fatalf("invalid job reached the ordinary collector: %+v", obs)
			}
		})
	}
}

func TestCollectorPreviewDiscardsRawPayloadAndKeepsCancellationDiagnostic(t *testing.T) {
	job := canonicalTCPJob(1)
	job.CommandID, job.CorrelationID = "agentless-check-preview", "agentless-check-preview"
	job.CollectorPreview = &entities.CollectorPreviewRequest{ItemKey: "v1:c:3:a:52:check:73:tcp:latency_ms", Unit: "milliseconds"}
	preview := previewCollectorReceipt(newObservationFromResult(job, Result{Status: "ok",
		Message: "private marker", Payload: map[string]any{"debug": "private marker"}}, time.Now()), job.CollectorPreview)
	wire, err := json.Marshal(preview)
	if err != nil || strings.Contains(string(wire), "private marker") || preview.Code != "collector_preview_sample_missing" {
		t.Fatalf("missing sample emitted a raw payload: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	obs := RunJob(ctx, job)
	if !obs.IsFinal || obs.IsPartial || obs.Status != "fail" || obs.Code != "probe_cancelled" ||
		obs.Payload["diagnostic_probe"] != true || obs.MonitoringSamples != nil {
		t.Fatalf("cancelled preview joined routine output: %+v", obs)
	}
}
