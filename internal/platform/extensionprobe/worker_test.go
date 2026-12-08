package extensionprobe

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/you/aiceberg_agent/internal/domain/monitoring"
)

func TestExtensionSandboxSubprocess(t *testing.T) {
	artifact, err := base64.StdEncoding.DecodeString("AGFzbQEAAAABBgFgAX8BfwMCAQAFBAEBAQEHFgIGbWVtb3J5AgAJdHJhbnNmb3JtAAAKBgEEACAACw==")
	if err != nil {
		t.Fatal(err)
	}
	input := []byte(`{"sample":43}`)
	request := monitoring.ExtensionSandboxInput{Artifact: artifact, Input: input, CPUMS: 100, OutputBytes: 64 << 10}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	spawn := func(ctx context.Context, mode string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], "-test.run=^TestExtensionWorkerFixture$", "--", mode)
	}
	t.Setenv("AICEBERG_EXTENSION_TEST_PARENT_SECRET", "fixture-private")
	if got, err := runWithCommand(ctx, request, spawn(ctx, "worker")); err != nil || string(got) != string(input) {
		t.Fatalf("worker output = %q, %v", got, err)
	}
	if got, err := runWithCommand(ctx, request, spawn(ctx, "crash")); len(got) != 0 || !errors.Is(err, monitoring.ErrExtensionWorker) {
		t.Fatalf("worker crash returned output = %q, %v", got, err)
	}
	if got, err := runWithCommand(ctx, request, spawn(ctx, "oversized")); len(got) != 0 || !errors.Is(err, monitoring.ErrExtensionWorker) {
		t.Fatalf("oversized worker output = %q, %v", got, err)
	}
	deadline, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stop()
	if got, err := runWithCommand(deadline, request, spawn(deadline, "stalled")); len(got) != 0 || !errors.Is(err, monitoring.ExtensionSandboxError("timeout")) {
		t.Fatalf("stalled worker output = %q, %v", got, err)
	}
	request.Artifact = []byte("invalid wasm")
	if got, err := runWithCommand(ctx, request, spawn(ctx, "worker")); len(got) != 0 || !errors.Is(err, monitoring.ExtensionSandboxError("invalid")) {
		t.Fatalf("invalid module output = %q, %v", got, err)
	}
}

func TestExtensionWorkerFixture(t *testing.T) {
	if len(os.Args) != 4 || os.Args[2] != "--" {
		return
	}
	if os.Getenv("AICEBERG_EXTENSION_TEST_PARENT_SECRET") != "" {
		os.Exit(2)
	}
	switch os.Args[3] {
	case "worker":
		os.Exit(Serve(context.Background(), os.Stdin, os.Stdout))
	case "crash":
		os.Exit(3)
	case "oversized":
		_, _ = fmt.Fprint(os.Stdout, strings.Repeat("x", maxReplyBytes+1))
		os.Exit(0)
	case "stalled":
		time.Sleep(10 * time.Second)
		os.Exit(0)
	}
}
