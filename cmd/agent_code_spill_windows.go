//go:build windows

package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// fallbackSpillLocation uses the current account's local app data directory on
// Windows rather than TEMP, which can point to a shared directory.
func fallbackSpillLocation() (root, dir string, ok bool) {
	cacheDir, err := os.UserCacheDir()
	if err != nil || cacheDir == "" {
		return "", "", false
	}
	return cacheDir, filepath.Join(cacheDir, "rhizome", spillDirName), true
}

func trustedSpillSIDs() (userSID, systemSID, adminSID *windows.SID, elevated bool, err error) {
	tok := windows.GetCurrentProcessToken()
	user, err := tok.GetTokenUser()
	if err != nil || user == nil || user.User.Sid == nil {
		return nil, nil, nil, false, fmt.Errorf("read current user SID: %w", err)
	}
	systemSID, err = windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return nil, nil, nil, false, fmt.Errorf("create local system SID: %w", err)
	}
	adminSID, err = windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return nil, nil, nil, false, fmt.Errorf("create administrators SID: %w", err)
	}
	return user.User.Sid, systemSID, adminSID, tok.IsElevated(), nil
}

// createPrivateDir creates dir atomically with a protected DACL granting access
// only to the current user, SYSTEM, and Administrators, so spill files inside
// even a shared vault directory never inherit other accounts' access.
func createPrivateDir(dir string) error {
	userSID, systemSID, adminSID, _, err := trustedSpillSIDs()
	if err != nil {
		return err
	}
	var entries []windows.EXPLICIT_ACCESS
	for _, sid := range []*windows.SID{userSID, systemSID, adminSID} {
		entries = append(entries, windows.EXPLICIT_ACCESS{
			AccessPermissions: windows.GENERIC_ALL,
			AccessMode:        windows.SET_ACCESS,
			Inheritance:       windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  windows.TRUSTEE_IS_UNKNOWN,
				TrusteeValue: windows.TrusteeValueFromSID(sid),
			},
		})
	}
	acl, err := windows.ACLFromEntries(entries, nil)
	if err != nil {
		return fmt.Errorf("build private ACL: %w", err)
	}
	sd, err := windows.NewSecurityDescriptor()
	if err != nil {
		return fmt.Errorf("create security descriptor: %w", err)
	}
	if err := sd.SetDACL(acl, true, false); err != nil {
		return fmt.Errorf("set private DACL: %w", err)
	}
	if err := sd.SetControl(windows.SE_DACL_PROTECTED, windows.SE_DACL_PROTECTED); err != nil {
		return fmt.Errorf("protect private DACL: %w", err)
	}
	sa := windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
	}
	pathPtr, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	if err := windows.CreateDirectory(pathPtr, &sa); err != nil {
		if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return os.ErrExist
		}
		return err
	}
	return nil
}

// verifyPrivateDir verifies that a Windows spill directory is a real directory
// owned by the current user (or Administrators when elevated) whose DACL does
// not grant access to any account outside {current user, SYSTEM, Administrators}.
func verifyPrivateDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("%s is a symlink or not a directory", dir)
	}
	userSID, systemSID, adminSID, elevated, err := trustedSpillSIDs()
	if err != nil {
		return err
	}
	sd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("inspect security descriptor for %s: %w", dir, err)
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil {
		return fmt.Errorf("read owner for %s: %w", dir, err)
	}
	if !owner.Equals(userSID) && !(elevated && owner.Equals(adminSID)) {
		return fmt.Errorf("%s is owned by another account", dir)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("read DACL for %s: %w", dir, err)
	}
	if dacl == nil {
		return fmt.Errorf("%s has a null DACL", dir)
	}
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return fmt.Errorf("read ACE %d for %s: %w", i, dir, err)
		}
		if ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return fmt.Errorf("%s has unsupported ACE type %d", dir, ace.Header.AceType)
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if !sid.Equals(userSID) && !sid.Equals(systemSID) && !sid.Equals(adminSID) {
			return fmt.Errorf("%s grants access to untrusted account %s", dir, sid.String())
		}
	}
	return nil
}
