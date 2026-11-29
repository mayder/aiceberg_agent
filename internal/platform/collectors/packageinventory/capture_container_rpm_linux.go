package packageinventory

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
	"github.com/you/aiceberg_agent/internal/platform/collectors/containers"
	"github.com/you/aiceberg_agent/internal/platform/collectors/packagequery"
)

// CaptureLinuxDockerRPM reads an independently authorized Docker package database.
func CaptureLinuxDockerRPM(ctx context.Context, socket, instance string) (securityinventory.Capture, error) {
	return captureLinuxContainerRPM(ctx, instance, func(queryCtx context.Context) (containers.ContainerRPMDatabase, string) {
		id, ok := containers.DockerRPMContainerID(instance)
		if !ok {
			return containers.ContainerRPMDatabase{}, "unsupported"
		}
		return containers.ObserveDockerRPM(queryCtx, socket, id)
	})
}

// CaptureLinuxContainerdRPM reads an independently authorized containerd task database.
func CaptureLinuxContainerdRPM(ctx context.Context, cfg config.Config, instance string) (securityinventory.Capture, error) {
	return captureLinuxContainerRPM(ctx, instance, func(queryCtx context.Context) (containers.ContainerRPMDatabase, string) {
		return containers.ObserveContainerdRPM(queryCtx, cfg.ContainerCtrPath, cfg.ContainerContainerdSocket,
			cfg.ContainerContainerdNamespace, instance)
	})
}

func captureLinuxContainerRPM(ctx context.Context, instance string,
	observe func(context.Context) (containers.ContainerRPMDatabase, string)) (securityinventory.Capture, error) {
	capture, err := captureLinuxContainer(ctx, instance, rpmTimeBudget, func(queryCtx context.Context) ([]securityinventory.Item, string) {
		if _, err := os.Stat(rpmBinary); err != nil {
			return nil, coverageReason(queryCtx, err)
		}
		db, reason := observe(queryCtx)
		return containerRPMItems(queryCtx, db, reason)
	})
	return withoutHostDistribution(capture), err
}

func containerRPMItems(ctx context.Context, db containers.ContainerRPMDatabase, reason string) ([]securityinventory.Item, string) {
	if reason != "" {
		return nil, reason
	}
	result, err := queryContainerRPM(ctx, rpmBinary, db)
	if err != nil {
		return nil, coverageReason(ctx, err)
	}
	if result.partial {
		return result.items, "collector_error"
	}
	return result.items, ""
}

func queryContainerRPM(ctx context.Context, binary string, db containers.ContainerRPMDatabase) (result observation, resultErr error) {
	if err := ctx.Err(); err != nil {
		return observation{}, err
	}
	dir, err := os.MkdirTemp("", "aiceberg-container-rpm-")
	if err != nil {
		return observation{}, err
	}
	defer func() { resultErr = errors.Join(resultErr, os.RemoveAll(dir)) }()
	path := filepath.Join(dir, "rpmdb.sqlite")
	if err := os.WriteFile(path, db.Main, 0600); err != nil {
		return observation{}, err
	}
	if len(db.WAL) != 0 {
		if err := os.WriteFile(path+"-wal", db.WAL, 0600); err != nil {
			return observation{}, err
		}
	}
	query := packageCommand(ctx, binary, "--noplugins", "--define", "_db_backend sqlite", "--dbpath", dir,
		"-qa", "--qf", rpmQueryFormat)
	output, err := packagequery.ReadOutput(query, byteBudget)
	if err != nil {
		return observation{}, err
	}
	if output == "" {
		return observation{}, errors.New("container RPM query returned no package rows")
	}
	return parseRPM(output)
}
