package ontology

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/app/indexwriter"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

type recordInvalidationFixture struct {
	root    string
	vault   obsidian.VaultDefinition
	indexer notemeta.Indexer
	store   *semdb.Store
	stamp   time.Time
}

// newRecordInvalidationFixture indexes RECORD hosts in model/*.yaml against
// Markdown notes in evidence/ and notes/.
func newRecordInvalidationFixture(t *testing.T, sdl string, files map[string]string) *recordInvalidationFixture {
	t.Helper()
	files[".rhizome/ontology/schema.graphql"] = sdl
	f := &recordInvalidationFixture{root: testkit.Vault(t, files), indexer: testkit.NoteMetadataIndexer(t), stamp: time.Unix(1900000000, 0)}
	f.vault = obsidian.VaultDefinition{Root: f.root, Includes: []string{"model/*.yaml", "evidence/**/*.md", "notes/*.md"}}
	var err error
	f.store, err = semdb.Open(filepath.Join(t.TempDir(), "incremental.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = f.store.Close() })
	_, err = syncPathsForTest(t.Context(), f.indexer, f.vault, &obsidian.Note{}, f.store, nil, nil, nil)
	require.NoError(t, err)
	return f
}

func (f *recordInvalidationFixture) write(t *testing.T, path, content string) {
	full := filepath.Join(f.root, path)
	require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
	require.NoError(t, os.WriteFile(full, []byte(content), 0o644))
	f.stamp = f.stamp.Add(time.Second)
	require.NoError(t, os.Chtimes(full, f.stamp, f.stamp))
}

func (f *recordInvalidationFixture) sync(t *testing.T, changed, deleted []string) *SyncResult {
	result, err := syncPathsForTest(t.Context(), f.indexer, f.vault, &obsidian.Note{}, f.store, nil, changed, deleted)
	require.NoError(t, err)
	return result
}

// edges lists relation edges touching the hosts or the notes, as src -> dst.
func (f *recordInvalidationFixture) edges(t *testing.T, relation string, paths ...string) []string {
	rows, err := f.store.OntologyEdgesForPaths(t.Context(), paths, true, "", 0)
	require.NoError(t, err)
	var out []string
	for _, edge := range rows {
		if edge.RelationName == relation {
			out = append(out, edge.SrcPath+" -> "+edge.DstPath)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func recordEvidence(id, kind, body string) string {
	return "---\nid: " + id + "\nkind: " + kind + "\n---\n# Evidence\n\n" + body + "\n"
}

// An edit reprojects the changed note, plus the RECORD hosts only when it
// touches a host, a binding key, or a note a host resolved to. Evidence has
// no path restriction, so before this rule every edit reprojected the vault.
func TestRecordBindingInvalidationReprojectsOnlyWhatChanged(t *testing.T) {
	for _, noteEdit := range []bool{false, true} {
		t.Run(map[bool]string{false: "published paths", true: "note edit"}[noteEdit], func(t *testing.T) {
			f := newRecordInvalidationFixture(t, `type Host @node(default:true){status:String}
interface Evidence {aoId:String}
type Assertion implements Evidence @node(matches:["evidence AND kind:assertion"]){aoId:String @field(source:"id")}
type Row @node(locator:EMBEDDED) @source(shape:RECORD,paths:["model/*.yaml"],select:"rows",key:{field:"id"},title:["id"],space:"test",logicalKind:"row"){
id:ID @field(path:"id")
evidence:[Evidence!] @field(path:"evidence") @references(to:["Evidence"],targetKey:["$fileStem","aoId"],mode:TOLERANT,values:ELEMENTS,edge:{name:"evidenced-by"})
}`, map[string]string{
				"model/a.yaml":      "rows: [{id: A, evidence: [a-1, missing]}]\n",
				"model/b.yaml":      "rows: [{id: B, evidence: [a-2]}]\n",
				"evidence/one.md":   recordEvidence("a-1", "assertion", "First."),
				"evidence/two.md":   recordEvidence("a-2", "assertion", "Second."),
				"evidence/loose.md": recordEvidence("a-9", "assertion", "Nobody cites this."),
				"notes/n1.md":       "# One\n",
				"notes/n2.md":       "# Two\n",
			})
			edges := func() []string { return f.edges(t, "evidenced-by", "model/a.yaml", "model/b.yaml") }
			require.Equal(t, []string{"model/a.yaml -> evidence/one.md", "model/b.yaml -> evidence/two.md"}, edges())

			for _, step := range []struct {
				name     string
				write    map[string]string
				remove   []string
				assessed int
				edges    []string
			}{
				{"plain note edit", map[string]string{"notes/n1.md": "# One\n\nEdited.\n"}, nil, 1,
					[]string{"model/a.yaml -> evidence/one.md", "model/b.yaml -> evidence/two.md"}},
				{"unreferenced target edit", map[string]string{"evidence/loose.md": recordEvidence("a-9", "assertion", "Still nobody.")}, nil, 1,
					[]string{"model/a.yaml -> evidence/one.md", "model/b.yaml -> evidence/two.md"}},
				// Hosts store the resolved note's root ref, whose byte span moved.
				{"referenced target edit", map[string]string{"evidence/one.md": recordEvidence("a-1", "assertion", "First, longer.")}, nil, 3,
					[]string{"model/a.yaml -> evidence/one.md", "model/b.yaml -> evidence/two.md"}},
				{"target key changed", map[string]string{"evidence/loose.md": recordEvidence("a-2", "assertion", "Still nobody.")}, nil, 3,
					[]string{"model/a.yaml -> evidence/one.md"}},
				{"target key restored", map[string]string{"evidence/loose.md": recordEvidence("a-9", "assertion", "Still nobody.")}, nil, 3,
					[]string{"model/a.yaml -> evidence/one.md", "model/b.yaml -> evidence/two.md"}},
				{"created target resolves a reference", map[string]string{"evidence/missing.md": recordEvidence("a-5", "assertion", "Found.")}, nil, 3,
					[]string{"model/a.yaml -> evidence/missing.md", "model/a.yaml -> evidence/one.md", "model/b.yaml -> evidence/two.md"}},
				{"renamed target keeps its key", map[string]string{"evidence/moved.md": recordEvidence("a-2", "assertion", "Second.")}, []string{"evidence/two.md"}, 3,
					[]string{"model/a.yaml -> evidence/missing.md", "model/a.yaml -> evidence/one.md", "model/b.yaml -> evidence/moved.md"}},
				{"retyped target", map[string]string{"evidence/one.md": recordEvidence("a-1", "other", "First, longer.")}, nil, 3,
					[]string{"model/a.yaml -> evidence/missing.md", "model/b.yaml -> evidence/moved.md"}},
				{"deleted target", nil, []string{"evidence/missing.md"}, 2,
					[]string{"model/b.yaml -> evidence/moved.md"}},
				// Unchanged targets resolve from their published roots, by stem and by key.
				{"host record block edit", map[string]string{"model/a.yaml": "rows: [{id: A, evidence: [loose, a-2]}]\n"}, nil, 2,
					[]string{"model/a.yaml -> evidence/loose.md", "model/a.yaml -> evidence/moved.md", "model/b.yaml -> evidence/moved.md"}},
			} {
				t.Run(step.name, func(t *testing.T) {
					var changed []string
					for path, content := range step.write {
						f.write(t, path, content)
						changed = append(changed, path)
					}
					for _, path := range step.remove {
						require.NoError(t, os.Remove(filepath.Join(f.root, path)))
					}
					var result *SyncResult
					if noteEdit && len(changed) == 1 && len(step.remove) == 0 {
						var err error
						result, err = syncNoteEditForTest(t.Context(), f.indexer, f.vault, f.store, changed[0])
						require.NoError(t, err)
					} else {
						result = f.sync(t, changed, step.remove)
					}
					require.Equal(t, step.assessed, result.Assessed, "notes reprojected")
					require.Equal(t, step.edges, edges())
					assertStructuredPublicationConverges(t, f.indexer, f.vault, f.store)
				})
			}
		})
	}
}

// A sync also repairs notes it was not told about: one whose metadata moved
// ahead of the ontology, one that left the vault, one whose published root row
// is missing or unreadable. Each can rebind hosts.
func TestRecordBindingRebindsForRepairedNotes(t *testing.T) {
	newFixture := func(t *testing.T) *recordInvalidationFixture {
		return newRecordInvalidationFixture(t, `type Host @node(default:true){status:String}
type Assertion @node(matches:["evidence AND kind:assertion"]){aoId:String @field(source:"id")}
type Row @node(locator:EMBEDDED) @source(shape:RECORD,paths:["model/*.yaml"],select:"rows",key:{field:"id"},title:["id"],space:"test",logicalKind:"row"){
id:ID @field(path:"id")
evidence:[Assertion!] @field(path:"evidence") @references(to:["Assertion"],targetKey:["aoId"],mode:TOLERANT,values:ELEMENTS,edge:{name:"evidenced-by"})
}`, map[string]string{
			"model/a.yaml":      "rows: [{id: A, evidence: [a-1]}]\n",
			"evidence/one.md":   recordEvidence("a-1", "assertion", "First."),
			"evidence/loose.md": recordEvidence("a-9", "assertion", "Nobody cites this."),
			"notes/n1.md":       "# One\n",
		})
	}
	damage := func(t *testing.T, f *recordInvalidationFixture, statement string) {
		result, err := f.store.DB().ExecContext(t.Context(), statement)
		require.NoError(t, err)
		rows, err := result.RowsAffected()
		require.NoError(t, err)
		require.Positive(t, rows)
	}
	t.Run("metadata moved ahead", func(t *testing.T) {
		f := newFixture(t)
		f.write(t, "evidence/loose.md", recordEvidence("a-1", "assertion", "Now ambiguous."))
		f.write(t, "notes/n1.md", "# One\n\nEdited.\n")
		f.sync(t, []string{"notes/n1.md"}, nil)
		assertStructuredPublicationConverges(t, f.indexer, f.vault, f.store)
	})
	t.Run("note left the vault", func(t *testing.T) {
		f := newFixture(t)
		require.NoError(t, os.Remove(filepath.Join(f.root, "evidence", "one.md")))
		f.write(t, "notes/n1.md", "# One\n\nEdited.\n")
		f.sync(t, []string{"notes/n1.md"}, nil)
		assertStructuredPublicationConverges(t, f.indexer, f.vault, f.store)
	})
	t.Run("root row missing while retyped", func(t *testing.T) {
		f := newFixture(t)
		damage(t, f, `DELETE FROM ontology_nodes WHERE note_path='evidence/one.md'`)
		f.write(t, "evidence/one.md", recordEvidence("a-1", "other", "First."))
		f.write(t, "notes/n1.md", "# One\n\nEdited.\n")
		f.sync(t, []string{"notes/n1.md"}, nil)
		require.Empty(t, f.edges(t, "evidenced-by", "model/a.yaml"))
		assertStructuredPublicationConverges(t, f.indexer, f.vault, f.store)
	})
	t.Run("root ref unreadable", func(t *testing.T) {
		f := newFixture(t)
		damage(t, f, `UPDATE ontology_nodes SET node_ref_json='corrupt' WHERE note_path='evidence/one.md' AND node_kind='NOTE'`)
		f.sync(t, nil, nil)
		assertStructuredPublicationConverges(t, f.indexer, f.vault, f.store)
	})
}

// A note no reference resolved to can still decide one by leaving: here two
// notes share a file stem, so the reference stays ambiguous until one goes.
func TestRecordBindingRebindsWhenAnAmbiguousTargetLeaves(t *testing.T) {
	for _, name := range []string{"deleted", "orphaned"} {
		t.Run(name, func(t *testing.T) {
			f := newRecordInvalidationFixture(t, `type Host @node(default:true){status:String}
type Assertion @node(matches:["evidence"]){aoId:String @field(source:"id")}
type Row @node(locator:EMBEDDED) @source(shape:RECORD,paths:["model/*.yaml"],select:"rows",key:{field:"id"},title:["id"],space:"test",logicalKind:"row"){
id:ID @field(path:"id")
evidence:[Assertion!] @field(path:"evidence") @references(to:["Assertion"],targetKey:["$fileStem"],mode:TOLERANT,values:ELEMENTS,edge:{name:"evidenced-by"})
}`, map[string]string{
				"model/a.yaml":      "rows: [{id: A, evidence: [dup]}]\n",
				"evidence/a/dup.md": "# A\n",
				"evidence/b/dup.md": "# B\n",
				"notes/n1.md":       "# One\n",
			})
			require.Empty(t, f.edges(t, "evidenced-by", "model/a.yaml"))
			require.NoError(t, os.Remove(filepath.Join(f.root, "evidence", "b", "dup.md")))
			if name == "deleted" {
				f.sync(t, nil, []string{"evidence/b/dup.md"})
			} else {
				f.write(t, "notes/n1.md", "# One\n\nEdited.\n")
				f.sync(t, []string{"notes/n1.md"}, nil)
			}
			require.Equal(t, []string{"model/a.yaml -> evidence/a/dup.md"}, f.edges(t, "evidenced-by", "model/a.yaml"))
			assertStructuredPublicationConverges(t, f.indexer, f.vault, f.store)
		})
	}
}

// An INBOUND edge is stored under its Markdown target, so the target's rows
// change whenever the hosts rebind, and reprojecting it alone would drop them.
func TestRecordBindingKeepsInboundEdgesOnMarkdownTargets(t *testing.T) {
	newFixture := func(t *testing.T) *recordInvalidationFixture {
		return newRecordInvalidationFixture(t, `type Host @node(default:true){status:String}
type Assertion @node(matches:["evidence"]){aoId:String @field(source:"id")}
type Row @node(locator:EMBEDDED) @source(shape:RECORD,paths:["model/*.yaml"],select:"rows",key:{field:"id"},title:["id"],space:"test",logicalKind:"row"){
id:ID @field(path:"id")
evidence:[Assertion!] @field(path:"evidence") @references(to:["Assertion"],targetKey:["$fileStem","aoId"],mode:TOLERANT,values:ELEMENTS,edge:{name:"supports",direction:INBOUND})
}`, map[string]string{
			"model/a.yaml":      "rows: [{id: A, evidence: [a-1]}]\n",
			"evidence/one.md":   recordEvidence("a-1", "assertion", "First."),
			"evidence/two.md":   recordEvidence("a-2", "assertion", "Second."),
			"evidence/loose.md": recordEvidence("a-9", "assertion", "Nobody cites this."),
			"notes/n1.md":       "# One\n\nSee [[one]].\n",
		})
	}
	supports := func(t *testing.T, f *recordInvalidationFixture) []string {
		return f.edges(t, "supports", "evidence/one.md", "evidence/two.md", "evidence/loose.md")
	}
	for _, step := range []struct {
		name  string
		path  string
		write string
		want  []string
	}{
		{"host cites an unchanged target", "model/a.yaml", "rows: [{id: A, evidence: [a-1, a-2]}]\n",
			[]string{"evidence/one.md -> model/a.yaml", "evidence/two.md -> model/a.yaml"}},
		{"another target takes the cited key", "evidence/loose.md", recordEvidence("a-1", "assertion", "Now ambiguous."), nil},
		{"a neighbor of the target changes", "notes/n1.md", "# One\n\nStill [[one]].\n",
			[]string{"evidence/one.md -> model/a.yaml"}},
	} {
		t.Run(step.name, func(t *testing.T) {
			f := newFixture(t)
			require.Equal(t, []string{"evidence/one.md -> model/a.yaml"}, supports(t, f))
			f.write(t, step.path, step.write)
			f.sync(t, []string{step.path}, nil)
			require.Equal(t, step.want, supports(t, f))
			assertStructuredPublicationConverges(t, f.indexer, f.vault, f.store)
		})
	}
}

// A target keyed by title is matched by the title it writes, not the one shown,
// whether it is reprojected or read as published.
func TestRecordBindingMatchesTheWrittenTitle(t *testing.T) {
	f := newRecordInvalidationFixture(t, `type Host @node(default:true){status:String}
type Assertion @node(matches:["evidence"]){title:String headline:String @display(role:TITLE)}
type Row @node(locator:EMBEDDED) @source(shape:RECORD,paths:["model/*.yaml"],select:"rows",key:{field:"id"},title:["id"],space:"test",logicalKind:"row"){
id:ID @field(path:"id")
evidence:[Assertion!] @field(path:"evidence") @references(to:["Assertion"],targetKey:["title"],mode:TOLERANT,values:ELEMENTS,edge:{name:"evidenced-by"})
}`, map[string]string{
		"model/a.yaml":    "rows: [{id: A, evidence: [Written, Heading]}]\n",
		"evidence/one.md": "---\ntitle: Written\nheadline: Shown\n---\n",
		"evidence/two.md": "# Heading\n",
	})
	want := []string{"model/a.yaml -> evidence/one.md"}
	require.Equal(t, want, f.edges(t, "evidenced-by", "model/a.yaml"))
	f.write(t, "model/a.yaml", "rows: [{id: A, evidence: [Written, Heading, Shown]}]\n")
	f.sync(t, []string{"model/a.yaml"}, nil)
	require.Equal(t, want, f.edges(t, "evidenced-by", "model/a.yaml"))
	assertStructuredPublicationConverges(t, f.indexer, f.vault, f.store)
	// An edit that keeps the written title leaves the hosts alone.
	f.write(t, "evidence/two.md", "# Heading\n\nEdited.\n")
	require.Equal(t, 1, f.sync(t, []string{"evidence/two.md"}, nil).Assessed)
}

// A present but empty key field offers no lookup entry, published or not.
func TestRecordBindingIgnoresEmptyTargetKeys(t *testing.T) {
	f := newRecordInvalidationFixture(t, `type Host @node(default:true){status:String}
type Assertion @node(matches:["evidence"]){aoId:String @field(source:"id")}
type Row @node(locator:EMBEDDED) @source(shape:RECORD,paths:["model/*.yaml"],select:"rows",key:{field:"id"},title:["id"],space:"test",logicalKind:"row"){
id:ID @field(path:"id")
evidence:[Assertion!] @field(path:"evidence") @references(to:["Assertion"],mode:TOLERANT,encoding:TYPED,values:ELEMENTS,targets:[{tag:"ev",type:"Assertion"}],targetKey:["aoId"],edge:{name:"evidenced-by"})
}`, map[string]string{
		"model/a.yaml":      "rows: [{id: A, evidence: [\"ev:a-1\"]}]\n",
		"evidence/one.md":   recordEvidence("a-1", "assertion", "First."),
		"evidence/empty.md": "---\nid: \"\"\n---\n# Empty\n",
	})
	f.write(t, "model/a.yaml", "rows: [{id: A, evidence: [\"ev:a-1\", \"ev:\"]}]\n")
	f.sync(t, []string{"model/a.yaml"}, nil)
	require.Equal(t, []string{"model/a.yaml -> evidence/one.md"}, f.edges(t, "evidenced-by", "model/a.yaml"))
	assertStructuredPublicationConverges(t, f.indexer, f.vault, f.store)
	// Editing the empty-keyed note leaves the hosts alone.
	f.write(t, "evidence/empty.md", "---\nid: \"\"\n---\n# Empty\n\nEdited.\n")
	require.Equal(t, 1, f.sync(t, []string{"evidence/empty.md"}, nil).Assessed)
}

// Ownership publication deletes a changed note's ontology rows before ontology
// sync runs. Carrying retired roots across that boundary lets sync notice when
// one of two ambiguous targets is retyped out of the target type while keeping
// unchanged-key edits narrow.
func TestRecordBindingRebindsAmbiguousRetypeAfterOwnershipRetirement(t *testing.T) {
	f := newRecordInvalidationFixture(t, `type Plain @node(default:true){title:String}
type Assertion @node(matches:["evidence AND kind:assertion"]){aoId:String @field(source:"id")}
type Row @node(locator:EMBEDDED) @source(shape:RECORD,paths:["model/*.yaml"],select:"rows",key:{field:"id"},title:["id"],space:"test",logicalKind:"row"){
id:ID @field(path:"id")
evidence:[Assertion!] @field(path:"evidence") @references(to:["Assertion"],targetKey:["aoId"],mode:TOLERANT,values:ELEMENTS,edge:{name:"evidenced-by"})
}`, map[string]string{
		"model/a.yaml":      "rows: [{id: A, evidence: [dup]}]\n",
		"evidence/one.md":   recordEvidence("dup", "assertion", "One."),
		"evidence/two.md":   recordEvidence("dup", "assertion", "Two."),
		"evidence/loose.md": recordEvidence("loose", "assertion", "Loose."),
	})
	require.Empty(t, f.edges(t, "evidenced-by", "model/a.yaml"))

	retireAndSync := func(path, content string) *SyncResult {
		t.Helper()
		f.write(t, path, content)
		retired, err := f.store.ApplyOwnershipTransitions(t.Context(), []semdb.OwnershipTransition{{
			Path:   path,
			Target: semdb.OwnershipTargetNote,
			Note: &semdb.NoteSourceState{
				Title:             path,
				FormatID:          "markdown",
				ContentHash:       "hash-" + content,
				ProviderVersion:   "1",
				ProjectionVersion: "1",
				Status:            semdb.NoteProjectionStatusStale,
				ObservedAt:        f.stamp.Unix(),
			},
		}})
		require.NoError(t, err)
		require.NoError(t, f.indexer.SyncPaths(t.Context(), f.vault, &obsidian.Note{}, f.store, []string{path}, nil))
		writer := indexwriter.New(t.Context(), indexwriter.Handlers{ApplyOntologyDelta: f.store.ApplyOntologyDeltaPreservingSemantic})
		defer func() { require.NoError(t, writer.Close()) }()
		res, err := SyncPublishedPathsWithOptions(t.Context(), f.indexer, f.vault, &obsidian.Note{}, f.store, writer, []string{path}, nil, SyncOptions{
			RetiredRoots: retired.RetiredOntologyRoots,
		})
		require.NoError(t, err)
		require.NoError(t, writer.FlushAndWait(t.Context()))
		return res
	}

	// Unreferenced target edit with unchanged type and key stays narrow.
	narrow := retireAndSync("evidence/loose.md", recordEvidence("loose", "assertion", "Loose edited."))
	require.Equal(t, 1, narrow.Assessed)

	// Retyping one ambiguous target out of Assertion rebinds hosts immediately.
	rebound := retireAndSync("evidence/one.md", recordEvidence("dup", "other", "One."))
	require.Greater(t, rebound.Assessed, 1)
	require.Equal(t, []string{"model/a.yaml -> evidence/two.md"}, f.edges(t, "evidenced-by", "model/a.yaml"))
	assertStructuredPublicationConverges(t, f.indexer, f.vault, f.store)
}

// OntologyReferencedTargetPaths matches only resolved references (non-empty
// target_node_id) and uses the partial target_note index.
func TestOntologyReferencedTargetPathsRequiresResolvedNodeAndUsesPartialIndex(t *testing.T) {
	f := newRecordInvalidationFixture(t, `type Host @node(default:true){status:String}
type Assertion @node(matches:["evidence"]){aoId:String @field(source:"id")}
type Row @node(locator:EMBEDDED) @source(shape:RECORD,paths:["model/*.yaml"],select:"rows",key:{field:"id"},title:["id"],space:"test",logicalKind:"row"){
id:ID @field(path:"id")
evidence:[Assertion!] @field(path:"evidence") @references(to:["Assertion"],targetKey:["aoId"],mode:TOLERANT,values:ELEMENTS,edge:{name:"evidenced-by"})
}`, map[string]string{
		"model/a.yaml":      "rows: [{id: A, evidence: [a-1]}]\n",
		"evidence/one.md":   recordEvidence("a-1", "assertion", "First."),
		"evidence/loose.md": recordEvidence("a-9", "assertion", "Unreferenced."),
	})
	var rowNodeID string
	require.NoError(t, f.store.DB().QueryRowContext(t.Context(), `SELECT node_id FROM ontology_nodes WHERE type_name = 'Row' LIMIT 1`).Scan(&rowNodeID))
	_, err := f.store.DB().ExecContext(t.Context(), `
		INSERT INTO ontology_node_field_values (
			node_id, note_path, type_name, field_name, field_kind, source_kind, value_kind,
			value_text, value_norm, target_node_id, target_ref_json, target_note_path,
			target_type_name, target_source_locator, list_ordinal, schema_hash, updated_at
		) VALUES (?, 'model/a.yaml', 'Row', 'evidence', 'REFERENCE', 'RECORD', 'STRING',
			'evidence/loose.md', 'evidence/loose.md', '', '', 'evidence/loose.md',
			'', '', 99, '', 1)
	`, rowNodeID)
	require.NoError(t, err)

	got, err := f.store.OntologyReferencedTargetPaths(t.Context(), []string{"Row"}, []string{"evidence"}, []string{"evidence/one.md", "evidence/loose.md"})
	require.NoError(t, err)
	require.Equal(t, map[string]bool{"evidence/one.md": true}, got)

	rows, err := f.store.DB().QueryContext(t.Context(), `
		EXPLAIN QUERY PLAN
		SELECT DISTINCT target_note_path FROM ontology_node_field_values
		WHERE type_name IN ('Row') AND field_name IN ('evidence') AND target_note_path != '' AND target_node_id != '' AND target_note_path IN ('evidence/one.md')
	`)
	require.NoError(t, err)
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var id, parent, notused int
		var detail string
		require.NoError(t, rows.Scan(&id, &parent, &notused, &detail))
		plan.WriteString(detail)
		plan.WriteByte('\n')
	}
	require.NoError(t, rows.Err())
	require.Contains(t, plan.String(), "idx_ontology_node_field_values_target_note")
}

// If an ambiguous target's published root row went missing before the note was
// retyped out of the target type, repair/sync still rebinds RECORD hosts so the
// surviving unique target resolves.
func TestRecordBindingRebindsAmbiguousRetypeWhenPriorRootMissing(t *testing.T) {
	for _, mode := range []string{"published paths", "note edit", "repair"} {
		t.Run(mode, func(t *testing.T) {
			f := newRecordInvalidationFixture(t, `type Plain @node(default:true){title:String}
type Assertion @node(matches:["evidence AND kind:assertion"]){aoId:String @field(source:"id")}
type Row @node(locator:EMBEDDED) @source(shape:RECORD,paths:["model/*.yaml"],select:"rows",key:{field:"id"},title:["id"],space:"test",logicalKind:"row"){
id:ID @field(path:"id")
evidence:[Assertion!] @field(path:"evidence") @references(to:["Assertion"],targetKey:["aoId"],mode:TOLERANT,values:ELEMENTS,edge:{name:"evidenced-by"})
}`, map[string]string{
				"model/a.yaml":    "rows: [{id: A, evidence: [dup]}]\n",
				"evidence/one.md": recordEvidence("dup", "assertion", "One."),
				"evidence/two.md": recordEvidence("dup", "assertion", "Two."),
			})
			require.Empty(t, f.edges(t, "evidenced-by", "model/a.yaml"))

			// Simulate a lost/corrupt published root row for evidence/one.md.
			_, err := f.store.DB().ExecContext(t.Context(), `DELETE FROM ontology_nodes WHERE note_path = 'evidence/one.md'`)
			require.NoError(t, err)
			if mode == "repair" {
				_, err = f.store.DB().ExecContext(t.Context(), `DELETE FROM ontology_note_types WHERE note_path = 'evidence/one.md'`)
				require.NoError(t, err)
			}

			f.write(t, "evidence/one.md", recordEvidence("dup", "other", "One."))
			switch mode {
			case "published paths":
				f.sync(t, []string{"evidence/one.md"}, nil)
			case "note edit":
				_, err := syncNoteEditForTest(t.Context(), f.indexer, f.vault, f.store, "evidence/one.md")
				require.NoError(t, err)
			case "repair":
				f.sync(t, nil, nil)
			}
			require.Equal(t, []string{"model/a.yaml -> evidence/two.md"}, f.edges(t, "evidenced-by", "model/a.yaml"))
			assertStructuredPublicationConverges(t, f.indexer, f.vault, f.store)
		})
	}
}
