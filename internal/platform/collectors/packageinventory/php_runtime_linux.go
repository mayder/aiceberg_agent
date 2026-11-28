package packageinventory

import (
	"bytes"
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
	"strings"

	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
)

const (
	maxProcEntries   = 8192
	maxPHPExecutable = 32 << 20
	maxPHPRead       = 64 << 20
)

var (
	phpExecutableName    = regexp.MustCompile(`^php(?:[0-9]+(?:\.[0-9]+)?)?(?:-(fpm|cgi))?(?:[0-9]+(?:\.[0-9]+)?)?$`)
	phpVersionMarker     = regexp.MustCompile("\\x00X-Powered-By: PHP/([0-9]{1,3}\\.[0-9]{1,3}\\.[0-9]{1,3}[A-Za-z0-9.+:~_-]{0,80})\\x00")
	errPHPMissingVersion = errors.New("version marker not unique in PHP executable")
)

type phpRuntimeScan struct {
	namespace os.FileInfo
	root      os.FileInfo
	budget    int64
	seen      map[string][]os.FileInfo
}

func capturePHPRuntime(ctx context.Context) (observation, string, error) {
	namespace, err := os.Stat("/proc/self/ns/mnt")
	if err != nil {
		return observation{}, "", err
	}
	root, err := os.Stat("/")
	if err != nil {
		return observation{}, "", err
	}
	proc, err := os.Open("/proc")
	if err != nil {
		return observation{}, "", err
	}
	defer proc.Close()
	names, err := proc.Readdirnames(maxProcEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return observation{}, "", err
	}
	if len(names) > maxProcEntries {
		return observation{}, "", errTooManyRows
	}
	scan := phpRuntimeScan{namespace: namespace, root: root, budget: maxPHPRead, seen: make(map[string][]os.FileInfo)}
	var result observation
	var partialReason string
	seen := make(map[string]bool)
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return observation{}, "", err
		}
		if name == "" || strings.Trim(name, "0123456789") != "" {
			continue
		}
		item, err := scan.observe(ctx, filepath.Join("/proc", name))
		if errors.Is(err, os.ErrNotExist) {
			continue // A process can exit between reading the directory and its executable.
		}
		if err != nil {
			result.partial = true
			reason := coverageReason(ctx, err)
			if partialReason == "" || partialReason == "collector_error" || reason == "truncated" {
				partialReason = reason
			}
			continue
		}
		if item.InstallationID != "" && !seen[item.InstallationID] {
			seen[item.InstallationID] = true
			result.items = append(result.items, item)
		}
	}
	return result, partialReason, ctx.Err()
}

func (s *phpRuntimeScan) observe(ctx context.Context, pidDir string) (securityinventory.Item, error) {
	empty := securityinventory.Item{}
	path := filepath.Join(pidDir, "exe")
	link, err := os.Readlink(path)
	if err != nil {
		return empty, err
	}
	binaryPath := strings.TrimSuffix(link, " (deleted)")
	name, sapi := phpRuntimeName(filepath.Base(binaryPath))
	if name == "" || !filepath.IsAbs(binaryPath) {
		return empty, nil
	}
	ns, err := os.Stat(filepath.Join(pidDir, "ns", "mnt"))
	if err != nil {
		return empty, err
	}
	root, err := os.Stat(filepath.Join(pidDir, "root"))
	if err != nil || !os.SameFile(root, s.root) {
		return empty, err
	}

	file, err := os.Open(path)
	if err != nil {
		return empty, err
	}
	defer file.Close()
	before, err := file.Stat()
	if err != nil {
		return empty, err
	}
	if !before.Mode().IsRegular() {
		return empty, errPHPMissingVersion
	}
	privateMount := !os.SameFile(ns, s.namespace)
	if privateMount && !matchesHostPHPExecutable(binaryPath, before) {
		return empty, errPHPMissingVersion
	}
	for _, seen := range s.seen[binaryPath] {
		if os.SameFile(seen, before) && seen.Size() == before.Size() && seen.ModTime().Equal(before.ModTime()) {
			return empty, nil
		}
	}
	if before.Size() > maxPHPExecutable || before.Size() > s.budget {
		return empty, errTooManyRows
	}
	s.budget -= before.Size()
	version, arch, digest, err := readPHPRuntime(ctx, io.LimitReader(file, before.Size()+1))
	if err != nil {
		return empty, err
	}
	if err := packageFileUnchanged(file, before); err != nil {
		return empty, err
	}
	current, err := os.Readlink(path)
	if err != nil || current != link {
		return empty, errPHPMissingVersion
	}
	linked, err := os.Stat(path)
	if err != nil || !os.SameFile(linked, before) || (privateMount && !matchesHostPHPExecutable(binaryPath, before)) {
		return empty, errPHPMissingVersion
	}
	s.seen[binaryPath] = append(s.seen[binaryPath], before)
	id := sha256.Sum256([]byte("php_runtime\x00" + binaryPath + "\x00" + digest))
	return securityinventory.Item{
		InstallationID: hex.EncodeToString(id[:]), Operation: "present", Ecosystem: "php_runtime",
		NativeName: name, NativeVersion: version, Architecture: arch, SAPI: sapi,
	}, nil
}

