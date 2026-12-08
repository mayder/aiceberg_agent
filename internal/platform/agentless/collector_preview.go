package agentless

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/you/aiceberg_agent/internal/domain/entities"
	"github.com/you/aiceberg_agent/internal/domain/monitoring"
)

var previewMetricKey = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,95}$`)
var previewUnit = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

type collectorPreviewSample struct {
	ItemKey      string  `json:"item_key"`
	Unit         string  `json:"unit"`
	ObservedAtMS int64   `json:"observed_at_ms"`
	Value        float64 `json:"value"`
}

func runCollectorPreview(ctx context.Context, job entities.AgentlessJob, resolve SNMPCredentialResolver) entities.AgentlessObservation {
	if !collectorPreviewAllowed(job) {
		result := newObservationFromResult(job, Result{Status: "fail", Code: "collector_preview_scope_invalid"}, time.Now())
		return previewCollectorReceipt(result, nil)
	}
	// Reuse the normal collector and projection. Only the selected sample is
	// retained in the diagnostic receipt. Partial observations stay local.
	observation := runProbeJob(ctx, job, nil, resolve)
	return previewCollectorReceipt(observation, job.CollectorPreview)
}

func collectorPreviewAllowed(job entities.AgentlessJob) bool {
	if job.ClienteID < 1 || job.AtivoID < 1 || job.CheckID < 1 || job.Endpoint == nil || job.Endpoint.ID < 1 ||
		job.CommandID == "" || job.CommandID != job.CorrelationID ||
		job.Config["diagnostic_probe"] != nil || job.Config["snmp_basic_probe"] == true || job.Config["entity_sensor_probe"] == true {
		return false
	}
	source := probeProtocol(job.Tipo)
	if source != "snmp" && !monitoring.LatencySource(source) && !monitoring.IsNumericProbe(source) {
		return false
	}
	if source == "snmp" && job.CredentialDelivery != entities.AgentlessCredentialReferenceV1 {
		return false
	}
	if source == "http" {
		method := getString(map[string]any(job.Config), "method", http.MethodGet)
		if method != http.MethodGet && method != http.MethodHead {
			return false
		}
	}
	prefix := fmt.Sprintf("v1:c:%d:a:%d:check:%d:%s:", job.ClienteID, job.AtivoID, job.CheckID, source)
	metric, scoped := strings.CutPrefix(job.CollectorPreview.ItemKey, prefix)
	return scoped && previewMetricKey.MatchString(metric) && previewUnit.MatchString(job.CollectorPreview.Unit)
}

func previewCollectorReceipt(observation entities.AgentlessObservation, selection *entities.CollectorPreviewRequest) entities.AgentlessObservation {
	sample, ok := previewCollectorSample(observation.MonitoringSamples, selection)
	observation.Payload = map[string]any{"diagnostic_probe": true, "collector_preview_v1": true}
	observation.Message = ""
	observation.MonitoringSamples = nil
	observation.IsPartial, observation.IsFinal = false, true
	switch {
	case observation.Status == "ok" && ok:
		observation.Payload["collector_preview_sample_v1"] = sample
	case observation.Status == "ok":
		observation.Status, observation.Code = "fail", "collector_preview_sample_missing"
		observation.ProbeReport = nil
	}
	return observation
}

func previewCollectorSample(batch *monitoring.Batch, selection *entities.CollectorPreviewRequest) (collectorPreviewSample, bool) {
	if batch == nil || selection == nil {
		return collectorPreviewSample{}, false
	}
	for _, sample := range batch.Samples {
		if sample.ItemKey == selection.ItemKey && sample.Unit == selection.Unit && sample.State == "ok" &&
			sample.Value != nil && !math.IsNaN(*sample.Value) && !math.IsInf(*sample.Value, 0) {
			return collectorPreviewSample{ItemKey: sample.ItemKey, Unit: sample.Unit, ObservedAtMS: batch.ObservedAtMS,
				Value: *sample.Value}, true
		}
	}
	return collectorPreviewSample{}, false
}
