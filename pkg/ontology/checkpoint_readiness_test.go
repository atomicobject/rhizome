package ontology

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestCheckpointAdversarialTamperCrashAndRecovery(t *testing.T) {
	const baseSchema = `
type Record @node(paths: ["notes/*.md"]) @traversal(intents: ["docs_for_code"], includeAmbient: true) {
  code: String!
  peer: Record @link(inverse: "peer")
}
type Alternate @node(matches: ["type:Alternate"]) {
  code: String!
}
type Item @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["model/*.yaml"], select: "items", key: {field: "id"}, title: ["name"], space: "test", logicalKind: "item") {
  id: String! @field(path: "id")
  name: String! @field(path: "name")
  target: String @field(path: "target") @references(to: ["Record"], targetKey: "code", mode: TOLERANT, values: VALUE, edge: {name: "targets"})
}
`
	setupVault := func(t *testing.T) (string, *semdb.Store, notemeta.Indexer, string, obsidian.VaultDefinition, *recordingDeltaQueue) {
		t.Helper()
		ctx := context.Background()
		root := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte("notes:\n  includes: [\"notes/*.md\", \"model/*.yaml\"]\n"), 0o644))
		writeOntologySchema(t, root, baseSchema)
		writeOntologyNote(t, root, "notes/a.md", "---\ncode: A1\n---\n# A\n")
		writeOntologyNote(t, root, "notes/b.md", "---\ncode: B1\npeer: \"[[a]]\"\n---\n# B\n")
		writeOntologyNote(t, root, "notes/c.md", "---\ncode: C1\n---\n# C\n")
		writeOntologyNote(t, root, "notes/bad.md", "# Missing required code\n")
		writeOntologyNote(t, root, "model/items.yaml", "items:\n  - id: item-1\n    name: Item One\n    target: A1\n")

		store, err := semdb.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, store.Close()) })
		indexer := testkit.NoteMetadataIndexer(t)
		formats, err := indexer.FormatRuntime()
		require.NoError(t, err)
		providerHash := OntologyProviderHash(formats)
		vault := obsidian.VaultDefinition{
			Root:     root,
			Includes: []string{"notes/*.md", "model/*.yaml"},
			Links:    obsidian.LinkTypeBoth,
		}
		queue := &recordingDeltaQueue{store: store}
		_, err = indexer.EnsureIndexed(ctx, vault, &obsidian.Note{}, store)
		require.NoError(t, err)
		res, err := syncPublishedPathsForTest(ctx, indexer, vault, &obsidian.Note{}, store, queue, nil, nil)
		require.NoError(t, err)
		require.NotNil(t, res.Schema, "test schema must compile cleanly: %v", res.Issues)
		ready, err := store.GetOntologyReadiness(ctx, providerHash)
		require.NoError(t, err)
		require.True(t, ready.Ready)
		itemNodes, err := store.OntologyNodesByPaths(ctx, []string{"model/items.yaml"})
		require.NoError(t, err)
		require.NotEmpty(t, itemNodes, "YAML RECORD host must be indexed")
		return root, store, indexer, providerHash, vault, queue
	}

	t.Run("pre_edit_and_midflight_sql_tamper_repaired", func(t *testing.T) {
		ctx := context.Background()
		root, store, indexer, providerHash, vault, queue := setupVault(t)

		// Pre-edit tamper on untouched notes/a.md wipes checkpoint and forces repair.
		_, err := store.DB().ExecContext(ctx, `UPDATE ontology_nodes SET structural_fingerprint = 'tampered' WHERE note_path = 'notes/a.md'`)
		require.NoError(t, err)
		cp, err := store.GetOntologyReadinessCheckpoint(ctx, providerHash)
		require.NoError(t, err)
		require.False(t, cp.Valid)

		writeOntologyNote(t, root, "notes/c.md", "---\ncode: C1\n---\n# C edited\n")
		require.NoError(t, indexer.SyncPaths(ctx, vault, &obsidian.Note{}, store, []string{"notes/c.md"}, nil))
		res, err := syncPublishedPathsForTest(ctx, indexer, vault, &obsidian.Note{}, store, queue, []string{"notes/c.md"}, nil)
		require.NoError(t, err)
		require.GreaterOrEqual(t, res.Assessed, 2)
		assertFullFreshSnapshotParity(t, ctx, root, vault, indexer, store)

		// Mid-flight tamper between ApplyNoteMetadataDelta and SyncPublishedPaths.
		writeOntologyNote(t, root, "notes/c.md", "---\ncode: C1\n---\n# C midflight\n")
		require.NoError(t, indexer.SyncPaths(ctx, vault, &obsidian.Note{}, store, []string{"notes/c.md"}, nil))
		cp, err = store.GetOntologyReadinessCheckpoint(ctx, providerHash)
		require.NoError(t, err)
		require.True(t, cp.Valid)

		_, err = store.DB().ExecContext(ctx, `UPDATE ontology_node_field_values SET value_text = 'Tampered', value_norm = 'tampered' WHERE note_path = 'notes/b.md' AND field_name = 'code'`)
		require.NoError(t, err)
		cp, err = store.GetOntologyReadinessCheckpoint(ctx, providerHash)
		require.NoError(t, err)
		require.False(t, cp.Valid)

		_, err = syncPublishedPathsForTest(ctx, indexer, vault, &obsidian.Note{}, store, queue, []string{"notes/c.md"}, nil)
		require.NoError(t, err)
		assertFullFreshSnapshotParity(t, ctx, root, vault, indexer, store)
	})

	t.Run("interrupted_type_change_with_and_without_checkpoint", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			corrupt func(t *testing.T, ctx context.Context, store *semdb.Store)
		}{
			{
				name:    "with_checkpoint",
				corrupt: func(*testing.T, context.Context, *semdb.Store) {},
			},
			{
				// Exact adv2_interrupted_type_change_no_checkpoint falsifier:
				// checkpoint rows are lost before the next unrelated scoped edit.
				name: "without_checkpoint_deleted",
				corrupt: func(t *testing.T, ctx context.Context, store *semdb.Store) {
					_, err := store.DB().ExecContext(ctx, `DELETE FROM ontology_readiness_checkpoint`)
					require.NoError(t, err)
					_, err = store.DB().ExecContext(ctx, `DELETE FROM ontology_readiness_pending`)
					require.NoError(t, err)
				},
			},
			{
				// Partial pending-set loss: checkpoint row remains intact while
				// notes/a.md's pending row is removed. pending_digest verification
				// must reject the checkpoint and fall back to full recovery.
				name: "with_partial_pending_row_deleted",
				corrupt: func(t *testing.T, ctx context.Context, store *semdb.Store) {
					_, err := store.DB().ExecContext(ctx, `DELETE FROM ontology_readiness_pending WHERE note_path = 'notes/a.md'`)
					require.NoError(t, err)
				},
			},
			{
				name: "with_pending_entry_tampered",
				corrupt: func(t *testing.T, ctx context.Context, store *semdb.Store) {
					_, err := store.DB().ExecContext(ctx, `UPDATE ontology_readiness_pending SET was_projectable = 0 WHERE note_path = 'notes/a.md'`)
					require.NoError(t, err)
				},
			},
			{
				name: "with_simultaneous_sql_tamper_fallback",
				corrupt: func(t *testing.T, ctx context.Context, store *semdb.Store) {
					_, err := store.DB().ExecContext(ctx, `UPDATE ontology_nodes SET structural_fingerprint = 'tampered' WHERE note_path = 'notes/c.md'`)
					require.NoError(t, err)
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx := context.Background()
				root, store, indexer, providerHash, vault, queue := setupVault(t)

				// notes/a.md changes type to Alternate without changing aliases, then crashes before ontology sync.
				writeOntologyNote(t, root, "notes/a.md", "---\ntype: Alternate\ncode: A1\n---\n# A\n")
				require.NoError(t, indexer.SyncPaths(ctx, vault, &obsidian.Note{}, store, []string{"notes/a.md"}, nil))
				tc.corrupt(t, ctx, store)
				if tc.name != "with_checkpoint" {
					cp, err := store.GetOntologyReadinessCheckpoint(ctx, providerHash)
					require.NoError(t, err)
					require.False(t, cp.Valid)
				}

				// Unrelated edit to notes/c.md must still expand notes/a.md's dependents (notes/b.md + RECORD host).
				writeOntologyNote(t, root, "notes/c.md", "---\ncode: C1\n---\n# C unrelated\n")
				require.NoError(t, indexer.SyncPaths(ctx, vault, &obsidian.Note{}, store, []string{"notes/c.md"}, nil))
				_, err := syncPublishedPathsForTest(ctx, indexer, vault, &obsidian.Note{}, store, queue, []string{"notes/c.md"}, nil)
				require.NoError(t, err)

				ready, err := store.GetOntologyReadiness(ctx, providerHash)
				require.NoError(t, err)
				require.True(t, ready.Ready)

				// Verify notes/a.md resolved to Alternate and notes/b.md did not keep stale dst_type="Record" or clean assessment.
				typesByPath, err := store.OntologyTypesByPaths(ctx, []string{"notes/a.md"})
				require.NoError(t, err)
				require.Equal(t, "Alternate", typesByPath["notes/a.md"].TypeName)

				bEdges, err := store.OntologyEdgesForPaths(ctx, []string{"notes/b.md"}, true, "", 0)
				require.NoError(t, err)
				for _, edge := range bEdges {
					if edge.SrcPath == "notes/b.md" && edge.DstPath == "notes/a.md" && edge.RelationName == "peer" {
						require.NotEqual(t, "Record", edge.DstType, "stale Record dst_type edge must not survive after notes/a.md became Alternate")
					}
				}
				bAssessments, err := store.OntologyAssessmentsByPaths(ctx, []string{"notes/b.md"})
				require.NoError(t, err)
				require.True(t, bAssessments["notes/b.md"].HasIssues, "notes/b.md must record target-type mismatch issue")

				assertFullFreshSnapshotParity(t, ctx, root, vault, indexer, store)
			})
		}
	})

	t.Run("interrupted_delete_of_issue_note_and_record_target", func(t *testing.T) {
		ctx := context.Background()
		root, store, indexer, providerHash, vault, queue := setupVault(t)

		// Delete both notes/bad.md (which carries a missing_required_field issue)
		// and notes/a.md (referenced by model/items.yaml), then crash before ontology sync.
		require.NoError(t, os.Remove(filepath.Join(root, "notes/bad.md")))
		require.NoError(t, os.Remove(filepath.Join(root, "notes/a.md")))
		require.NoError(t, indexer.SyncPaths(ctx, vault, &obsidian.Note{}, store, nil, []string{"notes/bad.md", "notes/a.md"}))
		cp, err := store.GetOntologyReadinessCheckpoint(ctx, providerHash)
		require.NoError(t, err)
		require.True(t, cp.Valid)
		require.Contains(t, cp.PendingPaths(), "notes/bad.md")
		require.Contains(t, cp.PendingPaths(), "notes/a.md")

		// Next unrelated scoped edit to notes/c.md must reconcile pendingDeleted:
		// subtract bad.md's issues, clean up a.md, rebind model/items.yaml, and match fresh.
		writeOntologyNote(t, root, "notes/c.md", "---\ncode: C1\n---\n# C after crash delete\n")
		require.NoError(t, indexer.SyncPaths(ctx, vault, &obsidian.Note{}, store, []string{"notes/c.md"}, nil))
		_, err = SyncPublishedNoteEdit(ctx, indexer, vault, &obsidian.Note{}, store, queue, "notes/c.md")
		require.NoError(t, err)
		ready, err := store.GetOntologyReadiness(ctx, providerHash)
		require.NoError(t, err)
		require.True(t, ready.Ready)
		assertFullFreshSnapshotParity(t, ctx, root, vault, indexer, store)
	})

	t.Run("schema_and_policy_change_force_full_convergence", func(t *testing.T) {
		ctx := context.Background()
		root, store, indexer, providerHash, vault, queue := setupVault(t)

		// Change schema traversal policy and add a new required field.
		writeOntologySchema(t, root, strings.ReplaceAll(baseSchema, "includeAmbient: true", "includeAmbient: false"))
		writeOntologyNote(t, root, "notes/c.md", "---\ncode: C1\n---\n# C schema edit\n")
		require.NoError(t, indexer.SyncPaths(ctx, vault, &obsidian.Note{}, store, []string{"notes/c.md"}, nil))
		res, err := SyncPublishedNoteEdit(ctx, indexer, vault, &obsidian.Note{}, store, queue, "notes/c.md")
		require.NoError(t, err)
		require.True(t, res.Rebuilt)
		ready, err := store.GetOntologyReadiness(ctx, providerHash)
		require.NoError(t, err)
		require.True(t, ready.Ready)
		assertFullFreshSnapshotParity(t, ctx, root, vault, indexer, store)
	})
}

