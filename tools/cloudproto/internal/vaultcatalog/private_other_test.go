//go:build !unix

package vaultcatalog

import (
	"errors"
	"testing"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func TestCatalogRequiresPrivateStorage(t *testing.T) {
	var c Catalog
	if err := c.initStore(t.TempDir(), [32]byte{42}); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected denial without POSIX ownership checks, got %v", err)
	}
}
