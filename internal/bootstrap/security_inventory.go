//go:build linux || windows

package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/common/logger"
	"github.com/you/aiceberg_agent/internal/common/schedule"
	"github.com/you/aiceberg_agent/internal/data/local/securityinventorystate"
	"github.com/you/aiceberg_agent/internal/data/remote"
	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
)

const (
	securityInventoryPoll        = time.Minute
	securityInventoryScan        = time.Hour
	securityInventoryRefresh     = 8 * time.Hour
	securityInventoryDebounce    = 2 * time.Minute
	securityInventoryRetry       = 5 * time.Minute
	securityInventoryManagedIdle = 15 * time.Minute
	securityInventoryBudget      = 2 * time.Minute
	securityInventoryPerPass     = 4
)

type inventoryBoundClient interface {
	securityinventory.PageSender
	ClaimBinding(context.Context, securityinventory.Binding) error
}

type securityInventoryScheduler struct {
	dir           string
	log           logger.Logger
	fetch         func(context.Context, *remote.SecurityInventoryCursor) ([]remote.SecurityInventoryBinding, *remote.SecurityInventoryCursor, error)
	client        func(string) inventoryBoundClient
	capture       func(context.Context, string, string) (securityinventory.Capture, error)
	changedAt     func(string, string) time.Time
	managedSecret string
	cursor        *remote.SecurityInventoryCursor
	due           map[securityinventory.Binding]inventorySchedule
}

type inventorySchedule struct {
	due      time.Time
	observed time.Time
}

func startSecurityInventory(ctx context.Context, cfg config.Config, log logger.Logger) func() {
	policy := inventoryPolicyFor(runtime.GOOS, cfg.RemoteConfigSignatureSecret,
		os.Getenv("AICEBERG_AGENT_SECURITY_INVENTORY_ENABLED"), os.Getenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY"))
	if (!policy.local && policy.managedSecret == "") || cfg.Agent.Token == "" || cfg.AgentID < 1 || cfg.AgentClientID < 1 ||
		strings.TrimSpace(cfg.OutboxPath) == "" {
		return func() {}
	}
	control := remote.NewSecurityInventoryClient(cfg, "")
	scheduler := &securityInventoryScheduler{
		dir: filepath.Join(filepath.Dir(cfg.OutboxPath), "security-inventory"), log: log,
		fetch:  control.FetchBindings,
		client: func(claim string) inventoryBoundClient { return control.ForClaim(claim) },
		capture: func(ctx context.Context, source, instance string) (securityinventory.Capture, error) {
			if policy.managedSecret != "" {
				return platformManagedWindowsRegistryCapture(ctx)
			}
			return platformSecurityInventoryCapture(ctx, cfg, source, instance)
		},
		changedAt:     platformSecurityInventoryChangedAt,
		managedSecret: policy.managedSecret,
		due:           make(map[securityinventory.Binding]inventorySchedule),
	}
	hostname, _ := os.Hostname()
	identity := schedule.Identity(cfg.AgentInstallationID, cfg.AgentClientID, cfg.AgentID, hostname)
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		scheduler.run(runCtx, identity)
	}()
	return func() { cancel(); <-done }
}

func securityInventoryLocallyEnabled() bool {
	return strings.TrimSpace(os.Getenv("AICEBERG_AGENT_SECURITY_INVENTORY_ENABLED")) == "true" &&
		strings.TrimSpace(os.Getenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY")) == "true"
}

func (s *securityInventoryScheduler) run(ctx context.Context, identity string) {
	timer := schedule.NewPeriodicTimer(identity, "security-inventory", securityInventoryPoll)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C():
			if s.managedSecret == "" && !securityInventoryLocallyEnabled() {
				timer.Reset()
				continue
			}
			pass, cancel := context.WithTimeout(ctx, securityInventoryBudget)
			delay := s.tick(pass, time.Now().UTC())
			cancel()
			timer.ResetAfter(delay)
		}
	}
}

