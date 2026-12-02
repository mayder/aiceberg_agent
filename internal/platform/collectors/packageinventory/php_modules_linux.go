package packageinventory

import (
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
	"golang.org/x/sys/unix"
)

const (
	phpModulesInstance = "modules"
	maxPHPMapsFile     = 512 << 10
	maxPHPMapsTotal    = 8 << 20
	maxPHPModuleFile   = 16 << 20
	maxPHPModulesRead  = 64 << 20
	maxPHPModuleItems  = 512
)

var (
	errPHPModuleChanged = errors.New("PHP shared module could not be attributed to its mapped file")
	phpExtensionPath    = regexp.MustCompile(`^/(?:usr/lib/php/[0-9]+|usr/lib(?:64)?/php/modules|usr/local/lib/php/extensions/(?:no-)?debug-(?:non-)?zts-[0-9]+|opt/(?:remi/php[0-9]+/root/usr/lib(?:64)?/php/modules|cpanel/ea-php[0-9]+/root/usr/lib(?:64)?/php/modules|plesk/php/[0-9]+\.[0-9]+/lib(?:64)?/php/modules))/([a-zA-Z0-9_][a-zA-Z0-9_-]{0,79})\.so$`)
	phpModuleName       = regexp.MustCompile(`^php-module-[a-zA-Z0-9_][a-zA-Z0-9_-]{0,79}$`)
	phpModuleSHA256     = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
)

type phpModuleMapping struct {
	path         string
	inode        uint64
	major, minor uint32
}

type phpModuleScan struct {
	mapsBudget int64
	fileBudget int64
	items      map[string]securityinventory.Item
	cache      map[phpModuleMapping]phpModuleContent
}

type phpModuleContent struct {
	stat              unix.Stat_t
	arch, fingerprint string
}

func CaptureLinuxPHPRuntimeModules(ctx context.Context) (securityinventory.Capture, error) {
	capture := linuxCapture("php_runtime", phpModulesInstance)
	if strings.TrimSpace(os.Getenv("AICEBERG_AGENT_ENABLE_PACKAGE_INVENTORY")) != "true" || !phpModulesEnabled() {
		capture.Reason = "disabled_by_policy"
		return capture, nil
	}
	if os.Getenv("AICEBERG_AGENT_PHP_RUNTIME_SNAPSHOT") == "true" {
		return captureFromPHPRuntimeSnapshot(ctx, capture)
	}
	return collectPHPModules(ctx, capture)
}

func phpModulesEnabled() bool {
	return strings.TrimSpace(os.Getenv("AICEBERG_AGENT_ENABLE_PHP_MODULE_INVENTORY")) == "true"
}

func collectPHPModules(ctx context.Context, capture securityinventory.Capture) (securityinventory.Capture, error) {
	queryCtx, cancel := context.WithTimeout(ctx, timeBudget)
	defer cancel()
	result, reason, err := capturePHPRuntimeModules(queryCtx)
	if ctx.Err() != nil {
		return securityinventory.Capture{}, ctx.Err()
	}
	if err != nil {
		capture.Reason = coverageReason(queryCtx, err)
		return capture, nil
	}
	return withLinuxObservation(capture, result, reason), nil
}

func capturePHPRuntimeModules(ctx context.Context) (observation, string, error) {
	hostRoot, err := os.Stat("/")
	if err != nil {
		return observation{}, "", err
	}
	proc, err := os.Open("/proc")
	if err != nil {
		return observation{}, "", err
	}
	defer proc.Close()
	pids, err := proc.Readdirnames(maxProcEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return observation{}, "", err
	}
	if len(pids) > maxProcEntries {
		return observation{}, "", errTooManyRows
	}
	scan := phpModuleScan{mapsBudget: maxPHPMapsTotal, fileBudget: maxPHPModulesRead,
		items: make(map[string]securityinventory.Item), cache: make(map[phpModuleMapping]phpModuleContent)}
	reason := ""
	for _, pid := range pids {
		if ctx.Err() != nil {
			return observation{}, "", ctx.Err()
		}
		if pid == "" || strings.Trim(pid, "0123456789") != "" {
			continue
		}
		err := scan.observePHPMappings(ctx, filepath.Join("/proc", pid), hostRoot)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			if errors.Is(err, errTooManyRows) {
				reason = "truncated"
				break
			}
			if reason == "" || reason == "collector_error" {
				reason = coverageReason(ctx, err)
			}
		}
	}
	result := observation{partial: reason != "", items: make([]securityinventory.Item, 0, len(scan.items))}
	for _, item := range scan.items {
		result.items = append(result.items, item)
	}
	return result, reason, ctx.Err()
}

