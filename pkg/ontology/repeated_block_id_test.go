package ontology

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

// Random notes repeat block IDs, item texts and headings. Every section and
// item must keep its own identity, read back as itself, and accept a block ID
// of its own.
func TestRepeatedBlockIDsKeepEveryNode(t *testing.T) {
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, `type Page @node(paths: ["*.md"]) { name: String @field }`)
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	parse := func(content string) (*PreparedDocument, *DocumentSnapshot, []*SectionNode) {
		snapshot, err := BuildDocumentSnapshot("a.md", content, time.Time{})
		require.NoError(t, err)
		prepared, err := snapshot.Prepare(schema)
		require.NoError(t, err)
		var sections []*SectionNode
		var walk func([]*SectionNode)
		walk = func(nodes []*SectionNode) {
			for _, node := range nodes {
				sections = append(sections, node)
				walk(node.Children)
			}
		}
		walk(snapshot.Sections)
		return prepared, snapshot, sections
	}
	ensured, refused := 0, 0
	for seed := range int64(400) {
		random := rand.New(rand.NewSource(seed))
		pick := func(values ...string) string { return values[random.Intn(len(values))] }
		var note strings.Builder
		note.WriteString("# Top\n")
		for range 2 + random.Intn(9) {
			id := pick("", " ^x1", " ^x1", " ^x2")
			switch random.Intn(5) {
			case 0:
				fmt.Fprintf(&note, "\n%s %s%s\n\n", pick("##", "###"), pick("Same", "Other"), id)
			case 1:
				fmt.Fprintf(&note, "\n## Below%s\n%s\n\n", pick("", " two"), strings.TrimSpace(id))
			case 2:
				fmt.Fprintf(&note, "\n## Loose\n%s\n\n", pick("body ^x1", "  ^x1", "id:: ^x1", "id:: x1\n^x1", "```\n^x1\n```\n^x1"))
			default:
				fmt.Fprintf(&note, "%s%s%s%s\n", pick("", "", "  "), pick("- ", "- [ ] "), pick("same", "other", "`^x1` code", "text ^x1.foo", "(^x1) text"), id)
			}
		}
		content := note.String()
		prepared, snapshot, sections := parse(content)
		seen := map[string]bool{}
		owners := map[string]int{}
		var refs []NodeRef
		add := func(id, owned string) {
			require.False(t, seen[id], "two nodes share %s in:\n%s", id, content)
			seen[id] = true
			if owned != "" {
				owners[owned]++
			}
			refs = append(refs, NodeRef{NotePath: "a.md", NodeID: id, Kind: NodeKindEmbedded})
		}
		for _, section := range sections {
			add(section.ID, section.BlockID)
		}
		for _, span := range snapshot.SourceSpans {
			if span.Shape != ontoschema.EmbeddedSourceShapeSection {
				add(span.ID, span.BlockID)
			}
		}
		for id, count := range owners {
			require.Equal(t, 1, count, "%s has several owners in:\n%s", id, content)
		}
		for _, ref := range refs {
			bound, err := prepared.ProjectBound(ref)
			require.NoError(t, err)
			require.NotNil(t, bound, "%s is not readable in:\n%s", ref.NodeID, content)
			require.Equal(t, ref.NodeID, bound.Ref.NodeID)
			read, err := prepared.ProjectForRead(bound.Ref)
			require.NoError(t, err)
			require.Equal(t, bound.Ref, read.Ref, content)

			target := *bound
			target.Ref.Kind = NodeKindEmbedded
			updated, id, err := EnsureBlockIDInSnapshot(snapshot, &target, "")
			if errors.Is(err, errUnsupportedTarget) {
				refused++
				continue
			}
			require.NoError(t, err, content)
			ensured++
			after, afterSnapshot, _ := parse(updated)
			linked, err := after.ProjectBound(NodeRef{NotePath: "a.md", NodeID: "a.md#^" + id, Kind: NodeKindEmbedded})
			require.NoError(t, err, "^%s for %s in:\n%s\nafter:\n%s", id, ref.NodeID, content, updated)
			require.NotNil(t, linked, "^%s for %s does not resolve in:\n%s\nafter:\n%s", id, ref.NodeID, content, updated)
			_, wasSection := snapshot.SectionsByID[ref.NodeID]
			_, isSection := afterSnapshot.SectionsByID[linked.Ref.NodeID]
			require.Equal(t, wasSection, isSection, "^%s for %s names another kind of node in:\n%s", id, ref.NodeID, updated)
			require.Equal(t, bound.Ref.StartByte, linked.Ref.StartByte, "^%s for %s names another node in:\n%s", id, ref.NodeID, updated)
		}
	}
	require.Less(t, refused*20, ensured, "block IDs are refused only on odd lines")
}

