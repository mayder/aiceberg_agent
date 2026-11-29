package app

import (
	"context"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
	"github.com/you/aiceberg_agent/internal/platform/collectors/packageinventory"
)

func platformManagedWindowsRegistryCapture(ctx context.Context) (securityinventory.Capture, error) {
	return packageinventory.CaptureManagedWindowsRegistry(ctx)
}

func platformSecurityInventoryChangedAt(_, _ string) time.Time {
	return time.Time{}
}

func platformSecurityInventoryBinding(source, instance string) bool {
	return (instance == "host" && source == "windows_registry") ||
		(instance == "windows-portable" && source == "php_runtime")
}

func platformSecurityInventoryCapture(ctx context.Context, _ config.Config, source, instance string) (securityinventory.Capture, error) {
	if source == "php_runtime" && instance == "windows-portable" {
		return packageinventory.CaptureWindowsPortablePHP(ctx)
	}
	return packageinventory.CaptureWindows(ctx, source, true)
}
