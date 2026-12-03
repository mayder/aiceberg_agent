package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/data/remote"
	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
	"github.com/you/aiceberg_agent/internal/platform/collectors/packageinventory"
)

func TestSecurityInventorySchedulerPersistsDebounceAndRefreshAcrossRestart(t *testing.T) {
	timing := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	fixture := newScheduledInventoryFixture(t, timing)
	scheduler := fixture.scheduler()
	scheduler.tick(t.Context(), timing)
	if fixture.captures != 1 || len(fixture.sent) != 1 || fixture.sent[0].Kind != "baseline" {
		t.Fatal("first authorized pass must capture and deliver a baseline")
	}
	fixture.now = timing.Add(securityInventoryScan)
	scheduler.tick(t.Context(), fixture.now)
	if fixture.captures != 2 || len(fixture.sent) != 1 {
		t.Fatal("unchanged presence during normal scan should not generate another upload")
	}
	fixture.now = fixture.now.Add(time.Minute)
	scheduler = fixture.scheduler()
	scheduler.tick(t.Context(), fixture.now)
	if fixture.captures != 2 {
		t.Fatal("restart should respect the persisted scan time")
	}
	fixture.now = timing.Add(securityInventoryRefresh)
	scheduler.tick(t.Context(), fixture.now)
	if fixture.captures != 3 || len(fixture.sent) != 2 || fixture.sent[1].Kind != "delta" ||
		len(fixture.sent[1].Items) != 0 || fixture.sent[1].BaseRevision != 1 {
		t.Fatal("freshness should update with an empty delta after the accepted baseline")
	}
}

func TestSecurityInventorySchedulerRetriesBeforeCapturingAndRefusesLostClaimedState(t *testing.T) {
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	fixture := newScheduledInventoryFixture(t, now)
	scheduler := fixture.scheduler()
	scheduler.changedAt = func(string, string) time.Time { return now.Add(time.Second) }
	fixture.fail = true
	scheduler.tick(t.Context(), now)
	if fixture.captures != 1 || len(fixture.sent) != 1 {
		t.Fatal("expected one outstanding collection after delivery error")
	}
	first := fixture.sent[0]
	fixture.fail = false
	fixture.now = now.Add(3 * time.Minute)
	scheduler.tick(t.Context(), fixture.now)
	if fixture.captures != 1 || len(fixture.sent) != 1 {
		t.Fatal("a local change must not bypass the delivery retry interval")
	}
	fixture.now = now.Add(securityInventoryRetry)
	fixture.scheduler().tick(t.Context(), fixture.now)
	if fixture.captures != 1 || len(fixture.sent) != 2 || fixture.sent[1].Header != first.Header ||
		fixture.sent[1].InventorySHA256 != first.InventorySHA256 {
		t.Fatal("a retry after restart must deliver the original capture")
	}
	fixture.dir = filepath.Join(t.TempDir(), "lost-state")
	fixture.scheduler().tick(t.Context(), fixture.now)
	if fixture.captures != 1 || len(fixture.sent) != 2 {
		t.Fatal("missing checkpoint for a server-claimed generation must stop capture")
	}
	entries, err := os.ReadDir(fixture.dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("lost claimant must not create replacement state: %v", err)
	}
}

func TestSecurityInventorySchedulerDebouncesLocalChangesAcrossRestart(t *testing.T) {
	start := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	fixture := newScheduledInventoryFixture(t, start)
	var changed time.Time
	buildScheduler := func() *securityInventoryScheduler {
		scheduler := fixture.scheduler()
		scheduler.changedAt = func(string, string) time.Time { return changed }
		capture := scheduler.capture
		scheduler.capture = func(ctx context.Context, source, instance string) (securityinventory.Capture, error) {
			observation, err := capture(ctx, source, instance)
			if !changed.IsZero() {
				observation.Items = []securityinventory.Item{{InstallationID: strings.Repeat("b", 64),
					Operation: "present", Ecosystem: "dpkg", NativeName: "fixture", NativeVersion: "1.0", Architecture: "arm64"}}
			}
			return observation, err
		}
		return scheduler
	}
	scheduler := buildScheduler()
	scheduler.tick(t.Context(), start)
	changed = start.Add(time.Minute)
	fixture.now = changed.Add(time.Minute)
	scheduler.tick(t.Context(), fixture.now)
	changed = fixture.now
	fixture.now = changed.Add(time.Minute)
	scheduler.tick(t.Context(), fixture.now)
	if fixture.captures != 1 {
		t.Fatal("changes during the debounce window started a new capture")
	}
	fixture.now = changed.Add(securityInventoryDebounce)
	buildScheduler().tick(t.Context(), fixture.now)
	if fixture.captures != 2 || len(fixture.sent) != 2 || fixture.sent[1].Kind != "delta" ||
		len(fixture.sent[1].Items) != 1 || fixture.sent[1].Items[0].NativeName != "fixture" {
		t.Fatal("expected one local-change delta after a quiet interval and restart")
	}
	fixture.now = fixture.now.Add(time.Minute)
	buildScheduler().tick(t.Context(), fixture.now)
	if fixture.captures != 2 {
		t.Fatal("the same change triggered again after the checkpoint was saved")
	}
}

