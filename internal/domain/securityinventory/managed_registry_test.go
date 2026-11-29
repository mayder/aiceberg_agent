package securityinventory

import (
	"testing"
	"time"
)

func TestManagedRegistryGrantMatchesWebAndRejectsScopeOrTimeChanges(t *testing.T) {
	now := time.Unix(1795896000, 0)
	binding := Binding{Scope: Scope{ClientID: 3, AgentID: 18, AssetID: 72}, Source: "windows_registry", Instance: "host", Generation: 2}
	grant := ManagedRegistryGrant{ExpiresAt: 1795896090,
		Signature: "3be4e471d65fdf7dafd8285f8bba9fe55358cecaf58e119871ddb0b498942e52"}
	const secret = "fixture-registry-grant-secret"
	if deadline, ok := grant.Deadline(binding, secret, now); !ok || deadline.Unix() != grant.ExpiresAt {
		t.Fatal("Web fixture signature was rejected")
	}
	for name, changed := range map[string]func(*Binding){
		"tenant":     func(b *Binding) { b.Scope.ClientID++ },
		"agent":      func(b *Binding) { b.Scope.AgentID++ },
		"asset":      func(b *Binding) { b.Scope.AssetID++ },
		"source":     func(b *Binding) { b.Source = "rpm" },
		"instance":   func(b *Binding) { b.Instance = "windows-portable" },
		"generation": func(b *Binding) { b.Generation++ },
	} {
		t.Run(name, func(t *testing.T) {
			different := binding
			changed(&different)
			if _, ok := grant.Deadline(different, secret, now); ok {
				t.Fatal("grant was reused across a different binding")
			}
		})
	}
	for _, when := range []time.Time{now.Add(-3 * time.Minute), time.Unix(grant.ExpiresAt, 0)} {
		if _, ok := grant.Deadline(binding, secret, when); ok {
			t.Fatal("grant was accepted outside its time window")
		}
	}
	if _, ok := grant.Deadline(binding, "other-fixture-key", now); ok {
		t.Fatal("grant was accepted with a different key")
	}
}
