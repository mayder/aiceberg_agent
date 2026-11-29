package packageinventory

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
)

func decodeInventoryRegistryString(raw []byte) (string, error) {
	if len(raw)%2 != 0 {
		return "", securityinventory.ErrInvalidItem
	}
	for len(raw) >= 2 && binary.LittleEndian.Uint16(raw[len(raw)-2:]) == 0 {
		raw = raw[:len(raw)-2]
	}
	var decoded strings.Builder
	for len(raw) > 0 {
		value := rune(binary.LittleEndian.Uint16(raw))
		raw = raw[2:]
		if value == 0 {
			return "", securityinventory.ErrInvalidItem
		}
		if utf16.IsSurrogate(value) {
			if len(raw) < 2 {
				return "", securityinventory.ErrInvalidItem
			}
			value = utf16.DecodeRune(value, rune(binary.LittleEndian.Uint16(raw)))
			if value == utf8.RuneError {
				return "", securityinventory.ErrInvalidItem
			}
			raw = raw[2:]
		}
		decoded.WriteRune(value)
	}
	return decoded.String(), nil
}

func registryInstallation(view, key, name, version, publisher string) (securityinventory.Item, bool) {
	digest := sha256.Sum256([]byte("windows_registry\x00" + view + "\x00" + strings.ToLower(key)))
	item := securityinventory.Item{
		InstallationID: hex.EncodeToString(digest[:]), Operation: "present", Ecosystem: "windows_registry",
		NativeName: strings.TrimSpace(name), NativeVersion: strings.TrimSpace(version),
		Vendor: strings.TrimSpace(publisher), Architecture: "unknown",
	}
	return item, item.ValidForBaseline()
}
