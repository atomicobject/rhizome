package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func inlineStoryServer(t *testing.T, content string) (string, string) {
	t.Helper()
	fixture := prepareOntologyFixtureVault(t)
	schemaPath := filepath.Join(fixture.root, ".rhizome", "ontology", "schema.graphql")
	schema, err := os.ReadFile(schemaPath)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(schemaPath, append(schema, inlinePropertySchema...), 0o644))
	notePath := filepath.Join(fixture.root, inlinePropertyNote)
	require.NoError(t, os.MkdirAll(filepath.Dir(notePath), 0o755))
	require.NoError(t, os.WriteFile(notePath, []byte(content), 0o644))
	_, err = ontologytest.Publish(context.Background(), testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
	require.NoError(t, err)
	server := httptest.NewServer(newFixtureServer(t, fixture, nil).Handler())
	t.Cleanup(server.Close)
	return server.URL, notePath
}

func TestEditSessionKeepsBlockIDOnOriginalStory(t *testing.T) {
	t.Run("revised narrative inserts duplicate heading before original block ID target", func(t *testing.T) {
		const before = inlinePropertyHead + "### Story A\nOld.\n\n### Story B\nSecond.\n"
		url, notePath := inlineStoryServer(t, before)
		start := strings.Index(before, "Old.")
		edit := OntologyEditOp{
			ID:               "edit",
			Kind:             "setNarrative",
			Path:             inlinePropertyNote + "#Story A",
			RangeStart:       start,
			RangeEnd:         start + len("Old."),
			PreviousMarkdown: "Old.",
			Markdown:         "Longer.",
		}
		var created, linked, saved OntologyEditSessionResponse
		postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{SessionID: "release", Ops: []OntologyEditOp{edit}}, &created)
		session := url + "/api/v1/edit-sessions/" + created.SessionID
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "link",
			ExpectedRevision: created.Revision,
			Ops:              []OntologyEditOp{{ID: "link", Kind: "ensureBlockID", Path: inlinePropertyNote + "#Story B", BlockID: "US-2"}},
		}, &linked)
		edit.Markdown = "Old.\n\n### Story B\nCopied."
		var refused map[string]any
		postJSONWithStatus(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "revise",
			ExpectedRevision: linked.Revision,
			Ops:              []OntologyEditOp{edit},
		}, http.StatusBadRequest, &refused)
		require.Contains(t, refused["error"], "source changed")
		postJSON(t, session+"/commit", OntologyEditSessionCommitRequest{RequestID: "save", ExpectedRevision: linked.Revision}, &saved)
		require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
		note, err := os.ReadFile(notePath)
		require.NoError(t, err)
		require.Equal(t, inlinePropertyHead+"### Story A\nLonger.\n\n### Story B\nSecond.\nid:: ^US-2\n", string(note))

		var result struct {
			Data struct {
				Stories []struct {
					ID      string `json:"id"`
					Content string `json:"content"`
				} `json:"userStory"`
			} `json:"data"`
		}
		postJSON(t, url+"/api/v1/graphql", map[string]any{"query": `{ userStory { id content } }`}, &result)
		found := false
		for _, story := range result.Data.Stories {
			if story.ID == "US-2" {
				found = true
				require.Contains(t, story.Content, "Second.")
				require.NotContains(t, story.Content, "Copied.")
			}
		}
		require.True(t, found, "expected US-2 story in GraphQL results: %+v", result.Data.Stories)
	})

	t.Run("add block ID then edit neighboring story prose", func(t *testing.T) {
		const before = inlinePropertyHead + "### Story A\nOld.\n\n### Story B\nSecond.\n"
		url, notePath := inlineStoryServer(t, before)
		start := strings.Index(before, "Second.")
		var created, edited, saved OntologyEditSessionResponse
		postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
			SessionID: "safe-neighbor",
			Ops:       []OntologyEditOp{{ID: "link", Kind: "ensureBlockID", Path: inlinePropertyNote + "#Story A", BlockID: "US-2"}},
		}, &created)
		session := url + "/api/v1/edit-sessions/" + created.SessionID
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "prose",
			ExpectedRevision: created.Revision,
			Ops: []OntologyEditOp{{
				ID:               "edit",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#Story B",
				RangeStart:       start,
				RangeEnd:         start + len("Second."),
				PreviousMarkdown: "Second.",
				Markdown:         "New.",
			}},
		}, &edited)
		postJSON(t, session+"/commit", OntologyEditSessionCommitRequest{RequestID: "save", ExpectedRevision: edited.Revision}, &saved)
		require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
		note, err := os.ReadFile(notePath)
		require.NoError(t, err)
		require.Equal(t, inlinePropertyHead+"### Story A\nOld.\n\nid:: ^US-2\n### Story B\nNew.\n", string(note))
	})

	t.Run("stale repeated paragraph edit is refused instead of rewriting second paragraph", func(t *testing.T) {
		const before = inlinePropertyHead + "### Story A\nSame.\nstatus:: open\nSame.\n"
		url, notePath := inlineStoryServer(t, before)
		start := strings.Index(before, "Same.")
		var created OntologyEditSessionResponse
		postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
			SessionID: "stale-para",
			Ops: []OntologyEditOp{{
				ID:               "first-edit",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#Story A",
				RangeStart:       start,
				RangeEnd:         start + len("Same."),
				PreviousMarkdown: "Same.",
				Markdown:         "First.",
			}},
		}, &created)
		session := url + "/api/v1/edit-sessions/" + created.SessionID
		var refused map[string]any
		postJSONWithStatus(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "stale-edit",
			ExpectedRevision: created.Revision,
			Ops: []OntologyEditOp{{
				ID:               "second-edit",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#Story A",
				RangeStart:       start,
				RangeEnd:         start + len("Same."),
				PreviousMarkdown: "Same.",
				Markdown:         "Stale.",
			}},
		}, http.StatusBadRequest, &refused)
		require.Contains(t, refused["error"], "narrative content changed")
		note, err := os.ReadFile(notePath)
		require.NoError(t, err)
		require.Equal(t, before, string(note))
	})

	t.Run("follow-up narrative edit stays on first paragraph when second matches intermediate text", func(t *testing.T) {
		const before = inlinePropertyHead + "### Story A\nSame.\nstatus:: open\nNext.\n"
		url, notePath := inlineStoryServer(t, before)
		start := strings.Index(before, "Same.")
		var created, followup, saved OntologyEditSessionResponse
		postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
			SessionID: "followup-para",
			Ops: []OntologyEditOp{{
				ID:               "first-edit",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#Story A",
				RangeStart:       start,
				RangeEnd:         start + len("Same."),
				PreviousMarkdown: "Same.",
				Markdown:         "Next.",
			}},
		}, &created)
		session := url + "/api/v1/edit-sessions/" + created.SessionID
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "second-edit",
			ExpectedRevision: created.Revision,
			Ops: []OntologyEditOp{{
				ID:               "second-edit",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#Story A",
				RangeStart:       start,
				RangeEnd:         start + len("Next."),
				PreviousMarkdown: "Next.",
				Markdown:         "Final.",
			}},
		}, &followup)
		postJSON(t, session+"/commit", OntologyEditSessionCommitRequest{RequestID: "save", ExpectedRevision: followup.Revision}, &saved)
		require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
		note, err := os.ReadFile(notePath)
		require.NoError(t, err)
		require.Equal(t, inlinePropertyHead+"### Story A\nFinal.\nstatus:: open\nNext.\n", string(note))
	})

	t.Run("stale repeated paragraph edit on intermediate text is refused", func(t *testing.T) {
		const before = inlinePropertyHead + "### Story A\nAaaa.\nstatus:: open\nBbbb.\n"
		url, notePath := inlineStoryServer(t, before)
		first := strings.Index(before, "Aaaa.")
		second := strings.Index(before, "Bbbb.")
		var refused map[string]any
		postJSONWithStatus(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
			SessionID: "stale-intermediate",
			Ops: []OntologyEditOp{
				{ID: "p1-next", Kind: "setNarrative", Path: inlinePropertyNote + "#Story A", RangeStart: first, RangeEnd: first + len("Aaaa."), PreviousMarkdown: "Aaaa.", Markdown: "Next."},
				{ID: "p2-next", Kind: "setNarrative", Path: inlinePropertyNote + "#Story A", RangeStart: second, RangeEnd: second + len("Bbbb."), PreviousMarkdown: "Bbbb.", Markdown: "Next."},
				{ID: "p1-final", Kind: "setNarrative", Path: inlinePropertyNote + "#Story A", RangeStart: first, RangeEnd: first + len("Next."), PreviousMarkdown: "Next.", Markdown: "Final."},
				{ID: "p1-stale", Kind: "setNarrative", Path: inlinePropertyNote + "#Story A", RangeStart: first, RangeEnd: first + len("Next."), PreviousMarkdown: "Next.", Markdown: "Stale."},
			},
		}, http.StatusBadRequest, &refused)
		require.Contains(t, refused["error"], "narrative content changed")
		note, err := os.ReadFile(notePath)
		require.NoError(t, err)
		require.Equal(t, before, string(note))
	})

	t.Run("continued narrative typing after external disk shift commits cleanly", func(t *testing.T) {
		const before = inlinePropertyHead + "### Story A\nOld.\nid:: ^US-1\n"
		url, notePath := inlineStoryServer(t, before)
		start := strings.Index(before, "Old.")
		var created, updated, saved OntologyEditSessionResponse
		postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
			SessionID: "external-shift",
			Ops: []OntologyEditOp{{
				ID:               "edit",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       start,
				RangeEnd:         start + len("Old."),
				PreviousMarkdown: "Old.",
				Markdown:         "First.",
			}},
		}, &created)

		external := strings.Replace(before, "## User Stories\n\n", "## User Stories\n\nIntro line.\n\n", 1)
		require.NoError(t, os.WriteFile(notePath, []byte(external), 0o644))
		shiftedStart := strings.Index(external, "Old.")

		session := url + "/api/v1/edit-sessions/" + created.SessionID
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "continue-typing",
			ExpectedRevision: created.Revision,
			Ops: []OntologyEditOp{{
				ID:               "edit",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       shiftedStart,
				RangeEnd:         shiftedStart + len("Old."),
				PreviousMarkdown: "Old.",
				Markdown:         "Second.",
			}},
		}, &updated)
		postJSON(t, session+"/commit", OntologyEditSessionCommitRequest{RequestID: "save", ExpectedRevision: updated.Revision}, &saved)
		require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
		note, err := os.ReadFile(notePath)
		require.NoError(t, err)
		require.Equal(t, strings.Replace(external, "Old.", "Second.", 1), string(note))
	})

	t.Run("lengthening first paragraph does not reject staged edit of second paragraph", func(t *testing.T) {
		const before = inlinePropertyHead + "### Story A\nAlpha.\nstatus:: open\nBeta.\nid:: ^US-1\n"
		url, notePath := inlineStoryServer(t, before)
		p1 := strings.Index(before, "Alpha.")
		p2 := strings.Index(before, "Beta.")
		var created, stagedP2, lengthenedP1, saved OntologyEditSessionResponse
		postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
			SessionID: "grow-p1",
			Ops: []OntologyEditOp{{
				ID:               "p1",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p1,
				RangeEnd:         p1 + len("Alpha."),
				PreviousMarkdown: "Alpha.",
				Markdown:         "Alpha one.",
			}},
		}, &created)
		session := url + "/api/v1/edit-sessions/" + created.SessionID
		delta := len("Alpha one.") - len("Alpha.")
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "p2",
			ExpectedRevision: created.Revision,
			Ops: []OntologyEditOp{{
				ID:               "p2",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p2 + delta,
				RangeEnd:         p2 + delta + len("Beta."),
				PreviousMarkdown: "Beta.",
				Markdown:         "Beta two.",
			}},
		}, &stagedP2)
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "p1-longer",
			ExpectedRevision: stagedP2.Revision,
			Ops: []OntologyEditOp{{
				ID:               "p1",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p1,
				RangeEnd:         p1 + len("Alpha one."),
				PreviousMarkdown: "Alpha one.",
				Markdown:         "Alpha one with a much longer sentence that extends past Beta's old range.",
			}},
		}, &lengthenedP1)
		postJSON(t, session+"/commit", OntologyEditSessionCommitRequest{RequestID: "save", ExpectedRevision: lengthenedP1.Revision}, &saved)
		require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
		note, err := os.ReadFile(notePath)
		require.NoError(t, err)
		require.Equal(t, inlinePropertyHead+"### Story A\nAlpha one with a much longer sentence that extends past Beta's old range.\nstatus:: open\nBeta two.\nid:: ^US-1\n", string(note))
	})

	t.Run("stale edit after earlier story shifts section down is refused", func(t *testing.T) {
		const before = inlinePropertyHead + "### Story 0\nstatus:: a\nid:: ^US-0\n\n### Story A\nAaaa.\nstatus:: open\nNext.\nid:: ^US-1\n"
		url, notePath := inlineStoryServer(t, before)
		p1 := strings.Index(before, "Aaaa.")
		var created, finalP1, moved, saved OntologyEditSessionResponse
		postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
			SessionID: "shifted-stale",
			Ops: []OntologyEditOp{{
				ID:               "p1-next",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p1,
				RangeEnd:         p1 + len("Aaaa."),
				PreviousMarkdown: "Aaaa.",
				Markdown:         "Next.",
			}},
		}, &created)
		session := url + "/api/v1/edit-sessions/" + created.SessionID
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "p1-final",
			ExpectedRevision: created.Revision,
			Ops: []OntologyEditOp{{
				ID:               "p1-final",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p1,
				RangeEnd:         p1 + len("Next."),
				PreviousMarkdown: "Next.",
				Markdown:         "Final.",
			}},
		}, &finalP1)
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "shift-story",
			ExpectedRevision: finalP1.Revision,
			Ops: []OntologyEditOp{{
				ID:    "story0-status",
				Kind:  "setField",
				Path:  inlinePropertyNote + "#^US-0",
				Field: "status",
				Value: "in progress",
			}},
		}, &moved)
		var refused map[string]any
		postJSONWithStatus(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "p1-stale",
			ExpectedRevision: moved.Revision,
			Ops: []OntologyEditOp{{
				ID:               "p1-stale",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p1,
				RangeEnd:         p1 + len("Next."),
				PreviousMarkdown: "Next.",
				Markdown:         "Stale.",
			}},
		}, http.StatusBadRequest, &refused)
		require.Contains(t, refused["error"], "narrative content changed")
		postJSON(t, session+"/commit", OntologyEditSessionCommitRequest{RequestID: "save", ExpectedRevision: moved.Revision}, &saved)
		require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
		note, err := os.ReadFile(notePath)
		require.NoError(t, err)
		require.Equal(t, inlinePropertyHead+"### Story 0\nstatus:: in progress\nid:: ^US-0\n\n### Story A\nFinal.\nstatus:: open\nNext.\nid:: ^US-1\n", string(note))
	})

	t.Run("revising earlier story by paragraph spacing keeps edit on second identical paragraph", func(t *testing.T) {
		const before = inlinePropertyHead + "### Story 0\nZero.\nid:: ^US-0\n\n### Story A\nSame.\nstatus:: open\nSame.\nid:: ^US-1\n"
		url, notePath := inlineStoryServer(t, before)
		p0 := strings.Index(before, "Zero.")
		p1 := strings.Index(before, "Same.")
		p2 := strings.LastIndex(before, "Same.")
		spacing := p2 - p1
		var created, stagedP2, revisedP0, saved OntologyEditSessionResponse
		postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
			SessionID: "base-coords",
			Ops: []OntologyEditOp{{
				ID:               "story0",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-0",
				RangeStart:       p0,
				RangeEnd:         p0 + len("Zero."),
				PreviousMarkdown: "Zero.",
				Markdown:         "Zero!.",
			}},
		}, &created)
		session := url + "/api/v1/edit-sessions/" + created.SessionID
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "p2",
			ExpectedRevision: created.Revision,
			Ops: []OntologyEditOp{{
				ID:               "p2",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p2 + 1,
				RangeEnd:         p2 + 1 + len("Same."),
				PreviousMarkdown: "Same.",
				Markdown:         "Second.",
			}},
		}, &stagedP2)
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "story0-longer",
			ExpectedRevision: stagedP2.Revision,
			Ops: []OntologyEditOp{{
				ID:               "story0",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-0",
				RangeStart:       p0,
				RangeEnd:         p0 + len("Zero!."),
				PreviousMarkdown: "Zero!.",
				Markdown:         "Zero!." + strings.Repeat("x", spacing),
			}},
		}, &revisedP0)
		postJSON(t, session+"/commit", OntologyEditSessionCommitRequest{RequestID: "save", ExpectedRevision: revisedP0.Revision}, &saved)
		require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
		note, err := os.ReadFile(notePath)
		require.NoError(t, err)
		require.Equal(t, inlinePropertyHead+"### Story 0\nZero!."+strings.Repeat("x", spacing)+"\nid:: ^US-0\n\n### Story A\nSame.\nstatus:: open\nSecond.\nid:: ^US-1\n", string(note))
	})
}
