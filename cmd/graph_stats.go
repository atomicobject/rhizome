package cmd

import (
	"cmp"
	"fmt"
	actions "github.com/atomicobject/rhizome/pkg/app/operations"
	"sort"
	"strings"

	vaultgraph "github.com/atomicobject/rhizome/pkg/graph"
	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/spf13/cobra"
)

func (commandOptions *graphInvocationOptions) makeGraphStatsCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "degrees",
		Aliases: []string{"stats"},
		Short:   "Show wikilink in/out degree counts for all notes",
		RunE: func(cmd *cobra.Command, args []string) error {
			selectedVault := commandOptions.vaultName
			if selectedVault == "" {
				vault := &repoconfig.Vault{Env: commandEnvFromContext(cmd.Context()).Config}
				defaultName, err := vault.DefaultName()
				if err != nil {
					return err
				}
				selectedVault = defaultName
			}

			vault := repoconfig.Vault{Env: commandEnvFromContext(cmd.Context()).Config, Name: selectedVault}
			note := obsidian.Note{}
			noteMetadata, err := newNoteMetadataIndexer()
			if err != nil {
				return err
			}

			analysis, err := actions.GraphAnalysis(&vault, &note, actions.GraphAnalysisParams{
				UseConfig:    true,
				NoteMetadata: noteMetadata,
				Options: vaultgraph.GraphAnalysisOptions{
					WikilinkOptions: markdownsyntax.WikilinkOptions{
						SkipAnchors: commandOptions.graphSkipAnchors,
						SkipEmbeds:  commandOptions.graphSkipEmbeds,
					},
					MinDegree:         commandOptions.graphMinDegree,
					MutualOnly:        commandOptions.graphMutualOnly,
					RecencyCascade:    commandOptions.graphRecencyCascade,
					RecencyCascadeSet: true,
				},
				ExcludePatterns: commandOptions.graphExcludePatterns,
				IncludePatterns: commandOptions.graphIncludePatterns,
			})
			if err != nil {
				return err
			}

			vaultPath, err := vault.Path()
			if err != nil {
				return err
			}

			fmt.Fprintf(cmd.OutOrStdout(), "Graph for vault %q (%s)\n", selectedVault, vaultPath)
			fmt.Fprintf(cmd.OutOrStdout(), "Nodes: %d  Edges: %d  Orphans: %d  Communities: %d\n\n", analysis.Stats.NodeCount, analysis.Stats.EdgeCount, len(analysis.Orphans), len(analysis.Communities))

			printTopNodes(cmd, analysis, commandOptions.graphLimit, commandOptions.graphShowAll)

			return nil
		},
	}
}

func (commandOptions *graphInvocationOptions) registerGraphStatsCommands(graphStatsCmd, graphCmd *cobra.Command) {
	graphStatsCmd.Flags().BoolVar(&commandOptions.graphSkipAnchors, "skip-anchors", false, "skip wikilinks that contain anchors (e.g. [[Note#Section]])")
	graphStatsCmd.Flags().BoolVar(&commandOptions.graphSkipEmbeds, "skip-embeds", false, "skip embedded wikilinks (e.g. ![[Embedded Note]])")

	graphCmd.AddCommand(graphStatsCmd)
}

func printTopNodes(cmd *cobra.Command, analysis *vaultgraph.GraphAnalysis, limit int, showAll bool) {
	if analysis == nil || len(analysis.Nodes) == 0 {
		return
	}

	nodes := make([]vaultgraph.GraphNode, 0, len(analysis.Nodes))
	for _, n := range analysis.Nodes {
		nodes = append(nodes, n)
	}

	max := limit
	if showAll {
		max = len(nodes)
	}
	if max > len(nodes) {
		max = len(nodes)
	}

	printTop := func(heading string, compare func(a, b *vaultgraph.GraphNode) int, details func(vaultgraph.GraphNode) string) {
		sort.Slice(nodes, func(i, j int) bool {
			if order := compare(&nodes[i], &nodes[j]); order != 0 {
				return order > 0
			}
			return nodes[i].Path < nodes[j].Path
		})
		fmt.Fprintf(cmd.OutOrStdout(), "Top %d by %s:\n", max, heading)
		for i := 0; i < max; i++ {
			fmt.Fprintf(cmd.OutOrStdout(), "  %d) %s %s\n", i+1, nodes[i].Path, details(nodes[i]))
		}
		if !showAll && len(nodes) > max {
			fmt.Fprintf(cmd.OutOrStdout(), "  ... (%d more)\n", len(nodes)-max)
		}
	}
	tagSuffix := func(n vaultgraph.GraphNode) string {
		if len(n.Tags) == 0 {
			return ""
		}
		return " tags:" + strings.Join(n.Tags, ",")
	}

	printTop("authority (cornerstone concepts)",
		func(a, b *vaultgraph.GraphNode) int { return cmp.Compare(a.Authority, b.Authority) },
		func(n vaultgraph.GraphNode) string {
			return fmt.Sprintf("auth=%.4f hub=%.4f in=%d out=%d community=%s%s", n.Authority, n.Hub, n.Inbound, n.Outbound, n.Community, tagSuffix(n))
		})
	fmt.Fprintln(cmd.OutOrStdout())
	printTop("hub (index/MOC notes)",
		func(a, b *vaultgraph.GraphNode) int { return cmp.Compare(a.Hub, b.Hub) },
		func(n vaultgraph.GraphNode) string {
			return fmt.Sprintf("hub=%.4f auth=%.4f in=%d out=%d community=%s%s", n.Hub, n.Authority, n.Inbound, n.Outbound, n.Community, tagSuffix(n))
		})
	fmt.Fprintln(cmd.OutOrStdout())
	printTop("inbound links",
		func(a, b *vaultgraph.GraphNode) int { return cmp.Compare(a.Inbound, b.Inbound) },
		func(n vaultgraph.GraphNode) string {
			return fmt.Sprintf("in=%d out=%d auth=%.4f hub=%.4f community=%s", n.Inbound, n.Outbound, n.Authority, n.Hub, n.Community)
		})
	fmt.Fprintln(cmd.OutOrStdout())
	printTop("outbound links",
		func(a, b *vaultgraph.GraphNode) int { return cmp.Compare(a.Outbound, b.Outbound) },
		func(n vaultgraph.GraphNode) string {
			return fmt.Sprintf("out=%d in=%d auth=%.4f hub=%.4f community=%s", n.Outbound, n.Inbound, n.Authority, n.Hub, n.Community)
		})
}
