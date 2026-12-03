package packageinventory

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
	"github.com/you/aiceberg_agent/internal/platform/collectors/packagequery"
	"golang.org/x/sys/unix"
)

const (
	dpkgDir        = "/var/lib/dpkg"
	dpkgBinary     = "/usr/bin/dpkg-query"
	rpmBinary      = "/usr/bin/rpm"
	rpmLegacyDir   = "/var/lib/rpm"
	rpmSystemDir   = "/usr/lib/sysimage/rpm"
	rpmQueryFormat = `%{NAME}\t%{EPOCHNUM}\t%{VERSION}\t%{RELEASE}\t%{ARCH}\t%{VENDOR}\n`
	timeBudget     = 5 * time.Second
	hostRPMBudget  = 60 * time.Second
	rpmTimeBudget  = 15 * time.Second
	byteBudget     = 4 * 1024 * 1024
)

var errNonHostDPKG = errors.New("dpkg configuration points away from the host database")
var rpmDatabaseNames = [...]string{"rpmdb.sqlite", "Packages.db", "Packages"}

// CaptureLinux reads the host surface as a separate observation from metrics.
// The caller supplies signed policy authorization in addition to the local opt-in.
func CaptureLinux(ctx context.Context, source string, enabled bool) (securityinventory.Capture, error) {
	if source != "dpkg" && source != "rpm" && source != "php_runtime" {
		return securityinventory.Capture{}, errors.New("invalid Linux security inventory source")
	}
	capture := linuxCapture(source, "host")
	if !enabled || strings.TrimSpace(os.Getenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY")) != "true" {
		capture.Reason = "disabled_by_policy"
		return capture, nil
	}
	if source == "php_runtime" && os.Getenv("AICEBERG_AGENT_PHP_RUNTIME_SNAPSHOT") == "true" {
		return captureFromPHPRuntimeSnapshot(ctx, capture)
	}
	budget := timeBudget
	if source == "rpm" {
		// A cold host RPM database can spend much of the scan waiting on storage.
		budget = hostRPMBudget
	}
	queryCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	var result observation
	var partialReason string
	var err error
	switch source {
	case "dpkg":
		result, err = captureHostDPKG(queryCtx)
	case "rpm":
		result, err = captureRPM(queryCtx, rpmBinary)
	case "php_runtime":
		result, partialReason, err = capturePHPRuntime(queryCtx)
	}
	if ctx.Err() != nil {
		return securityinventory.Capture{}, ctx.Err()
	}
	if err != nil {
		capture.Reason = coverageReason(queryCtx, err)
		return capture, nil
	}
	return withLinuxObservation(capture, result, partialReason), nil
}

func withLinuxObservation(capture securityinventory.Capture, result observation, partialReason string) securityinventory.Capture {
	capture.Coverage, capture.Items = "complete", result.items
	if result.partial {
		capture.Coverage, capture.Reason = "partial", partialReason
		if capture.Reason == "" {
			capture.Reason = "collector_error"
		}
	}
	return capture
}

func linuxCapture(source, instance string) securityinventory.Capture {
	var host unix.Utsname
	architecture := "unknown"
	if unix.Uname(&host) == nil {
		architecture = unix.ByteSliceToString(host.Machine[:])
	}
	distro, release := osRelease()
	return securityinventory.Capture{
		Surface: securityinventory.Surface{Source: source, Instance: instance, OS: "linux",
			Distribution: distro, OSRelease: release, Architecture: architecture},
		CapturedAt: time.Now().UTC().Truncate(time.Second), Coverage: "unavailable",
	}
}

func osRelease() (string, string) {
	file, err := os.Open("/etc/os-release")
	if err != nil {
		return "", "unknown"
	}
	defer file.Close()
	distro, release := "", "unknown"
	scanner := bufio.NewScanner(io.LimitReader(file, 16*1024))
	for scanner.Scan() {
		key, value, _ := strings.Cut(scanner.Text(), "=")
		value = strings.Trim(value, `"'`)
		if len(value) > 64 || !packageName.MatchString(value) {
			continue
		}
		switch key {
		case "ID":
			distro = value
		case "VERSION_ID":
			release = value
		}
	}
	return distro, release
}

func coverageReason(ctx context.Context, err error) string {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "timed_out"
	case errors.Is(err, packagequery.ErrTooLarge), errors.Is(err, errTooManyRows):
		return "truncated"
	case errors.Is(err, os.ErrPermission):
		return "permission_denied"
	case errors.Is(err, os.ErrNotExist), errors.Is(err, errNonHostDPKG):
		return "unsupported"
	default:
		return "collector_error"
	}
}

func captureHostDPKG(ctx context.Context) (observation, error) {
	if dir := os.Getenv("DPKG_ADMINDIR"); dir != "" && filepath.Clean(dir) != dpkgDir {
		return observation{}, errNonHostDPKG
	}
	if root := os.Getenv("DPKG_ROOT"); root != "" && filepath.Clean(root) != "/" {
		return observation{}, errNonHostDPKG
	}
	return captureDPKG(ctx, dpkgBinary, dpkgDir)
}

func captureDPKG(ctx context.Context, binary, dir string) (observation, error) {
	query := packageCommand(ctx, binary, "--admindir="+dir, "--show",
		`--showformat=${Package}\t${Architecture}\t${Version}\t${db:Status-Status}\t${source:Package}\t${source:Version}\n`)
	output, err := verifiedOutput(query, filepath.Join(dir, "status"))
	if err != nil {
		return observation{}, err
	}
	return parseDPKG(output)
}

func captureRPM(ctx context.Context, binary string) (observation, error) {
	output, err := packagequery.ReadOutput(packageCommand(ctx, binary, "--eval", "%{_dbpath}"), 1024)
	if err != nil {
		return observation{}, err
	}
	dir := filepath.Clean(strings.TrimSpace(output))
	if dir != rpmLegacyDir && dir != rpmSystemDir {
		return observation{}, errors.New("unsupported host RPM database location")
	}
	for _, name := range rpmDatabaseNames {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			continue
		}
		query := packageCommand(ctx, binary, "--dbpath", dir, "-qa", "--qf", rpmQueryFormat)
		var sidecars []string
		if name == "rpmdb.sqlite" {
			sidecars = []string{path + "-wal", path + "-journal"}
		}
		output, err = verifiedOutput(query, path, sidecars...)
		if err != nil {
			return observation{}, err
		}
		return parseRPM(output)
	}
	return observation{}, os.ErrNotExist
}

func packageCommand(ctx context.Context, binary string, args ...string) *exec.Cmd {
	query := exec.CommandContext(ctx, binary, args...)
	query.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin", "HOME=/", "DPKG_PAGER=cat", "DPKG_COLORS=never"}
	return query
}

func verifiedOutput(query *exec.Cmd, database string, sidecars ...string) (string, error) {
	main, err := os.Stat(database)
	if err != nil {
		return "", err
	}
	if !main.Mode().IsRegular() || main.Size() == 0 {
		return "", errors.New("local package database unavailable")
	}
	paths := map[string]os.FileInfo{database: main}
	for _, path := range sidecars {
		stat, err := os.Stat(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		paths[path] = stat
	}
	output, err := packagequery.ReadOutput(query, byteBudget)
	if err != nil {
		return "", err
	}
	for path, before := range paths {
		if err := packagequery.VerifyDatabase(path, before); err != nil {
			return "", err
		}
	}
	return output, nil
}
