package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/stretchr/testify/require"
)

func TestMakeLinkableRejectsDisplacedCopy(t *testing.T) {
	const owner = "- [ ] Book #action-item ^x\n"
	const selected = "- [x] Call #action-item ^x\n"
	const other = "- [ ] Call #action-item ^x\n"
	f := newItemEditFixture(t, owner+selected+"\n## Other\n\n"+other)
	server := httptest.NewServer(f.srv.Handler())
	defer server.Close()
	fix := planItemLink(t, server.URL, len(itemEditHead+owner), nil)

	workspace := requireNodeWorkspace(t, f.srv, fix.NodeID, nodeWorkspaceIncludes{Rendered: true})
	require.Equal(t, []OntologyEditOp{fix}, workspace.LinkFixOps)

	// Removing the checked item and heading puts a different Call at the
	// same offset, with the same parent, fingerprint and proposed ID.
	f.write(owner + other)
	replacement := planItemLink(t, server.URL, len(itemEditHead+owner), nil)
	require.Equal(t, fix.NodeID, replacement.NodeID)
	require.Equal(t, fix.Path, replacement.Path)
	require.Equal(t, fix.BlockID, replacement.BlockID)
	var refusal map[string]any
	legacy := fix
	legacy.Expected = nil
	legacy.Path, legacy.Structural, _ = strings.Cut(fix.Path, "#struct:")
	for _, op := range []OntologyEditOp{fix, legacy} {
		postJSONWithStatus(t, server.URL+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{Ops: []OntologyEditOp{op}}, http.StatusBadRequest, &refusal)
		require.Contains(t, fmt.Sprint(refusal), "reload")
	}

	draft := f.mustStage(OntologyEditOp{Kind: "setField", Path: "specs/100-demo/plan.md", Field: "summary", Value: "Keep my draft"})
	postJSONWithStatus(t, server.URL+"/api/v1/edit-sessions/"+draft.SessionID+"/stage", OntologyEditSessionStageRequest{
		RequestID: "stale", ExpectedRevision: draft.Revision, Ops: []OntologyEditOp{fix},
	}, http.StatusBadRequest, &refusal)
	var saved OntologyEditSessionResponse
	postJSON(t, server.URL+"/api/v1/edit-sessions/"+draft.SessionID+"/commit", OntologyEditSessionCommitRequest{
		RequestID: "save", ExpectedRevision: draft.Revision,
	}, &saved)
	require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
	require.Equal(t, []string{"specs/100-demo/plan.md"}, saved.TouchedPaths)
	content, err := os.ReadFile(f.path)
	require.NoError(t, err)
	require.Equal(t, itemEditHead+owner+other, string(content))
}

func TestMakeLinkableAfterPropertyEdit(t *testing.T) {
	const owner = "- [ ] Book #action-item ^x\n"
	const first = "- [x] Read #action-item ^x\n"
	const second = "- [ ] Send #action-item ^x\n"
	for name, order := range map[string][2]int{"forward": {0, 1}, "reverse": {1, 0}, "refreshed": {0, 1}} {
		t.Run(name, func(t *testing.T) {
			f := newItemEditFixture(t, todo("Alpha")+owner+first+second)
			server := httptest.NewServer(f.srv.Handler())
			defer server.Close()
			draft := f.mustStage(f.read().set("Alpha", 0, "priority", "high"))
			prefix := todo("Alpha") + "  priority:: high\n" + owner
			start := len(itemEditHead + prefix)
			fixes := []OntologyEditOp{
				planItemLink(t, server.URL, start, &draft),
				planItemLink(t, server.URL, start+len(first), &draft),
			}
			staged := f.mustStage(fixes[order[0]])
			if name == "refreshed" {
				fixes[1] = planItemLink(t, server.URL, start+len(first)+len(fixes[0].BlockID)-1, &staged)
			}
			staged = f.mustStage(fixes[order[1]])
			resent, err := f.srv.stageOntologyEditSessionResponse(context.Background(), f.sessionID, OntologyEditSessionStageRequest{
				Ops: staged.Ops, Replace: true, ExpectedRevision: staged.Revision,
			})
			require.NoError(t, err)
			require.Equal(t, staged.Ops, resent.Ops)
			require.Equal(t, prefix+strings.Replace(first, "^x", "^"+fixes[0].BlockID, 1)+strings.Replace(second, "^x", "^"+fixes[1].BlockID, 1), f.save())
		})
	}
	t.Run("outside insert before second fix", func(t *testing.T) {
		inserted, alpha, bravo, zulu := todo("Prep"), todo("Alpha"), todo("Bravo"), todo("Zulu1")
		f := newItemEditFixture(t, alpha+bravo+zulu)
		server := httptest.NewServer(f.srv.Handler())
		defer server.Close()
		fixAlpha := planItemLink(t, server.URL, len(itemEditHead), nil)
		staged := f.mustStage(fixAlpha)
		f.write(inserted + alpha + bravo + zulu)
		linkedAlpha := strings.TrimSuffix(alpha, "\n") + " ^" + fixAlpha.BlockID + "\n"
		fixBravo := planItemLink(t, server.URL, len(itemEditHead+inserted+linkedAlpha), &staged)
		f.mustStage(fixBravo)
		linkedBravo := strings.TrimSuffix(bravo, "\n") + " ^" + fixBravo.BlockID + "\n"
		require.Equal(t, inserted+linkedAlpha+linkedBravo+zulu, f.save())
	})
}

func planItemLink(t *testing.T, baseURL string, offset int, draft *OntologyEditSessionResponse) OntologyEditOp {
	t.Helper()
	body := map[string]any{
		"query": `query PublicNodeDetail($ref: String!) {
			node(ref: $ref) {
				locator { status fixActions { ref { notePath nodeId structural } blockId } }
				workspace { sourceRevision { contentFingerprint content } }
			}
		}`,
		"variables": map[string]string{"ref": fmt.Sprintf("%s#item-%d", itemEditNote, offset)},
	}
	if draft != nil {
		body["editSession"] = EditSessionReadRequest{SessionID: draft.SessionID, Snapshot: &OntologyEditSessionSnapshot{
			Version: 3, SessionID: draft.SessionID, Revision: draft.Revision, Ops: draft.Ops,
			BaseDocuments: draft.BaseDocuments, BaseFingerprints: draft.BaseFingerprints,
		}}
	}
	var response struct {
		Data struct {
			Node struct {
				Locator struct {
					Status     string
					FixActions []struct {
						Ref     struct{ NotePath, NodeID, Structural string }
						BlockID string
					}
				}
				Workspace struct{ SourceRevision ontology.NodeSourceRevision }
			}
		}
	}
	postJSON(t, baseURL+"/api/v1/graphql", body, &response)
	node := response.Data.Node
	require.Equal(t, "requires_fix", node.Locator.Status)
	require.Len(t, node.Locator.FixActions, 1)
	action := node.Locator.FixActions[0]
	revision := node.Workspace.SourceRevision
	return OntologyEditOp{
		Kind: "ensureBlockID", Path: action.Ref.NotePath + "#struct:" + action.Ref.Structural, NodeID: action.Ref.NodeID, BlockID: action.BlockID,
		Expected: &OntologyEditExpected{SourceHash: revision.ContentFingerprint, SourceContent: revision.Content},
	}
}