func TestEditRefusesBlockIDThatMovedToAnotherItem(t *testing.T) {
	const one, two = "- [ ] one #todo ^x1\n", "- [ ] two #todo ^x1\n"
	for name, tc := range map[string]struct {
		before, after, want string
		conflict            bool
	}{
		"a copy above takes the ID": {before: one, after: two + one, conflict: true},
		"the owner is gone":         {before: one + two, after: two, conflict: true},
		"unrelated text":            {before: one + two, after: one + two + "\nText.\n", conflict: true},
		"nothing changed":           {before: one + two, after: one + two, want: "- [x] one #todo ^x1\n" + two},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			writeOntologyTestConfig(t, root)
			writeOntologySchema(t, root, `type Todo implements Section @node(locator: EMBEDDED) @source(shape: CHECKBOX_ITEM, marker: "#todo") { done: Boolean! @field(sourceKind: CHECKBOX) }`)
			writeOntologyNote(t, root, "a.md", "# A\n\n"+tc.before)
			schema, err := ontoschema.LoadSchema(root)
			require.NoError(t, err)
			session := NewEditSession(obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, schema)
			require.NoError(t, session.SetScalarField(NodeRef{NotePath: "a.md", NodeID: "a.md#^x1", Kind: NodeKindEmbedded}, "done", "true"))
			_, err = session.Preview(t.Context())
			require.NoError(t, err)
			writeOntologyNote(t, root, "a.md", "# A\n\n"+tc.after)
			result, err := session.Commit(t.Context())
			require.NoError(t, err)
			saved, err := os.ReadFile(filepath.Join(root, "a.md"))
			require.NoError(t, err)
			if tc.conflict {
				require.Len(t, result.Conflicts, 1)
				require.Equal(t, ConflictKindSourceChanged, result.Conflicts[0].Kind)
				tc.want = tc.after
			}
			require.Equal(t, "# A\n\n"+tc.want, string(saved))
		})
	}
}

// Random edits meet random changes on disk. Each block holds a mark that no other
// block has, so the test can tell which one an edit reached. An edit of a node
// that shares its block ID is refused, or changes that node and no other.
func TestEditsNearRepeatedBlockIDsReachTheirNode(t *testing.T) {
	for shard := range int64(4) {
		t.Run(fmt.Sprint(shard), func(t *testing.T) {
			t.Parallel()
			requireRandomEditsReachTheirNode(t, shard*300, 300)
		})
	}
}

