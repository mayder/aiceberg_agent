package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/you/aiceberg_agent/internal/data/remote"
	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
)

func TestNativeWindowsManagedInventoryRevocationPreservesPendingCapture(t *testing.T) {
	if os.Getenv("AICEBERG_SECURITY_INVENTORY_NATIVE_FIXTURE") != "windows_registry" {
		t.Skip("requires an authorized Windows registry fixture")
	}
	const secret = "windows-native-test-grant"
	binding := securityinventory.Binding{Scope: securityinventory.Scope{ClientID: 3, AgentID: 18, AssetID: 72},
		Source: "windows_registry", Instance: "host", Generation: 2}
	dir := filepath.Join(t.TempDir(), "inventory")
	delivery := &nativeWindowsInventoryDelivery{}
	captures := 0
	newScheduler := func(grant *securityinventory.ManagedRegistryGrant) *securityInventoryScheduler {
		return &securityInventoryScheduler{dir: dir, log: testBootstrapLogger{}, managedSecret: secret,
			fetch: func(context.Context, *remote.SecurityInventoryCursor) ([]remote.SecurityInventoryBinding, *remote.SecurityInventoryCursor, error) {
				return []remote.SecurityInventoryBinding{{Binding: binding, Claimed: delivery.claims != 0, ManagedGrant: grant}}, nil, nil
			},
			client: func(string) inventoryBoundClient { return delivery },
			capture: func(ctx context.Context, _, _ string) (securityinventory.Capture, error) {
				captures++
				start := time.Now()
				capture, err := platformManagedWindowsRegistryCapture(ctx)
				t.Logf("HKLM capture took %s with coverage %s", time.Since(start), capture.Coverage)
				return capture, err
			},
			changedAt: platformSecurityInventoryChangedAt,
			due:       make(map[securityinventory.Binding]inventorySchedule),
		}
	}
	now := time.Now().UTC()
	newScheduler(nativeWindowsRegistryGrant(binding, secret, now)).tick(t.Context(), now)
	if captures != 1 || delivery.claims != 1 || len(delivery.attempts) != 1 || delivery.attempts[0].Coverage != "complete" {
		t.Fatal("a live grant must stage a complete native capture and attempt delivery")
	}
	if delay := newScheduler(nil).tick(t.Context(), time.Now().UTC()); delay != securityInventoryManagedIdle ||
		captures != 1 || delivery.claims != 1 || len(delivery.attempts) != 1 {
		t.Fatal("revocation must stop capture, claim and pending delivery after restart")
	}
	now = time.Now().UTC()
	newScheduler(nativeWindowsRegistryGrant(binding, secret, now)).tick(t.Context(), now)
	if captures != 1 || delivery.claims != 2 || len(delivery.attempts) != 2 ||
		delivery.attempts[1].Header != delivery.attempts[0].Header ||
		delivery.attempts[1].InventorySHA256 != delivery.attempts[0].InventorySHA256 {
		t.Fatal("renewal must reattempt the original revision without another capture")
	}
}

func nativeWindowsRegistryGrant(binding securityinventory.Binding, secret string, now time.Time) *securityinventory.ManagedRegistryGrant {
	expires := now.Add(90 * time.Second).Unix()
	mac := hmac.New(sha256.New, []byte(secret))
	scope := binding.Scope
	_, _ = fmt.Fprintf(mac, "agent.security-inventory.managed-windows-registry.v1\n%d\n%d\n%d\n%s\n%s\n%d\n%d",
		scope.ClientID, scope.AgentID, scope.AssetID, binding.Source, binding.Instance, binding.Generation, expires)
	return &securityinventory.ManagedRegistryGrant{ExpiresAt: expires, Signature: hex.EncodeToString(mac.Sum(nil))}
}

type nativeWindowsInventoryDelivery struct {
	claims   int
	attempts []securityinventory.Page
}

func (d *nativeWindowsInventoryDelivery) ClaimBinding(context.Context, securityinventory.Binding) error {
	d.claims++
	return nil
}

func (d *nativeWindowsInventoryDelivery) SendPage(_ context.Context, page securityinventory.Page) (securityinventory.Receipt, error) {
	d.attempts = append(d.attempts, page)
	return securityinventory.Receipt{}, securityinventory.ErrDeliveryUnavailable
}
