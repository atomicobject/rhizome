package cmd

import (
	"encoding/json"
	"fmt"
	"os"

	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
	"github.com/atomicobject/rhizome/pkg/vault/version"
	"github.com/spf13/cobra"
)

func registerVersionFamily(rootCmd *cobra.Command) {
	var asJSON bool
	versionCmd := &cobra.Command{
		Use:   "version",
		Short: "Print Rhizome build version and channel information",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			id := version.Current()
			if exe, err := os.Executable(); err == nil {
				id.BuildID = appruntime.BuildID(version.Version, exe)
			}
			if asJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				return enc.Encode(id)
			}
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "rzm version %s\n", id.Display())
			return err
		},
	}
	versionCmd.Flags().BoolVar(&asJSON, "json", false, "output structured build identity as JSON")
	rootCmd.AddCommand(versionCmd)
}
