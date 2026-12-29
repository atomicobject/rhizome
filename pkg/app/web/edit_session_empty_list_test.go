package web

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

const clearPlanSchema = `
type Plan @node(paths: ["plans/*.md"]) {
  status: String @field
  owners: [String!] @field
}
`

type clearPlanFixture struct {
	t       *testing.T
	env     vaultconfig.Env
	fixture fixtureVault
	srv     *Server
	server  *httptest.Server
}

func newClearPlanFixture(t *testing.T, noteContent string) *clearPlanFixture {
	t.Helper()
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome", "ontology"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte("version: 1\nname: test\nnotes:\n  include:\n    - \"**/*.md\"\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "ontology", "schema.graphql"), []byte(clearPlanSchema), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "plans"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "plans", "clear.md"), []byte(noteContent), 0o644))

	intelStore, err := semdb.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = intelStore.Close() })

	vaultDef := obsidian.VaultDefinition{Name: "test", Path: root, Root: root, Includes: []string{"**/*.md"}, Links: obsidian.LinkTypeBoth}
	_, err = ontologytest.Publish(vaultconfig.WithEnv(context.Background(), env), testkit.NoteMetadataIndexer(t), vaultDef, &obsidian.Note{}, intelStore)
	require.NoError(t, err)

	fixture := fixtureVault{
		root:       root,
		vault:      &repoconfig.Vault{Env: env, Name: "test"},
		vaultDef:   vaultDef,
		intelStore: intelStore,
	}
	srv := newFixtureServer(t, fixture, nil)
	server := httptest.NewServer(srv.Handler())
	t.Cleanup(server.Close)
	return &clearPlanFixture{t: t, env: env, fixture: fixture, srv: srv, server: server}
}

func (f *clearPlanFixture) readPlan() string {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.fixture.root, "plans", "clear.md"))
	require.NoError(f.t, err)
	return string(data)
}

func (f *clearPlanFixture) postRaw(path, body string, wantStatus int) []byte {
	f.t.Helper()
	req, err := http.NewRequest(http.MethodPost, f.server.URL+path, bytes.NewBufferString(body))
	require.NoError(f.t, err)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(f.t, err)
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(f.t, err)
	require.Equal(f.t, wantStatus, resp.StatusCode, string(raw))
	return raw
}

func (f *clearPlanFixture) reopenAndQueryPlan() (map[string]any, map[string]any) {
	f.t.Helper()
	reopenedStore, err := semdb.Open(filepath.Join(f.fixture.root, ".rhizome", "db.sqlite"))
	require.NoError(f.t, err)
	defer reopenedStore.Close()

	_, err = ontologytest.Publish(vaultconfig.WithEnv(context.Background(), f.env), testkit.NoteMetadataIndexer(f.t), f.fixture.vaultDef, &obsidian.Note{}, reopenedStore)
	require.NoError(f.t, err)
	reopenedFixture := fixtureVault{
		root:       f.fixture.root,
		vault:      f.fixture.vault,
		vaultDef:   f.fixture.vaultDef,
		intelStore: reopenedStore,
	}
	reopenedSrv := newFixtureServer(f.t, reopenedFixture, nil)
	reopenedHTTP := httptest.NewServer(reopenedSrv.Handler())
	defer reopenedHTTP.Close()

	var gqlResp struct {
		Data struct {
			Plan []map[string]any `json:"plan"`
			Node struct {
				Workspace struct {
					Fields []map[string]any `json:"fields"`
				} `json:"workspace"`
			} `json:"node"`
		} `json:"data"`
		Errors []any `json:"errors"`
	}
	postJSON(f.t, reopenedHTTP.URL+"/api/v1/graphql", map[string]any{
		"query": `{
			plan { path status owners }
			node(ref: "plans/clear.md") {
				workspace {
					fields { name present values }
				}
			}
		}`,
	}, &gqlResp)
	require.Empty(f.t, gqlResp.Errors)
	require.Len(f.t, gqlResp.Data.Plan, 1)
	fieldsByName := map[string]any{}
	for _, field := range gqlResp.Data.Node.Workspace.Fields {
		name, _ := field["name"].(string)
		fieldsByName[name] = field
	}
	return gqlResp.Data.Plan[0], fieldsByName
}

