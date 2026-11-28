//go:build !linux && !windows

package app

import (
	"context"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/common/logger"
)

func startSecurityInventory(context.Context, config.Config, logger.Logger) func() {
	return func() {}
}
