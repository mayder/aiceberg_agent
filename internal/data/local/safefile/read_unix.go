//go:build darwin || linux

package safefile

import (
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"syscall"
)

func readPrivateCredential(path string, limit int) ([]byte, error) {
	return readFile(path, limit, true)
}

func readFile(path string, limit int, private bool) ([]byte, error) {
	file, err := openReadFile(path)
	if err != nil {
		return nil, err
	}
	return readBounded(file, limit, private)
}

func openReadFile(path string) (*os.File, error) {
	parent, err := openDirectoryMode(filepath.Dir(path), false)
	if err != nil {
		return nil, err
	}
	defer unix.Close(parent)
	descriptor, err := unix.Openat(parent, filepath.Base(path), unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(descriptor), filepath.Base(path)), nil
}

// CheckPrivate verifies that a bounded owner-only file can be opened without reading it.
func CheckPrivate(path string, limit int) error {
	if !filepath.IsAbs(path) {
		return ErrInvalidFile
	}
	return checkPrivateCredential(systemPath(filepath.Clean(path)), limit)
}

func checkPrivateCredential(path string, limit int) error {
	file, err := openReadFile(path)
	if err != nil {
		return err
	}
	return checkBoundedFile(file, limit, true)
}

func privateFile(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid()) && info.Mode().Perm()&0o077 == 0
}
