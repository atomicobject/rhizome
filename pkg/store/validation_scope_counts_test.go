package store

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/atomicobject/rhizome/pkg/diag"
	"github.com/stretchr/testify/require"
)

func publishIssueCountParityFixture(t *testing.T, store *Store) (int64, map[string][]string) {
	t.Helper()
	ctx := context.Background()
	_, err := store.db.ExecContext(ctx, `INSERT INTO ontology_note_types (note_path, type_name, schema_hash, updated_at) VALUES
		('notes/project-a.md', 'Project', 'hash', 1),
		('notes/project-b.md', 'Project', 'hash', 1),
		('notes/bug-1.md', 'Bug', 'hash', 1),
		('notes/task-1.md', 'Task', 'hash', 1),
		('notes/person-1.md', 'Person', 'hash', 1)`)
	require.NoError(t, err)

	generation, err := store.SetValidationRunning(ctx)
	require.NoError(t, err)

	diagnostics := []ValidationDiagnostic{
		{
			// Explicit type issue with no note membership.
			IssueKey: "type-only", Check: "ontology", Code: "parent_cycle", Message: "cycle on Project",
			AffectedTypes: []string{"Project"},
		},
		{
			// Explicit interface issue with no note membership.
			IssueKey: "iface-only", Check: "ontology", Code: "interface_contract", Message: "interface issue",
			AffectedInterfaces: []string{"Work"},
		},
		{
			// Overlaps explicit type + two notes of that type + node + safe action.
			IssueKey: "project-overlap", Check: "ontology", Code: "type_ambiguous",
			Message: "SHARED-TEXT overlap across project notes", PrimaryPath: "notes/project-a.md",
			AffectedPaths:     []string{"notes/project-a.md", "notes/project-b.md"},
			AffectedNotePaths: []string{"notes/project-a.md", "notes/project-b.md"},
			AffectedNodeIDs:   []string{"story-1", "story-1"},
			AffectedTypes:     []string{"Project"},
			Variant:           diag.NewVariant("A+B", "A, B"),
		},
		{
			// Overlaps explicit interface + notes of two different implementing types + confirmable action.
			IssueKey: "work-overlap", Check: "broken_links", Code: "broken_note_link",
			Message: "broken link shared across Bug and Task", PrimaryPath: "notes/bug-1.md",
			AffectedPaths:      []string{"notes/bug-1.md", "notes/task-1.md"},
			AffectedNotePaths:  []string{"notes/bug-1.md", "notes/task-1.md"},
			AffectedNodeIDs:    []string{"story-1"},
			AffectedTypes:      []string{"Bug", "Task"},
			AffectedInterfaces: []string{"Work"},
			Variant:            diag.NewVariant("missing-target", "missing-target"),
		},
		{
			// Affected file path without note membership: counts for file scope, not note scope.
			IssueKey: "affected-only", Check: "views", Code: "unexpected_field",
			Message: "affected path without note membership", PrimaryPath: "notes/person-1.md",
			AffectedPaths: []string{"notes/person-1.md", "views/board.yaml"},
		},
		{
			// Agent-required guidance only (present, but inapplicable).
			IssueKey: "bug-agent-only", Check: "ontology", Code: "type_ambiguous",
			Message: "needs agent judgment", PrimaryPath: "notes/bug-1.md",
			AffectedPaths:     []string{"notes/bug-1.md"},
			AffectedNotePaths: []string{"notes/bug-1.md"},
			Variant:           diag.NewVariant("C+D", "C, D"),
		},
		{
			// Vault-wide diagnostic with no paths or scopes.
			IssueKey: "global-only", Check: "views", Code: "vault_config",
			Message: "SHARED-TEXT vault wide finding",
		},
	}

	actions := []ValidationActionSnapshot{
		{ID: "safe-1", Check: "ontology", IssueCode: "type_ambiguous", Kind: "set", Safety: "safe", Title: "Fix project", IssueKeys: []string{"project-overlap"}},
		{ID: "confirm-1", Check: "broken_links", IssueCode: "broken_note_link", Kind: "retarget", Safety: "needs_confirmation", Title: "Retarget", IssueKeys: []string{"work-overlap"}},
		{ID: "agent-1", Check: "ontology", IssueCode: "type_ambiguous", Kind: "guide", Safety: "agent_required", Title: "Review", IssueKeys: []string{"project-overlap", "bug-agent-only"}},
	}

	snapshot := ValidationSnapshot{
		VaultIdentity: "vault", Generation: generation, Scope: "default",
		SelectedChecks: []string{"ontology", "broken_links", "views"},
		Completion:     ValidationCompletionComplete,
		IssueCount:     len(diagnostics), AffectedFileCount: 6, AffectedNoteCount: 4, RepairActionCount: len(actions),
		Checks: []ValidationCheckSnapshot{
			{Check: "ontology", Outcome: ValidationCheckOutcomeCompleted, IssueCount: 4},
			{Check: "broken_links", Outcome: ValidationCheckOutcomeCompleted, IssueCount: 1},
			{Check: "views", Outcome: ValidationCheckOutcomeCompleted, IssueCount: 2},
		},
		Diagnostics: diagnostics,
		Actions:     actions,
	}
	published, err := store.PublishValidationSnapshot(ctx, snapshot)
	require.NoError(t, err)
	require.True(t, published)

	return generation, map[string][]string{"Work": {"Bug", "Task"}}
}

