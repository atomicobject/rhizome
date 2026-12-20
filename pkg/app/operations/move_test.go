package operations_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/mocks"
	actions "github.com/atomicobject/rhizome/pkg/app/operations"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/assert"
)

type moveStubVault struct {
	path    string
	name    string
	err     error
	nameErr error
}

func (s moveStubVault) DefaultName() (string, error) {
	if s.nameErr != nil {
		return "", s.nameErr
	}
	if s.name != "" {
		return s.name, nil
	}
	return "", nil
}
func (s moveStubVault) SetDefaultName(string) error { return nil }
func (s moveStubVault) Path() (string, error) {
	if s.err != nil {
		return "", s.err
	}
	return s.path, nil
}
func (s moveStubVault) Definition() (obsidian.VaultDefinition, error) {
	if s.err != nil {
		return obsidian.VaultDefinition{}, s.err
	}
	return obsidian.VaultDefinition{Name: s.name, Path: s.path}, nil
}

func TestMoveNotes_SingleMoveNoBacklinks(t *testing.T) {
	t.Parallel()
	vaultDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(vaultDir, "Note.md"), []byte("body"), 0o644); err != nil {
		t.Fatalf("seed note: %v", err)
	}

	uri := &mocks.MockUriManager{}
	summary, err := actions.MoveNotes(moveStubVault{path: vaultDir}, uri, actions.MoveParams{
		NoteMetadata: namespaceTestMetadata(t), PostApplyRefresher: namespaceTestRefresher(t, vaultDir),
		Moves: []actions.MoveRequest{
			{Source: "Note.md", Target: "Folder/Note.md"},
		},
	})

	assert.NoError(t, err)
	assert.Len(t, summary.Results, 1)
	assert.Equal(t, "Folder/Note.md", summary.Results[0].Target)
	assert.Equal(t, 0, summary.TotalLinkUpdates)

	_, statErr := os.Stat(filepath.Join(vaultDir, "Folder/Note.md"))
	assert.NoError(t, statErr)
	_, oldErr := os.Stat(filepath.Join(vaultDir, "Note.md"))
	assert.Error(t, oldErr)
	uri.AssertNotCalled(t, "Construct")
	uri.AssertNotCalled(t, "Execute")
}

func TestMoveNotes_BulkMoveWithBacklinks(t *testing.T) {
	t.Parallel()
	vaultDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(vaultDir, "One.md"), []byte("# One"), 0o644); err != nil {
		t.Fatalf("seed one: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vaultDir, "Two.md"), []byte("# Two"), 0o644); err != nil {
		t.Fatalf("seed two: %v", err)
	}
	ref := "Links [[One]] and [[Two]] plus [md](One.md)"
	if err := os.WriteFile(filepath.Join(vaultDir, "Ref.md"), []byte(ref), 0o644); err != nil {
		t.Fatalf("seed ref: %v", err)
	}

	uri := &mocks.MockUriManager{}
	summary, err := actions.MoveNotes(moveStubVault{path: vaultDir}, uri, actions.MoveParams{
		NoteMetadata: namespaceTestMetadata(t), PostApplyRefresher: namespaceTestRefresher(t, vaultDir),
		Moves: []actions.MoveRequest{
			{Source: "One", Target: "Dest/One"},
			{Source: "Two.md", Target: "Dest/Two.md"},
		},
		UpdateBacklinks: true,
	})

	assert.NoError(t, err)
	assert.Equal(t, 2, len(summary.Results))
	assert.GreaterOrEqual(t, summary.TotalLinkUpdates, 3)

	updated, readErr := os.ReadFile(filepath.Join(vaultDir, "Ref.md"))
	assert.NoError(t, readErr)
	assert.Contains(t, string(updated), "[[Dest/One]]")
	assert.Contains(t, string(updated), "[[Dest/Two]]")
	assert.Contains(t, string(updated), "(Dest/One.md)")
	uri.AssertNotCalled(t, "Construct")
	uri.AssertNotCalled(t, "Execute")
}

func TestMoveNotes_ShouldOpenSingle(t *testing.T) {
	t.Parallel()
	vaultDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(vaultDir, "Note.md"), []byte("body"), 0o644); err != nil {
		t.Fatalf("seed note: %v", err)
	}

	uri := &mocks.MockUriManager{}
	uri.On("Construct", "obsidian://open", map[string]string{"file": "Renamed.md", "vault": "vault"}).Return("obsidian://open?vault=vault&file=Renamed.md")
	uri.On("Execute", "obsidian://open?vault=vault&file=Renamed.md").Return(nil)

	_, err := actions.MoveNotes(moveStubVault{path: vaultDir, name: "vault"}, uri, actions.MoveParams{
		NoteMetadata: namespaceTestMetadata(t), PostApplyRefresher: namespaceTestRefresher(t, vaultDir),
		Moves:      []actions.MoveRequest{{Source: "Note.md", Target: "Renamed.md"}},
		ShouldOpen: true,
	})

	assert.NoError(t, err)
	uri.AssertExpectations(t)
}

