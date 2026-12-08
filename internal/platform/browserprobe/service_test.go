package browserprobe

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/data/remote"
	"github.com/you/aiceberg_agent/internal/domain/browserjourney"
	"github.com/you/aiceberg_agent/internal/domain/entities"
	"github.com/you/aiceberg_agent/internal/domain/monitoring"
	"github.com/you/aiceberg_agent/internal/platform/agentless"
)

func TestBrowserServiceRunsTheApprovedRecipeFromTheHub(t *testing.T) {
	chromium := chromiumFixture(t)
	var hits atomic.Int64
	var stall atomic.Bool
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			hits.Add(1)
			if stall.Load() {
				<-r.Context().Done()
				return
			}
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!doctype html><button data-testid="refresh"
onclick="document.querySelector('output').innerText='Reading updated'">Refresh</button>
<output data-testid="state">Pending</output>`))
		}
	}))
	defer app.Close()
	dir := serviceFixtureDir(t)
	profiles := filepath.Join(dir, "profiles")
	if err := os.Mkdir(profiles, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", profiles)
	t.Setenv("AICEBERG_BROWSER_JITLESS", "0")
	socket := filepath.Join(dir, "runner.sock")
	recipe := testRecipe(app.URL)
	digest := writeServiceFixture(t, dir, recipe)
	t.Setenv("AICEBERG_BROWSER_RUNNER_SOCKET", socket)

	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- Serve(ctx, socket, dir, chromium, true) }()
	t.Cleanup(func() {
		cancel()
		if err := <-stopped; err != nil {
			t.Errorf("runner shutdown: %v", err)
		}
		if _, err := os.Lstat(socket); !os.IsNotExist(err) {
			t.Errorf("runner socket was not removed: %v", err)
		}
	})
	waitForRunnerSocket(t, socket)
	verifyRunnerAdvertisedWithoutNavigation(t, &hits)

	job := entities.AgentlessJob{
		Tipo: "browser", ClienteID: 3, AtivoID: 42, CheckID: 90, BaseIntervalSec: 60,
		Endpoint: &entities.AgentlessEndpoint{Tipo: "url", ID: 12, Endereco: app.URL},
		Config: entities.AgentlessConfig{"recipe_sha256": digest, "metrics": []any{
			map[string]any{"id": "steps", "preset": "steps_completed"},
			map[string]any{"id": "duration", "preset": "duration_ms"},
		}},
		ProbePolicy: &monitoring.ProbePolicy{Contract: monitoring.ProbePolicyContract, BudgetMS: 12000, FreshnessSec: 180},
	}
	observation := agentless.RunJob(context.Background(), job)
	if observation.Status != "ok" || observation.ProbeReport == nil || observation.ProbeReport.Protocol != "browser" ||
		observation.MonitoringSamples == nil || len(observation.MonitoringSamples.Samples) != 2 {
		t.Fatalf("HUB did not receive the real browser result: %s", observation.Code)
	}
	steps, duration := observation.MonitoringSamples.Samples[0], observation.MonitoringSamples.Samples[1]
	if steps.Value == nil || *steps.Value != 3 || duration.Value == nil || *duration.Value <= 0 || duration.Unit != "milliseconds" {
		t.Fatalf("unexpected browser series: %+v %+v", steps, duration)
	}

	job.ClienteID++
	if got := agentless.RunJob(context.Background(), job); got.Code != "browser_not_allowed" {
		t.Fatalf("foreign scope reached the browser: %s", got.Code)
	}
	job.ClienteID--
	job.Config["recipe_sha256"] = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if got := agentless.RunJob(context.Background(), job); got.Code != "browser_not_allowed" {
		t.Fatalf("unreviewed recipe reached the browser: %s", got.Code)
	}
	if hits.Load() != 1 {
		t.Fatalf("unexpected re-execution of fixture: %d hits", hits.Load())
	}

	storedSteps := recipe.Steps
	recipe.Steps = []Step{storedSteps[0], {Action: "expect_text", TestID: "state", Text: "Pending"}}
	job.Config["recipe_sha256"] = writeServiceFixture(t, dir, recipe)
	readOnly := agentless.RunJob(t.Context(), job)
	if readOnly.Status != "ok" || readOnly.MonitoringSamples == nil || len(readOnly.MonitoringSamples.Samples) != 2 ||
		readOnly.MonitoringSamples.Samples[0].Value == nil || *readOnly.MonitoringSamples.Samples[0].Value != 2 {
		t.Fatalf("HUB did not accept the navigation and assertion receipt: %s", readOnly.Code)
	}
	verifyReadOnlyBrowserPreview(t, dir, job, recipe, storedSteps, readOnly.MonitoringSamples.Samples[0], &hits)

	stall.Store(true)
	recipe.Steps = storedSteps
	recipe.BudgetMS = 2500
	job.Config["recipe_sha256"] = writeServiceFixture(t, dir, recipe)
	beforeTimeout := hits.Load()
	timeout := agentless.RunJob(context.Background(), job)
	if timeout.Code != "browser_timeout" || timeout.ProbeReport == nil ||
		timeout.ProbeReport.Outcome != "timeout" || timeout.ProbeReport.Reason != "budget" || hits.Load() != beforeTimeout+1 {
		t.Fatalf("active navigation did not reach the runner budget: code=%s, hits=%d", timeout.Code, hits.Load()-beforeTimeout)
	}
	profileRoot := profiles
	if runtime.GOOS == "linux" {
		profileRoot = dir
	}
	if remaining, err := filepath.Glob(filepath.Join(profileRoot, "aiceberg-browser-probe-*")); err != nil || len(remaining) != 0 {
		t.Fatalf("runner left a Chromium profile after timeout: count=%d, err=%v", len(remaining), err)
	}
	stall.Store(false)
	recipe.BudgetMS = 12000
	job.Config["recipe_sha256"] = writeServiceFixture(t, dir, recipe)
	if got := agentless.RunJob(t.Context(), job); got.Status != "ok" || hits.Load() != beforeTimeout+2 {
		t.Fatalf("runner did not accept the next job after timeout: %s", got.Code)
	}
}

func verifyReadOnlyBrowserPreview(t *testing.T, dir string, job entities.AgentlessJob, recipe Journey,
	clickRecipe []Step, selected monitoring.Sample, hits *atomic.Int64,
) {
	t.Helper()
	job.CommandID, job.CorrelationID = "agentless-check-browser-preview", "agentless-check-browser-preview"
	job.CollectorPreview = &entities.CollectorPreviewRequest{ItemKey: selected.ItemKey, Unit: selected.Unit}
	preview := agentless.RunJob(t.Context(), job)
	raw, err := json.Marshal(preview.Payload["collector_preview_sample_v1"])
	var sample struct {
		ItemKey string  `json:"item_key"`
		Value   float64 `json:"value"`
	}
	if err != nil || json.Unmarshal(raw, &sample) != nil || sample.ItemKey != selected.ItemKey || sample.Value != 2 ||
		preview.Status != "ok" || preview.MonitoringSamples != nil || preview.Payload["diagnostic_probe"] != true {
		t.Fatalf("invalid browser preview: %s, %s", preview.Code, raw)
	}
	before := hits.Load()
	recipe.Steps = clickRecipe
	job.Config["recipe_sha256"] = writeServiceFixture(t, dir, recipe)
	preview = agentless.RunJob(t.Context(), job)
	if preview.Code != "browser_not_allowed" || hits.Load() != before {
		t.Fatalf("browser preview dispatched an interactive recipe: %s", preview.Code)
	}
}

func TestBrowserServiceRefusesUnapprovedOriginAndBackpressureKeepsScope(t *testing.T) {
	const origin = "http://127.0.0.1:8080"
	dir := serviceFixtureDir(t)
	recipe := testRecipe(origin)
	digest := writeServiceFixture(t, dir, recipe)
	runner := service{recipes: dir, slot: make(chan struct{}, 1), run: func(context.Context, Journey) Receipt {
		t.Fatal("unapproved or busy probe reached browser execution")
		return Receipt{}
	}}
	request := browserjourney.Request{
		Contract: browserjourney.RunContract, Scope: recipe.scope(), Origin: "http://127.0.0.1:8081", Digest: digest, BudgetMS: 10000,
	}
	if got := runner.handle(context.Background(), request); got.Outcome != "not_allowed" || !got.Matches(request) {
		t.Fatalf("unexpected origin decision: %+v", got)
	}
	request.Origin = origin
	runner.slot <- struct{}{}
	if got := runner.handle(context.Background(), request); got.Outcome != "busy" || !got.Matches(request) {
		t.Fatalf("unexpected backpressure receipt: %+v", got)
	}
}

func verifyRunnerAdvertisedWithoutNavigation(t *testing.T, hits *atomic.Int64) {
	t.Helper()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("browser_probe_capability"); got != "browser-probe-v1" {
			t.Errorf("running sidecar capability = %q", got)
		}
		_, _ = w.Write([]byte(`{"status":"ok","count":0,"jobs":[]}`))
	}))
	defer api.Close()
	client := remote.NewAgentlessHubClient(config.Config{
		APIBaseURL: api.URL, Agent: config.AgentCfg{Token: "fixture-token"}, AgentClientID: 3, AgentID: 42,
	})
	if _, err := client.FetchJobs(t.Context(), 1, true, 60); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 0 {
		t.Fatal("readiness probe unexpectedly navigated to the monitored page")
	}
}

func serviceFixtureDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ab-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	canonical, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return canonical
}

func writeServiceFixture(t *testing.T, dir string, journey Journey) string {
	t.Helper()
	raw, err := json.Marshal(journey)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "3-42-90-12.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func waitForRunnerSocket(t *testing.T, socket string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		info, err := os.Lstat(socket)
		if err == nil && info.Mode()&os.ModeSocket != 0 && info.Mode().Perm() == 0o660 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("runner socket was not ready")
}
