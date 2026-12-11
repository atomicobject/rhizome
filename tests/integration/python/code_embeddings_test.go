//go:build integration
// +build integration

package integration

import (
	"testing"

	"github.com/atomicobject/rhizome/tests/integration/internal/fixture"
)

func TestPython_CodeEmbeddings(t *testing.T) {
	t.Parallel()

	fixture.NewCodeEmbeddings(t).RequireSymbol(t, "src/todoapp/services/sync.py", "push_updates")
}
