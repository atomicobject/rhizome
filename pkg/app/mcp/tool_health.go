package mcp

import (
	"context"
	"fmt"

	actions "github.com/atomicobject/rhizome/pkg/app/operations"
	vaultgraph "github.com/atomicobject/rhizome/pkg/graph"
	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/mark3labs/mcp-go/mcp"
)

// VaultHealthTool implements the vault_health MCP tool.
func VaultHealthTool(config Config) func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := request.GetArguments()

		staleDays := 90
		if v, ok := args["staleDays"].(float64); ok {
			staleDays = int(v)
		}

		var include []string
		if incRaw, ok := args["include"].([]interface{}); ok {
			for _, v := range incRaw {
				if s, ok := v.(string); ok {
					include = append(include, s)
				}
			}
		}

		skipAnchors, _ := args["skipAnchors"].(bool)
		skipEmbeds, _ := args["skipEmbeds"].(bool)
		includeImages, _ := args["includeImages"].(bool)

		limit := 25
		if v, ok := args["limit"].(float64); ok {
			limit = int(v)
		}

		note := resolveNoteReader(config)

		params := actions.HealthParams{
			StaleDays:             staleDays,
			Include:               include,
			IncludeImages:         includeImages,
			SessionStore:          config.GetIntelStore(),
			NoteMetadata:          config.NoteMetadata,
			MetadataStoreFallback: metadataStoreFallbackPolicy(config),
			WikilinkOptions: markdownsyntax.WikilinkOptions{
				SkipAnchors: skipAnchors,
				SkipEmbeds:  skipEmbeds,
			},
		}

		report, err := actions.VaultHealth(config.Vault, note, params)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("Error analyzing vault health: %s", err)), nil
		}

		// Compute code ref statistics if available
		notesWithCodeRef := 0
		trulyOrphanCount := 0
		if store := config.GetIntelStore(); store != nil {
			codeRefCounts, _ := store.IndexedCodeNoteRefCounts(ctx)
			if len(codeRefCounts) > 0 {
				notesWithCodeRef = len(codeRefCounts)

				// Count truly orphaned notes (graph orphans with no code refs)
				allNotes, _ := store.CurrentNoteMetadataPaths(ctx)
				if len(allNotes) == 0 {
					allNotes, _ = note.GetNotesList(config.VaultDef)
				}
				aliasesByPath, _ := store.CurrentNoteAliases(ctx)
				noteCache := obsidian.BuildNotePathCacheWithAliases(allNotes, aliasesByPath)

				// Get graph stats to find orphans
				stats, _ := vaultgraph.ComputeGraphStats(config.VaultDef, note, markdownsyntax.DefaultWikilinkOptions)
				if stats != nil {
					for _, orphan := range stats.Orphans() {
						normalized := markdownGraphNotePath(orphan)
						// Check for wikilink resolution
						resolved, _ := noteCache.ResolveNote(orphan)
						if resolved != "" {
							normalized = markdownGraphNotePath(resolved)
						}
						// If no code refs, it's truly orphaned
						if codeRefCounts[normalized] == 0 {
							trulyOrphanCount++
						}
					}
				}
			}
		}

		response := VaultHealthResponse{
			Vault:            report.Vault,
			VaultPath:        report.VaultPath,
			AnalyzedAt:       report.AnalyzedAt,
			Stats:            report.Stats,
			NotesWithCodeRef: notesWithCodeRef,
			TrulyOrphanCount: trulyOrphanCount,
		}

		// Apply limit to each category
		response.BrokenLinks = capItems(report.BrokenLinks, limit)
		response.StaleNotes = capItems(report.StaleNotes, limit)
		response.DeadEnds = capItems(report.DeadEnds, limit)
		response.SuggestedMerges = capItems(report.SuggestedMerges, limit)
		response.SurprisingConnections = capItems(report.SurprisingConnections, limit)

		return respondJSON(response, "Error marshaling vault_health result")
	}
}

func capItems[T any](items []T, limit int) []T {
	if limit > 0 && len(items) > limit {
		return items[:limit]
	}
	return items
}

// markdownGraphNotePath keeps the Markdown compatibility rule at the legacy
// graph boundary. Vault health receives orphans from obsidian.ComputeGraphStats,
// which only scans Markdown links; descriptor-only formats are not graph input.
func markdownGraphNotePath(path string) string {
	return string(paths.EnsureNoteExtension(path, ".md"))
}