func TestPublicImmediateEditsClearListFieldWithEmptyValues(t *testing.T) {
	const before = "---\nstatus: open\nowners: [Nia, Pat]\n---\n# Clear\n"
	const after = "---\nstatus: open\nowners: []\n---\n# Clear\n"

	f := newClearPlanFixture(t, before)
	raw := f.postRaw(
		"/api/v1/edits",
		`{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","values":[],"expected":{"field":{"kind":"list","items":["Nia","Pat"]}}}]}`,
		http.StatusOK,
	)
	var committed OntologyEditSessionResponse
	require.NoError(t, json.Unmarshal(raw, &committed))
	require.Equal(t, ontology.CommitOutcomeCommitted, committed.Outcome)
	require.Equal(t, after, f.readPlan())

	plan, fields := f.reopenAndQueryPlan()
	require.Equal(t, "open", plan["status"])
	require.Equal(t, []any{}, plan["owners"])
	ownersField, ok := fields["owners"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, true, ownersField["present"])
	require.Empty(t, ownersField["values"])
}

func TestPublicImmediateEditsDistinguishEmptyListBlankItemScalarAndUnset(t *testing.T) {
	const base = "---\nstatus: open\nowners: [Nia, Pat]\n---\n# Clear\n"

	t.Run("block list cleared with values:[] writes empty flow list", func(t *testing.T) {
		f := newClearPlanFixture(t, "---\nstatus: open\nowners:\n  - Nia\n  - Pat\n---\n# Clear\n")
		raw := f.postRaw(
			"/api/v1/edits",
			`{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","values":[],"expected":{"field":{"kind":"list","items":["Nia","Pat"]}}}]}`,
			http.StatusOK,
		)
		var committed OntologyEditSessionResponse
		require.NoError(t, json.Unmarshal(raw, &committed))
		require.Equal(t, ontology.CommitOutcomeCommitted, committed.Outcome)
		require.Equal(t, "---\nstatus: open\nowners: []\n---\n# Clear\n", f.readPlan())
	})

	t.Run("fieldValue list empty items writes owners: []", func(t *testing.T) {
		for name, body := range map[string]string{
			"empty items":   `{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","fieldValue":{"kind":"list","items":[]},"expected":{"field":{"kind":"list","items":["Nia","Pat"]}}}]}`,
			"omitted items": `{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","fieldValue":{"kind":"list"},"expected":{"field":{"kind":"list","items":["Nia","Pat"]}}}]}`,
			"null items":    `{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","fieldValue":{"kind":"list","items":null},"expected":{"field":{"kind":"list","items":["Nia","Pat"]}}}]}`,
		} {
			t.Run(name, func(t *testing.T) {
				f := newClearPlanFixture(t, base)
				raw := f.postRaw("/api/v1/edits", body, http.StatusOK)
				var committed OntologyEditSessionResponse
				require.NoError(t, json.Unmarshal(raw, &committed))
				require.Equal(t, ontology.CommitOutcomeCommitted, committed.Outcome)
				require.Equal(t, "---\nstatus: open\nowners: []\n---\n# Clear\n", f.readPlan())
			})
		}
	})

	t.Run(`values:[""] and fieldValue list [""] keep explicit blank item`, func(t *testing.T) {
		for name, body := range map[string]string{
			"values":     `{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","values":[""],"expected":{"field":{"kind":"list","items":["Nia","Pat"]}}}]}`,
			"fieldValue": `{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","fieldValue":{"kind":"list","items":[""]},"expected":{"field":{"kind":"list","items":["Nia","Pat"]}}}]}`,
		} {
			t.Run(name, func(t *testing.T) {
				f := newClearPlanFixture(t, base)
				raw := f.postRaw("/api/v1/edits", body, http.StatusOK)
				var committed OntologyEditSessionResponse
				require.NoError(t, json.Unmarshal(raw, &committed))
				require.Equal(t, ontology.CommitOutcomeCommitted, committed.Outcome)
				require.Equal(t, "---\nstatus: open\nowners: [\"\"]\n---\n# Clear\n", f.readPlan())
			})
		}
	})

	t.Run("fieldValue unset removes owners key", func(t *testing.T) {
		f := newClearPlanFixture(t, base)
		raw := f.postRaw(
			"/api/v1/edits",
			`{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","fieldValue":{"kind":"unset"},"expected":{"field":{"kind":"list","items":["Nia","Pat"]}}}]}`,
			http.StatusOK,
		)
		var committed OntologyEditSessionResponse
		require.NoError(t, json.Unmarshal(raw, &committed))
		require.Equal(t, ontology.CommitOutcomeCommitted, committed.Outcome)
		require.Equal(t, "---\nstatus: open\n---\n# Clear\n", f.readPlan())
		plan, fields := f.reopenAndQueryPlan()
		require.Equal(t, []any{}, plan["owners"])
		ownersField := fields["owners"].(map[string]any)
		require.Equal(t, false, ownersField["present"])
	})

	t.Run(`scalar empty string still writes scalar status: ""`, func(t *testing.T) {
		for name, body := range map[string]string{
			"value":      `{"ops":[{"kind":"setField","field":"status","path":"plans/clear.md","value":"","expected":{"field":{"kind":"scalar","scalar":"open"}}}]}`,
			"fieldValue": `{"ops":[{"kind":"setField","field":"status","path":"plans/clear.md","fieldValue":{"kind":"scalar","scalar":""},"expected":{"field":{"kind":"scalar","scalar":"open"}}}]}`,
		} {
			t.Run(name, func(t *testing.T) {
				f := newClearPlanFixture(t, base)
				raw := f.postRaw("/api/v1/edits", body, http.StatusOK)
				var committed OntologyEditSessionResponse
				require.NoError(t, json.Unmarshal(raw, &committed))
				require.Equal(t, ontology.CommitOutcomeCommitted, committed.Outcome)
				require.Equal(t, "---\nstatus: \"\"\nowners: [Nia, Pat]\n---\n# Clear\n", f.readPlan())
			})
		}
	})

	t.Run("rejects scalar, omitted, or mismatched list forms without mutating disk", func(t *testing.T) {
		for name, tc := range map[string]struct {
			body       string
			wantStatus int
		}{
			"values:[] on scalar field":          {`{"ops":[{"kind":"setField","field":"status","path":"plans/clear.md","values":[]}]}`, http.StatusBadRequest},
			"value:\"\" on list field":           {`{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","value":""}]}`, http.StatusBadRequest},
			"fieldValue scalar on list field":    {`{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","fieldValue":{"kind":"scalar","scalar":""}}]}`, http.StatusBadRequest},
			"omitted value/values on list field": {`{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md"}]}`, http.StatusBadRequest},
			"values:null on list field":          {`{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","values":null}]}`, http.StatusBadRequest},
			"values:null on scalar field":        {`{"ops":[{"kind":"setField","field":"status","path":"plans/clear.md","values":null}]}`, http.StatusBadRequest},
			"values:[null] on list field":        {`{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","values":[null]}]}`, http.StatusBadRequest},
			"fieldValue items:[null] on list":    {`{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","fieldValue":{"kind":"list","items":[null]}}]}`, http.StatusBadRequest},
		} {
			t.Run(name, func(t *testing.T) {
				f := newClearPlanFixture(t, base)
				f.postRaw("/api/v1/edits", tc.body, tc.wantStatus)
				require.Equal(t, base, f.readPlan())
			})
		}
	})
}