func TestGetValidationScopeIssueCountsMatchesSummaries(t *testing.T) {
	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "scope-counts-parity.db"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	generation, impls := publishIssueCountParityFixture(t, store)

	noteScopes := []ValidationScope{
		{Kind: ValidationScopeNote, Key: "notes/missing.md"},
		{Kind: ValidationScopeNote, Key: "notes/bug-1.md"},
		{Kind: ValidationScopeNote, Key: "notes/person-1.md"},
		{Kind: ValidationScopeNote, Key: "notes/project-a.md"},
		{Kind: ValidationScopeNote, Key: "notes/bug-1.md"},
		{Kind: ValidationScopeNote, Key: "notes/missing.md"},
	}
	noteAndNodeScopes := []ValidationScope{
		{Kind: ValidationScopeNode, Key: "story-1"},
		{Kind: ValidationScopeNode, Key: "missing-node"},
		{Kind: ValidationScopeNote, Key: "notes/bug-1.md"},
		{Kind: ValidationScopeNote, Key: "notes/person-1.md"},
		{Kind: ValidationScopeNode, Key: "story-1"},
	}
	mixedScopes := []ValidationScope{
		{Kind: ValidationScopeGlobal},
		{Kind: ValidationScopeFile, Key: "notes/person-1.md"},
		{Kind: ValidationScopeNote, Key: "notes/person-1.md"},
		{Kind: ValidationScopeFile, Key: "notes/bug-1.md"},
		{Kind: ValidationScopeNote, Key: "notes/bug-1.md"},
		{Kind: ValidationScopeNode, Key: "story-1"},
		{Kind: ValidationScopeType, Key: "Project"},
		{Kind: ValidationScopeType, Key: "Bug"},
		{Kind: ValidationScopeType, Key: "Task"},
		{Kind: ValidationScopeType, Key: "MissingType"},
		{Kind: ValidationScopeInterface, Key: "Work"},
		{Kind: ValidationScopeInterface, Key: "MissingInterface"},
		{Kind: ValidationScopeInterface, Key: "Work"},
		{Kind: ValidationScopeFile, Key: "notes/missing.md"},
	}

	filters := []struct {
		name   string
		filter ValidationDiagnosticFilter
	}{
		{name: "empty", filter: ValidationDiagnosticFilter{InterfaceImplementors: impls}},
		{name: "repair_any", filter: ValidationDiagnosticFilter{RepairAvailability: ValidationRepairAvailabilityAny, InterfaceImplementors: impls}},
		{name: "repair_any_padded", filter: ValidationDiagnosticFilter{RepairAvailability: "  any  ", InterfaceImplementors: impls}},
		{name: "no_implementors", filter: ValidationDiagnosticFilter{}},
		{name: "check", filter: ValidationDiagnosticFilter{Check: "ontology", InterfaceImplementors: impls}},
		{name: "code", filter: ValidationDiagnosticFilter{Code: "type_ambiguous", InterfaceImplementors: impls}},
		{name: "code_and_variant", filter: ValidationDiagnosticFilter{Code: "type_ambiguous", Variant: "A+B", InterfaceImplementors: impls}},
		{name: "path", filter: ValidationDiagnosticFilter{Path: "notes/bug-1.md", InterfaceImplementors: impls}},
		{name: "text", filter: ValidationDiagnosticFilter{Text: "shared-text", InterfaceImplementors: impls}},
		{name: "scope_file", filter: ValidationDiagnosticFilter{ScopeKind: ValidationScopeFile, ScopeKey: "notes/person-1.md", InterfaceImplementors: impls}},
		{name: "scope_note", filter: ValidationDiagnosticFilter{ScopeKind: ValidationScopeNote, ScopeKey: "notes/bug-1.md", InterfaceImplementors: impls}},
		{name: "scope_node", filter: ValidationDiagnosticFilter{ScopeKind: ValidationScopeNode, ScopeKey: "story-1", InterfaceImplementors: impls}},
		{name: "scope_type", filter: ValidationDiagnosticFilter{ScopeKind: ValidationScopeType, ScopeKey: "Project", InterfaceImplementors: impls}},
		{name: "scope_interface", filter: ValidationDiagnosticFilter{ScopeKind: ValidationScopeInterface, ScopeKey: "Work", InterfaceImplementors: impls}},
		{name: "repair_present", filter: ValidationDiagnosticFilter{RepairAvailability: ValidationRepairAvailabilityPresent, InterfaceImplementors: impls}},
		{name: "repair_absent", filter: ValidationDiagnosticFilter{RepairAvailability: ValidationRepairAvailabilityAbsent, InterfaceImplementors: impls}},
		{name: "repair_applicable", filter: ValidationDiagnosticFilter{RepairAvailability: ValidationRepairAvailabilityApplicable, InterfaceImplementors: impls}},
		{name: "repair_inapplicable", filter: ValidationDiagnosticFilter{RepairAvailability: ValidationRepairAvailabilityInapplicable, InterfaceImplementors: impls}},
	}

	scopeSets := []struct {
		name   string
		scopes []ValidationScope
	}{
		{name: "note_only", scopes: noteScopes},
		{name: "note_and_node", scopes: noteAndNodeScopes},
		{name: "mixed_all_kinds", scopes: mixedScopes},
	}

	for _, scopeSet := range scopeSets {
		for _, tc := range filters {
			t.Run(scopeSet.name+"/"+tc.name, func(t *testing.T) {
				req := ValidationScopeSummaryRequest{Generation: generation, Scopes: scopeSet.scopes, Filter: tc.filter}
				summaries, err := store.GetValidationScopeSummaries(ctx, req)
				require.NoError(t, err)
				got, err := store.GetValidationScopeIssueCounts(ctx, req)
				require.NoError(t, err)
				require.Equal(t, scopeIssueCounts(summaries.Summaries), got)
			})
		}
	}

	// Pin key expected deduplicated values directly so parity bugs cannot hide behind shared errors.
	gotNotes, err := store.GetValidationScopeIssueCounts(ctx, ValidationScopeSummaryRequest{Generation: generation, Scopes: noteScopes})
	require.NoError(t, err)
	require.Equal(t, []int{0, 2, 0, 1, 2, 0}, gotNotes, "missing path is 0, affected-only person note is 0, duplicate bug note keeps order")

	gotMixed, err := store.GetValidationScopeIssueCounts(ctx, ValidationScopeSummaryRequest{
		Generation: generation, Scopes: mixedScopes, Filter: ValidationDiagnosticFilter{InterfaceImplementors: impls},
	})
	require.NoError(t, err)
	// Project: type-only + project-overlap = 2 (deduplicated across explicit type and two notes).
	// Work: iface-only + work-overlap + bug-agent-only = 3 (deduplicated across explicit interface, Bug, and Task).
	// File person-1.md: affected-only = 1, Note person-1.md: 0.
	require.Equal(t, []int{7, 1, 0, 2, 2, 2, 2, 2, 1, 0, 3, 0, 3, 0}, gotMixed)
}