func (s *securityInventoryScheduler) tick(ctx context.Context, now time.Time) time.Duration {
	bindings, next, err := s.fetch(ctx, s.cursor)
	if err != nil {
		if ctx.Err() == nil && !errors.Is(err, securityinventory.ErrInventoryDisabled) {
			s.log.Info(logger.KV("security inventory plan unavailable", "route", "security-inventory/bindings"))
		}
		return s.deferPlan()
	}
	for binding, due := range s.due {
		if now.Sub(due.due) > securityInventoryRefresh {
			delete(s.due, binding)
		}
	}
	processed := 0
	eligible := 0
	changes := make(map[string]time.Time)
	for _, row := range bindings {
		binding := row.Binding
		if ctx.Err() != nil || processed == securityInventoryPerPass {
			return securityInventoryPoll
		}
		s.cursor = &remote.SecurityInventoryCursor{Asset: binding.Scope.AssetID, Source: binding.Source, Instance: binding.Instance}
		if !platformSecurityInventoryBinding(binding.Source, binding.Instance) {
			continue
		}
		deadline, allowed := s.bindingDeadline(row, now)
		if !allowed {
			continue
		}
		eligible++
		changed := s.bindingChangedAt(binding, changes)
		due := s.due[binding]
		if now.Before(due.due) && !inventoryChangeDue(changed, due.observed, now) {
			continue
		}
		processed++
		due, err := s.processWithDeadline(ctx, row, now, changed, deadline)
		if errors.Is(err, securityinventory.ErrInventoryDisabled) {
			return s.deferPlan()
		}
		if err != nil && ctx.Err() == nil {
			s.log.Info(logger.KV("security inventory cycle deferred", "asset_id", binding.Scope.AssetID,
				"source", binding.Source, "generation", binding.Generation, "code", inventoryCycleError(err)))
		}
		s.due[binding] = due
	}
	s.cursor = next
	if s.managedSecret != "" && eligible == 0 && next == nil {
		return securityInventoryManagedIdle
	}
	return securityInventoryPoll
}

func (s *securityInventoryScheduler) deferPlan() time.Duration {
	s.cursor = nil
	if s.managedSecret != "" {
		return securityInventoryManagedIdle
	}
	return securityInventoryRetry
}

func (s *securityInventoryScheduler) bindingDeadline(row remote.SecurityInventoryBinding, now time.Time) (time.Time, bool) {
	if s.managedSecret == "" {
		return time.Time{}, true
	}
	return row.ManagedGrant.Deadline(row.Binding, s.managedSecret, now)
}

func (s *securityInventoryScheduler) processWithDeadline(ctx context.Context, row remote.SecurityInventoryBinding,
	now, changed, deadline time.Time) (inventorySchedule, error) {
	if deadline.IsZero() {
		return s.process(ctx, row, now, changed)
	}
	managedCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	if err := managedCtx.Err(); err != nil {
		return inventorySchedule{due: now.Add(securityInventoryRetry)}, err
	}
	return s.process(managedCtx, row, now, changed)
}
func (s *securityInventoryScheduler) process(ctx context.Context, row remote.SecurityInventoryBinding, now, changed time.Time) (inventorySchedule, error) {
	retry := inventorySchedule{due: now.Add(securityInventoryRetry)}
	store, err := openInventoryCheckpoint(s.dir, row)
	if err != nil {
		return retry, err
	}
	defer store.Close()
	timing, err := store.Timing(ctx)
	if err != nil {
		return retry, err
	}
	next := inventoryScheduleFor(timing, now)
	if !timing.Pending && next.due.After(now) && !inventoryChangeDue(changed, timing.LastObserved, now) {
		return next, nil
	}
	client := s.client(store.ClaimID())
	if err := client.ClaimBinding(ctx, row.Binding); err != nil {
		return retry, err
	}
	refresh := timing.LastAccepted.IsZero() || !now.Before(timing.LastAccepted.Add(securityInventoryRefresh))
	err = securityinventory.RunCycle(ctx, store, client, refresh, func(captureCtx context.Context) (securityinventory.Capture, error) {
		return s.captureBinding(captureCtx, row.Binding)
	})
	if errors.Is(err, securityinventory.ErrBaselineRequired) || errors.Is(err, securityinventory.ErrCaptureWindow) {
		return inventorySchedule{due: now}, err
	}
	if err != nil {
		return retry, err
	}
	timing, err = store.Timing(ctx)
	if err != nil {
		return retry, err
	}
	return inventoryScheduleFor(timing, now), nil
}

