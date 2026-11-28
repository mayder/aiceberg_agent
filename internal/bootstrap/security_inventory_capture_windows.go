package app

import (
	"context"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
	"github.com/you/aiceberg_agent/internal/platform/collectors/packageinventory"
)

func platformSecurityInventoryChangedAt(_, _ string) time.Time {
	return time.Time{}
}

func platformSecurityInventoryBinding(source, instance string) bool {
	return instance == "host" && source == "windows_registry"
}

func platformSecurityInventoryCapture(ctx context.Context, _ config.Config, source, _ string) (securityinventory.Capture, error) {
	return packageinventory.CaptureWindows(ctx, source, true)
}
