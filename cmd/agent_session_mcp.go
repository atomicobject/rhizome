package cmd

import (
	"os"

	"github.com/atomicobject/rhizome/pkg/app/agentchat/sessionmcp"
	"github.com/spf13/cobra"
)

func newAgentSessionMCPCmd() *cobra.Command {
	return &cobra.Command{Use: "session-mcp", Hidden: true, Args: cobra.NoArgs, RunE: func(command *cobra.Command, _ []string) error {
		token, err := sessionmcp.ReadToken(os.Getenv(sessionmcp.TokenFileEnv))
		if err != nil {
			return err
		}
		return sessionmcp.Serve(command.Context(), command.InOrStdin(), command.OutOrStdout(),
			os.Getenv(sessionmcp.URLEnv), token, os.Getenv(sessionmcp.AskUserEnv) == "1")
	}}
}
