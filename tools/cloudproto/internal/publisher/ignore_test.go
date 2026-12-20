package publisher

import (
	"maps"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/vault/ignore"
)

func TestProjectionExclusionsMatchRhizome(t *testing.T) {
	t.Parallel()
	expected := map[string]struct{}{}
	for _, dir := range ignore.DefaultIgnoreDirnames() {
		if !strings.HasPrefix(dir, ".") {
			expected[dir] = struct{}{}
		}
	}
	if !maps.Equal(expected, infrastructureDirs) || (TreeEntry{Mode: "100644", Path: "a/" + ignore.SystemContextFilename}).IsProjectedNote() {
		t.Fatal("cloud projection exclusions no longer match Rhizome")
	}
}
