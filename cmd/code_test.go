package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"
)

func runCodeAnchorsJSON(t *testing.T, vault string, args ...string) ([]byte, error) {
	t.Helper()
	root := newRootCommand(commandEnv{Getwd: os.Getwd, Config: testkit.Env(t)})
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(io.Discard)
	args = append([]string{"code", "anchors"}, args...)
	root.SetArgs(append(args, "--vault", vault, "--json"))
	err := root.Execute()
	return out.Bytes(), err
}

func TestCodeExplain_NoteJSON(t *testing.T) {
	dir := testkit.Vault(t, map[string]string{"anchors.md": `---
title: "Anchors"
code-anchors:
  py:
    - label: Billing
      decorator: svc.decorator
      args:
        tag: billing
---
`})
	out, err := runCodeAnchorsJSON(t, dir, "explain", filepath.Join(dir, "anchors.md"))
	require.NoError(t, err)

	var payload struct {
		Results []struct {
			Kind string           `json:"kind"`
			Note *codeanchor.Note `json:"note"`
		} `json:"results"`
		Count int `json:"count"`
	}
	require.NoError(t, json.Unmarshal(out, &payload))
	require.Equal(t, 1, payload.Count)
	require.Len(t, payload.Results, 1)
	require.Equal(t, "note", payload.Results[0].Kind)
	require.NotNil(t, payload.Results[0].Note)
	require.Equal(t, "Anchors", payload.Results[0].Note.Title)
	require.NotEmpty(t, payload.Results[0].Note.DefinedAnchors)
}

func TestCodeExplainReportsConfiguredHTMLAsUnsupportedNoteFormat(t *testing.T) {
	dir := testkit.Vault(t, map[string]string{
		".rhizome/config.yml":  "notes:\n  includes: [\"notes/*.html\"]\n",
		"notes/Reference.HTML": "<h1>Reference</h1>\n",
	})
	out, err := runCodeAnchorsJSON(t, dir, "explain", filepath.Join(dir, "notes", "Reference.HTML"))
	require.NoError(t, err)

	var payload struct {
		Results []struct {
			Kind  string           `json:"kind"`
			Note  *codeanchor.Note `json:"note"`
			Error string           `json:"error"`
		} `json:"results"`
	}
	require.NoError(t, json.Unmarshal(out, &payload))
	require.Len(t, payload.Results, 1)
	require.Equal(t, "note", payload.Results[0].Kind)
	require.Nil(t, payload.Results[0].Note)
	require.Equal(t, `code anchor explanation is not supported for note format "html"`, payload.Results[0].Error)
}

func TestCodeExplainRejectsUnownedPath(t *testing.T) {
	dir := testkit.Vault(t, map[string]string{"notes/Unknown.asset": "unknown\n"})
	_, err := runCodeAnchorsJSON(t, dir, "explain", filepath.Join(dir, "notes", "Unknown.asset"))
	require.ErrorContains(t, err, "has no configured ownership")
}

const codeConfigYAML = "code:\n  enabled: true\n"

const billingAnchor = `---
title: "Billing"
anchors:
  - define:
      label: "BillingDomain"
      kind: "annotation"
      lang: "py"
      annotation:
        symbol:
          pkg: ""
          name: "decorator"
`

const billingNote = billingAnchor + `        argFilters:
          tag: "billing"
---
`

func indexPythonAnchors(t *testing.T, vaultDir, notePath, codePath string) {
	t.Helper()
	store, err := semdb.Open(codeanchor.DefaultIndexPath(vaultDir))
	require.NoError(t, err)
	defer func() { require.NoError(t, store.Close()) }()
	opts := []codeanchor.ServiceOption{codeanchor.WithoutWarmCache(), codeanchor.WithBasePath(vaultDir)}
	if codePath != "" {
		opts = append(opts, codeanchor.WithWriteAccess())
	}
	svc := codeanchor.NewServiceWithOptions(store, []codeanchor.LanguageIndexer{codeanchor.NewPythonIndexerWithRoots([]string{"src", "lib"})}, opts...)
	noteContent, err := os.ReadFile(filepath.Join(vaultDir, notePath))
	require.NoError(t, err)
	_, err = svc.IngestNoteSource(t.Context(), testkit.NoteSource(t, notePath, string(noteContent), 0))
	require.NoError(t, err)
	if codePath != "" {
		codeContent, err := os.ReadFile(codePath)
		require.NoError(t, err)
		require.NoError(t, svc.IndexCodeFile(t.Context(), codeanchor.LangPy, codePath, codeContent))
		require.NoError(t, svc.RecomputeAnchorScopes(t.Context()))
	}
}

