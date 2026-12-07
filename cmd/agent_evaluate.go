package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/atomicobject/rhizome/pkg/app/agentapi"
	"github.com/atomicobject/rhizome/pkg/app/agentcode"
	"github.com/atomicobject/rhizome/pkg/app/provideraccess"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/spf13/cobra"
)

func (commandOptions *vaultCommandOptions) newAgentEvaluateCmd() *cobra.Command {
	return commandOptions.newAgentJSONStdinCmd("evaluate", "Evaluate supplied state with Jev using typed questions from JSON stdin")
}

// evaluateCredentialsResult is the JSON payload for --check-credentials.
// Reason and Hint are set only when Configured is false, and never carry keys.
type evaluateCredentialsResult struct {
	Configured bool                  `json:"configured"`
	Source     provideraccess.Source `json:"source"`
	Reason     string                `json:"reason,omitempty"`
	Hint       string                `json:"hint,omitempty"`
}

func typeSafeCredentialHint(report provideraccess.Report, team provideraccess.TeamStatus) string {
	expired := !team.SignedIn && team.ExpiresAt != nil && !team.ExpiresAt.IsZero()
	switch report.Reason {
	case "server_signed_out":
		if expired {
			return "Rhizome session expired — run `rzm auth login`"
		}
		return "Rhizome session expired or signed out — run `rzm auth login`"
	case "session_unavailable":
		return "Rhizome team session unavailable — unlock the system keychain or run `rzm auth login`"
	case "key_missing":
		return "TypeSafe key preference is set, but no key is configured — set TYPESAFE_API_KEY or add a key in Settings"
	case "configuration_unavailable", "invalid_preference":
		return "Provider access configuration unavailable — check Provider access in Settings"
	default:
		if expired {
			return "Rhizome session expired — run `rzm auth login` or set TYPESAFE_API_KEY"
		}
		return "No TypeSafe credential configured — run `rzm auth login` or set TYPESAFE_API_KEY"
	}
}

// newAgentEvaluateBatchCmd adds --check-credentials, which reports whether
// Jev has TypeSafe access and where it comes from, so a caller such as a task
// check can decide before it spends anything. It makes no model call and never
// prints a key, and it exits 0 either way.
func (commandOptions *vaultCommandOptions) newAgentEvaluateBatchCmd() *cobra.Command {
	cmd := commandOptions.newAgentJSONStdinCmd("evaluate-batch", "Evaluate independent Jev states from JSON stdin")
	var checkCredentials bool
	cmd.Flags().BoolVar(&checkCredentials, "check-credentials", false, `print {"configured", "source"} (plus "reason" and "hint" when unconfigured) for Jev's TypeSafe access instead of evaluating`)
	evaluate := cmd.RunE
	cmd.RunE = func(command *cobra.Command, args []string) error {
		if !checkCredentials {
			return evaluate(command, args)
		}
		factory := provideraccess.Default()
		report := factory.TypeSafeReport(vaultconfig.FromContext(command.Context()))
		result := evaluateCredentialsResult{
			Configured: report.Source != provideraccess.SourceNone,
			Source:     report.Source,
		}
		if !result.Configured {
			var team provideraccess.TeamStatus
			if report.Reason == "server_signed_out" || report.Reason == "not_configured" {
				team = factory.TeamStatus()
			}
			result.Reason = report.Reason
			result.Hint = typeSafeCredentialHint(report, team)
		}
		return json.NewEncoder(command.OutOrStdout()).Encode(result)
	}
	return cmd
}

func (commandOptions *vaultCommandOptions) newAgentGenerateCmd() *cobra.Command {
	var provider, model, effort, promptFile, schemaFile string
	cmd := &cobra.Command{
		Use:   "generate",
		Short: "Run one tool-free model call through Claude Code or Codex, prompt from stdin or --prompt-file",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			var prompt []byte
			var err error
			if promptFile != "" {
				prompt, err = os.ReadFile(promptFile)
			} else {
				prompt, err = io.ReadAll(command.InOrStdin())
			}
			if err != nil {
				return agentCodeError(fmt.Errorf("read prompt: %w", err))
			}
			input := map[string]any{"prompt": string(prompt)}
			maybeSetString(input, "provider", provider)
			maybeSetString(input, "model", model)
			maybeSetString(input, "effort", effort)
			if schemaFile != "" {
				data, err := os.ReadFile(schemaFile)
				if err != nil {
					return agentCodeError(fmt.Errorf("read schema: %w", err))
				}
				var schema map[string]any
				if err := json.Unmarshal(data, &schema); err != nil {
					return agentCodeError(fmt.Errorf("decode schema: %w", err))
				}
				input["schema"] = schema
			}
			if err := agentapi.ValidateCodeInput("generate", input); err != nil {
				return agentCodeError(err)
			}
			return commandOptions.runAgentJSONTool(command, 0, "generate", input)
		},
	}
	cmd.Flags().StringVar(&provider, "provider", "", "provider CLI to run: claude or codex (default: the agent.harness setting, else the only one installed and signed in)")
	cmd.Flags().StringVar(&model, "model", "", "provider model ID or alias (default: the CLI's configured model)")
	cmd.Flags().StringVar(&effort, "effort", "", "provider reasoning effort, such as low or high")
	cmd.Flags().StringVar(&promptFile, "prompt-file", "", "read the prompt from this file instead of stdin")
	cmd.Flags().StringVar(&schemaFile, "schema", "", "JSON Schema file for a structured result")
	return cmd
}

func (commandOptions *vaultCommandOptions) newAgentJSONStdinCmd(name, summary string) *cobra.Command {
	return &cobra.Command{
		Use: name, Short: summary, Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			data, err := io.ReadAll(io.LimitReader(command.InOrStdin(), agentcode.MaxExecuteCodeBytes+1))
			if err != nil {
				return agentCodeError(fmt.Errorf("read request: %w", err))
			}
			if len(data) > agentcode.MaxExecuteCodeBytes {
				return agentCodeError(fmt.Errorf("request exceeds %d-byte input limit", agentcode.MaxExecuteCodeBytes))
			}
			var input map[string]any
			if err := json.Unmarshal(data, &input); err != nil {
				return agentCodeError(fmt.Errorf("decode request: %w", err))
			}
			if err := agentapi.ValidateCodeInput(strings.ReplaceAll(name, "-", "_"), input); err != nil {
				return agentCodeError(err)
			}
			maybeSetString(input, "sessionId", commandOptions.agentSessionID)
			return commandOptions.runAgentJSONTool(command, 0, strings.ReplaceAll(name, "-", "_"), input)
		},
	}
}
