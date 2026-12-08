package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func AgentlessMySQLProfilesFile() string {
	path := strings.TrimSpace(os.Getenv("AICEBERG_MYSQL_PROBE_PROFILES_FILE"))
	if (runtime.GOOS != "linux" && runtime.GOOS != "darwin" && runtime.GOOS != "windows") || !filepath.IsAbs(path) {
		return ""
	}
	return path
}
