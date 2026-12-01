package query

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNodeTitleUsesTitleRoleValue(t *testing.T) {
	env := newCustomQueryTestEnv(t, `type Claim @node(paths: ["claims/*.md"]) { headline: String @field(source: "headline") @display(role: TITLE) }`, map[string]string{
		"claims/reminders-sent-day-before.md": "---\nheadline: Reminders go out the day before\n---\nBody.\n",
	})
	prepared, errs := Prepare(env.execSchema, `{ node(ref: "claims/reminders-sent-day-before.md") { title } }`)
	require.Empty(t, errs)
	result := Execute(context.Background(), env.deps(nil), env.schema, prepared)
	require.Empty(t, result.Errors)
	require.Equal(t, "Reminders go out the day before", result.Data["node"].(map[string]any)["title"])
}