func TestValidationDiagnosticFilterIsUnrestrictedCoversEveryField(t *testing.T) {
	require.Equal(t, 9, reflect.TypeOf(ValidationDiagnosticFilter{}).NumField(),
		"update validationDiagnosticFilterIsUnrestricted when adding fields to ValidationDiagnosticFilter")

	require.True(t, validationDiagnosticFilterIsUnrestricted(ValidationDiagnosticFilter{}))
	require.True(t, validationDiagnosticFilterIsUnrestricted(ValidationDiagnosticFilter{RepairAvailability: ValidationRepairAvailabilityAny}))
	require.True(t, validationDiagnosticFilterIsUnrestricted(ValidationDiagnosticFilter{
		RepairAvailability:    ValidationRepairAvailabilityAny,
		InterfaceImplementors: map[string][]string{"Work": {"Bug"}},
	}))

	for name, filter := range map[string]ValidationDiagnosticFilter{
		"check":        {Check: "ontology"},
		"code":         {Code: "x"},
		"variant":      {Variant: "v"},
		"path":         {Path: "a.md"},
		"text":         {Text: "needle"},
		"scopeKind":    {ScopeKind: ValidationScopeNote},
		"scopeKey":     {ScopeKey: "a.md"},
		"present":      {RepairAvailability: ValidationRepairAvailabilityPresent},
		"absent":       {RepairAvailability: ValidationRepairAvailabilityAbsent},
		"applicable":   {RepairAvailability: ValidationRepairAvailabilityApplicable},
		"inapplicable": {RepairAvailability: ValidationRepairAvailabilityInapplicable},
	} {
		require.False(t, validationDiagnosticFilterIsUnrestricted(filter), name)
	}
}

