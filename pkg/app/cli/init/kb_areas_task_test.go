package init

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/atomicobject/rhizome/pkg/vault/taskdef"
)

// The kb add-on installs its weekly area task as a team module task whose
// free check is areas.mjs, landing only area notes (SPEC-0145 US5).
func TestKbInstallsTheAreasTask(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeProjectConfig(t, root, "notes:\n  includes: [\"**/*.md\"]\n", repoconfig.LocalWorkflowConfig{})
	_, err := runInit(t, RunOptions{Dir: root, AddAddon: "kb"})
	require.NoError(t, err)

	rel := ".rhizome/modules/kb/tasks/areas.yml"
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	require.NoError(t, err)
	def, err := taskdef.ParseDefinition(rel, data)
	require.NoError(t, err)
	require.Equal(t, "kb/areas", def.ID)
	require.Equal(t, taskdef.ScopeTeam, def.Scope)
	require.Equal(t, 7*24*time.Hour, def.Cadence)
	require.Equal(t, []string{"node", ".rhizome/modules/kb/scripts/areas.mjs", "check"}, def.Check.Command)
	require.Equal(t, []string{"areas/**/*.md"}, def.Writes)
	require.Contains(t, def.Prompt, "areas.mjs packet --top 5")
	require.Contains(t, def.Prompt, "top-level `selected` array holds the run's order, leaves first, and `packets` follows that order")
	require.Contains(t, def.Prompt, "Every area with no summary yet is included when it holds a claim its audience can see")
	require.Contains(t, def.Prompt, "`childrenNote`")
	for _, file := range []string{"scripts/areas.mjs", "scripts/lib/areas-core.mjs", "scripts/reads/areas.js", "actions/areas-verify.yaml", "views/knowledge/lib/areas-core.mjs", "views/knowledge/lib/outline.ts", "ontology/areas.graphql"} {
		require.FileExists(t, filepath.Join(root, ".rhizome", "modules", "kb", filepath.FromSlash(file)))
	}
	requireUpToDate(t, root)
}
