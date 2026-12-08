package agentless

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/domain/entities"
	"github.com/you/aiceberg_agent/internal/domain/monitoring"
)

func TestJMXProbeReadsTheLocalJDKThroughVerifiedWorker(t *testing.T) {
	address := os.Getenv("AICEBERG_JMX_PROBE_FIXTURE_ADDRESS")
	if address == "" {
		t.Skip("run scripts/check-jmx-collector.py to start the JDK fixture")
	}
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	const ref = "jmx_probe_profile:22"
	metrics := []struct{ id, preset, unit string }{
		{"heap", "heap_used_bytes", "bytes"},
		{"heap_max", "heap_max_bytes", "bytes"},
		{"uptime", "uptime_ms", "milliseconds"},
		{"threads", "live_threads", "none"},
		{"daemons", "daemon_threads", "none"},
		{"classes", "loaded_classes", "none"},
	}
	selectors := make([]any, 0, len(metrics))
	for _, metric := range metrics {
		selectors = append(selectors, map[string]any{"id": metric.id, "preset": metric.preset})
	}
	job := entities.AgentlessJob{
		Tipo: "jmx", ClienteID: 3, AtivoID: 52, CheckID: 72, BaseIntervalSec: 60,
		Endpoint: &entities.AgentlessEndpoint{Tipo: "ip", ID: 17, Endereco: host, Porta: &port},
		Config:   entities.AgentlessConfig{"credential_ref": ref, "metrics": selectors},
		ProbePolicy: &monitoring.ProbePolicy{Contract: monitoring.ProbePolicyContract,
			BudgetMS: 6000, FreshnessSec: 180, CredentialRef: ref},
	}
	observation := RunJob(context.Background(), job)
	batch := observation.MonitoringSamples
	if observation.Status != "ok" || observation.ProbeReport == nil || observation.ProbeReport.Protocol != "jmx" ||
		batch == nil || len(batch.Samples) != len(metrics) {
		t.Fatalf("native JMX did not collect from the real JVM: %s", observation.Code)
	}
	if batch.Source != "agentless_jmx" || batch.Scope != (monitoring.Scope{ClientID: 3, AssetID: 52, CheckID: 72}) ||
		batch.FreshnessSec != 180 || batch.ObservedAtMS <= 0 {
		t.Fatalf("unexpected JMX sample envelope: %+v", batch)
	}
	for i, metric := range metrics {
		sample := batch.Samples[i]
		if sample.Value == nil || *sample.Value <= 0 || sample.Unit != metric.unit || sample.State != "ok" ||
			sample.Gap != "" || !strings.HasPrefix(sample.Metric, metric.id+".") ||
			sample.ItemKey != "v1:c:3:a:52:check:72:jmx:"+sample.Metric {
			t.Fatalf("unexpected JMX sample for %s: %+v", metric.preset, sample)
		}
	}
	checkJMXPreview(t, job, batch.Samples[2])
	checkJMXRestrictions(t, job, observation)
}

func checkJMXPreview(t *testing.T, job entities.AgentlessJob, routine monitoring.Sample) {
	t.Helper()
	job.CommandID, job.CorrelationID = "agentless-check-jmx-preview", "agentless-check-jmx-preview"
	job.CollectorPreview = &entities.CollectorPreviewRequest{ItemKey: routine.ItemKey, Unit: routine.Unit}
	preview := RunJobWithPartials(t.Context(), job, func(entities.AgentlessObservation) { t.Error("JMX preview emitted a partial") })
	sample, ok := preview.Payload["collector_preview_sample_v1"].(collectorPreviewSample)
	if !ok || sample.ItemKey != routine.ItemKey || sample.Unit != routine.Unit || sample.Value < *routine.Value ||
		sample.ObservedAtMS != preview.ObservedAt.UnixMilli() || preview.Status != "ok" || !preview.IsFinal ||
		preview.IsPartial || preview.MonitoringSamples != nil || preview.Payload["diagnostic_probe"] != true ||
		preview.Payload["collector_preview_v1"] != true || len(preview.Payload) != 3 {
		t.Fatalf("expected only the selected uptime sample in the diagnostic receipt: %s", preview.Code)
	}
}

