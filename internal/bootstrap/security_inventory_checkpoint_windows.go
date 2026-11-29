package app

import (
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"unsafe"

	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
	"golang.org/x/sys/windows"
)

func ensureInventoryCheckpointDirectory(dir string) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	owner := user.User.Sid
	sid := owner.String()
	sddl := "O:" + sid + "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
	if sid != "S-1-5-18" && sid != "S-1-5-32-544" {
		sddl += "(A;OICI;FA;;;" + sid + ")"
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return err
	}
	ptr, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	attrs := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	if err := windows.CreateDirectory(ptr, &attrs); err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return err
	}
	return enforceInventoryCheckpointACL(dir, ptr, owner, sd)
}

func enforceInventoryCheckpointACL(dir string, path *uint16, owner *windows.SID, expected *windows.SECURITY_DESCRIPTOR) error {
	handle, err := windows.CreateFile(path, windows.READ_CONTROL|windows.WRITE_DAC|windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil ||
		info.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) != windows.FILE_ATTRIBUTE_DIRECTORY {
		return securityinventory.ErrProducerState
	}
	actual, err := inventoryCheckpointDescriptor(handle, owner)
	if err != nil {
		return err
	}
	wanted, _, err := expected.DACL()
	if err != nil || wanted == nil {
		return securityinventory.ErrProducerState
	}
	if matchingInventoryCheckpointACL(actual, wanted) {
		return nil
	}
	// An older Windows agent could leave an empty directory before rejecting
	// its synthetic POSIX mode bits. Never adopt files from an untrusted ACL.
	if !inventoryCheckpointDirectoryEmpty(dir) {
		return securityinventory.ErrProducerState
	}
	if err := windows.SetSecurityInfo(handle, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, wanted, nil); err != nil {
		return err
	}
	actual, err = inventoryCheckpointDescriptor(handle, owner)
	if err != nil || !matchingInventoryCheckpointACL(actual, wanted) || !inventoryCheckpointDirectoryEmpty(dir) {
		return securityinventory.ErrProducerState
	}
	return nil
}

func inventoryCheckpointDescriptor(handle windows.Handle, owner *windows.SID) (*windows.SECURITY_DESCRIPTOR, error) {
	actual, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil || actual == nil {
		if err == nil {
			err = securityinventory.ErrProducerState
		}
		return nil, err
	}
	sid, _, err := actual.Owner()
	if err != nil || sid == nil || (!sid.Equals(owner) && !sid.IsWellKnown(windows.WinLocalSystemSid) &&
		!sid.IsWellKnown(windows.WinBuiltinAdministratorsSid)) {
		return nil, securityinventory.ErrProducerState
	}
	return actual, nil
}

func matchingInventoryCheckpointACL(actual *windows.SECURITY_DESCRIPTOR, expected *windows.ACL) bool {
	control, _, err := actual.Control()
	if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		return false
	}
	got, _, err := actual.DACL()
	if err != nil || got == nil || got.AceCount != expected.AceCount {
		return false
	}
	actualEntries, wantedEntries := inventoryCheckpointACEEntries(got), inventoryCheckpointACEEntries(expected)
	return actualEntries != nil && wantedEntries != nil && maps.Equal(actualEntries, wantedEntries)
}

type inventoryCheckpointACE struct {
	mask  windows.ACCESS_MASK
	flags uint8
}

func inventoryCheckpointACEEntries(acl *windows.ACL) map[string]inventoryCheckpointACE {
	entries := make(map[string]inventoryCheckpointACE, acl.AceCount)
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if windows.GetAce(acl, i, &ace) != nil || ace == nil || ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return nil
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String()
		if _, duplicate := entries[sid]; sid == "" || duplicate {
			return nil
		}
		entries[sid] = inventoryCheckpointACE{mask: ace.Mask, flags: ace.Header.AceFlags}
	}
	return entries
}

func inventoryCheckpointDirectoryEmpty(path string) bool {
	dir, err := os.Open(path)
	if err != nil {
		return false
	}
	defer dir.Close()
	_, err = dir.Readdirnames(1)
	return errors.Is(err, io.EOF)
}
