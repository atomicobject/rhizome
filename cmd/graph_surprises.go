package cmd

import (
	"fmt"
	"strings"

	"github.com/atomicobject/rhizome/pkg/app/operations"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/spf13/cobra"
)

func (commandOptions *graphInvocationOptions) makeGraphSurprisesCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "surprises",
		Short: "Surface unexpected connections in the knowledge graph",
		Long: `Analyze the graph to surface non-obvious, cross-community, or cross-type edges
that are most likely to represent surprising or valuable hidden connections.

Edges are scored by unexpectedness: inferred/ambiguous confidence, community
boundaries, code↔note type crossings, and peripheral nodes reaching hubs.`,
		RunE: commandOptions.runGraphSurprises,
	}
}

func (commandOptions *graphInvocationOptions) registerGraphSurprisesCommands(graphSurprisesCmd, graphCmd *cobra.Command) {
	graphSurprisesCmd.Flags().IntVar(&commandOptions.graphSurprisesLimit, "limit", 10, "maximum number of surprising connections to show")
	graphSurprisesCmd.Flags().Float64Var(&commandOptions.graphSurprisesMinScore, "min-score", 2.0, "minimum surprise score to include")
	graphCmd.AddCommand(graphSurprisesCmd)
}

func (commandOptions *graphInvocationOptions) runGraphSurprises(cmd *cobra.Command, args []string) error {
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
	vaultPath, err := vault.Path()
	if err != nil {
		return err
	}

	intelStore, cleanup, err := openOptionalIntelStoreForAnalysis(vaultPath)
	if err != nil {
		return err
	}
	if cleanup != nil {
		defer cleanup()
	}

	if intelStore == nil {
		return fmt.Errorf("no code index found for vault %q; run `rzm index` first", selectedVault)
	}

	conns, err := operations.LoadSurprisingConnections(cmd.Context(), intelStore, commandOptions.graphSurprisesLimit, commandOptions.graphSurprisesMinScore)
	if err != nil {
		return fmt.Errorf("loading graph surprises: %w", err)
	}

	if len(conns) == 0 {
		fmt.Fprintf(cmd.OutOrStdout(), "No surprising connections found (try --min-score 0 to see all).\n")
		return nil
	}

	fmt.Fprintln(cmd.OutOrStdout(), "Surprising connections (scored by unexpectedness):")
	for _, c := range conns {
		fmt.Fprintln(cmd.OutOrStdout())
		fmt.Fprintf(cmd.OutOrStdout(), "  %.1f  %s ←[%s]→ %s\n", c.Score, c.SrcPath, c.EdgeKind, c.DstPath)
		if len(c.Reasons) > 0 {
			fmt.Fprintf(cmd.OutOrStdout(), "       %s\n", strings.Join(c.Reasons, "; "))
		}
	}
	fmt.Fprintln(cmd.OutOrStdout())
	return nil
}