func checkJMXRestrictions(t *testing.T, job entities.AgentlessJob, observation entities.AgentlessObservation) {
	t.Helper()
	settings, ok := config.AgentlessJMXSettings()
	selection, err := monitoring.JMXSelectors(job.Config)
	if !ok || err != nil {
		t.Fatal("integration fixture settings invalid")
	}
	profile, ok := loadJMXProfile(settings.Profiles, job, selection)
	if !ok {
		t.Fatal("fixture profile did not resolve")
	}
	wire, err := json.Marshal(observation)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{profile.User, profile.Password, "BEGIN CERTIFICATE", profile.Host, settings.JAR} {
		if bytes.Contains(wire, []byte(forbidden)) {
			t.Fatal("private fixture details leaked in observation")
		}
	}

	foreign := job
	foreign.ClienteID++
	if result := RunJob(context.Background(), foreign); result.Code != "jmx_credential_unavailable" {
		t.Fatalf("cross-tenant profile accepted: %s", result.Code)
	}
	otherCheck := job
	otherCheck.CheckID++
	if result := RunJob(context.Background(), otherCheck); result.Code != "jmx_credential_unavailable" {
		t.Fatalf("profile accepted for a different check: %s", result.Code)
	}
	if err := os.Chmod(settings.Profiles, 0o640); err != nil {
		t.Fatal(err)
	}
	if result := RunJob(context.Background(), job); result.Code != "jmx_credential_unavailable" {
		t.Fatalf("group-readable credential profile accepted: %s", result.Code)
	}
	if err := os.Chmod(settings.Profiles, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AICEBERG_JMX_WORKER_SHA256", strings.Repeat("0", 64))
	if result := RunJob(context.Background(), job); result.Code != "jmx_worker_unavailable" || len(result.Payload) != 0 {
		t.Fatalf("unverified JAR accepted: %s", result.Code)
	}
}

func TestJMXProbeRejectsUnexpectedOrNonIntegralWorkerData(t *testing.T) {
	for _, raw := range []string{
		`{"status":"ok","metrics":{"heap_used_bytes":-1}}`,
		`{"status":"ok","metrics":{"heap_used_bytes":1.2}}`,
		`{"status":"ok","metrics":{"unreviewed_preset":1}}`,
		`{"status":"ok","metrics":{"heap_used_bytes":0},"raw":"hidden"}`,
		`{"status":"ok","metrics":{"heap_used_bytes":9007199254740992}}`,
	} {
		if _, err := decodeJMXWorkerReply([]byte(raw), nil); err == nil {
			t.Fatal("unapproved JMX result accepted")
		}
	}
	reply, err := decodeJMXWorkerReply([]byte(`{"status":"ok","metrics":{"heap_used_bytes":0}}`), nil)
	if err != nil || len(reply.Metrics) != 1 || reply.Metrics["heap_used_bytes"] != 0 {
		t.Fatal("zero must remain a valid measurement")
	}
}

func TestJMXProbeRequiresAtLeastOneSelectedMetric(t *testing.T) {
	heap := monitoring.JMXMetric{ID: "heap", Preset: "heap_used_bytes"}
	selection := monitoring.JMXSelection{
		CredentialRef: "jmx_probe_profile:22",
		Metrics:       []monitoring.JMXMetric{heap, {ID: "uptime", Preset: "uptime_ms"}},
	}
	metrics := map[string]int64{"live_threads": 42}
	if result := jmxSelectedResult(selection, metrics); result.Status != "fail" || result.Code != "jmx_response_rejected" || len(result.Payload) != 0 {
		t.Fatalf("check succeeded without selected metrics: %+v", result)
	}
	metrics[heap.Preset] = 0
	result := jmxSelectedResult(selection, metrics)
	values, _ := result.Payload["jmx_values_v1"].(map[string]any)
	if result.Status != "ok" || len(values) != 1 || values[selection.Reference(heap)] != float64(0) {
		t.Fatalf("valid partial result was lost: %+v", result)
	}
}
