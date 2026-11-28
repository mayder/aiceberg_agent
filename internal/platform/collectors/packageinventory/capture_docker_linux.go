package packageinventory

import (
	"context"
	"os"
	"strings"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
	"github.com/you/aiceberg_agent/internal/platform/collectors/containers"
)

// CaptureLinuxDocker uses the socket from local configuration after the scheduler claims the Docker surface.
func CaptureLinuxDocker(ctx context.Context, socket string) (securityinventory.Capture, error) {
	return captureLinuxContainer(ctx, "docker", func(queryCtx context.Context) ([]securityinventory.Item, string) {
		return containers.ObserveDockerInventory(queryCtx, socket)
	})
}

// CaptureLinuxContainerd requires agreement between the authorized binding and the local namespace.
func CaptureLinuxContainerd(ctx context.Context, cfg config.Config, instance string) (securityinventory.Capture, error) {
	return captureLinuxContainer(ctx, instance, func(queryCtx context.Context) ([]securityinventory.Item, string) {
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

func captureLinuxContainer(ctx context.Context, instance string,
	observe func(context.Context) ([]securityinventory.Item, string)) (securityinventory.Capture, error) {
	if err := ctx.Err(); err != nil {
		return securityinventory.Capture{}, err
	}
	capture := linuxCapture("container_inventory", instance)
	if !containerSecurityInventoryEnabled() {
		capture.Reason = "disabled_by_policy"
		return capture, nil
	}
	queryCtx, cancel := context.WithTimeout(ctx, timeBudget)
	defer cancel()
	capture.Items, capture.Reason = observe(queryCtx)
	if err := ctx.Err(); err != nil {
		return securityinventory.Capture{}, err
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
