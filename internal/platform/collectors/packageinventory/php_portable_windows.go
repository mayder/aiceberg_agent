package packageinventory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
	"golang.org/x/sys/windows"
)

// CaptureWindowsPortablePHP observes only PHP engine DLLs explicitly listed
// in the local Windows configuration and never loads or executes them.
func CaptureWindowsPortablePHP(ctx context.Context) (securityinventory.Capture, error) {
	capture := securityinventory.Capture{
		Surface: securityinventory.Surface{Source: "php_runtime", Instance: phpPortableInstance, OS: "windows",
			OSRelease: "unknown", Architecture: "unknown"},
		CapturedAt: time.Now().UTC().Truncate(time.Second), Coverage: "unavailable",
	}
	if err := ctx.Err(); err != nil {
		return securityinventory.Capture{}, err
	}
	if strings.TrimSpace(os.Getenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY")) != "true" {
		capture.Reason = "disabled_by_policy"
		return capture, nil
	}
	paths, err := portablePHPPaths(os.Getenv("AICEBERG_AGENT_WINDOWS_PORTABLE_PHP_PATHS"))
	if err != nil || len(paths) == 0 {
		capture.Reason = "disabled_by_policy"
		if err != nil {
			capture.Reason = portablePHPReason(err)
		}
		return capture, nil
	}
	release := windows.RtlGetVersion()
	capture.Surface.OSRelease = fmt.Sprintf("%d.%d.%d", release.MajorVersion, release.MinorVersion, release.BuildNumber)
	var process, native uint16
	if err := windows.IsWow64Process2(windows.CurrentProcess(), &process, &native); err == nil {
		if arch := portablePEArchitecture(native); arch != "" {
			capture.Surface.Architecture = arch
		}
	}
	return captureWindowsPortablePaths(ctx, capture, paths)
}

func captureWindowsPortablePaths(ctx context.Context, capture securityinventory.Capture, paths []portablePHPPath) (securityinventory.Capture, error) {
	queryCtx, cancel := context.WithTimeout(ctx, windowsInventoryBudget)
	defer cancel()
	var failed error
	remaining := int64(maxPortablePHPBytes)
	for _, path := range paths {
		if queryCtx.Err() != nil {
			break
		}
		item, err := observeLocalPortablePHP(queryCtx, path, &remaining)
		if err != nil {
			failed = errors.Join(failed, err)
		} else {
			capture.Items = append(capture.Items, item)
		}
	}
	if err := ctx.Err(); err != nil {
		return securityinventory.Capture{}, err
	}
	failed = errors.Join(failed, queryCtx.Err())
	switch {
	case failed == nil:
		capture.Coverage = "complete"
	case len(capture.Items) != 0:
		capture.Coverage = "partial"
		capture.Reason = portablePHPReason(failed)
	default:
		capture.Reason = portablePHPReason(failed)
	}
	return capture, nil
}

func portablePHPReason(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timed_out"
	case errors.Is(err, errTooManyRows):
		return "truncated"
	case errors.Is(err, os.ErrPermission):
		return "permission_denied"
	case errors.Is(err, os.ErrNotExist), errors.Is(err, errPortablePHPPath), errors.Is(err, errPortablePHPMetadata):
		return "unsupported"
	default:
		return "collector_error"
	}
}

func observeLocalPortablePHP(ctx context.Context, candidate portablePHPPath, remaining *int64) (securityinventory.Item, error) {
	root, err := windows.UTF16PtrFromString(candidate.path[:3])
	if err != nil || windows.GetDriveType(root) != windows.DRIVE_FIXED {
		return securityinventory.Item{}, errPortablePHPPath
	}
	components := strings.Split(candidate.path[3:], `\`)
	path := candidate.path[:2]
	for _, component := range components[:len(components)-1] {
		if err := ctx.Err(); err != nil {
			return securityinventory.Item{}, err
		}
		path += `\` + component
		dir, err := openWindowsPortablePath(path, true)
		if err != nil {
			return securityinventory.Item{}, err
		}
		defer windows.CloseHandle(dir)
	}
	handle, err := openWindowsPortablePath(candidate.path, false)
	if err != nil {
		return securityinventory.Item{}, err
	}
	file := os.NewFile(uintptr(handle), "portable PHP engine")
	defer file.Close()
	var final [2048]uint16
	length, err := windows.GetFinalPathNameByHandle(handle, &final[0], uint32(len(final)), 0)
	if err != nil || length == 0 || length >= uint32(len(final)) ||
		!strings.EqualFold(windows.UTF16ToString(final[:length]), `\\?\`+candidate.path) {
		return securityinventory.Item{}, errPortablePHPPath
	}
	info, err := file.Stat()
	if err != nil {
		return securityinventory.Item{}, err
	}
	if info.Size() > min(*remaining, maxPortablePHPSize) {
		return securityinventory.Item{}, errTooManyRows
	}
	*remaining -= info.Size()
	version, arch, err := observePortablePHPPE(ctx, file, info.Size(), candidate.major)
	if err != nil {
		return securityinventory.Item{}, err
	}
	digest := sha256.Sum256([]byte("windows_php_portable\x00" + strings.ToLower(candidate.path)))
	return securityinventory.Item{InstallationID: hex.EncodeToString(digest[:]), Operation: "present", Ecosystem: "php_runtime",
		NativeName: "php", NativeVersion: version, Architecture: arch}, nil
}

func openWindowsPortablePath(path string, directory bool) (windows.Handle, error) {
	pointer, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	access := uint32(windows.GENERIC_READ)
	flags := uint32(windows.FILE_FLAG_OPEN_REPARSE_POINT)
	if directory {
		access = windows.FILE_READ_ATTRIBUTES
		flags |= windows.FILE_FLAG_BACKUP_SEMANTICS
	}
	handle, err := windows.CreateFile(pointer, access, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, flags, 0)
	if err != nil {
		return 0, err
	}
	var info windows.ByHandleFileInformation
	err = windows.GetFileInformationByHandle(handle, &info)
	if err == nil && (info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 ||
		(info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != directory) {
		err = errPortablePHPPath
	}
	if err != nil {
		windows.CloseHandle(handle)
		return 0, err
	}
	return handle, nil
}
