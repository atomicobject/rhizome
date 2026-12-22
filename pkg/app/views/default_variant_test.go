package views

import (
	"context"
	"fmt"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology/viewconfig"
	"github.com/stretchr/testify/require"
)

func TestGeneratedWorkflowDefaultVariantAgreesWithTheCatalog(t *testing.T) {
	t.Parallel()
	spread := map[string]string{
		"tasks/a.md": "---\nstatus: planned\n---\n# A\n",
		"tasks/b.md": "---\nstatus: doing\n---\n# B\n",
		"tasks/c.md": "---\nstatus: shipped\n---\n# C\n",
	}
	oneColumn := map[string]string{
		"tasks/a.md": "---\nstatus: doing\n---\n# A\n",
		"tasks/b.md": "---\nstatus: doing\n---\n# B\n",
		"tasks/c.md": "---\nstatus: shipped\n---\n# C\n",
	}
	crowded := map[string]string{"tasks/z.md": "---\nstatus: doing\n---\n# Z\n"}
	for i := range boardOpenRecordLimit {
		crowded[fmt.Sprintf("tasks/t%02d.md", i)] = "---\nstatus: planned\n---\n# T\n"
	}
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"open work spans two columns", spread, "kanban"},
		{"one populated open column", oneColumn, "table"},
		{"more than sixty open records", crowded, "table"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, _ := newTypeViewsService(t, tc.files)
			id := viewconfig.GeneratedTypeID("Task")

			catalog, err := service.Catalog(context.Background())
			require.NoError(t, err)
			require.Equal(t, viewChoiceID(id, tc.want), findTarget(t, catalog, viewconfig.MountKindType, "Task").DefaultChoiceID)
			entry, err := service.View(context.Background(), id)
			require.NoError(t, err)
			require.Equal(t, tc.want, entry.Defaults.Variant)
			require.Equal(t, "table", entry.Definition.Defaults.Variant, "the definition stays count-independent")
			resp, err := service.Execute(context.Background(), id, ExecuteRequest{})
			require.NoError(t, err)
			require.Equal(t, tc.want, resp.Variant)
		})
	}
}

func TestBoardDefaultNeedsAWorkflowShape(t *testing.T) {
	t.Parallel()
	service, _ := newTypeViewsService(t, map[string]string{
		"projects/a.md": "---\nstatus: proposed\n---\n# A\n",
		"projects/b.md": "---\nstatus: live\n---\n# B\n",
	})
	catalog, err := service.Catalog(context.Background())
	require.NoError(t, err)
	require.Equal(t, viewChoiceID(viewconfig.GeneratedTypeID("Project"), "table"), findTarget(t, catalog, viewconfig.MountKindType, "Project").DefaultChoiceID)
}

func TestBoardFitsOpenWorkCountsOnlyOpenAndActiveValues(t *testing.T) {
	t.Parallel()
	stages := map[string]ontoschema.LifecycleStage{"Planned": ontoschema.StageOpen, "Doing": ontoschema.StageActive, "Done": ontoschema.StageDone}
	require.True(t, boardFitsOpenWork(stages, map[string]int{"planned": 1, "doing": 59, "done": 500}))
	require.False(t, boardFitsOpenWork(stages, map[string]int{"planned": 2, "doing": 59}))
	require.False(t, boardFitsOpenWork(stages, map[string]int{"doing": 3, "done": 3}))
}

func TestMostlyBlankFieldIsNotADefaultGroup(t *testing.T) {
	t.Parallel()
	service, _ := newTypeViewsService(t, map[string]string{
		"tasks/a.md":   "---\nstatus: doing\n---\n# A\n",
		"tasks/b.md":   "---\nstatus: planned\n---\n# B\n",
		"tasks/c.md":   "# C\n",
		"tasks/d.md":   "# D\n",
		"tasks/e.md":   "# E\n",
		"notes/one.md": "# First note\n\n- Keep it #choice\n  status:: live\n- Drop it #choice\n",
		"notes/two.md": "# Second note\n\n- Move it #choice\n- Sell it #choice\n",
	})
	ctx := context.Background()

	tasks, err := service.Execute(ctx, viewconfig.GeneratedTypeID("Task"), ExecuteRequest{})
	require.NoError(t, err)
	require.Equal(t, "table", tasks.Variant, "a mostly blank status does not open a board")
	require.Nil(t, tasks.State.Group)
	require.Empty(t, tasks.Groups)

	choices, err := service.Execute(ctx, viewconfig.GeneratedTypeID("Choice"), ExecuteRequest{})
	require.NoError(t, err)
	require.Equal(t, "notePath", choices.State.Group.Field, "embedded records fall back to their parent notes")
	labels := map[string]int{}
	for _, group := range choices.Groups {
		labels[group.Label] = group.TotalCount
	}
	require.Equal(t, map[string]int{"First note": 2, "Second note": 2}, labels)

	flat, err := service.Execute(ctx, viewconfig.GeneratedTypeID("Choice"), ExecuteRequest{Group: &viewconfig.GroupSpec{Field: viewconfig.GroupNone}})
	require.NoError(t, err)
	named := map[string]string{}
	for _, row := range flat.Rows {
		named[row.Title] = row.NoteTitle
	}
	require.Equal(t, map[string]string{"Keep it": "First note", "Drop it": "First note", "Move it": "Second note", "Sell it": "Second note"}, named, "a record names its note without a group to do it")
	require.Empty(t, tasks.Rows[0].NoteTitle, "a note is not written in another")

	catalog, err := service.Catalog(ctx)
	require.NoError(t, err)
	for _, entry := range catalog.Views {
		if entry.ID == viewconfig.GeneratedTypeID("Choice") {
			require.Equal(t, "notePath", entry.Defaults.Group.Field)
			require.Equal(t, "status", entry.Definition.Defaults.Group.Field, "the definition stays count-independent")
			fields := map[string]bool{}
			for _, column := range entry.Definition.Variants.Table.Columns {
				fields[column.Field] = true
			}
			require.True(t, fields["notePath"], "an embedded record names the note it is in")
			require.False(t, fields["updatedAt"], "it has no change time of its own")
		}
	}

	chosen, err := service.Execute(ctx, viewconfig.GeneratedTypeID("Task"), ExecuteRequest{Group: &viewconfig.GroupSpec{Field: "status"}})
	require.NoError(t, err)
	require.Equal(t, "No status", chosen.Groups[len(chosen.Groups)-1].Label)
}
