package validationrun

import (
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/notemeta"
)

func testNoteMetadata(t testing.TB) notemeta.Indexer {
	t.Helper()
	return testkit.NoteMetadataIndexer(t)
}
