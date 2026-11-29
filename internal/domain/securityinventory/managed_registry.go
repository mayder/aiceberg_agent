package securityinventory

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

const maxManagedRegistryGrantAge = 2 * time.Minute

// ManagedRegistryGrant is a short-lived permission to collect an already
// authorized Windows Registry binding. It carries no paths or commands.
type ManagedRegistryGrant struct {
	ExpiresAt int64  `json:"expires_at"`
	Signature string `json:"signature"`
}

func (g *ManagedRegistryGrant) Deadline(binding Binding, secret string, now time.Time) (time.Time, bool) {
	secret = strings.TrimSpace(secret)
	if g == nil || secret == "" || !binding.Valid() || binding.Source != "windows_registry" ||
		binding.Instance != "host" || !digestPattern.MatchString(g.Signature) {
		return time.Time{}, false
	}
	expires := time.Unix(g.ExpiresAt, 0)
	if !expires.After(now) || expires.After(now.Add(maxManagedRegistryGrantAge)) {
		return time.Time{}, false
	}
	supplied, err := hex.DecodeString(g.Signature)
	if err != nil {
		return time.Time{}, false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	scope := binding.Scope
	_, _ = fmt.Fprintf(mac, "agent.security-inventory.managed-windows-registry.v1\n%d\n%d\n%d\n%s\n%s\n%d\n%d",
		scope.ClientID, scope.AgentID, scope.AssetID, binding.Source, binding.Instance, binding.Generation, g.ExpiresAt)
	if !hmac.Equal(supplied, mac.Sum(nil)) {
		return time.Time{}, false
	}
	return expires, true
}