func TestGetValidationScopeIssueCountsErrorsAndGenerationExpiry(t *testing.T) {
	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "scope-counts-errors.db"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	var generations []int64
	for i := range 3 {
		gen, runErr := store.SetValidationRunning(ctx)
		require.NoError(t, runErr)
		generations = append(generations, gen)
		published, pubErr := store.PublishValidationSnapshot(ctx, validationStoreFixture(gen, i+1))
		require.NoError(t, pubErr)
		require.True(t, published)
	}
	expiredGen := generations[0]
	liveGen := generations[2]

	// Empty scopes still enforce generation existence inside the read transaction.
	counts, err := store.GetValidationScopeIssueCounts(ctx, ValidationScopeSummaryRequest{Generation: liveGen})
	require.NoError(t, err)
	require.Empty(t, counts)
	_, err = store.GetValidationScopeIssueCounts(ctx, ValidationScopeSummaryRequest{Generation: expiredGen})
	require.ErrorIs(t, err, ErrValidationGenerationExpired)
	_, err = store.GetValidationScopeIssueCounts(ctx, ValidationScopeSummaryRequest{
		Generation: expiredGen, Scopes: []ValidationScope{{Kind: ValidationScopeNote, Key: "notes/0000.md"}},
	})
	require.ErrorIs(t, err, ErrValidationGenerationExpired)
	_, err = store.GetValidationScopeIssueCounts(ctx, ValidationScopeSummaryRequest{
		Generation: expiredGen, Scopes: []ValidationScope{{Kind: ValidationScopeType, Key: "Project"}},
	})
	require.ErrorIs(t, err, ErrValidationGenerationExpired)

	// Invalid request errors match GetValidationScopeSummaries.
	tooMany := make([]ValidationScope, ValidationScopeBatchMax+1)
	for i := range tooMany {
		tooMany[i] = ValidationScope{Kind: ValidationScopeNote, Key: fmt.Sprintf("notes/%04d.md", i)}
	}
	for name, req := range map[string]ValidationScopeSummaryRequest{
		"nonpositive_gen":    {Generation: 0, Scopes: []ValidationScope{{Kind: ValidationScopeGlobal}}},
		"too_many_scopes":    {Generation: liveGen, Scopes: tooMany},
		"unknown_scope_kind": {Generation: liveGen, Scopes: []ValidationScope{{Kind: "bogus", Key: "x"}}},
		"note_missing_key":   {Generation: liveGen, Scopes: []ValidationScope{{Kind: ValidationScopeNote}}},
		"global_with_key":    {Generation: liveGen, Scopes: []ValidationScope{{Kind: ValidationScopeGlobal, Key: "x"}}},
		"variant_no_code":    {Generation: liveGen, Scopes: []ValidationScope{{Kind: ValidationScopeGlobal}}, Filter: ValidationDiagnosticFilter{Variant: "v"}},
		"bad_repair_filter":  {Generation: liveGen, Scopes: []ValidationScope{{Kind: ValidationScopeGlobal}}, Filter: ValidationDiagnosticFilter{RepairAvailability: "sometimes"}},
		"scope_kind_only":    {Generation: liveGen, Scopes: []ValidationScope{{Kind: ValidationScopeGlobal}}, Filter: ValidationDiagnosticFilter{ScopeKind: ValidationScopeNote}},
	} {
		_, err = store.GetValidationScopeIssueCounts(ctx, req)
		require.ErrorIs(t, err, ErrValidationScopeRequest, name)
	}
}

