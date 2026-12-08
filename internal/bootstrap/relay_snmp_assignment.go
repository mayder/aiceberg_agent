package app

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/common/logger"
	"github.com/you/aiceberg_agent/internal/common/retry"
	agentlessstore "github.com/you/aiceberg_agent/internal/data/local/agentless"
	"github.com/you/aiceberg_agent/internal/data/remote"
	"github.com/you/aiceberg_agent/internal/data/repositories"
	"github.com/you/aiceberg_agent/internal/domain/entities"
	"github.com/you/aiceberg_agent/internal/domain/monitoring"
	"github.com/you/aiceberg_agent/internal/domain/usecase"
	"github.com/you/aiceberg_agent/internal/platform/agentless"
)

func startRelaySNMPAssignment(ctx context.Context, cfg config.Config, log logger.Logger) (inspect func() map[string]any, stop func()) {
	settings, enabled := cfg.RelaySNMPAssignmentSettings()
	if !enabled || cfg.AgentlessOutboxPath == "" {
		return nil, func() {}
	}
	client := remote.NewRelaySNMPProbeClientWithIdentity(cfg, relayProbeIdentity(ctx, cfg))
	if !client.AssignmentTransportReady() {
		return func() map[string]any { return relayAssignmentUnavailable("transport_unavailable") }, func() {}
	}
	store, err := agentlessstore.NewBoltStore(cfg.AgentlessOutboxPath+".relay-assignment", cfg.AgentlessOutboxMaxMB)
	if err != nil {
		log.Error(logger.KV("delegated SNMP unavailable", "code", "relay_assignment_outbox_unavailable"))
		return func() map[string]any { return relayAssignmentUnavailable("outbox_unavailable") }, func() {}
	}
	scope := monitoring.CollectorAssignmentScope{ClientID: int64(cfg.AgentClientID), HubID: settings.HubID, OwnerID: int64(cfg.AgentID)}
	worker := usecase.NewRelaySNMPAssignmentWorker(client, repositories.NewAgentlessOutboxRepository(store), store,
		scope, settings.PublicKey, func(ctx context.Context, job entities.AgentlessJob) entities.AgentlessObservation {
			return agentless.RunJobWithCredentials(ctx, job, nil, client.ResolveAssignmentCredentials)
		})
	runCtx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		runRelayAssignmentPolling(runCtx, worker.Tick, log)
	}()
	return func() map[string]any { return relayAssignmentOutboxEvidence(store) },
		func() { cancel(); wg.Wait(); _ = store.Close() }
}

func relayAssignmentUnavailable(reason string) map[string]any {
	return map[string]any{"available": false, "reason": reason}
}

func relayAssignmentOutboxEvidence(store *agentlessstore.BoltStore) map[string]any {
	usage, err := store.RelayAssignmentUsage()
	if err != nil {
		return relayAssignmentUnavailable("outbox_unavailable")
	}
	out := map[string]any{
		"available":     true,
		"pending_items": usage.PendingItems, "pending_bytes": usage.PendingBytes, "pending_byte_limit": usage.PendingLimit,
		"fenced_items": usage.FencedItems, "fenced_bytes": usage.FencedBytes, "fenced_byte_limit": usage.FencedLimit,
	}
	if !usage.OldestCreated.IsZero() {
		out["oldest_pending_age_sec"] = int64(max(0, time.Since(usage.OldestCreated)) / time.Second)
	}
	return out
}

const relayAssignmentPollInterval = 15 * time.Second

func runRelayAssignmentPolling(ctx context.Context, tick func(context.Context) error, log logger.Logger) {
	timer := time.NewTimer(relayAssignmentPollInterval - rand.N(3*time.Second))
	defer timer.Stop()
	failures := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		if ctx.Err() != nil {
			return
		}
		next := time.Now().Add(relayAssignmentPollInterval)
		err := tick(ctx)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			failures = 0
			timer.Reset(time.Until(next))
			continue
		}
		failures = min(failures+1, 3)
		delay := retry.BackoffDelay(failures, relayAssignmentPollInterval, 45*time.Second, 0, 0, nil)
		timer.Reset(delay + rand.N(5*time.Second))
		log.Error(logger.KV("delegated SNMP pending", "code", relayAssignmentErrorCode(err)))
	}
}

func relayAssignmentErrorCode(err error) string {
	switch {
	case errors.Is(err, entities.ErrRelayAssignmentRetentionFull):
		return "relay_assignment_retention_full"
	case errors.Is(err, entities.ErrRelayAssignmentRetentionConflict):
		return "relay_assignment_retention_conflict"
	case errors.Is(err, entities.ErrRelayAssignmentCredentialDeferred):
		return entities.RelayAssignmentCredentialDeferred
	default:
		return "relay_assignment_cycle_failed"
	}
}
