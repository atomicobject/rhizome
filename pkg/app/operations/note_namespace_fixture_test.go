package operations_test

import (
	"github.com/atomicobject/rhizome/pkg/app/validationproduct"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/notemeta"

	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

type namespaceVault struct{ path, name string }

func (v namespaceVault) DefaultName() (string, error) { return v.name, nil }
func (v namespaceVault) SetDefaultName(string) error  { return nil }
func (v namespaceVault) Path() (string, error)        { return v.path, nil }
func (v namespaceVault) Definition() (obsidian.VaultDefinition, error) {
	return obsidian.VaultDefinition{Name: v.name, Path: v.path}, nil
}

func namespaceTestMetadata(t *testing.T) notemeta.Indexer {
	t.Helper()
	return testkit.NoteMetadataIndexer(t)
}

func namespaceTestRefresher(t *testing.T, root string) validationproduct.ValidationProjectionPostApplyRefresher {
	t.Helper()
	return validationproduct.ValidationProjectionPostApplyRefresher{
		VaultPath: root, VaultDef: obsidian.VaultDefinition{Path: root},
		NoteMetadata: namespaceTestMetadata(t), NoteReader: &obsidian.Note{},
	}
}
