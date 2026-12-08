package monitoring

import (
	"context"
	"errors"
	"time"

	"github.com/you/aiceberg_agent/internal/domain/monitoring/internal/scriptsandbox"
)

type ExtensionSandboxInput struct {
	Artifact    []byte `json:"artifact"`
	Input       []byte `json:"input"`
	CPUMS       int64  `json:"cpu_ms"`
	OutputBytes int64  `json:"output_bytes"`
}

func RunExtensionSandbox(ctx context.Context, request ExtensionSandboxInput) ([]byte, error) {
	if request.CPUMS < 1 || request.CPUMS > 30_000 || request.OutputBytes < 1 || request.OutputBytes > 64<<10 {
		return nil, scriptsandbox.ErrValueLimit
	}
	return scriptsandbox.RunExtension(ctx, request.Artifact, request.Input, time.Duration(request.CPUMS)*time.Millisecond, uint32(request.OutputBytes))
}

var ErrExtensionWorker = errors.New("monitoring_extension_worker_failed")

var extensionSandboxErrors = map[string]error{
	"invalid": scriptsandbox.ErrInvalid, "timeout": scriptsandbox.ErrTimeout,
	"busy": scriptsandbox.ErrBusy, "value_limit": scriptsandbox.ErrValueLimit, "trap": scriptsandbox.ErrTrap,
}

func ExtensionSandboxErrorCode(err error) string {
	for code, known := range extensionSandboxErrors {
		if errors.Is(err, known) {
			return code
		}
	}
	return "worker_failed"
}

func ExtensionSandboxError(code string) error {
	if err := extensionSandboxErrors[code]; err != nil {
		return err
	}
	return ErrExtensionWorker
}