func TestPublicImmediateEditsWitnessSeparatesEmptyListBlankItemScalarAndUnset(t *testing.T) {
	t.Run("stale witness on already-empty list still conflicts instead of pruning to unchanged", func(t *testing.T) {
		const emptyOnDisk = "---\nstatus: open\nowners: []\n---\n# Clear\n"
		f := newClearPlanFixture(t, emptyOnDisk)
		raw := f.postRaw(
			"/api/v1/edits",
			`{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","values":[],"expected":{"field":{"kind":"list","items":["Nia","Pat"]}}}]}`,
			http.StatusConflict,
		)
		var conflicted OntologyEditSessionResponse
		require.NoError(t, json.Unmarshal(raw, &conflicted))
		require.Equal(t, ontology.CommitOutcomeConflicted, conflicted.Outcome)
		require.Len(t, conflicted.Conflicts, 1)
		require.Equal(t, ontology.ConflictKindFieldChanged, conflicted.Conflicts[0].Kind)
		require.Equal(t, "list", conflicted.Conflicts[0].CurrentValueKind)
		require.Empty(t, conflicted.Conflicts[0].CurrentValues)
		require.Equal(t, emptyOnDisk, f.readPlan())

		// Matching empty-list witness is unchanged.
		raw = f.postRaw(
			"/api/v1/edits",
			`{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","values":[],"expected":{"field":{"kind":"list","items":[]}}}]}`,
			http.StatusOK,
		)
		var unchanged OntologyEditSessionResponse
		require.NoError(t, json.Unmarshal(raw, &unchanged))
		require.Equal(t, ontology.CommitOutcomeUnchanged, unchanged.Outcome)
		require.Equal(t, emptyOnDisk, f.readPlan())
	})

	t.Run(`does not conflate owners:[""] with owners:[] in witness or pruning`, func(t *testing.T) {
		const blankItemOnDisk = "---\nstatus: open\nowners: [\"\"]\n---\n# Clear\n"
		f := newClearPlanFixture(t, blankItemOnDisk)

		// Expecting empty [] against [""] must conflict.
		raw := f.postRaw(
			"/api/v1/edits",
			`{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","values":[],"expected":{"field":{"kind":"list","items":[]}}}]}`,
			http.StatusConflict,
		)
		var conflicted OntologyEditSessionResponse
		require.NoError(t, json.Unmarshal(raw, &conflicted))
		require.Equal(t, ontology.ConflictKindFieldChanged, conflicted.Conflicts[0].Kind)
		require.Equal(t, []string{""}, conflicted.Conflicts[0].CurrentValues)
		require.Equal(t, blankItemOnDisk, f.readPlan())

		// Expecting [""] against [""] clears to [] rather than pruning as unchanged.
		raw = f.postRaw(
			"/api/v1/edits",
			`{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","values":[],"expected":{"field":{"kind":"list","items":[""]}}}]}`,
			http.StatusOK,
		)
		var committed OntologyEditSessionResponse
		require.NoError(t, json.Unmarshal(raw, &committed))
		require.Equal(t, ontology.CommitOutcomeCommitted, committed.Outcome)
		require.Equal(t, "---\nstatus: open\nowners: []\n---\n# Clear\n", f.readPlan())
	})

	t.Run("empty list on disk does not match unset, scalar empty, or blank item witness", func(t *testing.T) {
		const emptyOnDisk = "---\nstatus: open\nowners: []\n---\n# Clear\n"
		for name, expected := range map[string]string{
			"unset":      `{"kind":"unset"}`,
			"scalar":     `{"kind":"scalar","scalar":""}`,
			"blank item": `{"kind":"list","items":[""]}`,
		} {
			t.Run(name, func(t *testing.T) {
				f := newClearPlanFixture(t, emptyOnDisk)
				body := `{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","values":["Nia"],"expected":{"field":` + expected + `}}]}`
				f.postRaw("/api/v1/edits", body, http.StatusConflict)
				require.Equal(t, emptyOnDisk, f.readPlan())
			})
		}
	})

	t.Run("unset and scalar empty on disk do not match empty list witness", func(t *testing.T) {
		for name, tc := range map[string]struct {
			disk string
			body string
		}{
			"unset": {
				disk: "---\nstatus: open\n---\n# Clear\n",
				body: `{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","values":["Nia"],"expected":{"field":{"kind":"list","items":[]}}}]}`,
			},
			"scalar empty": {
				disk: "---\nstatus: open\nowners: \"\"\n---\n# Clear\n",
				body: `{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","fieldValue":{"kind":"unset"},"expected":{"field":{"kind":"list","items":[]}}}]}`,
			},
		} {
			t.Run(name, func(t *testing.T) {
				f := newClearPlanFixture(t, tc.disk)
				raw := f.postRaw("/api/v1/edits", tc.body, http.StatusConflict)
				var conflicted OntologyEditSessionResponse
				require.NoError(t, json.Unmarshal(raw, &conflicted))
				require.Len(t, conflicted.Conflicts, 1)
				require.Equal(t, ontology.ConflictKindFieldChanged, conflicted.Conflicts[0].Kind)
				require.Equal(t, tc.disk, f.readPlan())
			})
		}
	})

	t.Run("editor payloads fill null list and null or blank relation keys and keep null distinct when pruning", func(t *testing.T) {
		// Markdown null list key accepts editor's expected: {kind:"list", items:[]} and writes values: [] (not pruned).
		f := newClearPlanFixture(t, "---\nstatus: open\nowners:\n---\n# Clear\n")
		raw := f.postRaw(
			"/api/v1/edits",
			`{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","values":[],"expected":{"field":{"kind":"list","items":[]}}}]}`,
			http.StatusOK,
		)
		var committed OntologyEditSessionResponse
		require.NoError(t, json.Unmarshal(raw, &committed))
		require.Equal(t, ontology.CommitOutcomeCommitted, committed.Outcome)
		require.Equal(t, "---\nstatus: open\nowners: []\n---\n# Clear\n", f.readPlan())

		// Stale witness against Markdown null list reports currentValueKind "list" so Keep mine can recover.
		fNull := newClearPlanFixture(t, "---\nstatus: open\nowners:\n---\n# Clear\n")
		conflictRaw := fNull.postRaw(
			"/api/v1/edits",
			`{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","values":["Nia"],"expected":{"field":{"kind":"list","items":["Pat"]}}}]}`,
			http.StatusConflict,
		)
		var conflicted OntologyEditSessionResponse
		require.NoError(t, json.Unmarshal(conflictRaw, &conflicted))
		require.Len(t, conflicted.Conflicts, 1)
		require.Equal(t, "list", conflicted.Conflicts[0].CurrentValueKind)
		require.Empty(t, conflicted.Conflicts[0].CurrentValues)
		keepMineRaw := fNull.postRaw(
			"/api/v1/edits",
			`{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","values":["Nia"],"expected":{"field":{"kind":"list","items":[]}}}]}`,
			http.StatusOK,
		)
		var recovered OntologyEditSessionResponse
		require.NoError(t, json.Unmarshal(keepMineRaw, &recovered))
		require.Equal(t, ontology.CommitOutcomeCommitted, recovered.Outcome)
		require.Contains(t, fNull.readPlan(), "owners:\n  - Nia\n")

		// Scalar-stored single value on list field prunes as unchanged on no-op list write,
		// while a matching scalar write is still rejected instead of being pruned.
		fSingle := newClearPlanFixture(t, "---\nstatus: open\nowners: Nia\n---\n# Clear\n")
		unchangedRaw := fSingle.postRaw(
			"/api/v1/edits",
			`{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","values":["Nia"]}]}`,
			http.StatusOK,
		)
		var unchanged OntologyEditSessionResponse
		require.NoError(t, json.Unmarshal(unchangedRaw, &unchanged))
		require.Equal(t, ontology.CommitOutcomeUnchanged, unchanged.Outcome)

		fSingle.postRaw(
			"/api/v1/edits",
			`{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","value":"Nia"}]}`,
			http.StatusBadRequest,
		)
		require.Equal(t, "---\nstatus: open\nowners: Nia\n---\n# Clear\n", fSingle.readPlan())

		// List-stored value on scalar field still rejects matching list writes instead of pruning.
		fListOnScalar := newClearPlanFixture(t, "---\nstatus: [open]\nowners: [Nia]\n---\n# Clear\n")
		fListOnScalar.postRaw(
			"/api/v1/edits",
			`{"ops":[{"kind":"setField","field":"status","path":"plans/clear.md","values":["open"]}]}`,
			http.StatusBadRequest,
		)
		require.Equal(t, "---\nstatus: [open]\nowners: [Nia]\n---\n# Clear\n", fListOnScalar.readPlan())

		// YAML null list element [null] stays distinct from literal string ["null"] in both pruning and witness checks,
		// and reports a valid wire CurrentValueKind so Keep mine can recover cleanly.
		fNullItem := newClearPlanFixture(t, "---\nstatus: open\nowners: [null]\n---\n# Clear\n")
		nullConflictRaw := fNullItem.postRaw(
			"/api/v1/edits",
			`{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","values":["Nia"],"expected":{"field":{"kind":"list","items":["null"]}}}]}`,
			http.StatusConflict,
		)
		var nullConflict OntologyEditSessionResponse
		require.NoError(t, json.Unmarshal(nullConflictRaw, &nullConflict))
		require.Len(t, nullConflict.Conflicts, 1)
		require.Equal(t, "scalar", nullConflict.Conflicts[0].CurrentValueKind)
		require.Equal(t, []string{"[null]"}, nullConflict.Conflicts[0].CurrentValues)
		require.Equal(t, "---\nstatus: open\nowners: [null]\n---\n# Clear\n", fNullItem.readPlan())

		// Keep mine echoes the reported conflict witness and finishes the edit.
		keepMineBody, err := json.Marshal(map[string]any{"ops": []OntologyEditOp{{
			Kind: "setField", Path: "plans/clear.md", Field: "owners", Values: []string{"Nia"},
			Expected: &OntologyEditExpected{Field: &OntologyEditFieldValue{
				Kind:   nullConflict.Conflicts[0].CurrentValueKind,
				Scalar: nullConflict.Conflicts[0].CurrentValue,
				Items:  nullConflict.Conflicts[0].CurrentValues,
			}},
		}}})
		require.NoError(t, err)
		recoveredNullRaw := fNullItem.postRaw("/api/v1/edits", string(keepMineBody), http.StatusOK)
		var recoveredNull OntologyEditSessionResponse
		require.NoError(t, json.Unmarshal(recoveredNullRaw, &recoveredNull))
		require.Equal(t, ontology.CommitOutcomeCommitted, recoveredNull.Outcome)
		require.Equal(t, "---\nstatus: open\nowners: [Nia]\n---\n# Clear\n", fNullItem.readPlan())

		// Writing literal ["null"] over [null] is not pruned as unchanged.
		fNullWrite := newClearPlanFixture(t, "---\nstatus: open\nowners: [null]\n---\n# Clear\n")
		writeNullStrRaw := fNullWrite.postRaw(
			"/api/v1/edits",
			`{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","values":["null"]}]}`,
			http.StatusOK,
		)
		var wroteNullStr OntologyEditSessionResponse
		require.NoError(t, json.Unmarshal(writeNullStrRaw, &wroteNullStr))
		require.Equal(t, ontology.CommitOutcomeCommitted, wroteNullStr.Outcome)
		require.Equal(t, "---\nstatus: open\nowners: [\"null\"]\n---\n# Clear\n", fNullWrite.readPlan())

		// Null-containing lists preserve item boundaries across concurrent external edits.
		fBoundary := newClearPlanFixture(t, "---\nstatus: open\nowners: [null, \"a, b\"]\n---\n# Clear\n")
		var boundarySession OntologyEditSessionResponse
		postJSON(t, fBoundary.server.URL+"/api/v1/edit-sessions", OntologyEditSessionCreateRequest{
			Ops: []OntologyEditOp{{Kind: "setField", Path: "plans/clear.md", Field: "owners", Values: []string{"Nia"}}},
		}, &boundarySession)
		const driftedBoundary = "---\nstatus: open\nowners: [null, a, b]\n---\n# Clear\n"
		require.NoError(t, os.WriteFile(filepath.Join(fBoundary.fixture.root, "plans", "clear.md"), []byte(driftedBoundary), 0o644))
		boundaryConflictRaw := fBoundary.postRaw(
			"/api/v1/edit-sessions/"+boundarySession.SessionID+"/commit",
			`{}`,
			http.StatusConflict,
		)
		var boundaryConflict OntologyEditSessionResponse
		require.NoError(t, json.Unmarshal(boundaryConflictRaw, &boundaryConflict))
		require.Len(t, boundaryConflict.Conflicts, 1)
		require.Equal(t, ontology.ConflictKindFieldChanged, boundaryConflict.Conflicts[0].Kind)
		require.Equal(t, "scalar", boundaryConflict.Conflicts[0].CurrentValueKind)
		require.Equal(t, []string{`[null,"a","b"]`}, boundaryConflict.Conflicts[0].CurrentValues)
		require.Equal(t, driftedBoundary, fBoundary.readPlan())

		// Markdown and HTML null/blank relation and list editor payloads + single-relation no-op pruning.
		for name, tc := range map[string]struct {
			path    string
			initial string
			op      OntologyEditOp
			want    string
		}{
			"md blank single relation": {
				"goals/a.md", "---\nstate: open\nparent: \"\"\n---\n# Goal\n",
				OntologyEditOp{Kind: "setLinkField", Path: "goals/a.md", Field: "parent", FieldValue: &OntologyEditFieldValue{Kind: "list", Items: []string{"[[goals/b]]"}}, Expected: &OntologyEditExpected{Field: &OntologyEditFieldValue{Kind: "list", Items: []string{}}}},
				"---\nstate: open\nparent: \"[[goals/b]]\"\n---\n# Goal\n",
			},
			"md null single relation": {
				"goals/a.md", "---\nstate: open\nparent:\n---\n# Goal\n",
				OntologyEditOp{Kind: "setLinkField", Path: "goals/a.md", Field: "parent", FieldValue: &OntologyEditFieldValue{Kind: "list", Items: []string{"[[goals/b]]"}}, Expected: &OntologyEditExpected{Field: &OntologyEditFieldValue{Kind: "list", Items: []string{}}}},
				"---\nstate: open\nparent: \"[[goals/b]]\"\n---\n# Goal\n",
			},
			"html null labels": {
				"goals/a.html", htmlNote(`"labels": null`, `"state": "open"`),
				OntologyEditOp{Kind: "setField", Path: "goals/a.html", Field: "labels", FieldValue: &OntologyEditFieldValue{Kind: "list", Items: []string{"one"}}, Expected: &OntologyEditExpected{Field: &OntologyEditFieldValue{Kind: "list", Items: []string{}}}},
				htmlNote("\"labels\": [\n    \"one\"\n  ]", `"state": "open"`),
			},
			"html null tags": {
				"goals/a.html", htmlNote(`"state": "open"`, `"tags": null`),
				OntologyEditOp{Kind: "setRootMetadataList", Path: "goals/a.html", Field: "tags", FieldValue: &OntologyEditFieldValue{Kind: "list", Items: []string{"one"}}, Expected: &OntologyEditExpected{Field: &OntologyEditFieldValue{Kind: "list", Items: []string{}}}},
				htmlNote(`"state": "open"`, "\"tags\": [\n    \"one\"\n  ]"),
			},
			"html null parent": {
				"goals/a.html", htmlNote(`"parent": null`, `"state": "open"`),
				OntologyEditOp{Kind: "setLinkField", Path: "goals/a.html", Field: "parent", FieldValue: &OntologyEditFieldValue{Kind: "list", Items: []string{"[[goals/b]]"}}, Expected: &OntologyEditExpected{Field: &OntologyEditFieldValue{Kind: "list", Items: []string{}}}},
				htmlNote(`"parent": "[[goals/b]]"`, `"state": "open"`),
			},
			"html blank parent": {
				"goals/a.html", htmlNote(`"parent": ""`, `"state": "open"`),
				OntologyEditOp{Kind: "setLinkField", Path: "goals/a.html", Field: "parent", FieldValue: &OntologyEditFieldValue{Kind: "list", Items: []string{"[[goals/b]]"}}, Expected: &OntologyEditExpected{Field: &OntologyEditFieldValue{Kind: "list", Items: []string{}}}},
				htmlNote(`"parent": "[[goals/b]]"`, `"state": "open"`),
			},
		} {
			t.Run(name, func(t *testing.T) {
				ef := newEditBytesFixture(t, map[string]string{tc.path: tc.initial, "goals/b.md": "# B\n"})
				resp := ef.save(http.StatusOK, tc.op)
				require.Equal(t, ontology.CommitOutcomeCommitted, resp.Outcome)
				require.Equal(t, tc.want, ef.read(tc.path))
			})
		}

		// No-op single relation edit prunes to clean session with 0 ops.
		efNoop := newEditBytesFixture(t, map[string]string{
			"goals/a.md": "---\nstate: open\nparent: \"[[goals/b]]\"\n---\n# Goal\n",
			"goals/b.md": "# B\n",
		})
		var created OntologyEditSessionResponse
		postJSON(t, strings.TrimSuffix(efNoop.url, "/edits")+"/edit-sessions", OntologyEditSessionCreateRequest{
			Ops: []OntologyEditOp{{
				Kind: "setLinkField", Path: "goals/a.md", Field: "parent",
				FieldValue: &OntologyEditFieldValue{Kind: "list", Items: []string{"[[goals/b]]"}},
			}},
		}, &created)
		require.Equal(t, OntologyEditSessionStatusClean, created.Status)
		require.Empty(t, created.Ops)
	})
}

