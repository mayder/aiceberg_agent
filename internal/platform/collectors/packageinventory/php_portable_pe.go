package packageinventory

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

const (
	phpPortableInstance = "windows-portable"
	maxPortablePHPPaths = 16
	maxPortablePHPSize  = 32 << 20
	maxPortablePHPBytes = 64 << 20
)

var (
	errPortablePHPMetadata = errors.New("unverified Windows PHP engine metadata")
	errPortablePHPPath     = errors.New("invalid local Windows PHP engine path")
	phpEngineFilename      = regexp.MustCompile(`(?i)^php([0-9]{1,2})(?:ts)?\.dll$`)
	phpPortableVersion     = regexp.MustCompile(`\x00X-Powered-By: PHP/([0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3})([A-Za-z0-9.+:~_-]{0,80})\x00`)
)

type portablePHPPath struct {
	path  string
	major string
}

func portablePHPPaths(value string) ([]portablePHPPath, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	if len(value) > maxPortablePHPPaths*520 {
		return nil, errTooManyRows
	}
	entries := strings.Split(value, ";")
	if len(entries) > maxPortablePHPPaths {
		return nil, errTooManyRows
	}
	paths := make([]portablePHPPath, 0, len(entries))
	seen := make(map[string]bool)
	for _, entry := range entries {
		path, err := parsePortablePHPPath(strings.TrimSpace(entry))
		if err != nil {
			return nil, err
		}
		key := strings.ToLower(path.path)
		if !seen[key] {
			seen[key] = true
			paths = append(paths, path)
		}
	}
	return paths, nil
}

func parsePortablePHPPath(path string) (portablePHPPath, error) {
	if len(path) < 4 || len(path) > 520 || path[1:3] != `:\` ||
		!strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ", rune(path[0])) {
		return portablePHPPath{}, errPortablePHPPath
	}
	parts := strings.Split(path[3:], `\`)
	if len(parts) > 32 {
		return portablePHPPath{}, errPortablePHPPath
	}
	for _, part := range parts {
		if part == "" || strings.Trim(part, " .") != part || strings.ContainsAny(part, `<>:"/|?*`) ||
			strings.ContainsFunc(part, func(r rune) bool { return r < 32 || r == 127 }) {
			return portablePHPPath{}, errPortablePHPPath
		}
	}
	match := phpEngineFilename.FindStringSubmatch(parts[len(parts)-1])
	if len(match) != 2 {
		return portablePHPPath{}, errPortablePHPPath
	}
	return portablePHPPath{path: path, major: match[1]}, nil
}

type portablePESection struct {
	offset int64
	size   int64
	rva    uint32
}

func observePortablePHPPE(ctx context.Context, file io.ReaderAt, size int64, major string) (version, arch string, err error) {
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	arch, data, resource, err := portablePHPPESections(file, size)
	if err != nil {
		return "", "", err
	}
	fixed, err := portablePHPFixedVersion(file, resource)
	if err != nil {
		return "", "", err
	}
	if !strings.HasPrefix(fixed, major+".") {
		return "", "", errPortablePHPMetadata
	}
	version, err = portablePHPEmbeddedVersion(ctx, io.NewSectionReader(file, data.offset, data.size), fixed)
	if err != nil {
		return "", "", err
	}
	return version, arch, nil
}

