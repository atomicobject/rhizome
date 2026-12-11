package identifierreconcile

import (
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/notemeta"
)

func testNoteMetadata(t *testing.T) notemeta.Indexer {
	t.Helper()
	return testkit.NoteMetadataIndexer(t)
}
