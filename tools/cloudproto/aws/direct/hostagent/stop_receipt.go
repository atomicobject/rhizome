package hostagent

import (
	"errors"
	"os"
	"path/filepath"
)

// Only ambiguous starts need receipts. Keep them for the host's lifetime,
// outside /run, so a retry after a lost stop reply or reboot can distinguish
// a verified stop from a launch that has not reached the host yet.
func (r *Runtime) stopReceipt(handle string) string {
	return filepath.Join(r.stateDir(), "stopped-"+handle)
}

func (r *Runtime) hasStopReceipt(handle string) bool {
	path := r.stopReceipt(handle)
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || !verifyOwnedByCurrentUser(fi) ||
		fi.Mode().Perm() != 0o600 || fi.Size() != int64(len(handle)) {
		return false
	}
	raw, err := os.ReadFile(path)
	return err == nil && string(raw) == handle
}

func (r *Runtime) recordStop(handle string) error {
	if err := os.MkdirAll(r.stateDir(), 0o700); err != nil {
		return err
	}
	dir, err := os.Open(r.stateDir())
	if err != nil {
		return err
	}
	defer dir.Close()
	f, err := os.CreateTemp(r.stateDir(), ".stop-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.WriteString(handle)
	if err := errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), r.stopReceipt(handle)); err != nil {
		return err
	}
	return dir.Sync()
}

func (r *Runtime) reserveSandboxDir(handle string) (string, error) {
	if err := os.MkdirAll(r.runDir(), 0o700); err != nil {
		return "", &StartError{Stage: StageSandboxPrepare, PreBoot: true}
	}
	dir := filepath.Join(r.runDir(), handle)
	if err := os.Mkdir(dir, 0o700); err != nil {
		// An existing directory may belong to an earlier live attempt.
		return "", &StartError{Stage: StageSandboxPrepare, PreBoot: !errors.Is(err, os.ErrExist)}
	}
	if _, err := os.Lstat(r.stopReceipt(handle)); !errors.Is(err, os.ErrNotExist) {
		_ = os.Remove(dir)
		return "", &StartError{Stage: StageSandboxPrepare, PreBoot: true}
	}
	return dir, nil
}
