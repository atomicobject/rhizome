package init

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/app/indexing"
	"github.com/atomicobject/rhizome/pkg/indexstore"
	"github.com/atomicobject/rhizome/pkg/noteformat/builtin"
	"github.com/atomicobject/rhizome/pkg/ontology"
	ontologyquery "github.com/atomicobject/rhizome/pkg/ontology/query"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

// Proves that installing ao-kb and dropping YAML RECORD files in model/ requires
// neither manual model/**/*.yaml entries in notes.includes nor refresh-bindings:
// plain unified indexing discovers, indexes, and serves KbItem/KbClaim/KbRule
// over GraphQL while honoring .rhizome/ignore and leaving unrelated YAML files out.
func TestAOKBAutomaticRecordDiscoveryViaPlainIndex(t *testing.T) {
	cases := []struct {
		name      string
		configYML string
	}{
		{
			name:      "omitted notes.includes",
			configYML: "notes:\n  links: wikilinks\n",
		},
		{
			name:      "explicit markdown-only notes.includes",
			configYML: "notes:\n  includes:\n    - '**/*.md'\n  links: wikilinks\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			root := machineRunRepo(t)
			_, err := Apply(RunOptions{
				Dir:      root,
				Workflow: "none",
				Addons:   "ao-kb",
				Agents:   "none",
				Search:   "off",
			})
			require.NoError(t, err)

			// Write config with NO model/**/*.yaml and do NOT run refresh-bindings.
			require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte(tc.configYML), 0o644))
			require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "ignore"), []byte("model/ignored.yaml\n"), 0o644))

			require.NoError(t, os.MkdirAll(filepath.Join(root, "model"), 0o755))
			require.NoError(t, os.MkdirAll(filepath.Join(root, "config"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(root, "model", "foo.yaml"), []byte(`items:
  - id: comp-intake
    kind: component
    name: Intake Service
    surfaceKind: api
    enforces: [INV-IDEM]
rules:
  - id: INV-IDEM
    ruleKind: invariant
    title: Require idempotency key
    severity: high
    appliesToSurfaceKinds: [api]
claims:
  - id: clm-intake-01
    kind: decision
    headline: Use idempotency keys on all intake POSTs
    status: active
    subjects: [comp-intake]
`), 0o644))
			require.NoError(t, os.WriteFile(filepath.Join(root, "model", "ignored.yaml"), []byte(`items:
  - id: comp-ignored
    kind: component
    name: Ignored Component
`), 0o644))
			require.NoError(t, os.WriteFile(filepath.Join(root, "config", "unrelated.yaml"), []byte(`items:
  - id: comp-unrelated
    kind: component
    name: Unrelated YAML
`), 0o644))

			// Verify selection.json was never created and config.yml has no model glob.
			require.NoFileExists(t, filepath.Join(root, ".rhizome", "modules", "ao-kb", "bindings", "selection.json"))
			resolved, err := repoconfig.Load(root)
			require.NoError(t, err)
			vaultDef := repoconfig.LocalConfigToDefinition(root, resolved.Local)
			require.Contains(t, vaultDef.Includes, "model/**/*.yaml")
			require.Contains(t, vaultDef.Includes, "products/*/model/**/*.yaml")

			lease, acquired, err := indexlock.TryAcquireLease(root, indexlock.AcquireOptions{Role: "test/auto-record-discovery"})
			require.NoError(t, err)
			require.True(t, acquired)
			defer func() { _ = lease.Release() }()

			noteMeta := testkit.NoteMetadataIndexer(t)
			require.NoError(t, indexing.RunUnifiedCore(ctx, lease, indexing.UnifiedOptions{
				VaultPath:             root,
				VaultDef:              vaultDef,
				Config:                &resolved,
				NoteMetadata:          noteMeta,
				SkipConfigPersistence: true,
			}))

			store, cleanup, err := indexstore.Open(root, indexstore.Options{Access: indexstore.ReadOnly, RequireEnabled: false})
			require.NoError(t, err)
			defer cleanup()

			notePaths, err := store.NotePaths(ctx)
			require.NoError(t, err)
			require.Contains(t, notePaths, "model/foo.yaml")
			require.NotContains(t, notePaths, "model/ignored.yaml")
			require.NotContains(t, notePaths, "config/unrelated.yaml")

			runtime, err := ontology.PublishedRuntimeWithStore(ctx, noteMeta, vaultDef, store)
			require.NoError(t, err)
			formats, err := builtin.NewRuntime()
			require.NoError(t, err)
			exec, err := ontologyquery.BuildExecutableSchema(runtime.Schema)
			require.NoError(t, err)

			prepared, errs := ontologyquery.Prepare(exec, `{
				kbItem(first: 10) { aoId name notePath }
				kbRule(first: 10) { aoId title }
				kbClaim(first: 10) { aoId headline }
			}`)
			require.Empty(t, errs)
			result := ontologyquery.ExecutePrepared(ctx, ontologyquery.Deps{
				VaultDef:    vaultDef,
				NoteReader:  &obsidian.Note{},
				NoteFormats: formats,
				Store:       store,
			}, runtime.Schema, exec, prepared)
			require.Empty(t, result.Errors)

			var payload struct {
				KbItem  []struct{ AoID, Name, NotePath string } `json:"kbItem"`
				KbRule  []struct{ AoID, Title string }          `json:"kbRule"`
				KbClaim []struct{ AoID, Headline string }       `json:"kbClaim"`
			}
			raw, err := json.Marshal(result.Data)
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal(raw, &payload))

			require.Len(t, payload.KbItem, 1)
			require.Equal(t, "comp-intake", payload.KbItem[0].AoID)
			require.Equal(t, "model/foo.yaml", payload.KbItem[0].NotePath)
			require.Len(t, payload.KbRule, 1)
			require.Equal(t, "INV-IDEM", payload.KbRule[0].AoID)
			require.Len(t, payload.KbClaim, 1)
			require.Equal(t, "clm-intake-01", payload.KbClaim[0].AoID)
		})
	}
}
