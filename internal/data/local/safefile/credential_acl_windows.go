//go:build windows

package safefile

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

func validPrivateCredentialACL(file windows.Handle) bool {
	if fileType, err := windows.GetFileType(file); err != nil || fileType != windows.FILE_TYPE_DISK {
		return false
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false
	}
	sd, err := windows.GetSecurityInfo(file, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	return protectedCredentialACL(sd, user.User.Sid)
}

func protectedCredentialACL(sd *windows.SECURITY_DESCRIPTOR, user *windows.SID) bool {
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !owner.Equals(user) {
		return false
	}
	control, _, err := sd.Control()
	if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		return false
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil || acl.AceCount == 0 {
		return false
	}
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if windows.GetAce(acl, i, &ace) != nil || !trustedCredentialACE(ace, owner) {
			return false
		}
	}
	return true
}

func trustedCredentialACE(ace *windows.ACCESS_ALLOWED_ACE, owner *windows.SID) bool {
	if ace == nil || ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Header.AceFlags != 0 {
		return false
	}
	// A SID starts with an eight-byte fixed header followed by its subauthorities.
	sidBytes := int(ace.Header.AceSize) - int(unsafe.Offsetof(ace.SidStart))
	if sidBytes < 8 {
		return false
	}
	sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
	if sid.Len() != sidBytes || !sid.IsValid() {
		return false
	}
	return sid.Equals(owner) || sid.IsWellKnown(windows.WinLocalSystemSid) || sid.IsWellKnown(windows.WinBuiltinAdministratorsSid)
}
