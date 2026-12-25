package cmd

import (
	"testing"

	"github.com/atomicobject/rhizome/pkg/app/mcp"
	"github.com/atomicobject/rhizome/pkg/app/oneshotruntime"
	"github.com/stretchr/testify/require"
)

// TestAgentOperationIntelStorePolicyForPlan pins the exact IntelStorePolicy
// outcome for every agent operation and request-plan variant so live note-state
// plans never change store-access fallback semantics.
func TestAgentOperationIntelStorePolicyForPlan(t *testing.T) {
	registry := oneshotruntime.DefaultRegistry()

	tests := []struct {
		name        string
		operationID oneshotruntime.OperationID
		args        map[string]any
		useDeclared bool
		want        mcp.IntelStorePolicy
	}{
		// Static read-only code-index plans
		{name: "file-context", operationID: "agent.file-context", useDeclared: true, want: mcp.IntelStoreManagedReadOnly},
		{name: "code-symbol", operationID: "agent.code-symbol", useDeclared: true, want: mcp.IntelStoreManagedReadOnly},
		{name: "code-references", operationID: "agent.code-references", useDeclared: true, want: mcp.IntelStoreManagedReadOnly},
		{name: "external-references", operationID: "agent.external-references", useDeclared: true, want: mcp.IntelStoreManagedReadOnly},
		{name: "graph-path", operationID: "agent.graph-path", useDeclared: true, want: mcp.IntelStoreManagedReadOnly},
		{name: "code-rationale", operationID: "agent.code-rationale", useDeclared: true, want: mcp.IntelStoreManagedReadOnly},

		// Static runtime-free plans
		{name: "check-paths", operationID: "agent.check-paths", useDeclared: true, want: mcp.IntelStoreFallbackAllowed},
		{name: "evaluate-batch", operationID: "agent.evaluate-batch", useDeclared: true, want: mcp.IntelStoreFallbackAllowed},
		{name: "evaluate", operationID: "agent.evaluate", useDeclared: true, want: mcp.IntelStoreFallbackAllowed},
		{name: "generate", operationID: "agent.generate", useDeclared: true, want: mcp.IntelStoreFallbackAllowed},

		// Exempt live read-write plan: must keep IntelStoreFallbackAllowed even with NoteStateLive
		{name: "code-symbol-context exemption", operationID: "agent.code-symbol-context", useDeclared: true, want: mcp.IntelStoreFallbackAllowed},
		{name: "code-symbol-context nil plan", operationID: "agent.code-symbol-context", want: mcp.IntelStoreFallbackAllowed},

		// Request-derived plans
		{name: "semantic-query", operationID: "agent.semantic-query", want: mcp.IntelStoreManagedReadOnly},
		{name: "files plain live", operationID: "agent.files", args: map[string]any{oneshotruntime.FilesRequestPlanHasPathInputsArg: false}, want: mcp.IntelStoreNoFallback},
		{name: "files depth-0 backlinks", operationID: "agent.files", args: map[string]any{oneshotruntime.FilesRequestPlanHasPathInputsArg: false, oneshotruntime.FilesRequestPlanIncludeBacklinksArg: true}, want: mcp.IntelStoreManagedReadOnly},
		{name: "files depth-0 code path", operationID: "agent.files", args: map[string]any{oneshotruntime.FilesRequestPlanHasPathInputsArg: true}, want: mcp.IntelStoreManagedReadOnly},
		{name: "files graph depth>0", operationID: "agent.files", args: map[string]any{"maxDepth": 1}, want: mcp.IntelStoreManagedReadOnly},
		{name: "list-tags", operationID: "agent.list-tags", want: mcp.IntelStoreManagedReadOnly},
		{name: "list-properties", operationID: "agent.list-properties", want: mcp.IntelStoreManagedReadOnly},
		{name: "community-list", operationID: "agent.community-list", want: mcp.IntelStoreManagedReadOnly},
		{name: "vault-health", operationID: "agent.vault-health", want: mcp.IntelStoreManagedReadOnly},
		{name: "report", operationID: "agent.report", args: map[string]any{"op": "doc_coverage"}, want: mcp.IntelStoreManagedReadOnly},
		{name: "vault-context minimal_bootstrap", operationID: "agent.vault-context", args: map[string]any{"requestScope": "minimal_bootstrap"}, want: mcp.IntelStoreNoFallback},
		{name: "vault-context indexed_bootstrap", operationID: "agent.vault-context", args: map[string]any{"requestScope": "indexed_bootstrap"}, want: mcp.IntelStoreManagedReadOnly},
		{name: "vault-context rich default", operationID: "agent.vault-context", args: map[string]any{}, want: mcp.IntelStoreManagedReadOnly},
		{name: "find-connections", operationID: "agent.find-connections", args: map[string]any{"note": "Alpha.md"}, want: mcp.IntelStoreManagedReadOnly},
		{name: "node-link", operationID: "agent.node-link", want: mcp.IntelStoreFallbackAllowed},
		{name: "note-rename-heading", operationID: "agent.note-rename-heading", want: mcp.IntelStoreFallbackAllowed},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var plan *oneshotruntime.Plan
			if tc.useDeclared {
				decl, ok := registry.Declaration(tc.operationID)
				require.True(t, ok, "declaration missing for %s", tc.operationID)
				if decl.StaticPlan != nil {
					plan = decl.StaticPlan
				} else if decl.ExemptionPlan != nil {
					plan = decl.ExemptionPlan
				}
				require.NotNil(t, plan, "expected declared plan for %s", tc.operationID)
			} else if tc.operationID != "agent.code-symbol-context" {
				derived, err := oneshotruntime.RequestPlan(tc.operationID, tc.args)
				require.NoError(t, err)
				plan = &derived
			}
			got := agentOperationIntelStorePolicyForPlan(tc.operationID, plan)
			require.Equal(t, tc.want, got)
		})
	}
}
