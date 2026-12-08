package app

import (
	"strings"

	"github.com/you/aiceberg_agent/internal/domain/ports"
	"github.com/you/aiceberg_agent/internal/domain/usecase"
)

func withOutboxRuntimeEvidence(snapshot map[string]any, repo ports.OutboxRepo, flush *usecase.FlushOutbox, agentless *usecase.AgentlessHub) map[string]any {
	snapshot["outbox_runtime"] = buildOutboxRuntimeEvidence(repo, flush)
	if agentless != nil {
		state, err := agentless.OutboxRuntimeSnapshot()
		evidence := map[string]any{"available": err == nil}
		if err == nil {
			evidence["pending_items"] = state.PendingItems
			evidence["pending_bytes"] = state.PendingBytes
			evidence["count_limit"] = state.CountLimit
			evidence["admission_headroom"] = state.AdmissionHeadroom
			if state.ByteLimit > 0 {
				evidence["byte_limit"] = state.ByteLimit
			}
		}
		snapshot["agentless_outbox_runtime"] = evidence
	}
	return snapshot
}

// Only bounded operational facts leave the host; raw transport errors can contain payloads.
func buildOutboxRuntimeEvidence(repo ports.OutboxRepo, flush *usecase.FlushOutbox) map[string]any {
	items, bytes := repo.Len()
	s := flush.Snapshot()
	return map[string]any{
		"queue_items": items, "queue_bytes": bytes,
		"batch_limit": s.BatchLimit, "concurrency": s.Concurrency,
		"last_error_kind":  outboxErrorKind(s.LastError),
		"last_error_route": s.LastErrorRoute, "last_error_batch": s.LastErrorBatch,
		"last_ack_route": s.LastAckRoute, "last_ack_batch": s.LastAckBatch,
		"last_ack_at_unix": s.LastAckAtUnix, "last_duration_ms": s.LastDurationMs,
		"last_retained": s.LastRetained, "oldest_pending_age_sec": s.OldestPendingAgeSec,
		"last_deferred":         s.LastDeferred,
		"last_read_batch":       s.LastReadBatch,
		"last_identity_reasons": s.LastIdentityReasons,
		"last_input_groups":     s.LastInputGroups, "last_dispatch_groups": s.LastDispatchGroups,
		"last_backoff_route": s.LastBackoffRoute, "last_backoff_until_unix": s.LastBackoffUntilUnix,
		"endpoint_backlog": s.EndpointBacklog,
	}
}

func outboxErrorKind(message string) string {
	switch {
	case message == "":
		return "none"
	case strings.Contains(message, "did not acknowledge"):
		return "ingest_ack_rejected"
	case strings.Contains(message, "timeout") || strings.Contains(message, "deadline"):
		return "timeout"
	case strings.Contains(message, "401"):
		return "http_401"
	case strings.Contains(message, "403"):
		return "http_403"
	case strings.Contains(message, "413"):
		return "http_413"
	case strings.Contains(message, "429"):
		return "http_429"
	case strings.Contains(message, "500"):
		return "http_500"
	case strings.Contains(message, "502"):
		return "http_502"
	case strings.Contains(message, "503"):
		return "http_503"
	case strings.Contains(message, "backoff"):
		return "backoff"
	case strings.Contains(message, "exceeds"):
		return "payload_limit"
	default:
		return "other"
	}
}
