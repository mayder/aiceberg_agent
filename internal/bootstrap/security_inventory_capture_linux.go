package app

import (
	"context"
	"errors"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
	"github.com/you/aiceberg_agent/internal/platform/collectors/containers"
	"github.com/you/aiceberg_agent/internal/platform/collectors/packageinventory"
)

func platformManagedWindowsRegistryCapture(context.Context) (securityinventory.Capture, error) {
	return securityinventory.Capture{}, errors.New("managed Windows registry inventory is unavailable on Linux")
}

func platformSecurityInventoryChangedAt(source, _ string) time.Time {
	return packageinventory.LinuxPackageDatabaseChangedAt(source)
}

func platformSecurityInventoryBinding(source, instance string) bool {
	if source == "container_inventory" {
		_, namespaced := containers.ContainerdInventoryNamespace(instance)
		_, dockerDPKG := containers.DockerDPKGContainerID(instance)
		_, dockerRPM := containers.DockerRPMContainerID(instance)
		return instance == "docker" || instance == "containerd" || namespaced || dockerDPKG ||
			dockerRPM || containers.IsContainerdDPKGInstance(instance) || containers.IsContainerdRPMInstance(instance)
	}
	if source == "php_runtime" && instance == "modules" {
		return true
	}
	return instance == "host" && (source == "rpm" || source == "dpkg" || source == "php_runtime")
}

func platformSecurityInventoryCapture(ctx context.Context, cfg config.Config, source, instance string) (securityinventory.Capture, error) {
	switch {
	case source == "container_inventory" && instance == "docker":
		return packageinventory.CaptureLinuxDocker(ctx, cfg.ContainerDockerSocket)
	case source == "container_inventory" && containers.IsContainerdDPKGInstance(instance):
		return packageinventory.CaptureLinuxContainerdDPKG(ctx, cfg, instance)
	case source == "container_inventory" && containers.IsContainerdRPMInstance(instance):
		return packageinventory.CaptureLinuxContainerdRPM(ctx, cfg, instance)
	case source == "container_inventory":
		if _, ok := containers.DockerDPKGContainerID(instance); ok {
			return packageinventory.CaptureLinuxDockerDPKG(ctx, cfg.ContainerDockerSocket, instance)
		}
		if _, ok := containers.DockerRPMContainerID(instance); ok {
			return packageinventory.CaptureLinuxDockerRPM(ctx, cfg.ContainerDockerSocket, instance)
		}
		return packageinventory.CaptureLinuxContainerd(ctx, cfg, instance)
	case source == "php_runtime" && instance == "modules":
		return packageinventory.CaptureLinuxPHPRuntimeModules(ctx)
	default:
		return packageinventory.CaptureLinux(ctx, source, true)
	}
}