func TestSecurityInventorySchedulerRequiresAuthorizedPlanAndBothLocalSwitches(t *testing.T) {
	t.Setenv("AICEBERG_AGENT_SECURITY_INVENTORY_ENABLED", "false")
	t.Setenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY", "true")
	if securityInventoryLocallyEnabled() {
		t.Fatal("legacy package flag alone is insufficient")
	}
	t.Setenv("AICEBERG_AGENT_SECURITY_INVENTORY_ENABLED", "true")
	t.Setenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY", "false")
	if securityInventoryLocallyEnabled() {
		t.Fatal("worker flag cannot override the local package opt-out")
	}
	t.Setenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY", "true")
	if !securityInventoryLocallyEnabled() {
		t.Fatal("both local flags should permit requesting the authorized plan")
	}
	fixture := newScheduledInventoryFixture(t, time.Now().UTC())
	fixture.disabled = true
	if delay := fixture.scheduler().tick(t.Context(), fixture.now); delay != securityInventoryRetry ||
		fixture.captures != 0 || len(fixture.sent) != 0 {
		t.Fatal("server-side opt-out must stop collection and transmission")
	}
	if _, err := os.Stat(fixture.dir); !os.IsNotExist(err) {
		t.Fatalf("server-side opt-out should not open storage: %v", err)
	}
}

func TestManagedInventorySchedulerStopsWithoutCurrentGrant(t *testing.T) {
	now := time.Now().UTC()
	fixture := newScheduledInventoryFixture(t, now)
	scheduler := fixture.scheduler()
	scheduler.managedSecret = "fixture-key"
	if delay := scheduler.tick(t.Context(), now); delay != securityInventoryManagedIdle {
		t.Fatalf("unsigned binding should leave the managed scheduler idle, got %s", delay)
	}
	row := remote.SecurityInventoryBinding{Binding: fixture.binding}
	_, err := scheduler.processWithDeadline(t.Context(), row, now, time.Time{}, now.Add(-time.Second))
	if err != context.DeadlineExceeded {
		t.Fatalf("an expired grant must stop the cycle, got %v", err)
	}
	if fixture.claimID != "" || fixture.captures != 0 || len(fixture.sent) != 0 {
		t.Fatal("missing or expired authorization must prevent claim, capture and delivery")
	}
	if _, err := os.Stat(fixture.dir); !os.IsNotExist(err) {
		t.Fatalf("the managed scheduler opened local state without authorization: %v", err)
	}
}

func TestSecurityInventorySchedulerStopsCurrentPlanWhenPolicyIsPaused(t *testing.T) {
	now := time.Now().UTC()
	fixture := newScheduledInventoryFixture(t, now)
	fixture.deliveryError = securityinventory.ErrInventoryDisabled
	scheduler := fixture.scheduler()
	other := fixture.binding
	other.Scope.AssetID++
	scheduler.fetch = func(context.Context, *remote.SecurityInventoryCursor) ([]remote.SecurityInventoryBinding, *remote.SecurityInventoryCursor, error) {
		return []remote.SecurityInventoryBinding{{Binding: fixture.binding}, {Binding: other}}, nil, nil
	}
	claims := 0
	client := scheduler.client
	scheduler.client = func(id string) inventoryBoundClient {
		claims++
		return client(id)
	}
	if delay := scheduler.tick(t.Context(), now); delay != securityInventoryRetry ||
		scheduler.cursor != nil || claims != 1 || fixture.captures != 1 || len(fixture.sent) != 1 {
		t.Fatal("paused policy must stop the remaining bindings immediately and reset the cursor")
	}

	fixture.deliveryError = nil
	fixture.now = now.Add(securityInventoryRetry)
	fixture.scheduler().tick(t.Context(), fixture.now)
	if fixture.captures != 1 || len(fixture.sent) != 2 || fixture.sent[0].Header != fixture.sent[1].Header ||
		fixture.sent[0].InventorySHA256 != fixture.sent[1].InventorySHA256 {
		t.Fatal("resuming the plan must reattempt the same persisted collection")
	}
}