func (s *phpModuleScan) observePHPMappings(ctx context.Context, pidDir string, hostRoot os.FileInfo) error {
	pidFD, err := unix.Open(pidDir, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(pidFD)
	process := "/proc/self/fd/" + strconv.Itoa(pidFD)
	executable := filepath.Join(process, "exe")
	path, err := os.Readlink(executable)
	if err != nil {
		return err
	}
	path = strings.TrimSuffix(path, " (deleted)")
	_, sapi := phpRuntimeName(filepath.Base(path))
	if sapi == "" || !filepath.IsAbs(path) {
		return nil
	}
	root, err := os.Stat(filepath.Join(process, "root"))
	if err != nil || !os.SameFile(hostRoot, root) {
		return err
	}
	before, err := os.Stat(executable)
	if err != nil {
		return err
	}
	if !matchesHostPHPExecutable(path, before) {
		return errPHPModuleChanged
	}
	maps, err := s.readProcessMaps(ctx, process)
	if err != nil {
		return err
	}
	current, err := os.Stat(executable)
	if err != nil || !os.SameFile(current, before) {
		return errPHPModuleChanged
	}
	root, err = os.Stat(filepath.Join(process, "root"))
	if err != nil || !os.SameFile(hostRoot, root) {
		return errPHPModuleChanged
	}
	return s.observeModuleFiles(ctx, sapi, maps)
}

func (s *phpModuleScan) readProcessMaps(ctx context.Context, process string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file, err := os.Open(filepath.Join(process, "maps"))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	limit := min(s.mapsBudget, maxPHPMapsFile)
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errTooManyRows
	}
	s.mapsBudget -= int64(len(data))
	return data, nil
}

func (s *phpModuleScan) observeModuleFiles(ctx context.Context, sapi string, maps []byte) error {
	var incomplete error
	seen := make(map[phpModuleMapping]bool)
	for line := range strings.SplitSeq(string(maps), "\n") {
		if err := ctx.Err(); err != nil {
			return err
		}
		module, name, err := parsePHPModuleMapping(line)
		if err != nil {
			incomplete = err
			continue
		}
		if name == "" || seen[module] {
			continue
		}
		seen[module] = true
		content, err := s.readModuleContent(ctx, module)
		if errors.Is(err, errTooManyRows) {
			return err
		}
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				err = errPHPModuleChanged
			}
			incomplete = err
			continue
		}
		hash := sha256.Sum256([]byte("php_runtime_module\x00" + sapi + "\x00" + module.path))
		id := hex.EncodeToString(hash[:])
		previous, exists := s.items[id]
		if !exists && len(s.items) >= maxPHPModuleItems {
			return errTooManyRows
		}
		if exists && previous.NativeVersion != content.fingerprint {
			incomplete = errPHPModuleChanged
			continue
		}
		s.items[id] = securityinventory.Item{InstallationID: id, Operation: "present", Ecosystem: "php_runtime",
			NativeName: "php-module-" + name, NativeVersion: content.fingerprint, Architecture: content.arch, SAPI: sapi}
	}
	return incomplete
}

func parsePHPModuleMapping(line string) (phpModuleMapping, string, error) {
	fields := strings.Fields(line)
	if len(fields) < 6 || !strings.Contains(fields[1], "x") {
		return phpModuleMapping{}, "", nil
	}
	path := fields[5]
	match := phpExtensionPath.FindStringSubmatch(path)
	if len(match) != 2 {
		return phpModuleMapping{}, "", nil
	}
	majorText, minorText, _ := strings.Cut(fields[3], ":")
	major, errMajor := strconv.ParseUint(majorText, 16, 32)
	minor, errMinor := strconv.ParseUint(minorText, 16, 32)
	inode, errInode := strconv.ParseUint(fields[4], 10, 64)
	if len(fields) != 6 || errMajor != nil || errMinor != nil || errInode != nil || inode == 0 {
		return phpModuleMapping{}, "", errPHPModuleChanged
	}
	return phpModuleMapping{path: path, inode: inode, major: uint32(major), minor: uint32(minor)}, match[1], nil
}