func TestEditSessionSerializationPreservesEmptyListThroughRestartAndReopen(t *testing.T) {
	const before = "---\nstatus: open\nowners: [Nia, Pat]\n---\n# Clear\n"
	const after = "---\nstatus: open\nowners: []\n---\n# Clear\n"

	f := newClearPlanFixture(t, before)

	// Create session with explicit empty values: [] and verify JSON serialization retains "values":[].
	createdRaw := f.postRaw(
		"/api/v1/edit-sessions",
		`{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","values":[],"expected":{"field":{"kind":"list","items":["Nia","Pat"]}}}]}`,
		http.StatusOK,
	)
	var createdJSON map[string]any
	require.NoError(t, json.Unmarshal(createdRaw, &createdJSON))
	opsJSON, ok := createdJSON["ops"].([]any)
	require.True(t, ok)
	require.Len(t, opsJSON, 1)
	firstOpJSON, ok := opsJSON[0].(map[string]any)
	require.True(t, ok)
	rawValues, hasValues := firstOpJSON["values"]
	require.True(t, hasValues, "serialized session op must preserve empty values key: %s", string(createdRaw))
	require.Equal(t, []any{}, rawValues)

	var created OntologyEditSessionResponse
	require.NoError(t, json.Unmarshal(createdRaw, &created))
	require.NotEmpty(t, created.SessionWitness)
	require.NotNil(t, created.Ops[0].Values)
	require.Empty(t, created.Ops[0].Values)

	// Witness must distinguish values:[] from values:[""] and unset.
	blankRaw := f.postRaw(
		"/api/v1/edit-sessions",
		`{"ops":[{"kind":"setField","field":"owners","path":"plans/clear.md","values":[""],"expected":{"field":{"kind":"list","items":["Nia","Pat"]}}}]}`,
		http.StatusOK,
	)
	var blankSession OntologyEditSessionResponse
	require.NoError(t, json.Unmarshal(blankRaw, &blankSession))
	require.NotEqual(t, created.SessionWitness, blankSession.SessionWitness)
	f.srv.deleteOntologyEditSession(blankSession.SessionID)

	// Preview, diff, and staged GraphQL read all observe owners: [] before commit.
	var preview OntologyEditSessionResponse
	postJSON(t, f.server.URL+"/api/v1/edit-sessions/"+created.SessionID+"/preview", map[string]any{}, &preview)
	require.Equal(t, created.SessionWitness, preview.SessionWitness)
	require.NotNil(t, preview.Plan)
	require.Len(t, preview.Plan.Files, 1)
	require.Equal(t, after, preview.Plan.Files[0].UpdatedContentPreview)

	diffRaw := f.postRaw("/api/v1/edit-sessions/"+created.SessionID+"/diff", `{}`, http.StatusOK)
	var diffJSON map[string]any
	require.NoError(t, json.Unmarshal(diffRaw, &diffJSON))
	notesJSON := diffJSON["notes"].([]any)
	require.Len(t, notesJSON, 1)
	diffOp := notesJSON[0].(map[string]any)["ops"].([]any)[0].(map[string]any)
	require.Equal(t, []any{}, diffOp["values"])

	var stagedGQL struct {
		Data struct {
			Plan []map[string]any `json:"plan"`
		} `json:"data"`
		Errors []any `json:"errors"`
	}
	postJSON(t, f.server.URL+"/api/v1/graphql", map[string]any{
		"query":       `{ plan { path status owners } }`,
		"editSession": map[string]any{"sessionId": created.SessionID},
	}, &stagedGQL)
	require.Empty(t, stagedGQL.Errors)
	require.Len(t, stagedGQL.Data.Plan, 1)
	require.Equal(t, []any{}, stagedGQL.Data.Plan[0]["owners"])

	// Simulate server restart: new Server instance restores from the JSON-round-tripped snapshot.
	restartedSrv := newFixtureServer(t, f.fixture, nil)
	restartedHTTP := httptest.NewServer(restartedSrv.Handler())
	defer restartedHTTP.Close()

	snapshotJSON := map[string]any{
		"version":       3,
		"revision":      createdJSON["revision"],
		"sessionId":     createdJSON["sessionId"],
		"ops":           createdJSON["ops"],
		"baseDocuments": createdJSON["baseDocuments"],
	}

	// Tampering snapshot ops from values:[] to omitted values must fail the witness guard.
	tamperedOp := map[string]any{}
	for k, v := range firstOpJSON {
		if k != "values" {
			tamperedOp[k] = v
		}
	}
	tamperedReq := map[string]any{
		"requestId":        "commit-tampered",
		"expectedRevision": created.Revision,
		"expectedWitness":  created.SessionWitness,
		"snapshot": map[string]any{
			"version":       3,
			"revision":      createdJSON["revision"],
			"sessionId":     createdJSON["sessionId"],
			"ops":           []any{tamperedOp},
			"baseDocuments": createdJSON["baseDocuments"],
		},
	}
	var tamperedResp ErrorResponse
	postJSONWithStatus(t, restartedHTTP.URL+"/api/v1/edit-sessions/"+created.SessionID+"/commit", tamperedReq, http.StatusBadRequest, &tamperedResp)
	require.Contains(t, tamperedResp.Error, "witness changed")
	require.Equal(t, before, f.readPlan())

	// Committing the intact JSON snapshot after restart writes owners: [] (not owners: [""]).
	commitReq := map[string]any{
		"requestId":        "commit-empty-list",
		"expectedRevision": created.Revision,
		"expectedWitness":  created.SessionWitness,
		"snapshot":         snapshotJSON,
	}
	var committed OntologyEditSessionResponse
	postJSON(t, restartedHTTP.URL+"/api/v1/edit-sessions/"+created.SessionID+"/commit", commitReq, &committed)
	require.Equal(t, ontology.CommitOutcomeCommitted, committed.Outcome)
	require.Equal(t, created.SessionWitness, committed.CommittedWitness)
	require.Equal(t, after, f.readPlan())

	plan, fields := f.reopenAndQueryPlan()
	require.Equal(t, "open", plan["status"])
	require.Equal(t, []any{}, plan["owners"])
	ownersField := fields["owners"].(map[string]any)
	require.Equal(t, true, ownersField["present"])
	require.Empty(t, ownersField["values"])
}
