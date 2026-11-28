package packageinventory

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPackageDatabaseChangeUsesLocalMetadataWithoutOpeningFiles(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "status")
	before := time.Now().Add(-time.Minute)
	if err := os.WriteFile(db, []byte("fixture"), 0000); err != nil {
		t.Fatal(err)
	}
	old := before.Add(-time.Hour)
	if err := os.Chtimes(db, old, old); err != nil {
		t.Fatal(err)
	}
	changed := newestPackageDatabaseChange(filepath.Join(dir, "absent"), db, dir)
	if changed.Before(before) {
		t.Fatalf("inode change should be detected even with preserved old mtime: %s", changed)
	}
	if extra := LinuxPackageDatabaseChangedAt("php_runtime"); !extra.IsZero() {
		t.Fatalf("source without advisory database returned a timestamp: %s", extra)
	}
}
