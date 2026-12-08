//go:build windows

package safefile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestPrivateCredentialWindowsUsesFileACL(t *testing.T) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "profile.json")
	if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	owner := user.User.Sid
	allowOwner := "(A;;FA;;;" + owner.String() + ")"
	setACL := func(protected bool, entries string) {
		t.Helper()
		sd, err := windows.SecurityDescriptorFromString("D:" + entries)
		if err != nil {
			t.Fatal(err)
		}
		dacl, _, err := sd.DACL()
		if err != nil {
			t.Fatal(err)
		}
		var flags windows.SECURITY_INFORMATION = windows.OWNER_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION | windows.UNPROTECTED_DACL_SECURITY_INFORMATION
		if protected {
			flags = windows.OWNER_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION
		}
		if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, flags, owner, nil, dacl, nil); err != nil {
			t.Fatal(err)
		}
	}

	setACL(true, allowOwner+"(A;;FA;;;SY)(A;;FA;;;BA)")
	if err := CheckPrivateCredential(path, 7); err != nil {
		t.Fatalf("protected file was not eligible for dispatch: %v", err)
	}
	if raw, err := ReadPrivateCredential(path, 7); err != nil || string(raw) != "fixture" {
		t.Fatalf("protected file could not be read: %v", err)
	}
	for _, candidate := range []struct {
		path  string
		limit int
	}{{path, 6}, {path + ":alternate", 7}} {
		assertWindowsCredentialRejected(t, candidate.path, candidate.limit)
	}
	if _, err := ReadPrivate(path, 7); !errors.Is(err, ErrInvalidFile) {
		t.Fatalf("Windows path unexpectedly enabled for other profile types: %v", err)
	}
	setACL(true, allowOwner+"(A;;FR;;;BU)")
	assertWindowsCredentialRejected(t, path, 7)
	setACL(false, allowOwner)
	assertWindowsCredentialRejected(t, path, 7)
}

func assertWindowsCredentialRejected(t *testing.T, path string, limit int) {
	t.Helper()
	if err := CheckPrivateCredential(path, limit); !errors.Is(err, ErrInvalidFile) {
		t.Fatalf("invalid file was eligible for dispatch: %v", err)
	}
	if _, err := ReadPrivateCredential(path, limit); !errors.Is(err, ErrInvalidFile) {
		t.Fatalf("invalid file was readable: %v", err)
	}
}
