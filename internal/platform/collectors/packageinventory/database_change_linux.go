package packageinventory

import (
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// LinuxPackageDatabaseChangedAt is a local scheduling hint. Inventory still
// comes from the verified query after the authorized binding is claimed.
func LinuxPackageDatabaseChangedAt(source string) time.Time {
	switch source {
	case "dpkg":
		return newestPackageDatabaseChange(filepath.Join(dpkgDir, "status"))
	case "rpm":
		var newest time.Time
		for _, dir := range [...]string{rpmLegacyDir, rpmSystemDir} {
			for _, file := range rpmDatabaseNames {
				path := filepath.Join(dir, file)
				changed := newestPackageDatabaseChange(path)
				if file == "rpmdb.sqlite" {
					changed = newerPackageDatabaseChange(changed, newestPackageDatabaseChange(path+"-wal", path+"-journal"))
				}
				newest = newerPackageDatabaseChange(newest, changed)
			}
		}
		return newest
	default:
		return time.Time{}
	}
}

func newestPackageDatabaseChange(paths ...string) time.Time {
	var newest time.Time
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		newest = newerPackageDatabaseChange(newest, info.ModTime())
		if stat, ok := info.Sys().(*syscall.Stat_t); ok {
			newest = newerPackageDatabaseChange(newest, time.Unix(stat.Ctim.Unix()))
		}
	}
	return newest
}

func newerPackageDatabaseChange(current, candidate time.Time) time.Time {
	if candidate.After(current) {
		return candidate
	}
	return current
}