func requireRandomEditsReachTheirNode(t *testing.T, first, count int64) {
	t.Helper()
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, `
type Page @node(paths: ["*.md"]) { stories: [Story!] @contains(level: H2) }
type Story implements Section @node(locator: EMBEDDED) { state: String @field owner: String @field }
type Todo implements Section @node(locator: EMBEDDED) @source(shape: CHECKBOX_ITEM, marker: "#todo") { done: Boolean! @field(sourceKind: CHECKBOX) }`)
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	type block struct{ mark, id, text, nested string }
	type found struct {
		ref             NodeRef
		blockID, authID string
		projection      *NodeProjection
	}
	render := func(items, sections []block) string {
		var note strings.Builder
		note.WriteString("# Top\n\n")
		for _, b := range append(append([]block{}, items...), sections...) {
			note.WriteString(b.text)
		}
		return note.String()
	}
	locate := func(content, mark string) *found {
		snapshot, err := BuildDocumentSnapshot("a.md", content, time.Time{})
		require.NoError(t, err)
		prepared, err := snapshot.Prepare(schema)
		require.NoError(t, err)
		at := strings.Index(content, mark+"\n")
		if at < 0 {
			return nil
		}
		var best *MarkdownSourceSpan
		for _, span := range snapshot.SourceSpans {
			typed := strings.HasPrefix(content[span.Range.Start:], "## ") || strings.HasPrefix(content[span.Range.Start:], "- [")
			if typed && span.Range.Start <= at && at < span.Range.End && (best == nil || span.Range.Start > best.Range.Start) {
				best = span
			}
		}
		require.NotNil(t, best, "%s in:\n%s", mark, content)
		bound, err := prepared.ProjectBound(NodeRef{NotePath: "a.md", NodeID: best.ID, Kind: NodeKindEmbedded})
		require.NoError(t, err)
		return &found{ref: bound.Ref, blockID: best.BlockID, authID: best.BlockID + best.RepeatedBlockID, projection: bound}
	}
	applied, refused := map[string]int{}, 0
	for seed := first; seed < first+count; seed++ {
		random := rand.New(rand.NewSource(seed))
		pick := func(values ...string) string { return values[random.Intn(len(values))] }
		marks := 0
		item := func() block {
			marks++
			b := block{mark: fmt.Sprintf("mark%02d", marks), id: pick("x1", "x1", "x2", "")}
			b.text = "- [ ] " + pick("same", "same", "other") + " #todo" + strings.TrimSuffix(" ^"+b.id, " ^") + "\n  - " + b.mark + "\n"
			return b
		}
		section := func() block {
			marks++
			b := block{mark: fmt.Sprintf("mark%02d", marks), id: pick("x1", "x1", "x2", "")}
			b.text = "\n## " + pick("Same", "Same", "Other") + "\n" + strings.TrimPrefix("^"+b.id+"\n", "^\n") + pick("", "state:: old\n") + "\n" + b.mark + "\n"
			if random.Intn(2) == 0 {
				b.nested = "nested" + b.mark
				b.text += "\n" + pick("", "### Below\n\n") + "- [ ] same #todo\n  - " + b.nested + "\n"
			}
			return b
		}
		change := func(blocks []block, add func() block) []block {
			out := append([]block{}, blocks...)
			at := random.Intn(len(out))
			switch random.Intn(4) {
			case 0:
				return append(out[:at:at], append([]block{add()}, out[at:]...)...)
			case 1:
				return append(out[:at:at], out[at+1:]...)
			case 2:
				other := random.Intn(len(out))
				out[at], out[other] = out[other], out[at]
			}
			return out
		}
		var items, sections []block
		for range 1 + random.Intn(3) {
			items, sections = append(items, item()), append(sections, section())
		}
		base := render(items, sections)
		diskItems, diskSections := items, sections
		if random.Intn(2) == 0 {
			diskItems, diskSections = change(items, item), change(sections, section)
		}
		disk := render(diskItems, diskSections)
		uses := func(blocks []block, id string) (n int) {
			for _, b := range blocks {
				if b.id == id {
					n++
				}
			}
			return n
		}
		all := append(append([]block{}, items...), sections...)
		onDisk := append(append([]block{}, diskItems...), diskSections...)

		writeOntologyNote(t, root, "a.md", base)
		session := NewEditSession(obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, schema)
		type edit struct {
			kind  string
			block block
			mark  string
			item  bool
			isNew string
		}
		var edits []edit
		targeted, named := map[string]int{}, true
		for n := range 1 + random.Intn(3) {
			b := all[random.Intn(len(all))]
			if b.id == "" || max(uses(all, b.id), uses(onDisk, b.id)) < 2 {
				continue
			}
			mark, isItem := b.mark, strings.HasPrefix(b.text, "- ")
			if b.nested != "" && random.Intn(2) == 0 {
				mark, isItem = b.nested, true
			}
			target := locate(base, mark)
			ref := target.ref
			switch random.Intn(5) {
			case 0:
				if target.blockID != "" {
					ref = NodeRef{NotePath: "a.md", NodeID: "a.md#^" + b.id, Kind: NodeKindEmbedded}
				}
			case 1:
				if isItem {
					ref.NodeID, ref.Fragment = "", "" // Its content alone still names an item.
				}
			}
			named = named && strings.Contains(ref.NodeID, "^") && uses(onDisk, b.id) > 1
			e := edit{kind: pick("set", "set", "delete", "ensure", "rename", "remove", "reorder"), block: b, mark: mark, item: isItem, isNew: fmt.Sprintf("new%d", n)}
			switch e.kind {
			case "set":
				if isItem {
					err = session.SetScalarField(ref, "done", "true")
				} else {
					err = session.SetScalarField(ref, pick("state", "owner"), e.isNew)
				}
			case "delete":
				err = session.DeleteNode(ref)
			case "ensure":
				err = session.EnsureBlockID(ref, e.isNew)
			case "rename":
				err = session.SetBlockID(ref, e.isNew)
			case "remove":
				err = session.RemoveBlockID(ref)
			case "reorder":
				var fragments []string
				for _, at := range random.Perm(len(sections)) {
					fragments = append(fragments, locate(base, sections[at].mark).ref.Fragment)
				}
				err = session.ReorderCollection(NodeRef{NotePath: "a.md", Kind: NodeKindNote}, "stories", fragments)
			}
			if err != nil {
				continue
			}
			edits = append(edits, e)
			if e.kind != "reorder" {
				targeted[b.mark]++
			}
		}
		if len(edits) == 0 {
			continue
		}
		_, previewErr := session.Preview(context.Background())
		writeOntologyNote(t, root, "a.md", disk)
		if named && random.Intn(4) == 0 {
			// A restart keeps only the base's fingerprint, so the edit is refused
			// when the ID it names still repeats.
			require.NoError(t, session.RestoreBaseFingerprints(context.Background(), map[string]string{"a.md": hashText(base)}))
		}
		result, commitErr := session.Commit(context.Background())
		saved, err := os.ReadFile(filepath.Join(root, "a.md"))
		require.NoError(t, err)
		about := fmt.Sprintf("seed %d edits %+v\nbase:\n%s\ndisk:\n%s\nsaved:\n%s\npreview: %v commit: %v", seed, edits, base, disk, saved, previewErr, commitErr)
		if commitErr != nil || len(result.Conflicts) > 0 {
			require.Equal(t, disk, string(saved), about)
			refused++
			continue
		}
		for _, b := range onDisk {
			if targeted[b.mark] == 0 {
				require.Contains(t, string(saved), strings.TrimSpace(b.text)+"\n", about)
			}
		}
		for _, e := range edits {
			applied[e.kind]++
			if e.kind == "reorder" || targeted[e.block.mark] > 1 {
				continue
			}
			now := locate(string(saved), e.mark)
			if e.mark == e.block.nested {
				require.Contains(t, string(saved), "\n"+e.block.mark+"\n", about)
			}
			if e.kind == "delete" {
				require.Nil(t, now, about)
				continue
			}
			require.NotNil(t, now, about)
			switch e.kind {
			case "set":
				values := append(append([]string{}, now.projection.Fields["state"].Values...), now.projection.Fields["owner"].Values...)
				require.Contains(t, append(values, now.projection.Fields["done"].Values...), map[bool]string{true: "true", false: e.isNew}[e.item], about)
			case "ensure":
				require.NotEmpty(t, now.blockID, about)
			case "rename":
				require.Equal(t, e.isNew, now.blockID, about)
			case "remove":
				require.Empty(t, now.authID, about)
			}
		}
	}
	require.Positive(t, refused)
	for _, kind := range []string{"set", "delete", "ensure", "rename", "remove"} {
		require.Positive(t, applied[kind], "no %s was saved, so the test proves nothing about it: %v", kind, applied)
	}
}

