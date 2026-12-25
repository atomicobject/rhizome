package indexlock

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/atomicobject/rhizome/pkg/fileio"
)

func uncleanStopPath(lockPath string) string { return lockPath + ".unclean" }

// UncleanStop reports that a vault writer died while it held the index lock,
// and that no ClearUncleanStop has followed. An unreadable marker counts.
func (l *Lease) UncleanStop() bool {
	_, err := os.Stat(uncleanStopPath(l.state.lockPath))
	return !errors.Is(err, fs.ErrNotExist)
}

// ClearUncleanStop records that the database was found intact.
func (l *Lease) ClearUncleanStop() error {
	if err := os.Remove(uncleanStopPath(l.state.lockPath)); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func acquireAfterStale(lockPath string, owner LockData, ownerJSON []byte, vaultWriter bool, stillStale func([]byte) bool) (func() error, bool, error) {
	var release func() error
	var acquired bool
	err := withLockGuard(lockPath, func() error {
		current, err := fileio.ReadFile(lockPath)
		if err != nil {
			if !os.IsNotExist(err) {
				return err
			}
		} else if !stillStale(current) {
			return nil
		} else if vaultWriter {
			// Before the takeover, so a crash in between cannot lose the evidence.
			if err := os.WriteFile(uncleanStopPath(lockPath), nil, 0o644); err != nil {
				return fmt.Errorf("record unclean stop: %w", err)
			}
		}
		var publishErr error
		if err == nil {
			publishErr = replaceLockMetadata(lockPath, ownerJSON)
		} else {
			publishErr = publishLockMetadata(lockPath, ownerJSON)
		}
		if publishErr != nil {
			if os.IsExist(publishErr) {
				return nil
			}
			return publishErr
		}
		release = func() error { return removeLockFileIfOwner(lockPath, owner) }
		acquired = true
		return nil
	})
	if errors.Is(err, errGuardBusy) {
		return nil, false, nil
	}
	return release, acquired, err
}
