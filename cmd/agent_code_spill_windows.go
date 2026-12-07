//go:build windows

package cmd

import (
	"fmt"
	"os"
	"path/filepath"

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

// verifyPrivateDir verifies that a Windows spill directory is a real directory
// with a present DACL owned by the current user (or Administrators when the
// process is elevated).
func verifyPrivateDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("%s is a symlink or not a directory", dir)
	}
	sd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("inspect security descriptor for %s: %w", dir, err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("read DACL for %s: %w", dir, err)
	}
	if dacl == nil {
		return fmt.Errorf("%s has a null DACL", dir)
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil {
		return fmt.Errorf("read owner for %s: %w", dir, err)
	}
	tok := windows.GetCurrentProcessToken()
	user, err := tok.GetTokenUser()
	if err != nil || user == nil || user.User.Sid == nil {
		return fmt.Errorf("read current user SID: %w", err)
	}
	if owner.Equals(user.User.Sid) {
		return nil
	}
	if tok.IsElevated() {
		if adminSID, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid); err == nil && owner.Equals(adminSID) {
			return nil
		}
	}
	return fmt.Errorf("%s is owned by another account", dir)
}
