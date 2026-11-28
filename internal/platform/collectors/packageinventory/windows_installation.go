package packageinventory

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
)

func registryInstallation(view, key, name, version, publisher string) (securityinventory.Item, bool) {
	digest := sha256.Sum256([]byte("windows_registry\x00" + view + "\x00" + strings.ToLower(key)))
	item := securityinventory.Item{
		InstallationID: hex.EncodeToString(digest[:]), Operation: "present", Ecosystem: "windows_registry",
		NativeName: strings.TrimSpace(name), NativeVersion: strings.TrimSpace(version),
		Vendor: strings.TrimSpace(publisher), Architecture: "unknown",
	}
	return item, item.ValidForBaseline()
}
