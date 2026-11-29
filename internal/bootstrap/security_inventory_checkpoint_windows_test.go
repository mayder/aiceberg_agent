package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/you/aiceberg_agent/internal/data/remote"
	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
)

func TestWindowsInventoryCheckpointCreatesAndReopensProtectedState(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "inventory")
	row := remote.SecurityInventoryBinding{Binding: securityinventory.Binding{
		Scope: securityinventory.Scope{ClientID: 1, AgentID: 2, AssetID: 3}, Source: "windows_registry", Instance: "host", Generation: 1,
	}}
	store, err := openInventoryCheckpoint(dir, row)
	if err != nil {
		t.Fatal(err)
	}
	claim := store.ClaimID()
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	row.Claimed = true
	store, err = openInventoryCheckpoint(dir, row)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if claim != store.ClaimID() {
		t.Fatal("checkpoint did not preserve its claim across reopen")
	}
}

func TestWindowsInventoryCheckpointRejectsFilesFromBeforeProtection(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "inventory")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fixture.txt"), []byte("owned test data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ensureInventoryCheckpointDirectory(dir); err == nil {
		t.Fatal("adopted files that predate checkpoint protection")
	}
}
