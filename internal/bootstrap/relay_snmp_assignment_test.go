package app

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	agentlessstore "github.com/you/aiceberg_agent/internal/data/local/agentless"
	"github.com/you/aiceberg_agent/internal/domain/entities"
)

func TestRelayAssignmentOutboxEvidenceSeparatesPendingAndFenced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "assignments.db")
	store, err := agentlessstore.NewBoltStore(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	now := time.Now()
	for _, item := range []entities.AgentlessObservation{
		{ID: "fenced-private", CreatedAt: now.Add(-10 * time.Minute)},
		{ID: "pending-private", CreatedAt: now.Add(-2 * time.Minute)},
		{ID: "newer-private", CreatedAt: now.Add(-time.Minute)},
	} {
		if err := store.Push(item); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.RetainFencedDelegatedSNMP("fenced-private"); err != nil {
		t.Fatal(err)
	}
	evidence := relayAssignmentOutboxEvidence(store)
	age, hasAge := evidence["oldest_pending_age_sec"].(int64)
	if evidence["available"] != true || evidence["pending_items"] != 2 || evidence["fenced_items"] != 1 ||
		!hasAge || age < 120 || age >= 600 || evidence["pending_byte_limit"] != int64(1<<20) {
		t.Fatalf("unexpected relay assignment evidence: %#v", evidence)
	}
	encoded, err := json.Marshal(evidence)
	if err != nil || strings.Contains(string(encoded), "private") || evidence["fenced_bytes"].(int64) <= 0 {
		t.Fatal("diagnostic exposed identifiers or omitted fenced usage")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if closed := relayAssignmentOutboxEvidence(store); closed["available"] != false {
		t.Fatal("closed outbox appeared healthy")
	}
}

func TestRelayAssignmentPollingBacksOffAndRecoversCadence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		last := time.Now()
		var intervals []time.Duration
		runRelayAssignmentPolling(ctx, func(context.Context) error {
			now := time.Now()
			intervals = append(intervals, now.Sub(last))
			last = now
			switch len(intervals) {
			case 1, 2, 3, 4:
				return errors.New("fixture delivery unavailable")
			case 6:
				return errors.New("fixture delivery unavailable after recovery")
			case 7:
				cancel()
			}
			return nil
		}, testBootstrapLogger{})
		bounds := [][2]int{{12, 15}, {15, 20}, {30, 35}, {45, 50}, {45, 50}, {15, 15}, {15, 20}}
		if len(intervals) != len(bounds) {
			t.Fatalf("got %d polling intervals, want %d", len(intervals), len(bounds))
		}
		for i, interval := range intervals {
			if interval < time.Duration(bounds[i][0])*time.Second || interval > time.Duration(bounds[i][1])*time.Second {
				t.Fatalf("interval %d=%v, expected [%d,%d]s", i, interval, bounds[i][0], bounds[i][1])
			}
		}
	})
}

func TestRelayAssignmentBootstrapUsesTheSameVerifiedRouteAsTheClient(t *testing.T) {
	t.Setenv("RELAY_SNMP_ASSIGNMENT_ENABLED", "true")
	t.Setenv("RELAY_SNMP_ASSIGNMENT_HUB_ID", "84")
	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)).Public().(ed25519.PublicKey)
	t.Setenv("RELAY_SNMP_ASSIGNMENT_PUBLIC_KEY", hex.EncodeToString(key))
	for _, tc := range []struct {
		name, mode, legacy, dedicated, api, hubReturn string
		insecure, enabled                             bool
	}{
		{name: "dedicated HTTPS with legacy HTTP", mode: "relay", legacy: "http://legacy.example", dedicated: "https://hub.example:9443", enabled: true},
		{name: "fallback to legacy HTTPS", mode: "relay", legacy: "https://legacy.example", enabled: true},
		{name: "dedicated HTTP never falls back", mode: "relay", legacy: "https://legacy.example", dedicated: "http://hub.example:9443"},
		{name: "userinfo rejected", mode: "relay", dedicated: "https://fixture@hub.example:9443"},
		{name: "certificate verification required", mode: "relay", dedicated: "https://hub.example:9443", insecure: true},
		{name: "HUB return uses API", mode: "hub", api: "https://api.example", hubReturn: "true", enabled: true},
		{name: "HUB return requires verified API", mode: "hub", api: "http://api.example", hubReturn: "true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("RELAY_SNMP_ASSIGNMENT_HUB_URL", tc.dedicated)
			t.Setenv("RELAY_SNMP_ASSIGNMENT_HUB_RETURN_ENABLED", tc.hubReturn)
			cfg := config.Config{
				AgentMode: tc.mode, AgentID: 424, AgentClientID: 2, HubURL: tc.legacy,
				APIBaseURL: tc.api, TLSInsecureSkip: tc.insecure,
				AgentlessOutboxPath: filepath.Join(t.TempDir(), "agentless"), AgentlessOutboxMaxMB: 1,
			}
			inspect, stop := startRelaySNMPAssignment(t.Context(), cfg, testBootstrapLogger{})
			if tc.enabled && (inspect == nil || inspect()["available"] != true) {
				t.Error("enabled assignment store is missing diagnostic evidence")
			}
			stop()
			_, err := os.Stat(cfg.AgentlessOutboxPath + ".relay-assignment")
			if tc.enabled && err != nil || !tc.enabled && !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected assignment outbox state: enabled=%t stat=%v", tc.enabled, err)
			}
		})
	}
}
