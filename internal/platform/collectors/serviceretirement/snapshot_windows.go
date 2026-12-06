package serviceretirement

import (
	"context"
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	windowsServicePageSize      = 64 * 1024
	windowsServiceSnapshotLimit = 4096
)

// WindowsServiceSnapshot reports SCM service names and language-independent states.
func WindowsServiceSnapshot(ctx context.Context) (map[string]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	handle, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT|windows.SC_MANAGER_ENUMERATE_SERVICE)
	if err != nil {
		return nil, err
	}
	defer func() { _ = windows.CloseServiceHandle(handle) }()
	return readWindowsServiceSnapshot(ctx, handle)
}

func readWindowsServiceSnapshot(ctx context.Context, handle windows.Handle) (map[string]string, error) {
	buf := make([]byte, windowsServicePageSize)
	services := make(map[string]string)
	var resume uint32
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		previousResume := resume
		var needed, count uint32
		err := windows.EnumServicesStatusEx(handle, windows.SC_ENUM_PROCESS_INFO, windows.SERVICE_WIN32,
			windows.SERVICE_STATE_ALL, &buf[0], uint32(len(buf)), &needed, &count, &resume, nil)
		if err != nil && !errors.Is(err, windows.ERROR_MORE_DATA) {
			return nil, err
		}
		if err != nil && (count == 0 || resume == 0 || resume == previousResume) {
			return nil, errors.New("service enumeration did not advance in SCM")
		}
		if uintptr(count) > uintptr(len(buf))/unsafe.Sizeof(windows.ENUM_SERVICE_STATUS_PROCESS{}) ||
			int(count)+len(services) > windowsServiceSnapshotLimit {
			return nil, errors.New("service enumeration exceeds the SCM limit")
		}
		entries := unsafe.Slice((*windows.ENUM_SERVICE_STATUS_PROCESS)(unsafe.Pointer(&buf[0])), int(count))
		for _, entry := range entries {
			name := windows.UTF16PtrToString(entry.ServiceName)
			if name == "" {
				return nil, errors.New("service enumeration returned an empty SCM service name")
			}
			if _, exists := services[name]; exists {
				return nil, errors.New("service enumeration returned a repeated SCM service name")
			}
			services[name] = windowsServiceStatus(entry.ServiceStatusProcess.CurrentState)
		}
		if err == nil {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return services, nil
		}
	}
}

func windowsServiceStatus(state uint32) string {
	switch state {
	case windows.SERVICE_STOPPED:
		return "STOPPED"
	case windows.SERVICE_START_PENDING:
		return "START_PENDING"
	case windows.SERVICE_STOP_PENDING:
		return "STOP_PENDING"
	case windows.SERVICE_RUNNING:
		return "RUNNING"
	case windows.SERVICE_CONTINUE_PENDING:
		return "CONTINUE_PENDING"
	case windows.SERVICE_PAUSE_PENDING:
		return "PAUSE_PENDING"
	case windows.SERVICE_PAUSED:
		return "PAUSED"
	default:
		return "UNKNOWN"
	}
}
