//go:build windows

package config

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

func ensureSecureDir(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return fmt.Errorf("create dir %s: %w", path, err)
	}
	return applyOwnerOnlyDACL(path, true)
}

func ensureSecureFile(path string, _ os.FileMode) error {
	return applyOwnerOnlyDACL(path, false)
}

// applyOwnerOnlyDACL replaces the NTFS DACL on path with a protected owner-only ACE
// (no Users/Everyone access) using the current process token SID.
func applyOwnerOnlyDACL(path string, isDir bool) error {
	tok := windows.GetCurrentProcessToken()
	tokUser, err := tok.GetTokenUser()
	if err != nil {
		return fmt.Errorf("get process token user: %w", err)
	}
	inherit := uint32(windows.NO_INHERITANCE)
	if isDir {
		inherit = windows.OBJECT_INHERIT_ACE | windows.CONTAINER_INHERIT_ACE
	}
	ea := []windows.EXPLICIT_ACCESS{
		{
			AccessPermissions: windows.GENERIC_ALL,
			AccessMode:        windows.GRANT_ACCESS,
			Inheritance:       inherit,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  windows.TRUSTEE_IS_USER,
				TrusteeValue: windows.TrusteeValueFromSID(tokUser.User.Sid),
			},
		},
	}
	acl, err := windows.ACLFromEntries(ea, nil)
	if err != nil {
		return fmt.Errorf("build owner-only ACL: %w", err)
	}
	if err := windows.SetNamedSecurityInfo(
		path,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil,
		nil,
		acl,
		nil,
	); err != nil {
		return fmt.Errorf("set owner-only DACL on %s: %w", path, err)
	}
	return nil
}

// CheckSecureDir inspects whether path exists and carries a readable owner DACL on Windows.
func CheckSecureDir(path string) (string, bool) {
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return "not_initialized", true
		}
		return "error", false
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return "ntfs_dacl_unknown", false
	}
	ctrl, _, err := sd.Control()
	if err != nil {
		return "ntfs_dacl_unknown", false
	}
	if ctrl&windows.SE_DACL_PROTECTED != 0 {
		return "ntfs_owner_dacl", true
	}
	return "ntfs_inherited_dacl", false
}

// MakeWritable clears FILE_ATTRIBUTE_READONLY on Windows so undo/delete succeeds cleanly.
func MakeWritable(path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	attrs, err := windows.GetFileAttributes(p)
	if err != nil {
		return err
	}
	if attrs&windows.FILE_ATTRIBUTE_READONLY != 0 {
		return windows.SetFileAttributes(p, attrs&^windows.FILE_ATTRIBUTE_READONLY)
	}
	return nil
}
