package web

import (
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/stretchr/testify/require"
)

func TestEditSessionMixedReplayNarrativeEdgeCases(t *testing.T) {
	for _, replace := range []bool{false, true} {
		name := "reused op id after paragraph split is refused"
		if replace {
			name += " on replace"
		}
		t.Run(name, func(t *testing.T) {
			const before = inlinePropertyHead + "### Story A\nAaaa.\nstatus:: open\nBbbb.\nid:: ^US-1\n"
			url, notePath := inlineStoryServer(t, before)
			p0 := strings.Index(before, "Aaaa.\n")
			p1 := strings.Index(before, "Bbbb.\n")

			var created, split OntologyEditSessionResponse
			postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
				SessionID: "reuse-id",
				Ops: []OntologyEditOp{{
					ID:               "n:1",
					Kind:             "setNarrative",
					Path:             inlinePropertyNote + "#^US-1",
					RangeStart:       p1,
					RangeEnd:         p1 + len("Bbbb.\n"),
					PreviousMarkdown: "Bbbb.",
					Markdown:         "Bedit.",
				}},
			}, &created)
			session := url + "/api/v1/edit-sessions/" + created.SessionID
			postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
				RequestID:        "split",
				ExpectedRevision: created.Revision,
				Ops: []OntologyEditOp{{
					ID:               "n:0",
					Kind:             "setNarrative",
					Path:             inlinePropertyNote + "#^US-1",
					RangeStart:       p0,
					RangeEnd:         p0 + len("Aaaa.\n"),
					PreviousMarkdown: "Aaaa.",
					Markdown:         "Head.\nowner:: x\nTail.",
				}},
			}, &split)
			tailStart := p0 + len("Head.\nowner:: x\n")
			reused := OntologyEditOp{
				ID:               "n:1",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       tailStart,
				RangeEnd:         tailStart + len("Tail.\n"),
				PreviousMarkdown: "Tail.",
				Markdown:         "Tail edited.",
			}
			ops := []OntologyEditOp{reused}
			if replace {
				ops = []OntologyEditOp{split.Ops[1], reused}
			}
			var refused map[string]any
			postJSONWithStatus(t, session+"/stage", OntologyEditSessionStageRequest{
				RequestID:        "reuse",
				ExpectedRevision: split.Revision,
				Replace:          replace,
				Ops:              ops,
			}, http.StatusBadRequest, &refused)
			require.Contains(t, refused["error"], "reused for a different edit target")
			note, err := os.ReadFile(notePath)
			require.NoError(t, err)
			require.Equal(t, before, string(note))
		})
	}

	t.Run("ambiguous follow-up edit to session-created duplicate paragraphs is refused", func(t *testing.T) {
		const before = inlinePropertyHead + "### Story 0\nZero.\nid:: ^US-0\n\n### Story A\nAaaa.\nid:: ^US-1\n"
		url, notePath := inlineStoryServer(t, before)
		p0 := strings.Index(before, "Zero.\n")
		p1 := strings.Index(before, "Aaaa.\n")

		var created, split OntologyEditSessionResponse
		postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
			SessionID: "created-dups",
			Ops: []OntologyEditOp{{
				ID:               "story0",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-0",
				RangeStart:       p0,
				RangeEnd:         p0 + len("Zero.\n"),
				PreviousMarkdown: "Zero.",
				Markdown:         "Zero!",
			}},
		}, &created)
		session := url + "/api/v1/edit-sessions/" + created.SessionID
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "split",
			ExpectedRevision: created.Revision,
			Ops: []OntologyEditOp{{
				ID:               "split",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p1,
				RangeEnd:         p1 + len("Aaaa.\n"),
				PreviousMarkdown: "Aaaa.",
				Markdown:         "Same.\nowner:: x\nSame.",
			}},
		}, &split)
		secondSame := p1 + len("Same.\nowner:: x\n")
		var refused map[string]any
		postJSONWithStatus(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "edit-second-same",
			ExpectedRevision: split.Revision,
			Ops: []OntologyEditOp{{
				ID:               "edit-second",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       secondSame,
				RangeEnd:         secondSame + len("Same.\n"),
				PreviousMarkdown: "Same.",
				Markdown:         "Final.",
			}},
		}, http.StatusBadRequest, &refused)
		require.Contains(t, refused["error"], "narrative content is ambiguous")
		note, err := os.ReadFile(notePath)
		require.NoError(t, err)
		require.Equal(t, before, string(note))
	})

	t.Run("chained narrative edits survive unrelated external edit earlier in note", func(t *testing.T) {
		const before = inlinePropertyHead + "### Story 0\nZero.\nid:: ^US-0\n\n### Story A\nAaaa.\nid:: ^US-1\n"
		url, notePath := inlineStoryServer(t, before)
		p1 := strings.Index(before, "Aaaa.\n")

		var created, chained, saved OntologyEditSessionResponse
		postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
			SessionID: "chained-external",
			Ops: []OntologyEditOp{{
				ID:               "step-1",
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
			RequestID:        "step-2",
			ExpectedRevision: created.Revision,
			Ops: []OntologyEditOp{{
				ID:               "step-2",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p1,
				RangeEnd:         p1 + len("Next.\n"),
				PreviousMarkdown: "Next.",
				Markdown:         "Final.",
			}},
		}, &chained)

		external := strings.Replace(before, "Zero.", "Externally updated Story 0.", 1)
		require.NoError(t, os.WriteFile(notePath, []byte(external), 0o644))

		postJSON(t, session+"/commit", OntologyEditSessionCommitRequest{
			RequestID:        "save",
			ExpectedRevision: chained.Revision,
		}, &saved)
		require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
		note, err := os.ReadFile(notePath)
		require.NoError(t, err)
		require.Equal(t, strings.Replace(external, "Aaaa.", "Final.", 1), string(note))
	})

	t.Run("reverting paragraph to original text allows a third edit under a new op id", func(t *testing.T) {
		const before = inlinePropertyHead + "### Story A\nAaaa.\nid:: ^US-1\n"
		url, notePath := inlineStoryServer(t, before)
		p1 := strings.Index(before, "Aaaa.\n")

		var created, reverted, finalEdit, saved OntologyEditSessionResponse
		postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
			SessionID: "revert-then-edit",
			Ops: []OntologyEditOp{{
				ID:               "step-1",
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
			RequestID:        "step-2",
			ExpectedRevision: created.Revision,
			Ops: []OntologyEditOp{{
				ID:               "step-2",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p1,
				RangeEnd:         p1 + len("Next.\n"),
				PreviousMarkdown: "Next.",
				Markdown:         "Aaaa.",
			}},
		}, &reverted)
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "step-3",
			ExpectedRevision: reverted.Revision,
			Ops: []OntologyEditOp{{
				ID:               "step-3",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p1,
				RangeEnd:         p1 + len("Aaaa.\n"),
				PreviousMarkdown: "Aaaa.",
				Markdown:         "Final.",
			}},
		}, &finalEdit)
		postJSON(t, session+"/commit", OntologyEditSessionCommitRequest{
			RequestID:        "save",
			ExpectedRevision: finalEdit.Revision,
		}, &saved)
		require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
		note, err := os.ReadFile(notePath)
		require.NoError(t, err)
		require.Equal(t, inlinePropertyHead+"### Story A\nFinal.\nid:: ^US-1\n", string(note))
	})

	t.Run("reopened paragraph accepts continued typing across multiple flushes", func(t *testing.T) {
		const before = inlinePropertyHead + "### Story A\nAaaa.\nid:: ^US-1\n"
		url, notePath := inlineStoryServer(t, before)
		p0 := strings.Index(before, "Aaaa.\n")

		var created, second, third, saved OntologyEditSessionResponse
		postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
			SessionID: "reopened-typing",
			Ops: []OntologyEditOp{{
				ID:               "n:0",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p0,
				RangeEnd:         p0 + len("Aaaa.\n"),
				PreviousMarkdown: "Aaaa.",
				Markdown:         "Next.",
			}},
		}, &created)
		session := url + "/api/v1/edit-sessions/" + created.SessionID
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "reopen-first-flush",
			ExpectedRevision: created.Revision,
			Ops: []OntologyEditOp{{
				ID:               "n:0",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p0,
				RangeEnd:         p0 + len("Next.\n"),
				PreviousMarkdown: "Next.",
				Markdown:         "Third.",
			}},
		}, &second)
		// Queued flush keeps the mount-time PreviousMarkdown ("Next.") and prior range end.
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "reopen-second-flush",
			ExpectedRevision: second.Revision,
			Ops: []OntologyEditOp{{
				ID:               "n:0",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p0,
				RangeEnd:         p0 + len("Next.\n"),
				PreviousMarkdown: "Next.",
				Markdown:         "Fourth.",
			}},
		}, &third)
		postJSON(t, session+"/commit", OntologyEditSessionCommitRequest{
			RequestID:        "save",
			ExpectedRevision: third.Revision,
		}, &saved)
		require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
		note, err := os.ReadFile(notePath)
		require.NoError(t, err)
		require.Equal(t, inlinePropertyHead+"### Story A\nFourth.\nid:: ^US-1\n", string(note))
	})

	t.Run("blank-line paragraph accepts reopened flushes and duplicate mapping after shift", func(t *testing.T) {
		const before = inlinePropertyHead + "### Story 0\n\nZero.\nid:: ^US-0\n\n### Story A\n\nSame.\nstatus:: open\n\nSame.\nid:: ^US-1\n"
		url, notePath := inlineStoryServer(t, before)
		story0Start := strings.Index(before, "\nZero.\n")
		firstSameStart := strings.Index(before, "\nSame.\n")
		secondSameStart := strings.LastIndex(before, "\nSame.\n")
		require.Greater(t, secondSameStart, firstSameStart)

		var created, s0Grown, editedSecond, reopenedSecond, finalSecond, saved OntologyEditSessionResponse
		postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
			SessionID: "blank-line-narrative",
			Ops: []OntologyEditOp{{
				ID:               "story0",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-0",
				RangeStart:       story0Start,
				RangeEnd:         story0Start + len("\nZero.\n"),
				PreviousMarkdown: "\nZero.",
				Markdown:         "Zero longer.",
			}},
		}, &created)
		session := url + "/api/v1/edit-sessions/" + created.SessionID
		shift := len("Zero longer.") - len("Zero.")
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "edit-second-blank-line",
			ExpectedRevision: created.Revision,
			Ops: []OntologyEditOp{{
				ID:               "n:1",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       secondSameStart + shift,
				RangeEnd:         secondSameStart + shift + len("\nSame.\n"),
				PreviousMarkdown: "\nSame.",
				Markdown:         "Second.",
			}},
		}, &editedSecond)
		// Reopen note and flush twice with raw leading-newline PreviousMarkdown.
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "reopen-blank-1",
			ExpectedRevision: editedSecond.Revision,
			Ops: []OntologyEditOp{{
				ID:               "n:1",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       secondSameStart + shift,
				RangeEnd:         secondSameStart + shift + len("\nSecond.\n"),
				PreviousMarkdown: "\nSecond.",
				Markdown:         "Third.",
			}},
		}, &reopenedSecond)
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "reopen-blank-2",
			ExpectedRevision: reopenedSecond.Revision,
			Ops: []OntologyEditOp{{
				ID:               "n:1",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       secondSameStart + shift,
				RangeEnd:         secondSameStart + shift + len("\nThird.\n"),
				PreviousMarkdown: "\nSecond.",
				Markdown:         "Fourth.",
			}},
		}, &finalSecond)
		// Further shift Story 0 to confirm n:1 stayed mapped to base coordinates.
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "shift-story0-again",
			ExpectedRevision: finalSecond.Revision,
			Ops: []OntologyEditOp{{
				ID:               "story0",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-0",
				RangeStart:       story0Start,
				RangeEnd:         story0Start + len("\nZero.\n"),
				PreviousMarkdown: "\nZero.",
				Markdown:         "Zero much much longer.",
			}},
		}, &s0Grown)
		postJSON(t, session+"/commit", OntologyEditSessionCommitRequest{
			RequestID:        "save",
			ExpectedRevision: s0Grown.Revision,
		}, &saved)
		require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
		note, err := os.ReadFile(notePath)
		require.NoError(t, err)
		expected := inlinePropertyHead + "### Story 0\n\nZero much much longer.\nid:: ^US-0\n\n### Story A\n\nSame.\nstatus:: open\n\nFourth.\nid:: ^US-1\n"
		require.Equal(t, expected, string(note))
	})

	t.Run("reused op id on partial live paragraph after split is refused", func(t *testing.T) {
		const before = inlinePropertyHead + "### Story A\nAaaa.\nid:: ^US-1\n"
		url, notePath := inlineStoryServer(t, before)
		p0 := strings.Index(before, "Aaaa.\n")

		var created OntologyEditSessionResponse
		postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
			SessionID: "split-reuse-0",
			Ops: []OntologyEditOp{{
				ID:               "n:0",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p0,
				RangeEnd:         p0 + len("Aaaa.\n"),
				PreviousMarkdown: "Aaaa.",
				Markdown:         "Head.\nowner:: x\nTail.",
			}},
		}, &created)
		session := url + "/api/v1/edit-sessions/" + created.SessionID
		var refused map[string]any
		postJSONWithStatus(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "reopen-head",
			ExpectedRevision: created.Revision,
			Ops: []OntologyEditOp{{
				ID:               "n:0",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p0,
				RangeEnd:         p0 + len("Head.\n"),
				PreviousMarkdown: "Head.",
				Markdown:         "Head edited.",
			}},
		}, http.StatusBadRequest, &refused)
		require.Contains(t, refused["error"], "reused for a different edit target")
		note, err := os.ReadFile(notePath)
		require.NoError(t, err)
		require.Equal(t, before, string(note))
	})

	for _, mounted := range []bool{false, true} {
		name := "reused op id on merged live paragraph after unsetting intervening property is refused"
		prevText := "Aedit.\nBbbb."
		if mounted {
			name += " while editor stays mounted"
			prevText = "Aaaa."
		}
		t.Run(name, func(t *testing.T) {
			const before = inlinePropertyHead + "### Story A\nAaaa.\nstatus:: open\nBbbb.\nid:: ^US-1\n"
			url, notePath := inlineStoryServer(t, before)
			p0 := strings.Index(before, "Aaaa.\n")

			var created OntologyEditSessionResponse
			postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
				SessionID: "merge-reuse-0",
				Ops: []OntologyEditOp{
					{
						ID:               "n:0",
						Kind:             "setNarrative",
						Path:             inlinePropertyNote + "#^US-1",
						RangeStart:       p0,
						RangeEnd:         p0 + len("Aaaa.\n"),
						PreviousMarkdown: "Aaaa.",
						Markdown:         "Aedit.",
					},
					{
						ID:         "unset-status",
						Kind:       "setField",
						Path:       inlinePropertyNote + "#^US-1",
						Field:      "status",
						FieldValue: &OntologyEditFieldValue{Kind: "unset"},
					},
				},
			}, &created)
			session := url + "/api/v1/edit-sessions/" + created.SessionID
			var refused map[string]any
			postJSONWithStatus(t, session+"/stage", OntologyEditSessionStageRequest{
				RequestID:        "edit-merged",
				ExpectedRevision: created.Revision,
				Ops: []OntologyEditOp{{
					ID:               "n:0",
					Kind:             "setNarrative",
					Path:             inlinePropertyNote + "#^US-1",
					RangeStart:       p0,
					RangeEnd:         p0 + len("Aedit.\nBbbb.\n"),
					PreviousMarkdown: prevText,
					Markdown:         "Aedit.\nBbbb changed.",
				}},
			}, http.StatusBadRequest, &refused)
			require.Contains(t, refused["error"], "reused for a different edit target")
			note, err := os.ReadFile(notePath)
			require.NoError(t, err)
			require.Equal(t, before, string(note))
		})
	}

	t.Run("ordinary append typing across repeated flushes succeeds", func(t *testing.T) {
		const before = inlinePropertyHead + "### Story A\nAaaa.\nid:: ^US-1\n"
		url, notePath := inlineStoryServer(t, before)
		p0 := strings.Index(before, "Aaaa.\n")

		var created, second, third, saved OntologyEditSessionResponse
		postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
			SessionID: "append-typing",
			Ops: []OntologyEditOp{{
				ID:               "n:0",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p0,
				RangeEnd:         p0 + len("Aaaa.\n"),
				PreviousMarkdown: "Aaaa.",
				Markdown:         "Aaaa. more",
			}},
		}, &created)
		session := url + "/api/v1/edit-sessions/" + created.SessionID
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "append-2",
			ExpectedRevision: created.Revision,
			Ops: []OntologyEditOp{{
				ID:               "n:0",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p0,
				RangeEnd:         p0 + len("Aaaa.\n"),
				PreviousMarkdown: "Aaaa.",
				Markdown:         "Aaaa. more text",
			}},
		}, &second)
		postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
			RequestID:        "append-3",
			ExpectedRevision: second.Revision,
			Ops: []OntologyEditOp{{
				ID:               "n:0",
				Kind:             "setNarrative",
				Path:             inlinePropertyNote + "#^US-1",
				RangeStart:       p0,
				RangeEnd:         p0 + len("Aaaa. more text\n"),
				PreviousMarkdown: "Aaaa.",
				Markdown:         "Aaaa. more text\n\nSecond paragraph.",
			}},
		}, &third)
		postJSON(t, session+"/commit", OntologyEditSessionCommitRequest{
			RequestID:        "save",
			ExpectedRevision: third.Revision,
		}, &saved)
		require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
		note, err := os.ReadFile(notePath)
		require.NoError(t, err)
		require.Equal(t, inlinePropertyHead+"### Story A\nAaaa. more text\n\nSecond paragraph.\nid:: ^US-1\n", string(note))
	})

	t.Run("mounted editor continues typing after appending property line or subheading", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			step1 string
			step2 string
			step3 string
		}{
			{
				name:  "property line and trailing prose",
				step1: "Aaaa.\nowner:: x",
				step2: "Aaaa.\nowner:: xy",
				step3: "Aaaa.\nowner:: xy\nTail.",
			},
			{
				name:  "subheading and body",
				step1: "Aaaa.\n\n#### Sub",
				step2: "Aaaa.\n\n#### Sub\nBody.",
				step3: "Aaaa.\n\n#### Sub\nBody updated.",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				const before = inlinePropertyHead + "### Story A\nAaaa.\nid:: ^US-1\n"
				url, notePath := inlineStoryServer(t, before)
				p0 := strings.Index(before, "Aaaa.\n")

				var created, second, third, saved OntologyEditSessionResponse
				postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
					SessionID: "mounted-structural-append",
					Ops: []OntologyEditOp{{
						ID:               "n:0",
						Kind:             "setNarrative",
						Path:             inlinePropertyNote + "#^US-1",
						RangeStart:       p0,
						RangeEnd:         p0 + len("Aaaa.\n"),
						PreviousMarkdown: "Aaaa.",
						Markdown:         tc.step1,
					}},
				}, &created)
				session := url + "/api/v1/edit-sessions/" + created.SessionID
				postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
					RequestID:        "flush-2",
					ExpectedRevision: created.Revision,
					Ops: []OntologyEditOp{{
						ID:               "n:0",
						Kind:             "setNarrative",
						Path:             inlinePropertyNote + "#^US-1",
						RangeStart:       p0,
						RangeEnd:         p0 + len("Aaaa.\n"),
						PreviousMarkdown: "Aaaa.",
						Markdown:         tc.step2,
					}},
				}, &second)
				postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
					RequestID:        "flush-3",
					ExpectedRevision: second.Revision,
					Ops: []OntologyEditOp{{
						ID:               "n:0",
						Kind:             "setNarrative",
						Path:             inlinePropertyNote + "#^US-1",
						RangeStart:       p0,
						RangeEnd:         p0 + len("Aaaa.\n"),
						PreviousMarkdown: "Aaaa.",
						Markdown:         tc.step3,
					}},
				}, &third)
				postJSON(t, session+"/commit", OntologyEditSessionCommitRequest{
					RequestID:        "save",
					ExpectedRevision: third.Revision,
				}, &saved)
				require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
				note, err := os.ReadFile(notePath)
				require.NoError(t, err)
				require.Equal(t, inlinePropertyHead+"### Story A\n"+tc.step3+"\nid:: ^US-1\n", string(note))
			})
		}
	})

	t.Run("reopened editor continues typing after appending property line or subheading", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			step2 string
			step3 string
		}{
			{
				name:  "property line",
				step2: "Aedit.\nowner:: x",
				step3: "Aedit.\nowner:: xy",
			},
			{
				name:  "subheading",
				step2: "Aedit.\n\n#### Sub",
				step3: "Aedit.\n\n#### Sub\nBody.",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				const before = inlinePropertyHead + "### Story A\nAaaa.\nid:: ^US-1\n"
				url, notePath := inlineStoryServer(t, before)
				p0 := strings.Index(before, "Aaaa.\n")

				var created, second, third, saved OntologyEditSessionResponse
				postJSON(t, url+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
					SessionID: "reopened-structural-append",
					Ops: []OntologyEditOp{{
						ID:               "n:0",
						Kind:             "setNarrative",
						Path:             inlinePropertyNote + "#^US-1",
						RangeStart:       p0,
						RangeEnd:         p0 + len("Aaaa.\n"),
						PreviousMarkdown: "Aaaa.",
						Markdown:         "Aedit.",
					}},
				}, &created)
				session := url + "/api/v1/edit-sessions/" + created.SessionID
				postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
					RequestID:        "reopen-append-1",
					ExpectedRevision: created.Revision,
					Ops: []OntologyEditOp{{
						ID:               "n:0",
						Kind:             "setNarrative",
						Path:             inlinePropertyNote + "#^US-1",
						RangeStart:       p0,
						RangeEnd:         p0 + len("Aedit.\n"),
						PreviousMarkdown: "Aedit.",
						Markdown:         tc.step2,
					}},
				}, &second)
				postJSON(t, session+"/stage", OntologyEditSessionStageRequest{
					RequestID:        "reopen-append-2",
					ExpectedRevision: second.Revision,
					Ops: []OntologyEditOp{{
						ID:               "n:0",
						Kind:             "setNarrative",
						Path:             inlinePropertyNote + "#^US-1",
						RangeStart:       p0,
						RangeEnd:         p0 + len("Aedit.\n"),
						PreviousMarkdown: "Aedit.",
						Markdown:         tc.step3,
					}},
				}, &third)
				postJSON(t, session+"/commit", OntologyEditSessionCommitRequest{
					RequestID:        "save",
					ExpectedRevision: third.Revision,
				}, &saved)
				require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
				note, err := os.ReadFile(notePath)
				require.NoError(t, err)
				require.Equal(t, inlinePropertyHead+"### Story A\n"+tc.step3+"\nid:: ^US-1\n", string(note))
			})
		}
	})
}
