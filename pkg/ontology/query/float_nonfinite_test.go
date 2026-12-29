package query

import (
	"context"
	"encoding/json"
	"math"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestExecute_NonFiniteFloatSectionScalars(t *testing.T) {
	t.Run("optional section Float returns null for non-finite values and keeps valid rows and diagnostics", func(t *testing.T) {
		oneilNote := `---
title: O'Neil
---
# O'Neil

## Tasks

### Next: step

effort:: -7
kind:: valid-neg

### Do it

effort:: Infinity
kind:: pos-inf

### Lower bound

effort:: -Inf
kind:: neg-inf

### Missing number

effort:: NaN
kind:: nan-val

### Fractional

effort:: .5
kind:: valid-frac
`
		env := newCustomQueryTestEnv(t, `
type Project @node(paths: ["projects/*.md"]) {
  title: String!
  tasks: Tasks @contains(level: H2, heading: "Tasks")
}

type Tasks implements Section @node(locator: EMBEDDED) {
  tasks: [Task!] @contains(level: H3)
}

type Task implements Section @node(locator: EMBEDDED) {
  effort: Float @field
  kind: String @field
}
`, map[string]string{
			"projects/oneil.md": oneilNote,
		})

		prepared, errs := Prepare(env.execSchema, `{ task { title effort kind } }`)
		require.Empty(t, errs)

		result := Execute(context.Background(), env.deps(nil), env.schema, prepared)
		require.Empty(t, result.Errors)

		wire, err := json.Marshal(result)
		require.NoError(t, err)

		var decoded struct {
			Data struct {
				Task []struct {
					Title  string   `json:"title"`
					Effort *float64 `json:"effort"`
					Kind   string   `json:"kind"`
				} `json:"task"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(wire, &decoded))
		require.Len(t, decoded.Data.Task, 5)

		byTitle := make(map[string]struct {
			effort *float64
			kind   string
		}, len(decoded.Data.Task))
		for _, row := range decoded.Data.Task {
			byTitle[row.Title] = struct {
				effort *float64
				kind   string
			}{effort: row.Effort, kind: row.Kind}
		}

		require.NotNil(t, byTitle["Next: step"].effort)
		require.Equal(t, -7.0, *byTitle["Next: step"].effort)
		require.Equal(t, "valid-neg", byTitle["Next: step"].kind)

		require.NotNil(t, byTitle["Fractional"].effort)
		require.Equal(t, 0.5, *byTitle["Fractional"].effort)
		require.Equal(t, "valid-frac", byTitle["Fractional"].kind)

		for _, tc := range []struct{ title, kind string }{
			{"Do it", "pos-inf"},
			{"Lower bound", "neg-inf"},
			{"Missing number", "nan-val"},
		} {
			require.Nil(t, byTitle[tc.title].effort, tc.title)
			require.Equal(t, tc.kind, byTitle[tc.title].kind, tc.title)
		}

		// Staged overlay on the section exercises the projection/inline read path too.
		overlay := &ReadOverlay{
			SourceFormat: "markdown",
			UpdatedContentByPath: map[string]string{
				"projects/oneil.md": oneilNote,
			},
			Status: "dirty",
		}
		overlayDeps := env.deps(nil)
		overlayDeps.ReadOverlay = overlay
		overlayResult := Execute(context.Background(), overlayDeps, env.schema, prepared)
		require.Empty(t, overlayResult.Errors)
		overlayWire, err := json.Marshal(overlayResult)
		require.NoError(t, err)
		var overlayDecoded struct {
			Data struct {
				Task []struct {
					Title  string   `json:"title"`
					Effort *float64 `json:"effort"`
					Kind   string   `json:"kind"`
				} `json:"task"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(overlayWire, &overlayDecoded))
		require.ElementsMatch(t, decoded.Data.Task, overlayDecoded.Data.Task)

		// Nested section traversal through Project.tasks.tasks must match too.
		nestedPrepared, nestedErrs := Prepare(env.execSchema, `{ project { title tasks { tasks { title effort kind } } } }`)
		require.Empty(t, nestedErrs)
		nestedResult := Execute(context.Background(), env.deps(nil), env.schema, nestedPrepared)
		require.Empty(t, nestedResult.Errors)
		nestedWire, err := json.Marshal(nestedResult)
		require.NoError(t, err)
		require.Contains(t, string(nestedWire), `"effort":null`)
		require.Contains(t, string(nestedWire), `"effort":-7`)
		require.Contains(t, string(nestedWire), `"effort":0.5`)

		// Underlying index diagnostics must report field_type_mismatch for each non-finite authored float.
		indexRes, err := ontology.BuildIndexWithStore(
			context.Background(),
			env.noteMetadata,
			configuredQueryTestVault(env.root, env.includes),
			&obsidian.Note{},
			env.store,
			env.schema,
			"notes-hash",
		)
		require.NoError(t, err)
		var messages []string
		for _, issue := range indexRes.ValidationIssues {
			if issue.Code == "field_type_mismatch" {
				messages = append(messages, issue.Message)
			}
		}
		for _, raw := range []string{"Infinity", "-Inf", "NaN"} {
			require.Condition(t, func() bool {
				for _, msg := range messages {
					if msg == `field effort value "`+raw+`" does not match Float` {
						return true
					}
				}
				return false
			}, "expected embedded field_type_mismatch for %q, got %v", raw, messages)
		}
	})

	t.Run("required and list section Float fields emit errors or null without dropping valid rows or siblings", func(t *testing.T) {
		env := newCustomQueryTestEnv(t, `
type Project @node(paths: ["projects/*.md"]) {
  title: String!
  tasks: Tasks @contains(level: H2, heading: "Tasks")
}

type Tasks implements Section @node(locator: EMBEDDED) {
  tasks: [Task!] @contains(level: H3)
}

type Task implements Section @node(locator: EMBEDDED) {
  effort: Float! @field
  estimates: [Float!] @field
  kind: String @field
}
`, map[string]string{
			"projects/p.md": `---
title: P
---
## Tasks

### Valid

effort:: 3.5
estimates:: 1.25
estimates:: 2.5
kind:: ok

### PosInf

effort:: +Infinity
estimates:: 1.0
estimates:: Infinity
kind:: pos-inf

### NegInf

effort:: -Inf
estimates:: -Inf
kind:: neg-inf

### NotANumber

effort:: NaN
estimates:: NaN
kind:: nan-val
`,
		})

		prepared, errs := Prepare(env.execSchema, `{ task { title effort estimates kind } }`)
		require.Empty(t, errs)

		result := Execute(context.Background(), env.deps(nil), env.schema, prepared)
		require.Len(t, result.Errors, 3)

		wire, err := json.Marshal(result)
		require.NoError(t, err)

		var decoded map[string]any
		require.NoError(t, json.Unmarshal(wire, &decoded))
		rows := decoded["data"].(map[string]any)["task"].([]any)
		require.Len(t, rows, 4)

		byTitle := map[string]map[string]any{}
		for _, item := range rows {
			row := item.(map[string]any)
			byTitle[row["title"].(string)] = row
		}

		require.Equal(t, 3.5, byTitle["Valid"]["effort"])
		require.Equal(t, []any{1.25, 2.5}, byTitle["Valid"]["estimates"])
		require.Equal(t, "ok", byTitle["Valid"]["kind"])

		for _, tc := range []struct{ title, kind string }{
			{"PosInf", "pos-inf"},
			{"NegInf", "neg-inf"},
			{"NotANumber", "nan-val"},
		} {
			row := byTitle[tc.title]
			require.NotContains(t, row, "effort", tc.title)
			require.Contains(t, row, "estimates", tc.title)
			require.Nil(t, row["estimates"], tc.title)
			require.Equal(t, tc.kind, row["kind"], tc.title)
		}
	})
}

func TestExecute_NonFiniteFloatNoteAndInterfaceScalars(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
interface Note {
  effort: Float
}

type Project @node(paths: ["projects/*.md"]) {
  title: String!
  score: Float
  requiredScore: Float!
  label: String
}
`, map[string]string{
		"projects/valid.md": "---\ntitle: Valid\nscore: 2.5\nrequired-score: 1.25\nlabel: ok\n---\n",
		"projects/inf.md":   "---\ntitle: Inf\nscore: Infinity\nrequired-score: -Inf\nlabel: inf\n---\n",
		"projects/nan.md":   "---\ntitle: NaN\nscore: NaN\nrequired-score: NaN\nlabel: nan\n---\n",
		"projects/yaml.md":  "---\ntitle: YAMLNonFinite\nscore: .inf\nrequired-score: 3.0\nlabel: yaml-inf\n---\n",
		"loose/untyped.md":  "---\ntitle: Untyped\neffort: Infinity\n---\n",
		"loose/neginf.md":   "---\ntitle: UntypedNeg\neffort: -Inf\n---\n",
		"loose/nan.md":      "---\ntitle: UntypedNaN\neffort: NaN\n---\n",
		"loose/good.md":     "---\ntitle: UntypedGood\neffort: 4.25\n---\n",
	})

	prepared, errs := Prepare(env.execSchema, `{
  project(sort: [{field: "path"}]) { title score requiredScore label }
  uInf: note(path: "loose/untyped.md") { title effort }
  uNeg: note(path: "loose/neginf.md") { title effort }
  uNaN: note(path: "loose/nan.md") { title effort }
  uGood: note(path: "loose/good.md") { title effort }
}`)
	require.Empty(t, errs)

	result := Execute(context.Background(), env.deps(nil), env.schema, prepared)
	require.Len(t, result.Errors, 2)

	wire, err := json.Marshal(result)
	require.NoError(t, err)

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(wire, &decoded))
	data := decoded["data"].(map[string]any)

	projects := data["project"].([]any)
	require.Len(t, projects, 4)
	byTitle := map[string]map[string]any{}
	for _, item := range projects {
		row := item.(map[string]any)
		byTitle[row["title"].(string)] = row
	}
	require.Equal(t, 2.5, byTitle["Valid"]["score"])
	require.Equal(t, 1.25, byTitle["Valid"]["requiredScore"])
	require.Equal(t, "ok", byTitle["Valid"]["label"])
	require.Nil(t, byTitle["YAMLNonFinite"]["score"])
	require.Equal(t, 3.0, byTitle["YAMLNonFinite"]["requiredScore"])
	require.Equal(t, "yaml-inf", byTitle["YAMLNonFinite"]["label"])

	for _, title := range []string{"Inf", "NaN"} {
		require.Nil(t, byTitle[title]["score"], title)
		require.NotContains(t, byTitle[title], "requiredScore", title)
		require.NotEmpty(t, byTitle[title]["label"], title)
	}

	// Untyped notes reading interface Note Float fields must also return null (never +Inf or a coerced string).
	for _, alias := range []string{"uInf", "uNeg", "uNaN"} {
		note := data[alias].(map[string]any)
		require.Contains(t, note, "effort", alias)
		require.Nil(t, note["effort"], alias)
	}
	require.Equal(t, 4.25, data["uGood"].(map[string]any)["effort"])
}

func TestScalarValueRejectsNonFiniteFloats(t *testing.T) {
	for _, raw := range []string{"Infinity", "+Infinity", "-Infinity", "Inf", "+Inf", "-Inf", "inf", "NaN", "nan", "+NaN", "-NaN"} {
		got := scalarValue("Float", raw)
		if f, ok := got.(float64); ok {
			require.False(t, math.IsNaN(f) || math.IsInf(f, 0), "scalarValue(Float, %q) returned non-finite float %v", raw, f)
		}
		_, err := json.Marshal(got)
		require.NoError(t, err, "scalarValue(Float, %q) must be JSON-marshalable", raw)
	}
	for _, tc := range []struct {
		raw  string
		want float64
	}{
		{"0", 0},
		{"-7", -7},
		{".5", 0.5},
		{"3.5", 3.5},
		{"1.5e+16", 1.5e16},
		{"1e-7", 1e-7},
	} {
		require.Equal(t, tc.want, scalarValue("Float", tc.raw))
	}
}