func TestCheckpointDifferentialRandomSequenceMatchesFreshRebuild(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte("notes:\n  includes: [\"notes/*.md\", \"model/*.yaml\"]\n"), 0o644))
	writeOntologySchema(t, root, `
type Record @node(paths: ["notes/*.md"]) {
  code: String!
  peer: Record @link(inverse: "peer")
}
type Alternate @node(matches: ["type:Alternate"]) {
  code: String!
}
type Item @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["model/*.yaml"], select: "items", key: {field: "id"}, title: ["name"], space: "test", logicalKind: "item") {
  id: String! @field(path: "id")
  name: String! @field(path: "name")
  target: String @field(path: "target") @references(to: ["Record"], targetKey: "code", mode: TOLERANT, values: VALUE, edge: {name: "targets"})
}
`)

	type noteSpec struct {
		exists    bool
		isAlt     bool
		missingID bool
		fatal     bool
		code      string
		alias     string
		peer      string
		rev       int
	}
	noteNames := []string{"notes/n0.md", "notes/n1.md", "notes/n2.md", "notes/n3.md", "notes/n4.md", "notes/n5.md"}
	specs := map[string]*noteSpec{}
	renderNote := func(path string, sp *noteSpec) string {
		if sp.fatal {
			return "---\ncode: [unterminated\n---\n# Broken\n"
		}
		var b strings.Builder
		b.WriteString("---\n")
		if sp.isAlt {
			b.WriteString("type: Alternate\n")
		}
		if !sp.missingID {
			fmt.Fprintf(&b, "code: %s\n", sp.code)
		}
		if sp.alias != "" {
			fmt.Fprintf(&b, "aliases: [%s]\n", sp.alias)
		}
		if sp.peer != "" {
			fmt.Fprintf(&b, "peer: \"[[%s]]\"\n", sp.peer)
		}
		b.WriteString("---\n\n")
		fmt.Fprintf(&b, "# %s\n\nBody rev %d %s.\n", path, sp.rev, strings.Repeat("+", sp.rev%5))
		return b.String()
	}
	for i, p := range noteNames {
		sp := &noteSpec{
			exists: true,
			code:   fmt.Sprintf("K%d", i),
			alias:  fmt.Sprintf("Alias%d", i),
			peer:   fmt.Sprintf("n%d", (i+1)%len(noteNames)),
		}
		specs[p] = sp
		writeOntologyNote(t, root, p, renderNote(p, sp))
	}
	yamlTargets := [2]string{"K0", "K1"}
	yamlRev := 0
	writeYAML := func(idx int) string {
		rel := fmt.Sprintf("model/host-%d.yaml", idx)
		body := fmt.Sprintf("items:\n  - id: item-%d-a\n    name: \"Item %dA rev %d\"\n    target: %s\n  - id: item-%d-b\n    name: \"Item %dB rev %d\"\n    target: K2\n",
			idx, idx, yamlRev, yamlTargets[idx], idx, idx, yamlRev)
		writeOntologyNote(t, root, rel, body)
		return rel
	}
	writeYAML(0)
	writeYAML(1)

	store, err := semdb.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	indexer := testkit.NoteMetadataIndexer(t)
	formats, err := indexer.FormatRuntime()
	require.NoError(t, err)
	providerHash := OntologyProviderHash(formats)
	vault := obsidian.VaultDefinition{
		Root:     root,
		Includes: []string{"notes/*.md", "model/*.yaml"},
		Links:    obsidian.LinkTypeBoth,
	}
	queue := &recordingDeltaQueue{store: store}
	reader := multiFormatNoteReader{Note: &obsidian.Note{}}
	_, err = indexer.EnsureIndexed(ctx, vault, reader, store)
	require.NoError(t, err)
	initRes, err := syncPublishedPathsForTest(ctx, indexer, vault, reader, store, queue, nil, nil)
	require.NoError(t, err)
	require.NotNil(t, initRes.Schema, "fuzz schema must compile cleanly: %v", initRes.Issues)
	hostNodes, err := store.OntologyNodesByPaths(ctx, []string{"model/host-0.yaml", "model/host-1.yaml"})
	require.NoError(t, err)
	require.NotEmpty(t, hostNodes, "YAML RECORD hosts must be indexed before fuzzing")
	assertFullFreshSnapshotParity(t, ctx, root, vault, indexer, store)

	rng := rand.New(rand.NewSource(20261220))
	for step := 0; step < 60; step++ {
		var changed, deleted []string
		op := rng.Intn(10)
		switch op {
		case 0, 1, 2:
			// Single or small batch body edit (in-place candidate shape).
			count := 1 + rng.Intn(3)
			for _, idx := range rng.Perm(len(noteNames))[:count] {
				p := noteNames[idx]
				sp := specs[p]
				if !sp.exists {
					continue
				}
				sp.rev++
				writeOntologyNote(t, root, p, renderNote(p, sp))
				changed = append(changed, p)
			}
		case 3:
			// Flip type (Record <-> Alternate) without changing alias.
			p := noteNames[rng.Intn(len(noteNames))]
			sp := specs[p]
			if sp.exists && !sp.fatal {
				sp.isAlt = !sp.isAlt
				sp.rev++
				writeOntologyNote(t, root, p, renderNote(p, sp))
				changed = append(changed, p)
			}
		case 4:
			// Alias add/remove/rename.
			p := noteNames[rng.Intn(len(noteNames))]
			sp := specs[p]
			if sp.exists && !sp.fatal {
				switch rng.Intn(3) {
				case 0:
					sp.alias = ""
				case 1:
					sp.alias = fmt.Sprintf("Alias%d", rng.Intn(len(noteNames)))
				case 2:
					sp.alias = fmt.Sprintf("FreshAlias%d", step)
				}
				sp.rev++
				writeOntologyNote(t, root, p, renderNote(p, sp))
				changed = append(changed, p)
			}
		case 5:
			// Missing required field or link redirect (toggles validation issues).
			p := noteNames[rng.Intn(len(noteNames))]
			sp := specs[p]
			if sp.exists && !sp.fatal {
				sp.missingID = !sp.missingID
				sp.peer = []string{"", "n0", "n1", "Alias2", "missing-target"}[rng.Intn(5)]
				sp.rev++
				writeOntologyNote(t, root, p, renderNote(p, sp))
				changed = append(changed, p)
			}
		case 6:
			// Toggle fatal invalid YAML <-> valid note.
			p := noteNames[rng.Intn(len(noteNames))]
			sp := specs[p]
			if sp.exists {
				sp.fatal = !sp.fatal
				sp.rev++
				writeOntologyNote(t, root, p, renderNote(p, sp))
				changed = append(changed, p)
			}
		case 7:
			// Delete or recreate a note.
			p := noteNames[rng.Intn(len(noteNames))]
			sp := specs[p]
			if sp.exists {
				sp.exists = false
				require.NoError(t, os.Remove(filepath.Join(root, p)))
				deleted = append(deleted, p)
			} else {
				sp.exists = true
				sp.fatal = false
				sp.rev++
				writeOntologyNote(t, root, p, renderNote(p, sp))
				changed = append(changed, p)
			}
		case 8:
			// Edit YAML RECORD host or change a Record's targetKey code (including duplicate key collisions).
			if rng.Intn(2) == 0 {
				idx := rng.Intn(2)
				yamlRev++
				yamlTargets[idx] = fmt.Sprintf("K%d", rng.Intn(len(noteNames)))
				changed = append(changed, writeYAML(idx))
			} else {
				p := noteNames[rng.Intn(len(noteNames))]
				sp := specs[p]
				if sp.exists && !sp.fatal {
					sp.code = fmt.Sprintf("K%d", rng.Intn(4)) // intentional key collisions & resolutions
					sp.rev++
					writeOntologyNote(t, root, p, renderNote(p, sp))
					changed = append(changed, p)
				}
			}
		case 9:
			// Random raw SQL tamper on one of the derived ontology tables.
			tampers := []string{
				`UPDATE ontology_nodes SET structural_fingerprint = 'fuzz-tamper' WHERE id = (SELECT id FROM ontology_nodes LIMIT 1)`,
				`DELETE FROM ontology_edges WHERE src_path = (SELECT src_path FROM ontology_edges LIMIT 1)`,
				`DELETE FROM ontology_note_types WHERE note_path = (SELECT note_path FROM ontology_note_types LIMIT 1)`,
				`DELETE FROM ontology_node_field_values WHERE id = (SELECT id FROM ontology_node_field_values LIMIT 1)`,
				`DELETE FROM ontology_node_field_value_dependencies WHERE id = (SELECT id FROM ontology_node_field_value_dependencies LIMIT 1)`,
				`UPDATE ontology_note_state SET resolved_type = 'Tampered' WHERE note_path = (SELECT note_path FROM ontology_note_state LIMIT 1)`,
			}
			_, err := store.DB().ExecContext(ctx, tampers[rng.Intn(len(tampers))])
			require.NoError(t, err)
		}

		if len(changed) > 0 || len(deleted) > 0 {
			require.NoError(t, indexer.SyncPaths(ctx, vault, reader, store, changed, deleted), "step %d metadata sync", step)
		}

		// On ~20% of mutating steps, simulate a crash after metadata write
		// (skipping ontology sync so pending state carries into the next step).
		if (len(changed) > 0 || len(deleted) > 0) && step < 59 && rng.Intn(5) == 0 {
			continue
		}

		if len(changed) > 0 && len(deleted) == 0 && op <= 2 {
			_, err = SyncPublishedNoteEdits(ctx, indexer, vault, reader, store, queue, changed, nil)
		} else {
			_, err = syncPublishedPathsForTest(ctx, indexer, vault, reader, store, queue, changed, deleted)
		}
		require.NoError(t, err, "step %d ontology sync (op=%d changed=%v deleted=%v)", step, op, changed, deleted)

		ready, err := store.GetOntologyReadiness(ctx, providerHash)
		require.NoError(t, err)
		require.True(t, ready.Ready, "step %d must achieve ontology readiness", step)
		assertFullFreshSnapshotParity(t, ctx, root, vault, indexer, store)
	}
}

