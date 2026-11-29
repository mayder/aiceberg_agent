package app

import (
	"os"

	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
)

func ensureInventoryCheckpointDirectory(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return securityinventory.ErrProducerState
	}
	return nil
}
