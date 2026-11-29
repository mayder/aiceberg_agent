package packageinventory

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
	"github.com/you/aiceberg_agent/internal/platform/collectors/containers"
)

// CaptureLinuxDocker uses the socket from local configuration after the scheduler claims the Docker surface.
func CaptureLinuxDocker(ctx context.Context, socket string) (securityinventory.Capture, error) {
	return captureLinuxContainer(ctx, "docker", timeBudget, func(queryCtx context.Context) ([]securityinventory.Item, string) {
		return containers.ObserveDockerInventory(queryCtx, socket)
	})
}

// CaptureLinuxDockerDPKG observes a separately authorized package database.
// Distribution and architecture are not inherited from the Docker host.
func CaptureLinuxDockerDPKG(ctx context.Context, socket, instance string) (securityinventory.Capture, error) {
	capture, err := captureLinuxContainer(ctx, instance, timeBudget, func(queryCtx context.Context) ([]securityinventory.Item, string) {
		id, ok := containers.DockerDPKGContainerID(instance)
		if !ok {
			return nil, "unsupported"
		}
		data, reason := containers.ObserveDockerDPKG(queryCtx, socket, id)
		return containerDPKGItems(queryCtx, data, reason)
	})
	return withoutHostDistribution(capture), err
}

// CaptureLinuxContainerdDPKG observes one authorized task from the local namespace.
func CaptureLinuxContainerdDPKG(ctx context.Context, cfg config.Config, instance string) (securityinventory.Capture, error) {
	capture, err := captureLinuxContainer(ctx, instance, timeBudget, func(queryCtx context.Context) ([]securityinventory.Item, string) {
		data, reason := containers.ObserveContainerdDPKG(queryCtx, cfg.ContainerCtrPath, cfg.ContainerContainerdSocket,
			cfg.ContainerContainerdNamespace, instance)
		return containerDPKGItems(queryCtx, data, reason)
	})
	return withoutHostDistribution(capture), err
}

func containerDPKGItems(ctx context.Context, data []byte, reason string) ([]securityinventory.Item, string) {
	if reason != "" {
		return nil, reason
	}
	result, err := parseContainerDPKG(data)
	if err != nil {
		return nil, coverageReason(ctx, err)
	}
	if result.partial {
		return result.items, "collector_error"
	}
	return result.items, ""
}

func withoutHostDistribution(capture securityinventory.Capture) securityinventory.Capture {
	capture.Surface.Distribution = ""
	capture.Surface.OSRelease = "unknown"
	capture.Surface.Architecture = "unknown"
	return capture
}

// CaptureLinuxContainerd requires agreement between the authorized binding and the local namespace.
func CaptureLinuxContainerd(ctx context.Context, cfg config.Config, instance string) (securityinventory.Capture, error) {
	return captureLinuxContainer(ctx, instance, timeBudget, func(queryCtx context.Context) ([]securityinventory.Item, string) {
		namespace, ok := containers.ContainerdInventoryNamespace(instance)
		if !ok {
			return nil, "unsupported"
		}
		if namespace != cfg.ContainerContainerdNamespace {
			return nil, "disabled_by_policy"
		}
		return containers.ObserveContainerdInventory(queryCtx, cfg.ContainerCtrPath, cfg.ContainerContainerdSocket, namespace)
	})
}

func captureLinuxContainer(ctx context.Context, instance string, budget time.Duration,
	observe func(context.Context) ([]securityinventory.Item, string)) (securityinventory.Capture, error) {
	if err := ctx.Err(); err != nil {
		return securityinventory.Capture{}, err
	}
	capture := linuxCapture("container_inventory", instance)
	if !containerSecurityInventoryEnabled() {
		capture.Reason = "disabled_by_policy"
		return capture, nil
	}
	queryCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	capture.Items, capture.Reason = observe(queryCtx)
	if err := ctx.Err(); err != nil {
		return securityinventory.Capture{}, err
	}
	if err := queryCtx.Err(); err != nil {
		capture.Reason = coverageReason(queryCtx, err)
	}
	switch {
	case capture.Reason == "":
		capture.Coverage = "complete"
	case len(capture.Items) != 0:
		capture.Coverage = "partial"
	}
	return capture, nil
}

func containerSecurityInventoryEnabled() bool {
	return strings.TrimSpace(os.Getenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY")) == "true" &&
		strings.TrimSpace(os.Getenv("AICEBERG_AGENT_CONTAINER_SECURITY_INVENTORY_ENABLED")) == "true"
}