func (s *securityInventoryScheduler) captureBinding(ctx context.Context, binding securityinventory.Binding) (securityinventory.Capture, error) {
	start := time.Now()
	capture, err := s.capture(ctx, binding.Source, binding.Instance)
	if err == nil && s.log != nil && binding.Source == "rpm" && binding.Instance == "host" {
		s.log.Info(logger.KV("security inventory RPM read finished", "asset_id", binding.Scope.AssetID,
			"duration_ms", time.Since(start).Milliseconds(), "coverage", capture.Coverage, "reason", capture.Reason))
	}
	return capture, err
}

func (s *securityInventoryScheduler) bindingChangedAt(binding securityinventory.Binding, changes map[string]time.Time) time.Time {
	if s.changedAt == nil || binding.Instance != "host" {
		return time.Time{}
	}
	if changed, ok := changes[binding.Source]; ok {
		return changed
	}
	changed := s.changedAt(binding.Source, binding.Instance)
	changes[binding.Source] = changed
	return changed
}

func inventoryChangeDue(changed, observed, now time.Time) bool {
	debounced := now.Add(-securityInventoryDebounce)
	return !observed.IsZero() && changed.After(observed) && !changed.After(debounced)
}

func inventoryScheduleFor(timing securityinventorystate.Timing, now time.Time) inventorySchedule {
	return inventorySchedule{due: inventoryNextScan(timing, now), observed: timing.LastObserved}
}

func inventoryNextScan(timing securityinventorystate.Timing, now time.Time) time.Time {
	if timing.Pending || timing.LastObserved.IsZero() || timing.LastObserved.After(now.Add(5*time.Minute)) {
		return now
	}
	interval := securityInventoryScan
	if timing.RetryCaptureTimeout {
		interval = securityInventoryRetry
	}
	due := timing.LastObserved.Add(interval)
	refresh := timing.LastAccepted.Add(securityInventoryRefresh)
	if refresh.After(timing.LastObserved) && refresh.Before(due) {
		return refresh
	}
	return due
}

func openInventoryCheckpoint(dir string, row remote.SecurityInventoryBinding) (*securityinventorystate.Store, error) {
	if err := ensureInventoryCheckpointDirectory(dir); err != nil {
		return nil, err
	}
	key := row.Binding
	digest := sha256.Sum256([]byte(fmt.Sprintf("%d/%d/%d/%s/%s/%d", key.Scope.ClientID, key.Scope.AgentID,
		key.Scope.AssetID, key.Source, key.Instance, key.Generation)))
	path := filepath.Join(dir, hex.EncodeToString(digest[:])+".db")
	existing, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		if row.Claimed {
			return nil, securityinventory.ErrReconcile
		}
		return securityinventorystate.Create(path, key)
	}
	if err != nil || !existing.Mode().IsRegular() {
		return nil, securityinventory.ErrProducerState
	}
	return securityinventorystate.Open(path, key)
}

func inventoryCycleError(err error) string {
	switch {
	case errors.Is(err, securityinventory.ErrReconcile):
		return "generation_reconciliation"
	case errors.Is(err, securityinventory.ErrBaselineRequired):
		return "baseline_required"
	case errors.Is(err, securityinventory.ErrCaptureWindow):
		return "capture_window"
	default:
		return "inventory_cycle_unavailable"
	}
}
