package sourcetxn

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	namespaceadmission "github.com/atomicobject/rhizome/pkg/sourcetxn/admission"
	"github.com/stretchr/testify/require"
)

// observeSyncs reports what is on disk at each ordering point and counts the
// full syncs. A power loss can only lose writes made after the last point.
func observeSyncs(t *testing.T, root string) (points *[]string, full *int) {
	t.Helper()
	points, full = new([]string), new(int)
	durable, ordered := durableSyncs, orderedSyncs
	t.Cleanup(func() { durableSyncs, orderedSyncs = durable, ordered })
	durableSyncs.file = func(file *os.File) error { *full++; return durable.file(file) }
	durableSyncs.directory = func(path string) error { *full++; return durable.directory(path) }
	orderedSyncs.order = func(path string) error {
		*points = append(*points, describeTransaction(t, root))
		return ordered.order(path)
	}
	return points, full
}

func describeTransaction(t *testing.T, root string) string {
	t.Helper()
	exists := func(path string) bool { _, err := os.Lstat(path); return err == nil }
	journals, err := filepath.Glob(filepath.Join(root, ".rhizome", "repair-journal", "v1", "*"))
	require.NoError(t, err)
	require.Len(t, journals, 1)
	manifest, err := readRepairJournalManifest(journals[0])
	if errors.Is(err, os.ErrNotExist) {
		return "announcing"
	}
	require.NoError(t, err)
	artifacts, saved := 0, 0
	for _, entry := range manifest.Entries {
		for _, path := range []string{entry.BackupPath, entry.StagePath} {
			if path != "" && exists(path) {
				artifacts++
			}
		}
		content, err := os.ReadFile(filepath.Join(root, entry.Path))
		require.NoError(t, err)
		if string(content) == "new" {
			saved++
		}
	}
	_, detached, err := namespaceadmission.ParseCleanupName(filepath.Base(journals[0]))
	require.NoError(t, err)
	return fmt.Sprintf("owned=%d artifacts=%d saved=%d committed=%t detached=%t", len(manifest.OwnedArtifacts),
		artifacts, saved, exists(filepath.Join(journals[0], "COMMITTED")), detached)
}

func TestSaveOrdersEachStepAndWaitsForTheDriveOnce(t *testing.T) {
	root, options, intent := sourceFixture(t)
	points, full := observeSyncs(t, root)
	require.NoError(t, applySourceFixture(context.Background(), root, intent, options))
	require.Equal(t, []string{
		"announcing",
		"owned=0 artifacts=0 saved=0 committed=false detached=false",
		"owned=0 artifacts=4 saved=0 committed=false detached=false",
		"owned=4 artifacts=4 saved=0 committed=false detached=false",
		"owned=4 artifacts=2 saved=2 committed=false detached=false",
		"owned=4 artifacts=0 saved=2 committed=true detached=false",
		"owned=4 artifacts=0 saved=2 committed=true detached=true",
	}, *points)
	require.Equal(t, 1, *full, "only the commit marker waits for the drive")
}

func TestRenamesWaitForEveryFlush(t *testing.T) {
	points := 0
	original := orderedSyncs.order
	t.Cleanup(func() { orderedSyncs.order = original })
	orderedSyncs.order = func(string) error { points++; return nil }
	for name, test := range map[string]struct {
		manifest Manifest
		want     int
	}{
		"edit":      {Manifest{}, 1},
		"rename":    {Manifest{Renamed: []Rename{{From: "a.md", To: "b.md"}}}, 0},
		"namespace": {Manifest{Namespace: &NamespacePurpose{}}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			points = 0
			require.NoError(t, syncsFor(t.TempDir(), test.manifest, nil).order(""))
			require.Equal(t, test.want, points)
		})
	}
}
