package indexlock

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/atomicobject/rhizome/pkg/fileio"
)

func uncleanStopPath(lockPath string) string { return lockPath + ".unclean" }

// UncleanStop identifies the last time a vault writer died while it held the
// index lock, or MarkUnclean ran, and is empty when neither happened. A reader
// compares it with the one it last acted on, so several databases can each act
// on the same stop.
func (l *Lease) UncleanStop() (string, error) {
	id, err := fileio.ReadFile(uncleanStopPath(l.state.lockPath))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return string(id), err
}

// MarkUnclean asks for the same attention a dead writer does. It is a file, so
// it works when the database itself cannot be written.
func (l *Lease) MarkUnclean() error { return markUnclean(l.state.lockPath) }

func markUnclean(lockPath string) error {
	marker := uncleanStopPath(lockPath)
	// A crash in between leaves a stale lock, whose takeover marks again.
	if err := os.Remove(marker); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return publishLockMetadata(marker, []byte(rand.Text()))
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
			if err := markUnclean(lockPath); err != nil {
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
