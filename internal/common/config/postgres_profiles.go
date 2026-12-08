package config

import (
	"os"
	"path/filepath"
	"runtime"
)

// MaxSQLProbeProfileBytes is the file limit shared by PostgreSQL and MySQL.
const MaxSQLProbeProfileBytes = 512 << 10

// AgentlessPostgresProfilesFile is provisioned by the host operator, outside
// of remote agent configuration and the target cache.
func AgentlessPostgresProfilesFile() string {
	path := os.Getenv("AICEBERG_POSTGRES_PROFILES_FILE")
	if (runtime.GOOS == "linux" || runtime.GOOS == "darwin" || runtime.GOOS == "windows") && filepath.IsAbs(path) {
		return path
	}
	return ""
}