func assertFullFreshSnapshotParity(t *testing.T, ctx context.Context, root string, vault obsidian.VaultDefinition, indexer notemeta.Indexer, actual *semdb.Store) {
	t.Helper()
	freshDB := filepath.Join(t.TempDir(), "fresh.sqlite")
	freshStore, err := semdb.Open(freshDB)
	require.NoError(t, err)
	defer func() { require.NoError(t, freshStore.Close()) }()
	_, err = indexer.EnsureIndexed(ctx, vault, &obsidian.Note{}, freshStore)
	require.NoError(t, err)
	queue := &recordingDeltaQueue{store: freshStore}
	_, err = syncPublishedPathsForTest(ctx, indexer, vault, &obsidian.Note{}, freshStore, queue, nil, nil)
	require.NoError(t, err)

	got, err := actual.OntologyReadinessSnapshot(ctx)
	require.NoError(t, err)
	want, err := freshStore.OntologyReadinessSnapshot(ctx)
	require.NoError(t, err)

	normalize := func(s *semdb.OntologyReadinessSnapshot) {
		s.SchemaState.LoadedAt = 0
		s.MetadataState.LoadedAt = 0
		for i := range s.Metadata {
			s.Metadata[i].NoteID = 0
			s.Metadata[i].IndexedAt = 0
			s.Metadata[i].IndexerVersion = ""
			s.Metadata[i].Projection.UpdatedAt = 0
		}
		for k, v := range s.NoteStates {
			v.UpdatedAt = 0
			s.NoteStates[k] = v
		}
		for k, v := range s.Assessments {
			v.UpdatedAt = 0
			s.Assessments[k] = v
		}
		for i := range s.Nodes {
			s.Nodes[i].UpdatedAt = 0
		}
		for i := range s.FieldValues {
			s.FieldValues[i].UpdatedAt = 0
		}
		for i := range s.NoteTypes {
			s.NoteTypes[i].UpdatedAt = 0
		}
		for i := range s.Edges {
			s.Edges[i].UpdatedAt = 0
		}
		for i := range s.LinkDependencies {
			s.LinkDependencies[i].UpdatedAt = 0
		}
		for i := range s.TypePolicies {
			s.TypePolicies[i].UpdatedAt = 0
		}
	}
	normalize(&got)
	normalize(&want)
	gotJSON, err := json.Marshal(got)
	require.NoError(t, err)
	wantJSON, err := json.Marshal(want)
	require.NoError(t, err)
	require.JSONEq(t, string(wantJSON), string(gotJSON), "vault %s incremental snapshot diverged from fresh full rebuild", root)
}

type multiFormatNoteReader struct {
	*obsidian.Note
}

func (r multiFormatNoteReader) GetContents(cfg obsidian.VaultDefinition, noteName string) (string, error) {
	if strings.HasSuffix(strings.ToLower(noteName), ".yaml") {
		raw, err := os.ReadFile(filepath.Join(cfg.BasePath(), filepath.FromSlash(noteName)))
		return string(raw), err
	}
	return r.Note.GetContents(cfg, noteName)
}

func (r multiFormatNoteReader) GetModTime(cfg obsidian.VaultDefinition, noteName string) (time.Time, error) {
	if strings.HasSuffix(strings.ToLower(noteName), ".yaml") {
		info, err := os.Stat(filepath.Join(cfg.BasePath(), filepath.FromSlash(noteName)))
		if err != nil {
			return time.Time{}, err
		}
		return info.ModTime(), nil
	}
	return r.Note.GetModTime(cfg, noteName)
}
