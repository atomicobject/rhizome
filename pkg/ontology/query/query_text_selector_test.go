package query

import (
	"context"
	"strings"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	"github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"
)

func newTextSelectorEnv(t *testing.T) *queryTestEnv {
	t.Helper()
	notes := map[string]string{
		"notes/meetings/kickoff.md":  "---\ntype: Meeting\nstatus: open\n---\n# Kickoff\nWe reviewed the indemnity clause with legal. The indemnity clause needs another pass.\n",
		"notes/meetings/standup.md":  "---\ntype: Meeting\nstatus: closed\n---\n# Standup\nThe indemnity clause is settled.\n",
		"notes/meetings/retro.md":    "---\ntype: Meeting\nstatus: open\n---\n# Retro\nIndemnity came up, but no clause was discussed.\n",
		"notes/meetings/planning.md": "---\ntype: Meeting\nstatus: open\n---\n# Planning\nInvoices and billing only.\n",
		"notes/matters/contract.md":  "---\ntype: Matter\nstatus: open\n---\n# Contract\nTrack the indemnity clause.\n",
		"notes/meetings/soc.md":      "---\ntype: Meeting\nstatus: open\n---\n# Audit prep\nThe SOC review is next week.\n",
		"notes/meetings/cafe.md":     "---\ntype: Meeting\nstatus: open\n---\n# Lunch\nThe Cafe\u0301teria opens at noon.\n",
		"notes/meetings/cafe-2.md":   "---\ntype: Meeting\nstatus: open\n---\n# Lunch\nThe Cafe Teria opens at noon.\n",
		"notes/meetings/soc-2.md":    "---\ntype: Meeting\nstatus: open\n---\n# Audit\nSOC 2 evidence is due. Check the H₂O sensor.\n",
	}
	env := newCustomQueryTestEnv(t, `
interface Work {
  status: String
}

type Meeting implements Work @node(paths: ["notes/meetings/*.md"]) {
  status: String
}

type Matter implements Work @node(paths: ["notes/matters/*.md"]) {
  status: String
}
`, notes)
	// The query fixture does not run the doc-section indexer, so write the
	// rows it would: one root section per note.
	for path, body := range notes {
		content := body[strings.Index(body[3:], "---")+6:]
		require.NoError(t, env.store.ReplaceIntelDocSections(context.Background(), path, nil, nil, []codeanchor.IntelFTSRow{{
			ItemType: "doc_section", ItemID: path + "#root", Path: path, Body: content,
		}}))
	}
	return env
}

func runTextQuery(t *testing.T, env *queryTestEnv, query string) Result {
	t.Helper()
	prepared, errs := Prepare(env.execSchema, query)
	require.Empty(t, errs)
	require.True(t, prepared.UsesLexical, "text reads the lexical index, so the read cache must bypass it")
	require.False(t, prepared.UsesSearch, "text needs no search or embedding runtime")
	return Execute(context.Background(), env.deps(nil), env.schema, prepared)
}

func resultPaths(rows any) []string {
	var out []string
	for _, row := range rows.([]any) {
		out = append(out, row.(map[string]any)["path"].(string))
	}
	return out
}

func TestTypedRootTextRequiresEveryWordWithinTheType(t *testing.T) {
	env := newTextSelectorEnv(t)
	result := runTextQuery(t, env, `{ meeting(text: "indemnity clause", first: 10) { path score } }`)
	require.Empty(t, result.Errors)
	rows := result.Data["meeting"].([]any)
	// retro.md has both words in one section; planning.md has neither; the
	// Matter note matches but is another type.
	require.ElementsMatch(t, []string{"notes/meetings/kickoff.md", "notes/meetings/standup.md", "notes/meetings/retro.md"}, resultPaths(rows))
	require.Equal(t, "notes/meetings/kickoff.md", rows[0].(map[string]any)["path"], "repeated terms rank first")
	for _, row := range rows {
		require.Greater(t, row.(map[string]any)["score"].(float64), 0.0)
	}
}

func TestTypedRootTextIntersectsFiltersAndHonoursSort(t *testing.T) {
	env := newTextSelectorEnv(t)
	result := runTextQuery(t, env, `{
	  open: meeting(text: "indemnity clause", first: 10, filters: [{field: "status", op: eq, value: "open"}]) { path }
	  sorted: meeting(text: "indemnity", first: 10, sort: [{field: "path", direction: desc}]) { path }
	  paged: meeting(text: "indemnity", first: 1, offset: 1, sort: [{field: "path", direction: asc}]) { path }
	}`)
	require.Empty(t, result.Errors)
	require.Empty(t, result.Extensions["warnings"])
	require.ElementsMatch(t, []string{"notes/meetings/kickoff.md", "notes/meetings/retro.md"}, resultPaths(result.Data["open"]))
	require.Equal(t, []string{"notes/meetings/standup.md", "notes/meetings/retro.md", "notes/meetings/kickoff.md"}, resultPaths(result.Data["sorted"]))
	require.Equal(t, []string{"notes/meetings/retro.md"}, resultPaths(result.Data["paged"]))
	coverage := result.Extensions["typedRoots"].(map[string]typedRootCoverage)
	require.Equal(t, "complete", coverage["open"].Status)
	require.Equal(t, "capped", coverage["paged"].Status)
}

