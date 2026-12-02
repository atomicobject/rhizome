package cmd

import (
	"encoding/json"

	initactions "github.com/atomicobject/rhizome/pkg/app/cli/init"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/spf13/cobra"
)

func (commandOptions *vaultCommandOptions) makeConfigAddNoteIncludesCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "add-note-includes PATTERN...",
		Short: "Append note include patterns to .rhizome/config.yml",
		Long: `Append note include patterns to the .rhizome/config.yml found from the
working directory, skipping patterns already listed, and print the appended
patterns as JSON: {"added": [...]}. An absent list starts with **/*.md.

Used by module scripts, such as the AO KB binding compiler, that compute which
sources indexing needs.`,
		Hidden:       true,
		SilenceUsage: true,
		Args:         cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd, err := commandEnvFromContext(cmd.Context()).Getwd()
			if err != nil {
				return err
			}
			root, _, err := repoconfig.FindLocalConfig(cwd)
			if err != nil {
				return err
			}
			added, err := initactions.AddNoteIncludes(cmd.Context(), root, args)
			if err != nil {
				return err
			}
			if added == nil {
				added = []string{}
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string][]string{"added": added})
		},
	}
}
