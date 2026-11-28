package app

import (
	"context"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
	"github.com/you/aiceberg_agent/internal/platform/collectors/containers"
	"github.com/you/aiceberg_agent/internal/platform/collectors/packageinventory"
)

func platformSecurityInventoryChangedAt(source, _ string) time.Time {
	return packageinventory.LinuxPackageDatabaseChangedAt(source)
}

func platformSecurityInventoryBinding(source, instance string) bool {
	if source == "container_inventory" {
		_, namespaced := containers.ContainerdInventoryNamespace(instance)
		return instance == "docker" || instance == "containerd" || namespaced
	}
	return instance == "host" && (source == "rpm" || source == "dpkg" || source == "php_runtime")
}

func platformSecurityInventoryCapture(ctx context.Context, cfg config.Config, source, instance string) (securityinventory.Capture, error) {
	switch {
	case source == "container_inventory" && instance == "docker":
		return packageinventory.CaptureLinuxDocker(ctx, cfg.ContainerDockerSocket)
	case source == "container_inventory":
		return packageinventory.CaptureLinuxContainerd(ctx, cfg, instance)
	default:
		return packageinventory.CaptureLinux(ctx, source, true)
	}
}
