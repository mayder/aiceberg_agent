package packageinventory

import (
	"bytes"
	"encoding/binary"
	"io"
)

const (
	peResourceDirectory = uint32(1 << 31)
	peResourceVersion   = 16
)

var peVersionInfoKey = []byte("V\x00S\x00_\x00V\x00E\x00R\x00S\x00I\x00O\x00N\x00_\x00I\x00N\x00F\x00O\x00\x00\x00")

func portablePHPFixedVersion(file io.ReaderAt, section portablePESection) (string, error) {
	data := make([]byte, section.size)
	if _, err := file.ReadAt(data, section.offset); err != nil {
		return "", errPortablePHPMetadata
	}
	types, err := portablePEResourceEntries(data, 0)
	if err != nil {
		return "", err
	}
	var directory uint32
	for i := 0; i < len(types); i += 8 {
		if binary.LittleEndian.Uint32(types[i:]) != peResourceVersion {
			continue
		}
		target := binary.LittleEndian.Uint32(types[i+4:])
		if target&peResourceDirectory == 0 || directory != 0 {
			return "", errPortablePHPMetadata
		}
		directory = target
	}
	if directory&^peResourceDirectory == 0 {
		return "", errPortablePHPMetadata
	}
	return portablePHPVersionLanguages(data, directory, section.rva)
}

func portablePHPVersionLanguages(data []byte, directory, rva uint32) (string, error) {
	names, err := portablePEResourceEntries(data, directory&^peResourceDirectory)
	if err != nil {
		return "", err
	}
	var version string
	for i := 0; i < len(names); i += 8 {
		target := binary.LittleEndian.Uint32(names[i+4:])
		if target&peResourceDirectory == 0 {
			return "", errPortablePHPMetadata
		}
		langs, err := portablePEResourceEntries(data, target&^peResourceDirectory)
		if err != nil {
			return "", err
		}
		for j := 0; j < len(langs); j += 8 {
			leaf := binary.LittleEndian.Uint32(langs[j+4:])
			value, err := portablePHPVersionLeaf(data, leaf, rva)
			if err != nil || (version != "" && version != value) {
				return "", errPortablePHPMetadata
			}
			version = value
		}
	}
	if version == "" {
		return "", errPortablePHPMetadata
	}
	return version, nil
}

func portablePEResourceEntries(data []byte, offset uint32) ([]byte, error) {
	start := uint64(offset)
	if start%4 != 0 || start+16 > uint64(len(data)) {
		return nil, errPortablePHPMetadata
	}
	header := data[start : start+16]
	count := uint64(binary.LittleEndian.Uint16(header[12:])) + uint64(binary.LittleEndian.Uint16(header[14:]))
	end := start + 16 + count*8
	if count < 1 || count > 128 || end > uint64(len(data)) {
		return nil, errPortablePHPMetadata
	}
	return data[start+16 : end], nil
}

func portablePHPVersionLeaf(data []byte, leaf, rva uint32) (string, error) {
	start := uint64(leaf)
	if leaf%4 != 0 || start+16 > uint64(len(data)) {
		return "", errPortablePHPMetadata
	}
	address := binary.LittleEndian.Uint32(data[start:])
	size := uint64(binary.LittleEndian.Uint32(data[start+4:]))
	if address < rva {
		return "", errPortablePHPMetadata
	}
	start = uint64(address - rva)
	if start+size > uint64(len(data)) || size < 92 {
		return "", errPortablePHPMetadata
	}
	versionInfo := data[start : start+size]
	blockLen := uint64(binary.LittleEndian.Uint16(versionInfo[:2]))
	if blockLen < 92 || blockLen > size || binary.LittleEndian.Uint16(versionInfo[2:4]) != 52 ||
		binary.LittleEndian.Uint16(versionInfo[4:6]) != 0 || !bytes.Equal(versionInfo[6:38], peVersionInfoKey) ||
		binary.LittleEndian.Uint32(versionInfo[40:44]) != 0xfeef04bd {
		return "", errPortablePHPMetadata
	}
	return fixedPHPVersion(versionInfo[40:92]), nil
}
