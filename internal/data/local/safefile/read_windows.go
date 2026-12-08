//go:build windows

package safefile

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func readFile(path string, limit int, private bool) ([]byte, error) {
	if private {
		return nil, ErrInvalidFile
	}
	file, err := openWindowsFile(path, false)
	if err != nil {
		return nil, err
	}
	return readBounded(file, limit, false)
}

func readPrivateCredential(path string, limit int) ([]byte, error) {
	file, err := openWindowsCredential(path)
	if err != nil {
		return nil, err
	}
	return readBounded(file, limit, false)
}

func checkPrivateCredential(path string, limit int) error {
	file, err := openWindowsCredential(path)
	if err != nil {
		return err
	}
	return checkBoundedFile(file, limit, false)
}

func openWindowsCredential(path string) (*os.File, error) {
	volume := filepath.VolumeName(path)
	if len(volume) != 2 || volume[1] != ':' || strings.ContainsRune(path[len(volume):], ':') {
		return nil, ErrInvalidFile
	}
	root, err := windows.UTF16PtrFromString(volume + string(filepath.Separator))
	if err != nil || windows.GetDriveType(root) != windows.DRIVE_FIXED {
		return nil, ErrInvalidFile
	}
	return openWindowsFile(path, true)
}

func openWindowsFile(path string, private bool) (*os.File, error) {
	pins, err := pinDirectoriesMode(filepath.Dir(path), false)
	if err != nil {
		return nil, err
	}
	defer func() {
		for _, pin := range pins {
			_ = windows.CloseHandle(pin)
		}
	}()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	access, share := uint32(windows.GENERIC_READ), uint32(windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE)
	if private {
		access |= windows.READ_CONTROL
		share = windows.FILE_SHARE_READ
	}
	handle, err := windows.CreateFile(name, access, share, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, err
	}
	var info windows.ByHandleFileInformation
	err = windows.GetFileInformationByHandle(handle, &info)
	if err != nil || info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		_ = windows.CloseHandle(handle)
		if err == nil {
			err = ErrInvalidFile
		}
		return nil, err
	}
	if private && (info.NumberOfLinks != 1 || !validPrivateCredentialACL(handle)) {
		_ = windows.CloseHandle(handle)
		return nil, ErrInvalidFile
	}
	return os.NewFile(uintptr(handle), filepath.Base(path)), nil
}

func privateFile(os.FileInfo) bool { return false }

// CheckPrivate applies the Unix owner-only policy and is unsupported on Windows.
func CheckPrivate(string, int) error { return ErrInvalidFile }