func (s *phpModuleScan) readModuleContent(ctx context.Context, module phpModuleMapping) (phpModuleContent, error) {
	fd, err := unix.Openat2(unix.AT_FDCWD, module.path, &unix.OpenHow{
		Flags: unix.O_PATH | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS,
	})
	if err != nil {
		return phpModuleContent{}, err
	}
	defer unix.Close(fd)
	var before unix.Stat_t
	if err := unix.Fstat(fd, &before); err != nil {
		return phpModuleContent{}, err
	}
	if before.Mode&unix.S_IFMT != unix.S_IFREG || before.Ino != module.inode ||
		unix.Major(before.Dev) != module.major || unix.Minor(before.Dev) != module.minor {
		return phpModuleContent{}, errPHPModuleChanged
	}
	if cached, ok := s.cache[module]; ok && samePHPModuleStat(cached.stat, before) {
		return cached, nil
	}
	if before.Size > maxPHPModuleFile || before.Size > s.fileBudget {
		return phpModuleContent{}, errTooManyRows
	}
	s.fileBudget -= before.Size
	content, err := readPHPModuleFingerprint(ctx, fd, before)
	if err == nil {
		s.cache[module] = content
	}
	return content, err
}

func readPHPModuleFingerprint(ctx context.Context, fd int, before unix.Stat_t) (phpModuleContent, error) {
	file, err := os.Open("/proc/self/fd/" + strconv.Itoa(fd))
	if err != nil {
		return phpModuleContent{}, err
	}
	defer file.Close()
	var header [20]byte
	if _, err := io.ReadFull(file, header[:]); err != nil {
		return phpModuleContent{}, errPHPModuleChanged
	}
	arch := phpELFArchitecture(header[:])
	if arch == "" || !isPHPELFSharedObject(header[:]) {
		return phpModuleContent{}, errPHPModuleChanged
	}
	digest, err := hashPHPModule(ctx, file, header[:], before.Size-int64(len(header)))
	if err != nil {
		return phpModuleContent{}, err
	}
	var after unix.Stat_t
	if err := unix.Fstat(fd, &after); err != nil || !samePHPModuleStat(before, after) {
		return phpModuleContent{}, errPHPModuleChanged
	}
	return phpModuleContent{stat: after, arch: arch, fingerprint: digest}, nil
}

func hashPHPModule(ctx context.Context, file io.Reader, header []byte, remaining int64) (string, error) {
	hash := sha256.New()
	hash.Write(header)
	var buffer [64 * 1024]byte
	for remaining > 0 {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		chunk := buffer[:min(remaining, int64(len(buffer)))]
		if _, err := io.ReadFull(file, chunk); err != nil {
			return "", errPHPModuleChanged
		}
		hash.Write(chunk)
		remaining -= int64(len(chunk))
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if _, err := io.ReadFull(file, buffer[:1]); err != io.EOF {
		return "", errPHPModuleChanged
	}
	return "sha256:" + hex.EncodeToString(hash.Sum(nil)), nil
}

func isPHPELFSharedObject(header []byte) bool {
	switch elf.Data(header[elf.EI_DATA]) {
	case elf.ELFDATA2LSB:
		return elf.Type(binary.LittleEndian.Uint16(header[16:18])) == elf.ET_DYN
	case elf.ELFDATA2MSB:
		return elf.Type(binary.BigEndian.Uint16(header[16:18])) == elf.ET_DYN
	default:
		return false
	}
}

func validPHPModuleSnapshotItem(item securityinventory.Item) bool {
	return (item.SAPI == "cli" || item.SAPI == "fpm" || item.SAPI == "cgi") &&
		phpModuleName.MatchString(item.NativeName) && phpModuleSHA256.MatchString(item.NativeVersion)
}

func samePHPModuleStat(a, b unix.Stat_t) bool {
	return a.Ino == b.Ino && a.Dev == b.Dev && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}
