package packageinventory

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
	"golang.org/x/sys/unix"
)

const (
	phpRuntimeSnapshotDir      = "/run/aiceberg-php-runtime"
	phpRuntimeSnapshotName     = "capture.json"
	phpModulesSnapshotName     = "modules.json"
	phpRuntimeSnapshotFormat   = "aiceberg-php-runtime.v1"
	maxPHPRuntimeSnapshotBytes = 1024 * 1024
	maxPHPRuntimeSnapshotAge   = 20 * time.Minute
)

var errPHPRuntimeSnapshot = errors.New("invalid or stale PHP runtime snapshot")

type phpRuntimeSnapshot struct {
	Format  string                    `json:"format"`
	Capture securityinventory.Capture `json:"capture"`
}

// WritePHPRuntimeSnapshot is used only by the opt-in local system service.
// Its output contains normalized observations without process or file paths.
func WritePHPRuntimeSnapshot(ctx context.Context) error {
	if os.Geteuid() != 0 {
		return os.ErrPermission
	}
	if err := checkSnapshotDirectory(phpRuntimeSnapshotDir, 0); err != nil {
		return err
	}
	queryCtx, cancel := context.WithTimeout(ctx, timeBudget)
	capture := linuxCapture("php_runtime", "host")
	observation, reason, err := capturePHPRuntime(queryCtx)
	if err != nil {
		capture.Reason = coverageReason(queryCtx, err)
	} else {
		capture = withLinuxObservation(capture, observation, reason)
	}
	cancel()
	if err := validatePHPRuntimeSnapshot(capture, capture.Surface, time.Now()); err != nil {
		return err
	}
	if err := writePHPRuntimeSnapshot(phpRuntimeSnapshotDir, capture); err != nil || !phpModulesEnabled() {
		return err
	}
	return writePHPModulesSnapshot(ctx)
}

func writePHPModulesSnapshot(ctx context.Context) error {
	capture := linuxCapture("php_runtime", phpModulesInstance)
	result, err := collectPHPModules(ctx, capture)
	if err != nil {
		return err
	}
	if err := validatePHPRuntimeSnapshot(result, capture.Surface, time.Now()); err != nil {
		return err
	}
	return writePHPRuntimeSnapshot(phpRuntimeSnapshotDir, result)
}

func phpSnapshotFilename(instance string) string {
	if instance == phpModulesInstance {
		return phpModulesSnapshotName
	}
	return phpRuntimeSnapshotName
}

func writePHPRuntimeSnapshot(dir string, capture securityinventory.Capture) error {
	data, err := json.Marshal(phpRuntimeSnapshot{Format: phpRuntimeSnapshotFormat, Capture: capture})
	if err != nil {
		return err
	}
	if len(data) > maxPHPRuntimeSnapshotBytes {
		return errTooManyRows
	}
	temp, err := os.CreateTemp(dir, ".capture-")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	if _, err := temp.Write(data); err != nil {
		return err
	}
	if err := temp.Chmod(0640); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), filepath.Join(dir, phpSnapshotFilename(capture.Surface.Instance)))
}

func captureFromPHPRuntimeSnapshot(ctx context.Context, unavailable securityinventory.Capture) (securityinventory.Capture, error) {
	if err := ctx.Err(); err != nil {
		return securityinventory.Capture{}, err
	}
	capture, err := readPHPRuntimeSnapshot(phpRuntimeSnapshotDir, 0, unavailable.Surface, time.Now())
	if ctx.Err() != nil {
		return securityinventory.Capture{}, ctx.Err()
	}
	if err != nil {
		unavailable.Reason = coverageReason(ctx, err)
		return unavailable, nil
	}
	return capture, nil
}

func checkSnapshotDirectory(dir string, owner uint32) error {
	var stat unix.Stat_t
	if err := unix.Lstat(dir, &stat); err != nil {
		return err
	}
	if stat.Uid != owner || stat.Mode != unix.S_IFDIR|0750 {
		return os.ErrPermission
	}
	return nil
}

func readPHPRuntimeSnapshot(dir string, owner uint32, surface securityinventory.Surface, now time.Time) (securityinventory.Capture, error) {
	empty := securityinventory.Capture{}
	if err := checkSnapshotDirectory(dir, owner); err != nil {
		return empty, err
	}
	name := phpSnapshotFilename(surface.Instance)
	fd, err := unix.Open(filepath.Join(dir, name), unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return empty, err
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return empty, err
	}
	if stat.Uid != owner || stat.Mode != unix.S_IFREG|0640 {
		return empty, os.ErrPermission
	}
	if stat.Size > maxPHPRuntimeSnapshotBytes {
		return empty, errTooManyRows
	}
	data, err := io.ReadAll(io.LimitReader(file, maxPHPRuntimeSnapshotBytes+1))
	if err != nil {
		return empty, err
	}
	if len(data) > maxPHPRuntimeSnapshotBytes {
		return empty, errTooManyRows
	}
	var snapshot phpRuntimeSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil || snapshot.Format != phpRuntimeSnapshotFormat {
		return empty, errPHPRuntimeSnapshot
	}
	if err := validatePHPRuntimeSnapshot(snapshot.Capture, surface, now); err != nil {
		return empty, err
	}
	return snapshot.Capture, nil
}

func validatePHPRuntimeSnapshot(capture securityinventory.Capture, surface securityinventory.Surface, now time.Time) error {
	if capture.Surface != surface || capture.CapturedAt.Before(now.Add(-maxPHPRuntimeSnapshotAge)) || capture.CapturedAt.After(now) {
		return errPHPRuntimeSnapshot
	}
	if capture.Surface.Instance == phpModulesInstance && len(capture.Items) > maxPHPModuleItems {
		return errTooManyRows
	}
	switch capture.Coverage {
	case "complete":
		if capture.Reason != "" {
			return errPHPRuntimeSnapshot
		}
	case "partial", "unavailable":
		if capture.Coverage == "unavailable" && len(capture.Items) != 0 {
			return errPHPRuntimeSnapshot
		}
		switch capture.Reason {
		case "collector_error", "permission_denied", "timed_out", "truncated", "unsupported":
		default:
			return errPHPRuntimeSnapshot
		}
	default:
		return errPHPRuntimeSnapshot
	}
	seen := make(map[string]bool, len(capture.Items))
	for _, item := range capture.Items {
		if !item.ValidForBaseline() || item.Ecosystem != "php_runtime" || item.SAPI == "" || seen[item.InstallationID] {
			return errPHPRuntimeSnapshot
		}
		if capture.Surface.Instance == phpModulesInstance && !validPHPModuleSnapshotItem(item) {
			return errPHPRuntimeSnapshot
		}
		seen[item.InstallationID] = true
	}
	return nil
}
