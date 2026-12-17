//go:build !cgo || !fts5

package publisher

import (
	"testing"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

type stubSnapshotReader struct{}

func openSnapshotForTest(t *testing.T, _ string, _ hosted.Snapshot) *stubSnapshotReader {
	t.Helper()
	t.Skip("requires cgo and fts5 build tags")
	return nil
}

func searchSnapshotForTest(t *testing.T, _ *stubSnapshotReader, _ string) []string {
	t.Helper()
	t.Skip("requires cgo and fts5 build tags")
	return nil
}

func readSnapshotForTest(t *testing.T, _ *stubSnapshotReader, _ string) []byte {
	t.Helper()
	t.Skip("requires cgo and fts5 build tags")
	return nil
}