func TestTypedRootTextWarnsOnlyForUnavailableHits(t *testing.T) {
	lowerPublicRootFirstMax(t, 4)
	env := newTextSelectorEnv(t)
	const missing = "notes/meetings/kickoff.md"
	const deleted = "notes/meetings/retro.md"
	deps := env.deps(nil)
	deps.ReadOverlay = &ReadOverlay{SourceFormat: "markdown", Notes: map[string]noderead.ReadOverlayNote{
		deleted: {Deleted: true},
	}}
	load := deps.ExactNoteMetadataRows
	deps.ExactNoteMetadataRows = func(ctx context.Context, paths []string) (map[string]store.NoteMetadataRow, error) {
		rows, err := load(ctx, paths)
		delete(rows, missing)
		return rows, err
	}
	prepared, errs := Prepare(env.execSchema, `{
	  affected: work(text: "indemnity", first: 3, filters: [{field: "status", op: eq, value: "open"}]) { ... on NoteNode { path } }
	  capped: work(text: "indemnity", first: 1, sort: [{field: "path", direction: asc}]) { ... on NoteNode { path } }
	  singleton: meeting(text: "legal", first: 3) { path }
	  staged: meeting(text: "discussed", first: 3) { path }
	  absent: meeting(text: "unmatched", first: 3) { path }
	}`)
	require.Empty(t, errs)
	result := Execute(t.Context(), deps, env.schema, prepared)
	require.Empty(t, result.Errors)
	require.Equal(t, []string{"notes/matters/contract.md"}, resultPaths(result.Data["affected"]))
	require.Len(t, resultPaths(result.Data["capped"]), 1)
	require.Empty(t, result.Data["singleton"])
	require.Empty(t, result.Data["staged"])
	require.Empty(t, result.Data["absent"])
	warnings, _ := result.Extensions["warnings"].([]Warning)
	require.Len(t, warnings, 3)
	for i, alias := range []string{"affected", "capped", "singleton"} {
		require.Equal(t, "source_unavailable", warnings[i].Code)
		require.Equal(t, []string{alias}, warnings[i].Path)
		require.Contains(t, warnings[i].Message, missing)
		require.NotContains(t, warnings[i].Message, deleted)
		require.NotContains(t, warnings[i].Message, "standup.md")
	}
	coverage := result.Extensions["typedRoots"].(map[string]typedRootCoverage)
	require.Equal(t, "unknown_candidate_bound", coverage["affected"].Status)
	require.Nil(t, coverage["affected"].HasMore)
	require.Nil(t, coverage["affected"].NextOffset)
	require.Equal(t, "capped", coverage["capped"].Status)
	require.NotNil(t, coverage["capped"].HasMore)
	require.True(t, *coverage["capped"].HasMore)
	require.NotNil(t, coverage["capped"].NextOffset)
	require.Equal(t, 1, *coverage["capped"].NextOffset)
	require.Equal(t, "unknown_candidate_bound", coverage["singleton"].Status)
	require.Nil(t, coverage["singleton"].HasMore)
	require.Nil(t, coverage["singleton"].NextOffset)
	require.Equal(t, "complete", coverage["staged"].Status)
	require.NotNil(t, coverage["staged"].HasMore)
	require.False(t, *coverage["staged"].HasMore)
	require.Equal(t, "complete", coverage["absent"].Status)
	require.NotNil(t, coverage["absent"].HasMore)
	require.False(t, *coverage["absent"].HasMore)
}

func TestInterfaceRootTextSpansImplementors(t *testing.T) {
	env := newTextSelectorEnv(t)
	result := runTextQuery(t, env, `{ work(text: "indemnity clause", first: 10, filters: [{field: "status", op: eq, value: "open"}]) { ... on NoteNode { path } } }`)
	require.Empty(t, result.Errors)
	require.ElementsMatch(t, []string{"notes/meetings/kickoff.md", "notes/meetings/retro.md", "notes/matters/contract.md"}, resultPaths(result.Data["work"]))
}

func TestTypedRootTextNeverWidens(t *testing.T) {
	env := newTextSelectorEnv(t)
	result := runTextQuery(t, env, `{
	  none: meeting(text: "-- !!", first: 10) { path }
	  short: meeting(text: "SOC 2", first: 10) { path }
	  joined: meeting(text: "soc_2", first: 10) { path }
	  internal: meeting(text: "doc section", first: 10) { path }
	  filename: meeting(text: "kickoff md", first: 10) { path }
	  subscript: meeting(text: "H₂O", first: 10) { path }
	  accent: meeting(text: "Cafe\u0301teria", first: 10) { path }
	  quoted: meeting(text: "\"SOC", first: 10) { path }
	}`)
	require.Empty(t, result.Errors)
	require.Empty(t, result.Data["none"], "text without words matches nothing")
	require.Equal(t, []string{"notes/meetings/soc-2.md"}, resultPaths(result.Data["short"]), "one-character words are still required")
	require.Equal(t, []string{"notes/meetings/soc-2.md"}, resultPaths(result.Data["joined"]), "punctuation separates words")
	require.Empty(t, result.Data["internal"], "index metadata columns never match")
	require.Empty(t, result.Data["filename"], "the path column never matches")
	require.Equal(t, []string{"notes/meetings/soc-2.md"}, resultPaths(result.Data["subscript"]), "words split where the index tokenizer splits them")
	require.Equal(t, []string{"notes/meetings/cafe.md"}, resultPaths(result.Data["accent"]), "combining marks stay inside the word")
	require.ElementsMatch(t, []string{"notes/meetings/soc.md", "notes/meetings/soc-2.md"}, resultPaths(result.Data["quoted"]), "quotes in the input are literal")

	for query, message := range map[string]string{
		`{ meeting(text: "  ") { path } }`:                      "text must contain at least one word",
		`{ meeting(text: "clause", find: "Kickoff") { path } }`: "at most one of path, find, property, semantic, or text",
	} {
		_, errs := Prepare(env.execSchema, query)
		require.NotEmpty(t, errs, query)
		require.Contains(t, errs[0].Message, message, query)
	}
}