func TestSecurityInventorySchedulerRetriesCaptureTimeoutOnceAcrossRestarts(t *testing.T) {
	start := time.Date(2026, 12, 2, 20, 0, 0, 0, time.UTC)
	fixture := newScheduledInventoryFixture(t, start)
	fixture.binding.Source = "rpm"
	for _, step := range []struct {
		elapsed  time.Duration
		timeout  bool
		captures int
	}{
		{0, false, 1},
		{time.Hour, true, 2},
		{time.Hour + 4*time.Minute, true, 2},
		{time.Hour + 5*time.Minute, true, 3},
		{time.Hour + 10*time.Minute, true, 3},
		{2*time.Hour + 5*time.Minute, false, 4},
		{3*time.Hour + 5*time.Minute, true, 5},
		{3*time.Hour + 10*time.Minute, false, 6},
	} {
		fixture.now = start.Add(step.elapsed)
		scheduler := fixture.scheduler()
		capture := scheduler.capture
		scheduler.capture = func(ctx context.Context, source, instance string) (securityinventory.Capture, error) {
			observation, err := capture(ctx, source, instance)
			if step.timeout {
				observation.Coverage, observation.Reason = "unavailable", "timed_out"
			}
			return observation, err
		}
		scheduler.tick(t.Context(), fixture.now)
		if fixture.captures != step.captures || len(fixture.sent) != step.captures {
			t.Fatalf("at %s: %d captures and %d sends, want %d", step.elapsed, fixture.captures, len(fixture.sent), step.captures)
		}
	}
	for _, index := range []int{1, 2, 4} {
		if fixture.sent[index].Reason != "timed_out" || fixture.sent[index].Coverage != "unavailable" {
			t.Fatalf("revision %d lost its timeout status", index+1)
		}
	}
	if last := fixture.sent[5]; last.Coverage != "complete" || last.Kind != "baseline" || last.Revision != 6 {
		t.Fatal("recovery must send a new complete baseline after the coverage-only receipt")
	}
}

func TestSecurityInventorySchedulerNativeDpkg(t *testing.T) {
	if os.Getenv("AICEBERG_SECURITY_INVENTORY_NATIVE_FIXTURE") != "dpkg" {
		t.Skip("requires disposable dpkg environment")
	}
	t.Setenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY", "true")
	fixture := newScheduledInventoryFixture(t, time.Now().UTC())
	scheduler := fixture.scheduler()
	scheduler.capture = func(ctx context.Context, source, _ string) (securityinventory.Capture, error) {
		if fixture.claimID == "" {
			t.Fatal("native package collection must follow authorization")
		}
		return packageinventory.CaptureLinux(ctx, source, true)
	}
	scheduler.tick(t.Context(), fixture.now)
	if len(fixture.sent) != 1 || fixture.sent[0].Coverage != "complete" || len(fixture.sent[0].Items) == 0 {
		t.Fatal("scheduled native capture must deliver a complete inventory")
	}
	t.Logf("scheduled dpkg collection delivered %d installations", len(fixture.sent[0].Items))
}

type scheduledInventoryFixture struct {
	dir           string
	now           time.Time
	binding       securityinventory.Binding
	claimID       string
	captures      int
	sent          []securityinventory.Page
	fail          bool
	disabled      bool
	deliveryError error
}

func newScheduledInventoryFixture(t *testing.T, now time.Time) *scheduledInventoryFixture {
	return &scheduledInventoryFixture{dir: filepath.Join(t.TempDir(), "inventory"), now: now,
		binding: securityinventory.Binding{Scope: securityinventory.Scope{ClientID: 3, AgentID: 7, AssetID: 9},
			Source: "dpkg", Instance: "host", Generation: 1}}
}