// A service can have a private mount namespace while running a host executable.
// Require the same executable inode in the host view before accepting it.
func matchesHostPHPExecutable(path string, executable os.FileInfo) bool {
	host, err := os.Stat(path)
	return err == nil && os.SameFile(host, executable)
}

func packageFileUnchanged(file *os.File, before os.FileInfo) error {
	after, err := file.Stat()
	if err != nil {
		return err
	}
	if after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return errPHPMissingVersion
	}
	return nil
}

func phpRuntimeName(base string) (string, string) {
	match := phpExecutableName.FindStringSubmatch(base)
	if match == nil {
		return "", ""
	}
	if match[1] == "" {
		return "php", "cli"
	}
	return "php-" + match[1], match[1]
}

func readPHPRuntime(ctx context.Context, file io.Reader) (version, arch, digest string, err error) {
	var buf [64 * 1024]byte
	header := buf[:20]
	if _, err := io.ReadFull(file, header); err != nil {
		return "", "", "", err
	}
	arch = phpELFArchitecture(header)
	if arch == "" {
		return "", "", "", errPHPMissingVersion
	}
	hash := sha256.New()
	hash.Write(header)
	prefix := len(header)
	limited := &io.LimitedReader{R: file, N: maxPHPExecutable - int64(prefix) + 1}
	for {
		if err := ctx.Err(); err != nil {
			return "", "", "", err
		}
		n, err := io.ReadFull(limited, buf[prefix:])
		hash.Write(buf[prefix : prefix+n])
		if limited.N == 0 {
			return "", "", "", errTooManyRows
		}
		data := buf[:prefix+n]
		if bytes.Contains(data, []byte("X-Powered-By: PHP/")) {
			for _, match := range phpVersionMarker.FindAllSubmatch(data, -1) {
				if version != "" && version != string(match[1]) {
					return "", "", "", errPHPMissingVersion
				}
				version = string(match[1])
			}
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			break
		}
		if err != nil {
			return "", "", "", err
		}
		// Keep enough bytes to match a version split across two reads.
		prefix = copy(buf[:128], data[len(data)-128:])
	}
	if version == "" {
		return "", "", "", errPHPMissingVersion
	}
	return version, arch, hex.EncodeToString(hash.Sum(nil)), nil
}

func phpELFArchitecture(header []byte) string {
	if string(header[:4]) != elf.ELFMAG {
		return ""
	}
	var order binary.ByteOrder
	switch elf.Data(header[elf.EI_DATA]) {
	case elf.ELFDATA2LSB:
		order = binary.LittleEndian
	case elf.ELFDATA2MSB:
		order = binary.BigEndian
	default:
		return ""
	}
	switch elf.Machine(order.Uint16(header[18:20])) {
	case elf.EM_X86_64:
		return "amd64"
	case elf.EM_AARCH64:
		return "arm64"
	case elf.EM_386:
		return "386"
	case elf.EM_ARM:
		return "arm"
	default:
		return ""
	}
}
