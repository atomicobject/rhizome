package store

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMalformedNoteSourcesDoesNotScanNotes(t *testing.T) {
	t.Parallel()
	store, err := Open(currentSchemaTestDBPath(t, "malformed.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })

	plan := explainPlanLines(t, store, malformedNoteSourcesSQL, nil)
	require.Contains(t, plan, "SEARCH n USING INTEGER PRIMARY KEY")
	require.Contains(t, plan, "SEARCH p USING INTEGER PRIMARY KEY")
	require.Contains(t, plan, "note_projection_diagnostics USING COVERING INDEX idx_note_projection_diagnostics_operation (affected_operation=?)")
	require.Contains(t, plan, "note_projection_state USING COVERING INDEX idx_note_projection_state_status")
}