func (f *scheduledInventoryFixture) scheduler() *securityInventoryScheduler {
	return &securityInventoryScheduler{dir: f.dir, log: testBootstrapLogger{},
		fetch: func(context.Context, *remote.SecurityInventoryCursor) ([]remote.SecurityInventoryBinding, *remote.SecurityInventoryCursor, error) {
			if f.disabled {
				return nil, nil, securityinventory.ErrInventoryDisabled
			}
			return []remote.SecurityInventoryBinding{{Binding: f.binding, Claimed: f.claimID != ""}}, nil, nil
		},
		client: func(claimID string) inventoryBoundClient {
			return &scheduledInventoryClient{fixture: f, claimID: claimID}
		},
		capture: func(_ context.Context, source, instance string) (securityinventory.Capture, error) {
			// Establish the test ordering without depending on timing or a real host scan.
			if f.claimID == "" {
				return securityinventory.Capture{}, securityinventory.ErrReconcile
			}
			f.captures++
			return securityinventory.Capture{Surface: securityinventory.Surface{Source: source, Instance: instance, OS: "linux",
				OSRelease: "13", Architecture: "arm64"}, CapturedAt: f.now, Coverage: "complete"}, nil
		},
		due: make(map[securityinventory.Binding]inventorySchedule),
	}
}

type scheduledInventoryClient struct {
	fixture *scheduledInventoryFixture
	claimID string
}

func (c *scheduledInventoryClient) ClaimBinding(_ context.Context, binding securityinventory.Binding) error {
	f := c.fixture
	if c.claimID == "" || binding != f.binding || (f.claimID != "" && c.claimID != f.claimID) {
		return securityinventory.ErrReconcile
	}
	f.claimID = c.claimID
	return nil
}

func (c *scheduledInventoryClient) SendPage(_ context.Context, page securityinventory.Page) (securityinventory.Receipt, error) {
	c.fixture.sent = append(c.fixture.sent, page)
	if c.fixture.deliveryError != nil {
		return securityinventory.Receipt{}, c.fixture.deliveryError
	}
	if c.fixture.fail {
		return securityinventory.Receipt{}, securityinventory.ErrDeliveryUnavailable
	}
	if page.Coverage != "complete" {
		return securityinventory.Receipt{Status: "coverage_only"}, nil
	}
	return securityinventory.Receipt{Status: "apply"}, nil
}

func TestSecurityInventorySeparatesDockerAndHostBindings(t *testing.T) {
	if !platformSecurityInventoryBinding("container_inventory", "docker") ||
		!platformSecurityInventoryBinding("container_inventory", "containerd") ||
		!platformSecurityInventoryBinding("container_inventory", "containerd.k8s.io") ||
		platformSecurityInventoryBinding("container_inventory", "containerd.") ||
		platformSecurityInventoryBinding("container_inventory", "host") ||
		platformSecurityInventoryBinding("dpkg", "docker") ||
		!platformSecurityInventoryBinding("dpkg", "host") {
		t.Fatal("Docker and host inventory bindings are not separated")
	}
}

func TestSecurityInventorySchedulerReportsContainerdCoverage(t *testing.T) {
	t.Setenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY", "true")
	for _, tc := range []struct{ optIn, reason string }{
		{"true", "unsupported"}, {"false", "disabled_by_policy"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			t.Setenv("AICEBERG_AGENT_CONTAINER_SECURITY_INVENTORY_ENABLED", tc.optIn)
			fixture := newScheduledInventoryFixture(t, time.Now().UTC())
			fixture.binding.Source, fixture.binding.Instance = "container_inventory", "containerd"
			scheduler := fixture.scheduler()
			scheduler.capture = func(ctx context.Context, source, instance string) (securityinventory.Capture, error) {
				return platformSecurityInventoryCapture(ctx, config.Config{}, source, instance)
			}
			scheduler.tick(t.Context(), fixture.now)
			if fixture.claimID == "" || len(fixture.sent) != 1 {
				t.Fatal("the authorized containerd surface must report coverage")
			}
			page := fixture.sent[0]
			if page.Scope != fixture.binding.Scope || page.Surface.Source != fixture.binding.Source ||
				page.Surface.Instance != fixture.binding.Instance || page.Coverage != "unavailable" ||
				page.Reason != tc.reason || len(page.Items) != 0 {
				t.Fatalf("unexpected containerd coverage: %+v", page)
			}
		})
	}
}
