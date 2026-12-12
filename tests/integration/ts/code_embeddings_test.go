//go:build integration
// +build integration

package integration

import (
	"testing"

	"github.com/atomicobject/rhizome/tests/integration/internal/fixture"
)

func TestTS_CodeEmbeddings(t *testing.T) {
	t.Parallel()

	fixture.NewCodeEmbeddings(t).RequireSymbol(t, "tsapp/src/components/SomeComponent.tsx", "SomeComponent")
}