func indexedInvoiceVault(t *testing.T) (string, string) {
	t.Helper()
	dir := testkit.Vault(t, map[string]string{
		".rhizome/config.yml": codeConfigYAML,
		"Billing.md":          billingNote,
		"svc/invoice.py": `@decorator(tag="billing")
class InvoiceService: pass
`,
	})
	path := filepath.Join(dir, "svc", "invoice.py")
	indexPythonAnchors(t, dir, "Billing.md", path)
	return dir, path
}

func TestCodeExplain_FileJSON(t *testing.T) {
	dir, codePath := indexedInvoiceVault(t)
	out, err := runCodeAnchorsJSON(t, dir, "explain", codePath)
	require.NoError(t, err)

	var payload struct {
		Results []struct {
			Kind        string                  `json:"kind"`
			FileContext *codeanchor.FileContext `json:"fileContext"`
		} `json:"results"`
		Count int `json:"count"`
	}
	require.NoError(t, json.Unmarshal(out, &payload))
	require.Equal(t, 1, payload.Count)
	require.Len(t, payload.Results, 1)
	require.Equal(t, "file", payload.Results[0].Kind)
	require.NotNil(t, payload.Results[0].FileContext)
	require.Contains(t, payload.Results[0].FileContext.Anchors, "BillingDomain")
	require.NotEmpty(t, payload.Results[0].FileContext.Trace)
}

type listedAnchor struct {
	Label     string   `json:"label"`
	NotePaths []string `json:"notePaths"`
	Symbols   []string `json:"symbols"`
}

func singleCodeAnchor(t *testing.T, dir string, args ...string) listedAnchor {
	t.Helper()
	out, err := runCodeAnchorsJSON(t, dir, args...)
	require.NoError(t, err)
	var payload struct {
		Anchors []listedAnchor `json:"anchors"`
		Count   int            `json:"count"`
	}
	require.NoError(t, json.Unmarshal(out, &payload))
	require.Equal(t, 1, payload.Count)
	require.Len(t, payload.Anchors, 1)
	return payload.Anchors[0]
}

func TestCodeAnchorsList_JSON(t *testing.T) {
	dir := testkit.Vault(t, map[string]string{".rhizome/config.yml": codeConfigYAML, "Billing.md": billingNote})
	indexPythonAnchors(t, dir, "Billing.md", "")
	anchor := singleCodeAnchor(t, dir, "list")
	require.Equal(t, "BillingDomain", anchor.Label)
	require.NotEmpty(t, anchor.NotePaths)
}

func TestCodeAnchorsMatch_DecoratorJSON(t *testing.T) {
	dir := testkit.Vault(t, map[string]string{".rhizome/config.yml": codeConfigYAML, "Billing.md": billingAnchor + "---\n"})
	indexPythonAnchors(t, dir, "Billing.md", "")
	anchor := singleCodeAnchor(t, dir, "match", "--kind", "decorator", "--value", "py:decorator")
	require.Equal(t, "BillingDomain", anchor.Label)
}

func TestCodeAnchorsMatch_ByLabelShowsInstances(t *testing.T) {
	dir, _ := indexedInvoiceVault(t)
	anchor := singleCodeAnchor(t, dir, "match", "BillingDomain")
	require.Equal(t, "BillingDomain", anchor.Label)
	require.NotEmpty(t, anchor.Symbols)
}

func TestCodeAnchorsMatch_KindDirMatchesDirAnchors(t *testing.T) {
	dir := testkit.Vault(t, map[string]string{
		".rhizome/config.yml":           codeConfigYAML,
		"src/todoapp/services/tasks.py": "# stub\n",
		"Notes/DirAnchor.md": `---
title: "Dir anchor"
code-anchors:
  python:
    - dir: src/todoapp/services
---
`,
	})
	indexPythonAnchors(t, dir, "Notes/DirAnchor.md", "")
	codePath := filepath.Join(dir, "src", "todoapp", "services", "tasks.py")
	anchor := singleCodeAnchor(t, dir, "match", "--kind", "dir", "--value", codePath)
	require.Equal(t, "src/todoapp/services", anchor.Label)
}
