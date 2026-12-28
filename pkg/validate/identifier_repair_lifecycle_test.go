package validate

import (
	"context"
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"testing"
)

func TestIdentifierRepairAdapterAllowsClosedEffortInboundBrokenLinkRepair(t *testing.T) {
	t.Parallel()
	const closedPath = "efforts/closed.md"
	const closedContent = "---\ntype: EffortNote\nstatus: complete\n---\n# Closed\n[[specs/SPEC-0001-loser]]\n"
	fixture := buildIdentifierRepairAdapterFixtureWithFiles(t, map[string]string{
		closedPath: closedContent,
	})
	plan, err := BuildIdentifierRepairPlan(context.Background(), fixture.runCtx, fixture.assembly, fixture.bindings)
	require.NoError(t, err)

	operation := identifierRepairOperationForPath(t, plan, closedPath)
	require.Equal(t, LifecycleAllowed, operation.Lifecycle.Decision)
	require.Len(t, operation.LifecycleClaims, 1)
	claim := operation.LifecycleClaims[0]
	require.Equal(t, LifecycleEditBrokenLink, claim.Kind)
	require.Equal(t, "specs/SPEC-0001-loser", claim.ExpectedText)
	require.Equal(t, "specs/SPEC-0002-loser", claim.Replacement)
	require.Equal(t, claim.ExpectedText, closedContent[claim.StartByte:claim.EndByte])

	execution, err := ApplyIdentifierRepairPlan(context.Background(), fixture.runCtx, plan, fixture.assembly, fixture.bindings, ApplyOptions{
		Fix: true, NonInteractive: true,
		PostApplyRefresher: &identifierRepairRuntimeRefresher{t: t, runCtx: fixture.runCtx},
	})
	require.NoError(t, err)
	require.Equal(t, []string{fixture.bindings[0].Action.ID}, execution.Applied)
	content, err := os.ReadFile(filepath.Join(fixture.root, filepath.FromSlash(closedPath)))
	require.NoError(t, err)
	require.Contains(t, string(content), "[[specs/SPEC-0002-loser]]")
}

func TestIdentifierRepairAdapterAllowsClosedEffortRekeyAndRenameWithHistoricalAuthority(t *testing.T) {
	t.Parallel()
	fixture := buildClosedEffortIdentifierRepairFixture(t, false)
	plan, err := BuildIdentifierRepairPlan(context.Background(), fixture.runCtx, fixture.assembly, fixture.bindings)
	require.NoError(t, err)
	before, err := os.ReadFile(filepath.Join(fixture.root, filepath.FromSlash(fixture.oldPath)))
	require.NoError(t, err)

	// Without historical authority the protected rekey and rename are skipped
	// and leave the closed effort untouched.
	skipped, err := ApplyIdentifierRepairPlan(context.Background(), fixture.runCtx, plan, fixture.assembly, fixture.bindings, ApplyOptions{
		Fix: true, NonInteractive: true,
		PostApplyRefresher: &identifierRepairRuntimeRefresher{t: t, runCtx: fixture.runCtx},
	})
	require.NoError(t, err)
	require.Equal(t, []string{fixture.bindings[0].Action.ID}, skipped.Skipped)
	require.Empty(t, skipped.Applied)
	require.Equal(t, fixture.bindings[0].Action.IssueKeys, skipped.RemainingIssueKeys)
	require.Len(t, skipped.Transactions, 1)
	require.Equal(t, "skipped_lifecycle", skipped.Transactions[0].Status)
	after, err := os.ReadFile(filepath.Join(fixture.root, filepath.FromSlash(fixture.oldPath)))
	require.NoError(t, err)
	require.Equal(t, before, after)
	_, err = os.Stat(filepath.Join(fixture.root, filepath.FromSlash(fixture.newPath)))
	require.ErrorIs(t, err, os.ErrNotExist)

	execution, err := ApplyIdentifierRepairPlan(context.Background(), fixture.runCtx, plan, fixture.assembly, fixture.bindings, ApplyOptions{
		Fix: true, NonInteractive: true, AllowHistorical: true,
		PostApplyRefresher: &identifierRepairRuntimeRefresher{t: t, runCtx: fixture.runCtx},
	})
	require.NoError(t, err)
	require.Equal(t, []string{fixture.bindings[0].Action.ID}, execution.Applied)
	_, err = os.Stat(filepath.Join(fixture.root, filepath.FromSlash(fixture.oldPath)))
	require.ErrorIs(t, err, os.ErrNotExist)
	content, err := os.ReadFile(filepath.Join(fixture.root, filepath.FromSlash(fixture.newPath)))
	require.NoError(t, err)
	require.Contains(t, string(content), "id: EFF-0002")
	require.Contains(t, string(content), "aliases: [EFF-0002]")
	require.NotContains(t, string(content), "EFF-0001", "the collided identifier must not survive as a loser alias")
}

