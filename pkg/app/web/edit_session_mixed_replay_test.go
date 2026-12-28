package web

import (
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/stretchr/testify/require"
)

func TestEditSessionMixedReplayNarrativeGuards(t *testing.T) {
	t.Run("replace true maps new narrative op to base coordinates", func(t *testing.T) {
		const before = inlinePropertyHead + "### Story 0\nZero.\nid:: ^US-0\n\n### Story A\nSame.\nstatus:: open\nSame.\nid:: ^US-1\n"
		url, notePath := inlineStoryServer(t, before)
		p0 := strings.Index(before, "Zero.")
		p1 := strings.Index(before, "Same.")
		p2 := strings.LastIndex(before, "Same.")
		spacing := p2 - p1

		var created, replaced, revised, saved OntologyEditSessionResponse
		postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
			SessionID: "replace-map",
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
			RequestID:        "replace-with-p2",
			ExpectedRevision: created.Revision,
			Replace:          true,
			Ops: []OntologyEditOp{
				created.Ops[0],
				{
					ID:               "p2",
					Kind:             "setNarrative",
					Path:             inlinePropertyNote + "#^US-1",
					RangeStart:       p2 + 1,
					RangeEnd:         p2 + 1 + len("Same."),
					PreviousMarkdown: "Same.",
					Markdown:         "Second.",
				},
			},
		}, &replaced)
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "story0-longer",
			ExpectedRevision: replaced.Revision,
			Ops: []OntologyEditOp{{
				ID:               "story0",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-0",
				RangeStart:       p0,
				RangeEnd:         p0 + len("Zero!."),
				PreviousMarkdown: "Zero!.",
				Markdown:         "Zero!." + strings.Repeat("x", spacing),
			}},
		}, &revised)
		postJSON(t, session+"/commit", OntologyEditSessionCommitRequest{RequestID: "save", ExpectedRevision: revised.Revision}, &saved)
		require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
		note, err := os.ReadFile(notePath)
		require.NoError(t, err)
		require.Equal(t, inlinePropertyHead+"### Story 0\nZero!."+strings.Repeat("x", spacing)+"\nid:: ^US-0\n\n### Story A\nSame.\nstatus:: open\nSecond.\nid:: ^US-1\n", string(note))
	})

	t.Run("opaque whole-file transform refuses ambiguous repeated narrative", func(t *testing.T) {
		const before = inlinePropertyHead + "### Story 0\nZero.\nid:: ^US-0\n\n### Story A\nSame.\nstatus:: open\nSame.\nid:: ^US-1\n"
		url, notePath := inlineStoryServer(t, before)
		p0 := strings.Index(before, "Zero.")
		p2 := strings.LastIndex(before, "Same.")

		var created, scaffolded OntologyEditSessionResponse
		postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
			SessionID: "opaque-ambiguous",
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
			RequestID:        "scaffold",
			ExpectedRevision: created.Revision,
			Ops: []OntologyEditOp{{
				ID:      "scaffold",
				Kind:    "addSectionScaffold",
				Path:    inlinePropertyNote,
				Level:   "H2",
				Heading: "Appendix",
			}},
		}, &scaffolded)
		var refused map[string]any
		postJSONWithStatus(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "p2-after-opaque",
			ExpectedRevision: scaffolded.Revision,
			Ops: []OntologyEditOp{{
				ID:               "p2",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p2 + 1,
				RangeEnd:         p2 + 1 + len("Same."),
				PreviousMarkdown: "Same.",
				Markdown:         "Second.",
			}},
		}, http.StatusBadRequest, &refused)
		require.Contains(t, refused["error"], "narrative content is ambiguous")
		note, err := os.ReadFile(notePath)
		require.NoError(t, err)
		require.Equal(t, before, string(note))
	})

	t.Run("rebased replay refuses when external shift aligns first paragraph onto second offset", func(t *testing.T) {
		const before = inlinePropertyHead + "### Story A\nAaaa.\nstatus:: open\nNext.\nid:: ^US-1\n"
		url, notePath := inlineStoryServer(t, before)
		p1 := strings.Index(before, "Aaaa.")
		p2 := strings.Index(before, "Next.")
		spacing := p2 - p1

		var created, stagedP2 OntologyEditSessionResponse
		postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
			SessionID: "rebased-spacing",
			Ops: []OntologyEditOp{{
				ID:               "p1",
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
			RequestID:        "p2",
			ExpectedRevision: created.Revision,
			Ops: []OntologyEditOp{{
				ID:               "p2",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p2,
				RangeEnd:         p2 + len("Next."),
				PreviousMarkdown: "Next.",
				Markdown:         "Final.",
			}},
		}, &stagedP2)

		// Externally insert exactly `spacing` bytes above Story A so P1 sits at P2's old byte offset.
		insert := strings.Repeat("x", spacing-1) + "\n"
		external := strings.Replace(before, "### Story A", insert+"### Story A", 1)
		require.Equal(t, p2, strings.Index(external, "Aaaa."))
		require.NoError(t, os.WriteFile(notePath, []byte(external), 0o644))

		var conflicted OntologyEditSessionResponse
		postJSONWithStatus(t, session+"/commit", OntologyEditSessionCommitRequest{
			RequestID:        "save",
			ExpectedRevision: stagedP2.Revision,
		}, http.StatusConflict, &conflicted)
		require.Equal(t, ontology.CommitOutcomeConflicted, conflicted.Outcome)
		note, err := os.ReadFile(notePath)
		require.NoError(t, err)
		require.Equal(t, external, string(note))
	})

	t.Run("revising earlier story still allows follow-up edit of intermediate narrative text", func(t *testing.T) {
		const before = inlinePropertyHead + "### Story 0\nZero.\nid:: ^US-0\n\n### Story A\nAaaa.\nid:: ^US-1\n"
		url, notePath := inlineStoryServer(t, before)
		p0 := strings.Index(before, "Zero.")
		p1 := strings.Index(before, "Aaaa.")

		var created, stagedP1, stagedP1b, revised, saved OntologyEditSessionResponse
		postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
			SessionID: "followup-after-shift",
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
			RequestID:        "p1",
			ExpectedRevision: created.Revision,
			Ops: []OntologyEditOp{{
				ID:               "p1",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p1 + 1,
				RangeEnd:         p1 + 1 + len("Aaaa."),
				PreviousMarkdown: "Aaaa.",
				Markdown:         "Next.",
			}},
		}, &stagedP1)
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "p1b",
			ExpectedRevision: stagedP1.Revision,
			Ops: []OntologyEditOp{{
				ID:               "p1b",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p1 + 1,
				RangeEnd:         p1 + 1 + len("Next."),
				PreviousMarkdown: "Next.",
				Markdown:         "Final.",
			}},
		}, &stagedP1b)
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "story0-longer",
			ExpectedRevision: stagedP1b.Revision,
			Ops: []OntologyEditOp{{
				ID:               "story0",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-0",
				RangeStart:       p0,
				RangeEnd:         p0 + len("Zero!."),
				PreviousMarkdown: "Zero!.",
				Markdown:         "Zero much longer.",
			}},
		}, &revised)
		postJSON(t, session+"/commit", OntologyEditSessionCommitRequest{RequestID: "save", ExpectedRevision: revised.Revision}, &saved)
		require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
		note, err := os.ReadFile(notePath)
		require.NoError(t, err)
		require.Equal(t, inlinePropertyHead+"### Story 0\nZero much longer.\nid:: ^US-0\n\n### Story A\nFinal.\nid:: ^US-1\n", string(note))
	})

	t.Run("replace true preserves base range for revised existing narrative op", func(t *testing.T) {
		const spacing = len("Same.\nstatus:: open\n")
		before := inlinePropertyHead + "### Story 0\n" + strings.Repeat("z", spacing+4) + "\nid:: ^US-0\n\n### Story A\nSame.\nstatus:: open\nSame.\nid:: ^US-1\n"
		url, notePath := inlineStoryServer(t, before)
		p0 := strings.Index(before, strings.Repeat("z", spacing+4))
		p1 := strings.Index(before, "Same.\n")
		p2 := strings.LastIndex(before, "Same.\n")

		var created, shortened, replaced, saved OntologyEditSessionResponse
		postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
			SessionID: "replace-existing-base",
			Ops: []OntologyEditOp{{
				ID:               "p2",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p2,
				RangeEnd:         p2 + len("Same.\n"),
				PreviousMarkdown: "Same.",
				Markdown:         "Second.",
			}},
		}, &created)
		session := url + "/api/v1/edit-sessions/" + created.SessionID
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "shorten-story0",
			ExpectedRevision: created.Revision,
			Ops: []OntologyEditOp{{
				ID:               "story0",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-0",
				RangeStart:       p0,
				RangeEnd:         p0 + spacing + 4 + len("\n"),
				PreviousMarkdown: strings.Repeat("z", spacing+4),
				Markdown:         "zzzz",
			}},
		}, &shortened)
		// Resend [p2 revised with preview range == p1, story0] via replace:true.
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "replace-revised",
			ExpectedRevision: shortened.Revision,
			Replace:          true,
			Ops: []OntologyEditOp{
				{
					ID:               "p2",
					Kind:             "setNarrative",
					Path:             inlinePropertyNote + "#^US-1",
					RangeStart:       p1,
					RangeEnd:         p1 + len("Same.\n"),
					PreviousMarkdown: "Same.",
					Markdown:         "Second, more.",
				},
				shortened.Ops[1],
			},
		}, &replaced)
		postJSON(t, session+"/commit", OntologyEditSessionCommitRequest{RequestID: "save", ExpectedRevision: replaced.Revision}, &saved)
		require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
		note, err := os.ReadFile(notePath)
		require.NoError(t, err)
		require.Equal(t, inlinePropertyHead+"### Story 0\nzzzz\nid:: ^US-0\n\n### Story A\nSame.\nstatus:: open\nSecond, more.\nid:: ^US-1\n", string(note))
	})

	t.Run("follow-up edit stays on first paragraph when earlier story shrinks by spacing", func(t *testing.T) {
		const spacing = len("Aaaa.\nstatus:: open\n")
		before := inlinePropertyHead + "### Story 0\n" + strings.Repeat("z", spacing+4) + "\nid:: ^US-0\n\n### Story A\nAaaa.\nstatus:: open\nBbbb.\nid:: ^US-1\n"
		url, notePath := inlineStoryServer(t, before)
		p0 := strings.Index(before, strings.Repeat("z", spacing+4))
		p1 := strings.Index(before, "Aaaa.\n")
		p2 := strings.Index(before, "Bbbb.\n")

		var created, stagedP1, stagedP2, stagedP1b, shrunk, saved OntologyEditSessionResponse
		postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
			SessionID: "followup-shrink-spacing",
			Ops: []OntologyEditOp{{
				ID:               "story0",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-0",
				RangeStart:       p0,
				RangeEnd:         p0 + spacing + 4 + len("\n"),
				PreviousMarkdown: strings.Repeat("z", spacing+4),
				Markdown:         strings.Repeat("z", spacing+5),
			}},
		}, &created)
		session := url + "/api/v1/edit-sessions/" + created.SessionID
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "p1",
			ExpectedRevision: created.Revision,
			Ops: []OntologyEditOp{{
				ID:               "p1",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p1 + 1,
				RangeEnd:         p1 + 1 + len("Aaaa.\n"),
				PreviousMarkdown: "Aaaa.",
				Markdown:         "Next.",
			}},
		}, &stagedP1)
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "p2",
			ExpectedRevision: stagedP1.Revision,
			Ops: []OntologyEditOp{{
				ID:               "p2",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p2 + 1,
				RangeEnd:         p2 + 1 + len("Bbbb.\n"),
				PreviousMarkdown: "Bbbb.",
				Markdown:         "Next.",
			}},
		}, &stagedP2)
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "p1b",
			ExpectedRevision: stagedP2.Revision,
			Ops: []OntologyEditOp{{
				ID:               "p1b",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p1 + 1,
				RangeEnd:         p1 + 1 + len("Next.\n"),
				PreviousMarkdown: "Next.",
				Markdown:         "Final.",
			}},
		}, &stagedP1b)
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "shrink-story0",
			ExpectedRevision: stagedP1b.Revision,
			Ops: []OntologyEditOp{{
				ID:               "story0",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-0",
				RangeStart:       p0,
				RangeEnd:         p0 + spacing + 5 + len("\n"),
				PreviousMarkdown: strings.Repeat("z", spacing+5),
				Markdown:         "zzzz",
			}},
		}, &shrunk)
		postJSON(t, session+"/commit", OntologyEditSessionCommitRequest{RequestID: "save", ExpectedRevision: shrunk.Revision}, &saved)
		require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
		note, err := os.ReadFile(notePath)
		require.NoError(t, err)
		require.Equal(t, inlinePropertyHead+"### Story 0\nzzzz\nid:: ^US-0\n\n### Story A\nFinal.\nstatus:: open\nNext.\nid:: ^US-1\n", string(note))
	})

	t.Run("external spacing shift refuses ambiguous intermediate follow-up edit", func(t *testing.T) {
		const before = inlinePropertyHead + "### Story A\nAaaa.\nstatus:: open\nBbbb.\nid:: ^US-1\n"
		url, notePath := inlineStoryServer(t, before)
		p1 := strings.Index(before, "Aaaa.\n")
		p2 := strings.Index(before, "Bbbb.\n")
		spacing := p2 - p1

		var created, stagedP2, stagedP2b OntologyEditSessionResponse
		postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
			SessionID: "external-intermediate-spacing",
			Ops: []OntologyEditOp{{
				ID:               "p1",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p1,
				RangeEnd:         p1 + len("Aaaa.\n"),
				PreviousMarkdown: "Aaaa.",
				Markdown:         "Next.",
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
				RangeStart:       p2,
				RangeEnd:         p2 + len("Bbbb.\n"),
				PreviousMarkdown: "Bbbb.",
				Markdown:         "Next.",
			}},
		}, &stagedP2)
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "p2b",
			ExpectedRevision: stagedP2.Revision,
			Ops: []OntologyEditOp{{
				ID:               "p2b",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p2,
				RangeEnd:         p2 + len("Next.\n"),
				PreviousMarkdown: "Next.",
				Markdown:         "Final.",
			}},
		}, &stagedP2b)

		insert := strings.Repeat("x", spacing-1) + "\n"
		external := strings.Replace(before, "### Story A", insert+"### Story A", 1)
		require.Equal(t, p2, strings.Index(external, "Aaaa.\n"))
		require.NoError(t, os.WriteFile(notePath, []byte(external), 0o644))

		var saved OntologyEditSessionResponse
		postJSON(t, session+"/commit", OntologyEditSessionCommitRequest{
			RequestID:        "save",
			ExpectedRevision: stagedP2b.Revision,
		}, &saved)
		require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
		note, err := os.ReadFile(notePath)
		require.NoError(t, err)
		require.Equal(t, strings.NewReplacer("Aaaa.", "Next.", "Bbbb.", "Final.").Replace(external), string(note))
	})

	t.Run("follow-up edit refuses when its original paragraph changes and another takes its old text", func(t *testing.T) {
		const before = inlinePropertyHead + "### Story A\nAaaa.\nstatus:: open\nBbbb.\nid:: ^US-1\n"
		url, notePath := inlineStoryServer(t, before)
		p1 := strings.Index(before, "Aaaa.\n")
		p2 := strings.Index(before, "Bbbb.\n")

		var created, stagedP2, stagedP1b, revisedP2 OntologyEditSessionResponse
		postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
			SessionID: "followup-orphan-refusal",
			Ops: []OntologyEditOp{{
				ID:               "p1",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p1,
				RangeEnd:         p1 + len("Aaaa.\n"),
				PreviousMarkdown: "Aaaa.",
				Markdown:         "Next.",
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
				RangeStart:       p2,
				RangeEnd:         p2 + len("Bbbb.\n"),
				PreviousMarkdown: "Bbbb.",
				Markdown:         "Other.",
			}},
		}, &stagedP2)
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "p1b",
			ExpectedRevision: stagedP2.Revision,
			Ops: []OntologyEditOp{{
				ID:               "p1b",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p1,
				RangeEnd:         p1 + len("Next.\n"),
				PreviousMarkdown: "Next.",
				Markdown:         "Final.",
			}},
		}, &stagedP1b)
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "p2-next",
			ExpectedRevision: stagedP1b.Revision,
			Ops: []OntologyEditOp{{
				ID:               "p2",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p2,
				RangeEnd:         p2 + len("Other.\n"),
				PreviousMarkdown: "Other.",
				Markdown:         "Next.",
			}},
		}, &revisedP2)
		var refused map[string]any
		postJSONWithStatus(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "p1-revised",
			ExpectedRevision: revisedP2.Revision,
			Ops: []OntologyEditOp{{
				ID:               "p1",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p1,
				RangeEnd:         p1 + len("Next.\n"),
				PreviousMarkdown: "Next.",
				Markdown:         "Revised.",
			}},
		}, http.StatusBadRequest, &refused)
		require.Contains(t, refused["error"], "narrative content changed")
		note, err := os.ReadFile(notePath)
		require.NoError(t, err)
		require.Equal(t, before, string(note))
	})
}
