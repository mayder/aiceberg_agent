package browserprobe

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/you/aiceberg_agent/internal/domain/entities"
	"github.com/you/aiceberg_agent/internal/platform/agentless"
)

func TestBrowserCollectorPreviewWireFixture(t *testing.T) {
	recipe := []byte(os.Getenv("AICEBERG_TEST_COLLECTOR_BROWSER_RECIPE"))
	if len(recipe) == 0 {
		t.Skip("cross-repository browser collector fixture required")
	}
	journey, err := Decode(recipe)
	if err != nil || journey.Address != "127.0.0.1" || len(journey.Steps) != 2 {
		t.Fatal("fixture requires a loopback navigation and assertion")
	}
	job := decodeBrowserFixtureJob(t, journey, recipe)
	dir := serviceFixtureDir(t)
	socket := filepath.Join(dir, "runner.sock")
	name := fmt.Sprintf("%d-%d-%d-%d.json", job.ClienteID, job.AtivoID, job.CheckID, job.Endpoint.ID)
	if err := os.WriteFile(filepath.Join(dir, name), recipe, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AICEBERG_BROWSER_RUNNER_SOCKET", socket)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	stopped := make(chan error, 1)
	chromium := chromiumFixture(t)
	go func() { stopped <- Serve(ctx, socket, dir, chromium, false) }()
	defer func() {
		cancel()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	}()
	waitForRunnerSocket(t, socket)
	receipt := agentless.RunJob(ctx, job)
	if receipt.Status != "ok" || receipt.MonitoringSamples != nil || !receipt.IsFinal ||
		receipt.Payload["collector_preview_sample_v1"] == nil {
		t.Fatalf("missing isolated browser receipt: %s", receipt.Code)
	}
	if err := json.NewEncoder(os.Stdout).Encode(receipt); err != nil {
		t.Fatal(err)
	}
}

func decodeBrowserFixtureJob(t *testing.T, journey Journey, recipe []byte) entities.AgentlessJob {
	t.Helper()
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, (64<<10)+1))
	if err != nil || len(raw) > 64<<10 {
		t.Fatalf("invalid browser fixture input: %v", err)
	}
	digest := sha256.Sum256(recipe)
	var job entities.AgentlessJob
	if json.Unmarshal(raw, &job) != nil || job.Tipo != "browser" || job.CollectorPreview == nil ||
		job.Endpoint == nil || job.Endpoint.Endereco != journey.Origin || job.Config["recipe_sha256"] != hex.EncodeToString(digest[:]) {
		t.Fatal("browser fixture job must match the approved loopback recipe")
	}
	return job
}