func portablePHPPESections(file io.ReaderAt, size int64) (string, portablePESection, portablePESection, error) {
	var empty portablePESection
	if size > maxPortablePHPSize {
		return "", empty, empty, errTooManyRows
	}
	var dos [64]byte
	if _, err := file.ReadAt(dos[:], 0); err != nil || string(dos[:2]) != "MZ" {
		return "", empty, empty, errPortablePHPMetadata
	}
	peOffset := int64(binary.LittleEndian.Uint32(dos[60:]))
	var header [24]byte
	if peOffset < 64 || peOffset > min(size-int64(len(header)), 1<<20) {
		return "", empty, empty, errPortablePHPMetadata
	}
	if _, err := file.ReadAt(header[:], peOffset); err != nil || string(header[:4]) != "PE\x00\x00" ||
		binary.LittleEndian.Uint16(header[22:])&0x2002 != 0x2002 {
		return "", empty, empty, errPortablePHPMetadata
	}
	arch := portablePEArchitecture(binary.LittleEndian.Uint16(header[4:]))
	sections := int64(binary.LittleEndian.Uint16(header[6:]))
	optional := int64(binary.LittleEndian.Uint16(header[20:]))
	table := peOffset + int64(len(header)) + optional
	if arch == "" || sections < 1 || sections > 96 || optional < 96 || table+sections*40 > size {
		return "", empty, empty, errPortablePHPMetadata
	}
	var magic [2]byte
	if _, err := file.ReadAt(magic[:], peOffset+int64(len(header))); err != nil {
		return "", empty, empty, errPortablePHPMetadata
	}
	want := uint16(0x20b)
	if arch == "386" {
		want = 0x10b
	}
	if binary.LittleEndian.Uint16(magic[:]) != want {
		return "", empty, empty, errPortablePHPMetadata
	}
	data, resource, err := findPortablePHPSections(file, table, sections, size)
	return arch, data, resource, err
}

func portablePEArchitecture(machine uint16) string {
	switch machine {
	case 0x8664:
		return "amd64"
	case 0x014c:
		return "386"
	case 0xaa64:
		return "arm64"
	default:
		return ""
	}
}

func findPortablePHPSections(file io.ReaderAt, table, count, fileSize int64) (portablePESection, portablePESection, error) {
	var data, resource portablePESection
	var entry [40]byte
	for i := int64(0); i < count; i++ {
		if _, err := file.ReadAt(entry[:], table+i*int64(len(entry))); err != nil {
			return data, resource, errPortablePHPMetadata
		}
		name := strings.TrimRight(string(entry[:8]), "\x00")
		if name != ".rdata" && name != ".rsrc" {
			continue
		}
		section := portablePESection{offset: int64(binary.LittleEndian.Uint32(entry[20:])),
			size: int64(binary.LittleEndian.Uint32(entry[16:])), rva: binary.LittleEndian.Uint32(entry[12:])}
		const initializedNonExecutable = 0x40
		if section.offset < table+count*40 || section.size <= 0 || section.offset+section.size > fileSize ||
			binary.LittleEndian.Uint32(entry[36:])&0x20000040 != initializedNonExecutable {
			return data, resource, errPortablePHPMetadata
		}
		if name == ".rdata" && data.size == 0 {
			data = section
		} else if name == ".rsrc" && resource.size == 0 {
			resource = section
		} else {
			return data, resource, errPortablePHPMetadata
		}
	}
	if data.size == 0 || resource.size == 0 || resource.size > 1<<20 {
		return data, resource, errPortablePHPMetadata
	}
	if data.offset < resource.offset+resource.size && resource.offset < data.offset+data.size {
		return data, resource, errPortablePHPMetadata
	}
	return data, resource, nil
}

func portablePHPEmbeddedVersion(ctx context.Context, reader io.Reader, fixed string) (string, error) {
	var buf [64 << 10]byte
	var version string
	prefix := 0
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := io.ReadFull(reader, buf[prefix:])
		data := buf[:prefix+n]
		for _, match := range phpPortableVersion.FindAllSubmatch(data, -1) {
			value := string(match[1]) + string(match[2])
			if string(match[1]) != fixed || (version != "" && version != value) {
				return "", errPortablePHPMetadata
			}
			version = value
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			break
		}
		if err != nil {
			return "", err
		}
		prefix = copy(buf[:128], data[len(data)-128:])
	}
	if version == "" {
		return "", errPortablePHPMetadata
	}
	return version, nil
}

func fixedPHPVersion(numbers []byte) string {
	versionMS := binary.LittleEndian.Uint32(numbers[8:])
	versionLS := binary.LittleEndian.Uint32(numbers[12:])
	return fmt.Sprintf("%d.%d.%d", versionMS>>16, versionMS&0xffff, versionLS>>16)
}
