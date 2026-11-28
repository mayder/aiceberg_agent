package packageretirement

import (
	"context"
	"errors"
	"os"
	"os/exec"

	"github.com/you/aiceberg_agent/internal/domain/monitoring"
	"github.com/you/aiceberg_agent/internal/platform/collectors/packagequery"
)

func Run(ctx context.Context, client, asset int64, publish func(context.Context, []monitoring.DiscoveryEvent) error) error {
	if err := validatePackageRetirementScope(client, asset, publish); err != nil {
		return err
	}
	debian, debianErr := newDebianProbe()
	rpm, rpmErr := newRPMProbe(ctx)
	if debianErr != nil && rpmErr != nil {
		return errors.Join(debianErr, rpmErr)
	}
	return watchPackageProbes(ctx, client, asset, publish, []packageProbe{debian, rpm})
}

const packageOutputLimit = 2 * 1024 * 1024

func readPackageOutput(cmd *exec.Cmd) (string, error) {
	return packagequery.ReadOutput(cmd, packageOutputLimit)
}

func verifyPackageDatabase(status string, before os.FileInfo) error {
	return packagequery.VerifyDatabase(status, before)
}
