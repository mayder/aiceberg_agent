package containers

import (
	"bytes"
	"errors"
	"os"
	"testing"
)

func TestContainerRPMStableDatabaseIncludesWAL(t *testing.T) {
	main := append([]byte("SQLite format 3\x00"), bytes.Repeat([]byte{0}, 120)...)
	wal := []byte("fixture WAL bytes")
	path := "var/lib/rpm/rpmdb.sqlite"
	seen := make(map[string]int)
	read := func(name string, limit int64) ([]byte, error) {
		seen[name]++
		switch name {
		case path:
			if limit != containerRPMDBLimit {
				t.Errorf("wrong main file limit: %d", limit)
			}
			return main, nil
		case path + "-wal":
			if limit != containerRPMWALLimit {
				t.Errorf("wrong WAL limit: %d", limit)
			}
			return wal, nil
		default:
			return nil, os.ErrNotExist
		}
	}
	got, err := readStableContainerRPM(read)
	if err != nil || !bytes.Equal(got.Main, main) || !bytes.Equal(got.WAL, wal) {
		t.Fatalf("stable database was unavailable: %v", err)
	}
	if seen["usr/lib/sysimage/rpm/rpmdb.sqlite"] != 1 || seen[path] != 2 || seen[path+"-wal"] != 2 || seen[path+"-journal"] != 2 {
		t.Fatalf("snapshot was not verified: %+v", seen)
	}
}

func TestContainerRPMRefusesChangedWALAndActiveRollbackJournal(t *testing.T) {
	const path = "usr/lib/sysimage/rpm/rpmdb.sqlite"
	main := append([]byte("SQLite format 3\x00"), bytes.Repeat([]byte{0}, 120)...)
	for _, hotJournal := range []bool{false, true} {
		reads := 0
		db, err := readStableContainerRPM(func(name string, _ int64) ([]byte, error) {
			switch name {
			case path:
				return main, nil
			case path + "-wal":
				reads++
				return []byte{byte(reads)}, nil
			case path + "-journal":
				if hotJournal {
					return []byte{1}, nil
				}
			}
			return nil, os.ErrNotExist
		})
		if !errors.Is(err, errContainerRPMChanged) || db.Main != nil || db.WAL != nil {
			t.Fatalf("unstable snapshot accepted (hot journal=%t): %v", hotJournal, err)
		}
	}
}

func TestDockerPackageReadsRejectMountsOverDatabase(t *testing.T) {
	for mount, want := range map[string]bool{
		"/var/lib": true, "/var/lib/rpm": true, "/usr/lib/sysimage/rpm/rpmdb.sqlite-wal": true,
		"/usr/lib/rpm": true, "/etc/rpm/macros": true,
		"/var/lib/rpm-tmp": false, "/data": false,
	} {
		if got := overlapsDockerInventoryPath(mount, []string{rpmPrimaryPath, rpmLegacyPath, rpmVendorMacros, rpmSystemMacros}); got != want {
			t.Errorf("mount overlap for %q: %t, want %t", mount, got, want)
		}
	}
}

func TestContainerRPMUsesConfiguredDatabaseWhenBothPathsExist(t *testing.T) {
	primary := append([]byte("SQLite format 3\x00"), bytes.Repeat([]byte{0}, 120)...)
	legacy := append([]byte("SQLite format 3\x00"), bytes.Repeat([]byte{1}, 120)...)
	for _, tc := range []struct {
		name, override string
		want           []byte
	}{
		{name: "Oracle Linux configured legacy path", want: legacy},
		{name: "system overrides vendor", override: "%_dbpath %{_usr}/lib/sysimage/rpm", want: primary},
		{name: "unknown path", override: "%_dbpath /tmp/rpm"},
		{name: "macro cannot be evaluated", override: "%_dbpath %(false)"},
		{name: "non-SQLite backend", override: "%_db_backend bdb"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := readStableContainerRPM(func(path string, _ int64) ([]byte, error) {
				switch path {
				case "usr/lib/rpm/macros":
					return []byte("%_dbpath\t\t%{_var}/lib/rpm\n%_db_backend\t      sqlite\n"), nil
				case "etc/rpm/macros":
					return []byte(tc.override), nil
				case "usr/lib/sysimage/rpm/rpmdb.sqlite":
					return primary, nil
				case "var/lib/rpm/rpmdb.sqlite":
					return legacy, nil
				default:
					return nil, os.ErrNotExist
				}
			})
			if tc.want == nil && !errors.Is(err, os.ErrNotExist) || tc.want != nil && err != nil {
				t.Fatalf("unexpected database selection error: %v", err)
			}
			if !bytes.Equal(got.Main, tc.want) {
				t.Fatal("snapshot did not use the configured database")
			}
		})
	}
}
