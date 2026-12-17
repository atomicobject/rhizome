//go:build cgo && fts5

package publisher

import (
	"context"
	"testing"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
)

func openSnapshotForTest(t *testing.T, vault string, snap hosted.Snapshot) *snapshot.Reader {
	t.Helper()
	r, _, err := snapshot.Open(context.Background(), vault, snap.Revision, snapshot.Key(snap.Key), snap.Ciphertext)
	if err != nil {
		t.Fatalf("snapshot.Open(%s, %s): %v", vault, snap.Revision, err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

func searchSnapshotForTest(t *testing.T, r *snapshot.Reader, query string) []string {
	t.Helper()
	handles, err := r.Search(context.Background(), query)
	if err != nil {
		t.Fatalf("snapshot.Search(%q): %v", query, err)
	}
	return handles
}

func readSnapshotForTest(t *testing.T, r *snapshot.Reader, handle string) []byte {
	t.Helper()
	body, err := r.Note(handle)
	if err != nil {
		t.Fatalf("snapshot.Read(%q): %v", handle, err)
	}
	return body
}