func TestMoveNotes_DuplicateTargets(t *testing.T) {
	t.Parallel()
	vaultDir := t.TempDir()
	uri := &mocks.MockUriManager{}
	if err := os.WriteFile(filepath.Join(vaultDir, "One.md"), []byte("one"), 0o644); err != nil {
		t.Fatalf("write one: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vaultDir, "Two.md"), []byte("two"), 0o644); err != nil {
		t.Fatalf("write two: %v", err)
	}

	_, err := actions.MoveNotes(moveStubVault{path: vaultDir}, uri, actions.MoveParams{
		NoteMetadata: namespaceTestMetadata(t), PostApplyRefresher: namespaceTestRefresher(t, vaultDir),
		Moves: []actions.MoveRequest{
			{Source: "One", Target: "Dest/Note"},
			{Source: "Two", Target: "Dest/Note"},
		},
	})

	assert.EqualError(t, err, "duplicate target Dest/Note.md for sources One.md and Two.md")
	for name, want := range map[string]string{"One.md": "one", "Two.md": "two"} {
		got, readErr := os.ReadFile(filepath.Join(vaultDir, name))
		assert.NoError(t, readErr)
		assert.Equal(t, want, string(got))
	}
	_, destErr := os.Stat(filepath.Join(vaultDir, "Dest"))
	assert.ErrorIs(t, destErr, os.ErrNotExist)
}

func TestMoveNotes_BacklinkRewriteFolderSpecific(t *testing.T) {
	t.Parallel()
	vaultDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(vaultDir, "Folder"), 0o755); err != nil {
		t.Fatalf("make folder: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(vaultDir, "Archive"), 0o755); err != nil {
		t.Fatalf("make archive: %v", err)
	}

	notePath := filepath.Join(vaultDir, "Folder", "Note.md")
	if err := os.WriteFile(notePath, []byte("# body"), 0o644); err != nil {
		t.Fatalf("seed note: %v", err)
	}
	refContent := strings.Join([]string{
		"[[Folder/Note]]",
		"[[Folder/Note#Heading]]",
		"[[Folder/Note#^block|Alias]]",
		"[md](Folder/Note.md#h)",
		"[[Note]]",
	}, "\n")
	refPath := filepath.Join(vaultDir, "Ref.md")
	if err := os.WriteFile(refPath, []byte(refContent), 0o644); err != nil {
		t.Fatalf("seed ref: %v", err)
	}

	uri := &mocks.MockUriManager{}
	summary, err := actions.MoveNotes(moveStubVault{path: vaultDir}, uri, actions.MoveParams{
		NoteMetadata: namespaceTestMetadata(t), PostApplyRefresher: namespaceTestRefresher(t, vaultDir),
		Moves:           []actions.MoveRequest{{Source: "Folder/Note", Target: "Archive/Note"}},
		UpdateBacklinks: true,
	})
	assert.NoError(t, err)
	assert.Greater(t, summary.TotalLinkUpdates, 0)

	updated, readErr := os.ReadFile(refPath)
	assert.NoError(t, readErr)
	updatedStr := string(updated)
	assert.Contains(t, updatedStr, "[[Archive/Note]]")
	assert.Contains(t, updatedStr, "[[Archive/Note#Heading]]")
	assert.Contains(t, updatedStr, "[[Archive/Note#^block|Alias]]")
	assert.Contains(t, updatedStr, "(Archive/Note.md#h)")
	assert.Contains(t, updatedStr, "[[Note]]") // bare note name should remain untouched
}

func TestMoveNotes_DuplicateBasenameSkipsBareLinks(t *testing.T) {
	t.Parallel()
	vaultDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(vaultDir, "Folder"), 0o755); err != nil {
		t.Fatalf("make folder: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(vaultDir, "Area"), 0o755); err != nil {
		t.Fatalf("make area: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vaultDir, "Area", "Old Note.md"), []byte("# root"), 0o644); err != nil {
		t.Fatalf("write root note: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vaultDir, "Folder", "Old Note.md"), []byte("# other"), 0o644); err != nil {
		t.Fatalf("write folder note: %v", err)
	}

	refContent := strings.Join([]string{
		"[[Old Note]]",           // ambiguous, should not rewrite
		"[md](Area/Old Note.md)", // fully-qualified, should rewrite
		"[[Folder/Old Note]]",    // should stay untouched
	}, "\n")
	refPath := filepath.Join(vaultDir, "Ref.md")
	if err := os.WriteFile(refPath, []byte(refContent), 0o644); err != nil {
		t.Fatalf("write ref: %v", err)
	}

	uri := &mocks.MockUriManager{}
	summary, err := actions.MoveNotes(moveStubVault{path: vaultDir}, uri, actions.MoveParams{
		NoteMetadata: namespaceTestMetadata(t), PostApplyRefresher: namespaceTestRefresher(t, vaultDir),
		Moves:           []actions.MoveRequest{{Source: "Area/Old Note", Target: "Area/Renamed Note"}},
		UpdateBacklinks: true,
	})
	assert.NoError(t, err)
	assert.Equal(t, 1, len(summary.Results))

	updated, readErr := os.ReadFile(refPath)
	assert.NoError(t, readErr)
	updatedStr := string(updated)
	assert.Contains(t, updatedStr, "[md](Area/Renamed Note.md)")
	assert.Contains(t, updatedStr, "[[Old Note]]")
	assert.Contains(t, updatedStr, "[[Folder/Old Note]]")
	assert.NotContains(t, updatedStr, "[[Renamed Note]]")
}