func TestIdentifierRepairAdapterKeepsMixedClosedEffortLinkAndIdentifierWriteProtected(t *testing.T) {
	t.Parallel()
	fixture := buildClosedEffortIdentifierRepairFixture(t, true)
	plan, err := BuildIdentifierRepairPlan(context.Background(), fixture.runCtx, fixture.assembly, fixture.bindings)
	require.NoError(t, err)

	operation := identifierRepairOperationForPath(t, plan, fixture.oldPath)
	require.Equal(t, RepairOperationWrite, operation.Kind)
	require.Equal(t, LifecycleProtected, operation.Lifecycle.Decision)
	require.Contains(t, operation.Lifecycle.Reason, "uncovered output changes")
	require.Len(t, operation.LifecycleClaims, 1)
	require.Equal(t, LifecycleEditBrokenLink, operation.LifecycleClaims[0].Kind)
	require.Contains(t, string(operation.Content), "id: EFF-0002")
	require.Contains(t, string(operation.Content), "[[efforts/EFF-0002-loser]]")

	execution, err := ApplyIdentifierRepairPlan(context.Background(), fixture.runCtx, plan, fixture.assembly, fixture.bindings, ApplyOptions{
		Fix: true, NonInteractive: true,
		PostApplyRefresher: &identifierRepairRuntimeRefresher{t: t, runCtx: fixture.runCtx},
	})
	require.NoError(t, err)
	require.Len(t, execution.Transactions, 1)
	require.Equal(t, "skipped_lifecycle", execution.Transactions[0].Status)
	content, err := os.ReadFile(filepath.Join(fixture.root, filepath.FromSlash(fixture.oldPath)))
	require.NoError(t, err)
	require.Contains(t, string(content), "id: EFF-0001")
	require.Contains(t, string(content), "[[efforts/EFF-0001-loser]]")
}

func identifierRepairOperationForPath(t *testing.T, plan *RepairPlan, notePath string) RepairOperation {
	t.Helper()
	for _, operation := range plan.Operations {
		if operation.Path == notePath && operation.Kind == RepairOperationWrite {
			return operation
		}
	}
	require.FailNow(t, "identifier repair write operation not found", notePath)
	return RepairOperation{}
}

func buildClosedEffortIdentifierRepairFixture(t *testing.T, selfLink bool) identifierRepairAdapterFixture {
	t.Helper()
	root := t.TempDir()
	writeIdentifierAdapterFile(t, root, ".rhizome/ontology/identifiers.graphql", `
enum EffortStatus { planned active complete archived }
type EffortNote @node(paths: ["efforts/*.md"]) {
  id: String! @field @identifier(preferred: true, prefix: "EFF", separator: "-", pad: 4)
  aliases: [String!] @field
  status: EffortStatus!
  createdAt: DateTime! @field(source: "created-at")
  summary: String!
}
`)
	const oldPath = "efforts/EFF-0001-loser.md"
	writeIdentifierAdapterFile(t, root, "efforts/000-keeper.md", "---\ntype: EffortNote\nid: EFF-0001\naliases: [EFF-0001]\nstatus: active\ncreated-at: 2026-07-15T00:00:00Z\nsummary: Keeper\n---\n# Keeper\n")
	loser := "---\ntype: EffortNote\nid: EFF-0001\naliases: [EFF-0001]\nstatus: complete\ncreated-at: 2026-07-15T00:00:00Z\nsummary: Loser\n---\n# Loser\n"
	if selfLink {
		loser += "[[efforts/EFF-0001-loser]]\n"
	}
	writeIdentifierAdapterFile(t, root, oldPath, loser)
	if !selfLink {
		writeIdentifierAdapterFile(t, root, "notes/inbound.md", "[[efforts/EFF-0001-loser]]\n")
	}

	return buildIdentifierCollisionFixture(t, root, false, identifierCollisionCase{
		prefix: "EFF", typeName: "EffortNote", keeperPath: "efforts/000-keeper.md",
		oldPath: oldPath, newPath: "efforts/EFF-0002-loser.md",
		oldID: "EFF-0001", newID: "EFF-0002",
		action: FixAction{
			ID: "action:duplicate-effort-identifier", Check: CheckIdentifiers, Kind: "resolve_duplicate_identifier",
			Safety: FixSafetySafe, Title: "Resolve duplicate effort identifier", IssueKeys: []string{"issue:duplicate-effort-identifier"},
		},
	})
}
