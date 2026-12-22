package sourcetxn

import "os"

// transactionSyncs says how a transaction keeps an earlier write ahead of the
// ones that depend on it. Recovery relies on that order after a power loss, not
// on each step being persisted before the next one starts.
type transactionSyncs struct {
	file      func(*os.File) error
	directory func(path string) error
	// order runs after a group of file and directory flushes and before the next
	// group. path must be on the drive that received them.
	order func(path string) error
}

var (
	// durableSyncs waits for the drive on every flush, so nothing is left to order.
	durableSyncs = transactionSyncs{
		file: (*os.File).Sync, directory: syncDirectory, order: func(string) error { return nil },
	}
	// orderedSyncs leaves persisting to the full sync that publishes the commit
	// marker. A full sync costs about 5 ms on macOS and a save had 31 of them.
	orderedSyncs = transactionSyncs{file: flushFile, directory: flushDirectory, order: orderWrites}
)

// syncsFor falls back to durable flushes in two cases. orderWrites on the
// journal's drive cannot order writes on another one. And a rename's source must
// be gone before its destination exists: recovery refuses to choose between two.
func syncsFor(journalDir string, manifest Manifest, parents []string) transactionSyncs {
	if manifest.Namespace != nil || len(manifest.Renamed) > 0 || !sameDrive(journalDir, parents) {
		return durableSyncs
	}
	return orderedSyncs
}
