package indexcore_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/atomicobject/rhizome/pkg/app/indexcore"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"
)

// changingWriter changes the vault right after the first ownership commit.
type changingWriter struct {
	indexcore.Writer
	change func()
}

func (w *changingWriter) SubmitOwnershipTransitions(ctx context.Context, transitions []sqlite.OwnershipTransition) (sqlite.OwnershipTransitionResult, error) {
	result, err := w.Writer.SubmitOwnershipTransitions(ctx, transitions)
	if w.change != nil {
		w.change()
		w.change = nil
	}
	return result, err
}

func TestCompletePublicationSeesAffectedNotesChangeAfterItsWalk(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		change func(source, target string) error
		want   []string
	}{
		"the deleted note returns": {
			change: func(_, target string) error { return os.WriteFile(target, []byte("# Target\n"), 0o600) },
			want:   []string{"notes/source.md", "notes/target.md", "notes/untouched.md"},
		},
		"its referring note changes case": {
			change: func(source, _ string) error {
				return os.Rename(source, filepath.Join(filepath.Dir(source), "SOURCE.md"))
			},
			want: []string{"notes/SOURCE.md", "notes/untouched.md"},
		},
		"its referring note is ignored": {
			change: func(source, _ string) error {
				return os.WriteFile(filepath.Join(filepath.Dir(source), "../.rhizome/ignore"), []byte("notes/source.md\n"), 0o600)
			},
			want: []string{"notes/untouched.md"},
		},
		"its referring note becomes a link to another file": {
			change: func(source, _ string) error {
				other := filepath.Join(filepath.Dir(source), "other.txt")
				if err := os.Rename(source, other); err != nil {
					return err
				}
				return os.Symlink(other, source)
			},
			want: []string{"notes/source.md", "notes/untouched.md"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			if runtime.GOOS == "windows" && name == "its referring note becomes a link to another file" {
				t.Skip("symlinks need a privilege on Windows")
			}
			f := newFixture(t)
			f.publish(t, f.request)
			source, target := filepath.Join(f.root, "notes/source.md"), filepath.Join(f.root, "notes/target.md")
			require.NoError(t, os.Remove(target))
			discovery, err := indexcore.Discover(t.Context(), f.request, f.store)
			require.NoError(t, err)
			require.True(t, discovery.FullDiscovery)
			writer := &changingWriter{Writer: f.writer, change: func() { require.NoError(t, test.change(source, target)) }}
			_, err = indexcore.Publish(t.Context(), f.lease, f.request, discovery, f.service, f.store, writer, indexcore.PublishOptions{})
			require.NoError(t, err)
			indexed, err := f.store.CurrentNoteMetadataPaths(t.Context())
			require.NoError(t, err)
			require.ElementsMatch(t, test.want, indexed)
		})
	}
}
