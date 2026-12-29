package cmd

import (
	"fmt"

	vaultgraph "github.com/atomicobject/rhizome/pkg/graph"
	"github.com/spf13/cobra"
)

func (commandOptions *graphInvocationOptions) makeGraphCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "graph",
		Short: "Link graph utilities (wikilinks)",
	}
}

func (commandOptions *graphInvocationOptions) registerGraphCommands(graphCmd, rootCmd *cobra.Command) {
	graphCmd.PersistentFlags().StringVarP(&commandOptions.vaultName, "vault", "v", "", "vault name")
	graphCmd.PersistentFlags().IntVar(&commandOptions.graphLimit, "limit", 100, "max items to show in summaries (authority/hub, communities, clusters)")
	graphCmd.PersistentFlags().BoolVar(&commandOptions.graphShowAll, "all", false, "show full listings instead of summaries")
	graphCmd.PersistentFlags().BoolVar(&commandOptions.graphNoColor, "no-color", false, "disable colored graph output")
	graphCmd.PersistentFlags().StringSliceVar(&commandOptions.graphExcludePatterns, "exclude", nil, "exclude notes matching these patterns (same syntax as list/prompt)")
	graphCmd.PersistentFlags().StringSliceVar(&commandOptions.graphIncludePatterns, "include", nil, "include only notes matching these patterns (same syntax as list/prompt)")
	graphCmd.PersistentFlags().IntVar(&commandOptions.graphMinDegree, "min-degree", 2, "drop notes whose in+out degree is below this number before analysis (0 = no filter)")
	graphCmd.PersistentFlags().BoolVar(&commandOptions.graphMutualOnly, "mutual-only", false, "only consider mutual (bidirectional) links when building the graph")
	graphCmd.PersistentFlags().BoolVar(&commandOptions.graphRecencyCascade, "recency-cascade", true, "cascade inferred recency beyond 1 hop (disable for legacy single-hop)")
	graphCmd.PersistentFlags().BoolVar(&commandOptions.graphTimings, "timings", false, "print graph analysis timings (load/build/hits/label/recency/total)")
	rootCmd.AddCommand(graphCmd)
}

func printTimings(cmd *cobra.Command, t vaultgraph.GraphTimingsMillis) {
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Timings:\n")
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "  load:    %d ms\n", t.LoadEntries)
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "  build:   %d ms\n", t.BuildGraph)
	fmt.Fprintf(cmd.OutOrStdout(), "  hits:    %d ms\n", t.HITS)
	fmt.Fprintf(cmd.OutOrStdout(), "  label:   %d ms\n", t.LabelProp)
	fmt.Fprintf(cmd.OutOrStdout(), "  recency: %d ms\n", t.Recency)
	fmt.Fprintf(cmd.OutOrStdout(), "  total:   %d ms\n", t.Total)
}
