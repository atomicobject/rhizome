//go:build !darwin

package sourcetxn

import "os"

// flushFile is already durable here. Only macOS separates handing writes to the
// drive from persisting them.
func flushFile(file *os.File) error { return file.Sync() }

// orderWrites has nothing to do once every earlier flush was durable.
func orderWrites(string) error { return nil }
