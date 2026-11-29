package packageinventory

import (
	"context"
	"debug/pe"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	windowsInventoryKey    = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`
	windowsInventoryBudget = 5 * time.Second
)

type inventoryRegistryView struct {
	name string
	flag uint32
}

func CaptureWindows(ctx context.Context, source string, enabled bool) (securityinventory.Capture, error) {
	if source != "windows_registry" {
		return securityinventory.Capture{}, errors.New("invalid Windows security inventory source")
	}
	return captureWindowsRegistry(ctx, enabled && strings.TrimSpace(os.Getenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY")) == "true")
}

// CaptureManagedWindowsRegistry is for a live, verified managed inventory grant.
func CaptureManagedWindowsRegistry(ctx context.Context) (securityinventory.Capture, error) {
	return captureWindowsRegistry(ctx, true)
}

func captureWindowsRegistry(ctx context.Context, enabled bool) (securityinventory.Capture, error) {
	capture := securityinventory.Capture{
		Surface: securityinventory.Surface{Source: "windows_registry", Instance: "host", OS: "windows",
			OSRelease: "unknown", Architecture: "unknown"},
		CapturedAt: time.Now().UTC().Truncate(time.Second), Coverage: "unavailable",
	}
	if err := ctx.Err(); err != nil {
		return securityinventory.Capture{}, err
	}
	if !enabled {
		capture.Reason = "disabled_by_policy"
		return capture, nil
	}

	release := windows.RtlGetVersion()
	capture.Surface.OSRelease = fmt.Sprintf("%d.%d.%d", release.MajorVersion, release.MinorVersion, release.BuildNumber)
	var process, native uint16
	if err := windows.IsWow64Process2(windows.CurrentProcess(), &process, &native); err != nil {
		capture.Reason = windowsRegistryReason(err)
		return capture, nil
	}
	views := []inventoryRegistryView{{"64", registry.WOW64_64KEY}, {"32", registry.WOW64_32KEY}}
	switch native {
	case pe.IMAGE_FILE_MACHINE_I386:
		capture.Surface.Architecture = "386"
		views = []inventoryRegistryView{{"32", 0}}
	case pe.IMAGE_FILE_MACHINE_AMD64:
		capture.Surface.Architecture = "amd64"
	case pe.IMAGE_FILE_MACHINE_ARM64:
		capture.Surface.Architecture = "arm64"
		// The 32-bit view depends on the process architecture and does not span both ARM and x86.
		capture.Reason = "unsupported"
	default:
		capture.Reason = "unsupported"
		return capture, nil
	}

	queryCtx, cancel := context.WithTimeout(ctx, windowsInventoryBudget)
	defer cancel()
	items, err := scanInventoryRegistryViews(queryCtx, views, readInventoryRegistryView)
	capture.Items = items
	if err != nil {
		capture.Reason = windowsRegistryReason(err)
	}
	if err := ctx.Err(); err != nil {
		return securityinventory.Capture{}, err
	}
	if queryCtx.Err() != nil {
		capture.Reason = windowsRegistryReason(queryCtx.Err())
	}
	switch {
	case capture.Reason == "":
		capture.Coverage = "complete"
	case len(capture.Items) > 0:
		capture.Coverage = "partial"
	}
	return capture, nil
}

func windowsRegistryReason(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timed_out"
	case errors.Is(err, errRegistryInventoryLimit):
		return "truncated"
	case errors.Is(err, windows.ERROR_ACCESS_DENIED):
		return "permission_denied"
	case errors.Is(err, registry.ErrNotExist), errors.Is(err, windows.ERROR_PROC_NOT_FOUND):
		return "unsupported"
	default:
		return "collector_error"
	}
}

func readInventoryRegistryView(ctx context.Context, view inventoryRegistryView, remaining int) ([]securityinventory.Item, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	root, err := registry.OpenKey(registry.LOCAL_MACHINE, windowsInventoryKey, registry.READ|view.flag)
	if err != nil {
		return nil, 0, err
	}
	defer root.Close()
	before, err := root.Stat()
	if err != nil {
		return nil, 0, err
	}
	if before.SubKeyCount > uint32(remaining) {
		return nil, 0, errRegistryInventoryLimit
	}
	names, err := root.ReadSubKeyNames(remaining + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, min(len(names), remaining), err
	}
	if len(names) > remaining {
		return nil, remaining, errRegistryInventoryLimit
	}

	items := make([]securityinventory.Item, 0, len(names))
	var incomplete error
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, len(names), err
		}
		item, err := readInventoryRegistryEntry(root, view, name)
		if err != nil {
			incomplete = err
			continue
		}
		if item.InstallationID != "" {
			items = append(items, item)
		}
	}
	after, err := root.Stat()
	if err != nil {
		return nil, len(names), err
	}
	if uint32(len(names)) != after.SubKeyCount || !registryInventoryUnchanged(before, after) {
		return nil, len(names), errors.New("inventory registry view changed during capture")
	}
	return items, len(names), incomplete
}

func readInventoryRegistryEntry(root registry.Key, view inventoryRegistryView, name string) (securityinventory.Item, error) {
	empty := securityinventory.Item{}
	key, err := registry.OpenKey(root, name, registry.QUERY_VALUE|view.flag)
	if err != nil {
		return empty, err
	}
	defer key.Close()
	before, err := key.Stat()
	if err != nil {
		return empty, err
	}
	display, err := readInventoryRegistryString(key, "DisplayName")
	if err != nil {
		return empty, err
	}
	if strings.TrimSpace(display) == "" {
		return empty, checkInventoryRegistryEntry(key, before)
	}
	version, err := readInventoryRegistryString(key, "DisplayVersion")
	if err != nil {
		return empty, err
	}
	publisher, err := readInventoryRegistryString(key, "Publisher")
	if err != nil {
		return empty, err
	}
	if err := checkInventoryRegistryEntry(key, before); err != nil {
		return empty, err
	}
	item, ok := registryInstallation(view.name, name, display, version, publisher)
	if !ok {
		return empty, securityinventory.ErrInvalidItem
	}
	return item, nil
}

func checkInventoryRegistryEntry(key registry.Key, before *registry.KeyInfo) error {
	after, err := key.Stat()
	if err != nil {
		return err
	}
	if !registryInventoryUnchanged(before, after) {
		return errors.New("inventory registry entry changed during capture")
	}
	return nil
}

func registryInventoryUnchanged(before, after *registry.KeyInfo) bool {
	return before.SubKeyCount == after.SubKeyCount && before.ValueCount == after.ValueCount &&
		before.ModTime().Equal(after.ModTime())
}

func readInventoryRegistryString(key registry.Key, field string) (string, error) {
	// A label may have 255 supplementary characters, plus a terminator.
	var raw [1022]byte
	size, kind, err := key.GetValue(field, raw[:])
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if kind != registry.SZ || size < 0 || size > len(raw) {
		return "", securityinventory.ErrInvalidItem
	}
	return decodeInventoryRegistryString(raw[:size])
}