func TestReorderRefusesToMoveARepeatedBlockID(t *testing.T) {
	for name, tc := range map[string]struct {
		inA, inB string
		refused  bool
	}{
		"nested headings": {"### Below\n^x1\n", "### Below\n^x1\n", true},
		"nested items":    {"- one ^x1\n", "- two ^x1\n", true},
		"different IDs":   {"- one ^x1\n", "- two ^x2\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			writeOntologyTestConfig(t, root)
			writeOntologySchema(t, root, `
type Page @node(paths: ["*.md"]) { stories: [Story!] @contains(level: H2) }
type Story implements Section @node(locator: EMBEDDED) { state: String @field }`)
			schema, err := ontoschema.LoadSchema(root)
			require.NoError(t, err)
			a, b := "## A\n^a1\n\n"+tc.inA+"\n", "## B\n^b1\n\n"+tc.inB
			writeOntologyNote(t, root, "a.md", "# Top\n\nCopy ^z9\n\n- also ^z9\n- again ^z9\n\n"+a+b)
			session := NewEditSession(obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, schema)
			require.NoError(t, session.ReorderCollection(NodeRef{NotePath: "a.md", Kind: NodeKindNote}, "stories", []string{"^b1", "^a1"}))
			result, err := session.Commit(t.Context())
			require.NoError(t, err)
			saved, err := os.ReadFile(filepath.Join(root, "a.md"))
			require.NoError(t, err)
			require.Equal(t, tc.refused, len(result.Conflicts) > 0, "%+v", result.Conflicts)
			require.Equal(t, tc.refused, strings.Index(string(saved), "## A") < strings.Index(string(saved), "## B"), string(saved))
		})
	}
}
