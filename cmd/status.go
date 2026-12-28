package cmd

import (
	"github.com/atomicobject/rhizome/pkg/app/cli/status"
	"github.com/spf13/cobra"
)

func registerStatusFamily(rootCmd *cobra.Command) {
	options := &vaultCommandOptions{root: rootCmd}
	statusCmd := &cobra.Command{
		Use:     "status",
		Aliases: []string{"doctor", "health"},
		Short:   "Show whether setup, the index, search and the runtime are in order",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			def, err := options.indexScopeVault(cmd)
			if err != nil {
				return err
			}
			metadata, err := newNoteMetadataIndexer()
			if err != nil {
				return err
			}
			return status.Write(cmd.Context(), cmd.OutOrStdout(), def, metadata)
		},
	}
	statusCmd.Flags().StringVarP(&options.vaultName, "vault", "v", "", "vault name (uses the current folder's vault if unset)")
	rootCmd.AddCommand(statusCmd)
}