func TestGetValidationScopeIssueCountsQueryPlans(t *testing.T) {
	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "scope-counts-plan.db"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	const noteCount = 500
	const issueCount = 1000
	tx, err := store.db.BeginTx(ctx, nil)
	require.NoError(t, err)
	for i := range noteCount {
		_, err = tx.ExecContext(ctx, `INSERT INTO ontology_note_types(note_path, type_name, schema_hash, updated_at) VALUES (?, ?, 'h', 1)`,
			fmt.Sprintf("notes/note-%04d.md", i), fmt.Sprintf("Type%d", i%10))
		require.NoError(t, err)
	}
	require.NoError(t, tx.Commit())

	gen, err := store.SetValidationRunning(ctx)
	require.NoError(t, err)
	diags := make([]ValidationDiagnostic, issueCount)
	actions := make([]ValidationActionSnapshot, 0, issueCount/2)
	for i := range issueCount {
		p1 := fmt.Sprintf("notes/note-%04d.md", i%noteCount)
		p2 := fmt.Sprintf("notes/note-%04d.md", (i+7)%noteCount)
		key := fmt.Sprintf("issue:%04d", i)
		diags[i] = ValidationDiagnostic{
			IssueKey: key, Check: "ontology", Code: "missing_field", PrimaryPath: p1,
			AffectedPaths: []string{p1, p2}, AffectedNotePaths: []string{p1, p2},
			AffectedTypes: []string{fmt.Sprintf("Type%d", i%10)},
		}
		if i%2 == 0 {
			actions = append(actions, ValidationActionSnapshot{
				ID: fmt.Sprintf("act:%04d", i/2), Check: "ontology", Kind: "fix", Safety: "safe", Title: "Fix",
				IssueKeys: []string{key}, AffectedPaths: []string{p1},
			})
		}
	}
	published, err := store.PublishValidationSnapshot(ctx, ValidationSnapshot{
		VaultIdentity: "plan", Generation: gen, Scope: "default", SelectedChecks: []string{"ontology"},
		Completion: ValidationCompletionComplete, IssueCount: len(diags),
		AffectedFileCount: noteCount, AffectedNoteCount: noteCount, RepairActionCount: len(actions),
		Checks:      []ValidationCheckSnapshot{{Check: "ontology", Outcome: ValidationCheckOutcomeCompleted, IssueCount: len(diags)}},
		Diagnostics: diags, Actions: actions,
	})
	require.NoError(t, err)
	require.True(t, published)

	noteScopes := make([]ValidationScope, ValidationScopeBatchMax)
	for i := range noteScopes {
		noteScopes[i] = ValidationScope{Kind: ValidationScopeNote, Key: fmt.Sprintf("notes/note-%04d.md", i)}
	}
	railScopes := make([]ValidationScope, 0, 12)
	for i := range 10 {
		railScopes = append(railScopes, ValidationScope{Kind: ValidationScopeType, Key: fmt.Sprintf("Type%d", i)})
	}
	railScopes = append(railScopes,
		ValidationScope{Kind: ValidationScopeInterface, Key: "IfaceA"},
		ValidationScope{Kind: ValidationScopeInterface, Key: "IfaceB"},
	)
	impls := map[string][]string{
		"IfaceA": {"Type0", "Type1", "Type2", "Type3", "Type4"},
		"IfaceB": {"Type5", "Type6", "Type7", "Type8", "Type9"},
	}

	for _, analyzed := range []bool{false, true} {
		if analyzed {
			_, err = store.db.ExecContext(ctx, "ANALYZE")
			require.NoError(t, err)
		}
		t.Run(fmt.Sprintf("note_fast_path/analyzed=%v", analyzed), func(t *testing.T) {
			for _, availability := range []string{"", ValidationRepairAvailabilityAny} {
				norm, normErr := normalizeValidationScopeSummaryRequest(ValidationScopeSummaryRequest{
					Generation: gen, Scopes: noteScopes, Filter: ValidationDiagnosticFilter{RepairAvailability: availability},
				})
				require.NoError(t, normErr)
				query, args := validationScopeIssueCountsSQL(norm)
				plan := explainQueryPlan(t, store, query, args)
				require.Contains(t, plan, "SEARCH p USING COVERING INDEX idx_validation_diagnostic_paths_scope (generation=? AND path=?)")
				require.NotContains(t, plan, "SCAN p")
				require.NotContains(t, plan, "validation_diagnostics")
				require.NotContains(t, plan, "validation_action_issues")
				require.NotContains(t, plan, "AUTOMATIC")
			}
		})
		t.Run(fmt.Sprintf("rail_unfiltered/analyzed=%v", analyzed), func(t *testing.T) {
			for _, availability := range []string{"", ValidationRepairAvailabilityAny} {
				norm, normErr := normalizeValidationScopeSummaryRequest(ValidationScopeSummaryRequest{
					Generation: gen, Scopes: railScopes,
					Filter: ValidationDiagnosticFilter{RepairAvailability: availability, InterfaceImplementors: impls},
				})
				require.NoError(t, normErr)
				query, args := validationScopeIssueCountsSQL(norm)
				require.NotContains(t, query, "JOIN validation_diagnostics d ON d.generation = ? AND d.issue_key = c.issue_key",
					"normalized repair filter 'any' must use unrestricted count-only path")
				plan := explainQueryPlan(t, store, query, args)
				require.NotContains(t, plan, "validation_action_issues")
			}
		})
		t.Run(fmt.Sprintf("note_filtered_falls_back/analyzed=%v", analyzed), func(t *testing.T) {
			norm, normErr := normalizeValidationScopeSummaryRequest(ValidationScopeSummaryRequest{
				Generation: gen, Scopes: noteScopes,
				Filter: ValidationDiagnosticFilter{RepairAvailability: ValidationRepairAvailabilityApplicable},
			})
			require.NoError(t, normErr)
			query, args := validationScopeIssueCountsSQL(norm)
			require.Contains(t, query, "JOIN validation_diagnostics d ON d.generation = ? AND d.issue_key = c.issue_key")
			plan := explainQueryPlan(t, store, query, args)
			require.Contains(t, plan, "validation_diagnostics")
		})
	}
}
