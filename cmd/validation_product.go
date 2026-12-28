package cmd

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"

	actions "github.com/atomicobject/rhizome/pkg/app/operations"
	"github.com/atomicobject/rhizome/pkg/validate"
	"github.com/spf13/cobra"
)

type validationProductRequest = actions.ValidationProductRequest
type validationProductRunner = actions.ValidationProductRunner

const defaultValidationMaxIssues = 20

type validationProductOptions struct {
	vaultName       string
	maxIssues       int
	skipAnchors     bool
	skipEmbeds      bool
	includeImages   bool
	scopeNote       string
	scopeTarget     string
	scopeRef        string
	apply           bool
	allowHistorical bool
	selectActions   []string
	fromPlan        string
}

// newValidateProductCmdWithRunner builds the human validation surface around
// an injected production runner without owning command registration.
func (commandOptions *vaultCommandOptions) newValidateProductCmdWithRunner(runner validationProductRunner) *cobra.Command {
	runOptions := validationProductOptions{}
	var asJSON bool
	cmd := &cobra.Command{
		Use:           "validate [selector] [path...]",
		Short:         "Run focused or configured vault validation",
		Long:          validationProductLong,
		Args:          cobra.ArbitraryArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			surface, renderer := validationProductOutput(asJSON)
			request := runOptions.request(args, surface, false, asJSON)
			return executeValidationProduct(cmd, runner, request, renderer)
		},
	}
	cmd.PersistentFlags().BoolVar(&asJSON, "json", false, "write the JSON that rzm agent validate writes")
	addValidationProductRunFlags(cmd, &runOptions, true)
	cmd.AddCommand(newValidationProductListCmd(&asJSON))
	cmd.AddCommand(commandOptions.newValidationProductFixCmd(runner, &asJSON, true))
	return cmd
}

// newAgentValidateProductCmdWithRunner builds the JSON-only agent mirror. It
// never carries a confirmation callback; apply is always non-interactive.
func (commandOptions *vaultCommandOptions) newAgentValidateProductCmdWithRunner(runner validationProductRunner) *cobra.Command {
	runOptions := validationProductOptions{}
	asJSON := true
	cmd := &cobra.Command{
		Use:           "validate [selector] [path...]",
		Short:         "Run focused or configured validation as JSON",
		Long:          validationProductLong,
		Args:          cobra.ArbitraryArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			runOptions.vaultName = commandOptions.vaultName
			request := runOptions.request(args, validate.SurfaceAgent, false, true)
			return executeValidationProduct(cmd, runner, request, validationProductRenderJSON)
		},
	}
	cmd.PersistentFlags().Bool("json", true, "accepted because rzm validate takes it; the output is always JSON")
	addValidationProductRunFlags(cmd, &runOptions, false)
	cmd.AddCommand(newValidationProductListCmd(&asJSON))
	cmd.AddCommand(commandOptions.newValidationProductFixCmd(runner, &asJSON, false))
	return cmd
}

// newCIProductCmdWithRunner builds the read-only CI shell without registering
// it. A single enum flag keeps GitHub workflow commands out of JSON output.
func newCIProductCmdWithRunner(runner validationProductRunner) *cobra.Command {
	formatValue := ciFormatSelection{value: string(actions.CIFormatGitHub)}
	var vaultName string
	cmd := &cobra.Command{
		Use:           "ci [selector]",
		Short:         "Run Rhizome content validation for CI",
		Args:          cobra.MaximumNArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if formatValue.count > 1 {
				err := fmt.Errorf("CI format expected exactly one renderer; got %d --format values", formatValue.count)
				fmt.Fprintln(cmd.ErrOrStderr(), err)
				return silentExitError{code: actions.ValidationExitFailure}
			}
			format, err := actions.ParseCIFormat(formatValue.value)
			if err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), err)
				return silentExitError{code: actions.ValidationExitFailure}
			}
			request := validationProductRequest{
				Selectors: append([]string(nil), args...),
				Surface:   validate.SurfaceCI,
				VaultName: vaultName,
				MaxIssues: defaultValidationMaxIssues,
			}
			request.ApplyCommand = buildValidationProductApplyCommand(args, validate.SurfaceLocal, validationProductOptions{vaultName: vaultName})
			if runner == nil {
				return renderCIProductError(cmd, format, fmt.Errorf("validation product runner is not configured"))
			}
			result, err := runner.Run(cmd.Context(), request)
			if err != nil {
				return renderCIProductError(cmd, format, err)
			}
			if err := actions.RenderCI(cmd.OutOrStdout(), format, result); err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), err)
				return silentExitError{code: actions.ValidationExitFailure}
			}
			return validationProductExit(result.ExitCode())
		},
	}
	cmd.Flags().Var(&formatValue, "format", "output format: github or json")
	cmd.Flags().StringVarP(&vaultName, "vault", "v", "", "vault name (uses default if unset)")
	return cmd
}

type ciFormatSelection struct {
	value string
	count int
}

func (selection *ciFormatSelection) Set(value string) error {
	selection.value = value
	selection.count++
	return nil
}

func (selection *ciFormatSelection) String() string {
	return selection.value
}

func (*ciFormatSelection) Type() string {
	return "ci-format"
}

func newValidationProductListCmd(asJSON *bool) *cobra.Command {
	return &cobra.Command{
		Use:           "list",
		Short:         "List validation checks, suites, and prerequisites",
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			catalog := actions.BuildValidationCatalog()
			if !*asJSON {
				_, err := io.WriteString(cmd.OutOrStdout(), actions.RenderValidationCatalogHuman(catalog))
				return err
			}
			payload, err := actions.RenderValidationCatalogJSON(catalog)
			if err != nil {
				return err
			}
			_, err = cmd.OutOrStdout().Write(payload)
			return err
		},
	}
}

func (commandOptions *vaultCommandOptions) newValidationProductFixCmd(runner validationProductRunner, asJSON *bool, includeVault bool) *cobra.Command {
	options := validationProductOptions{}
	cmd := &cobra.Command{
		Use:           "fix [selector] [path...]",
		Short:         "Plan or apply deterministic validation repairs",
		Args:          cobra.ArbitraryArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			surface, renderer := validationProductOutput(*asJSON)
			if !includeVault {
				options.vaultName = commandOptions.vaultName
			}
			selection, err := actions.ResolveValidationApplySelection(options.apply, options.selectActions, options.fromPlan)
			if err != nil {
				return renderValidationProductError(cmd, renderer, err)
			}
			request := options.request(args, surface, true, *asJSON)
			request.ApplySelection = selection
			if request.Apply && !request.NonInteractive {
				request.Confirm = newValidationProductConfirm(cmd)
			}
			return executeValidationProduct(cmd, runner, request, renderer)
		},
	}
	addValidationProductRunFlags(cmd, &options, includeVault)
	cmd.Flags().BoolVar(&options.apply, "apply", false, "apply safe deterministic repairs after planning")
	cmd.Flags().BoolVar(&options.allowHistorical, "allow-historical", false, "allow lifecycle-protected historical edits without bypassing other safety rules")
	cmd.Flags().StringArrayVar(&options.selectActions, "action", nil, "with --apply, apply exactly this reviewed action ID or issue key (repeatable; includes needs_confirmation actions)")
	cmd.Flags().StringVar(&options.fromPlan, "from-plan", "", "with --apply, apply exactly the action IDs or issue keys listed in this file (JSON array or one per line)")
	return cmd
}

func newValidationProductConfirm(cmd *cobra.Command) func(string) (bool, error) {
	reader := bufio.NewReader(cmd.InOrStdin())
	return func(question string) (bool, error) {
		if strings.TrimSpace(question) == "" {
			return false, nil
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s [y/N]: ", question); err != nil {
			return false, err
		}
		line, err := reader.ReadString('\n')
		if err != nil && err != io.EOF {
			return false, err
		}
		answer := strings.ToLower(strings.TrimSpace(line))
		return answer == "y" || answer == "yes", nil
	}
}

func addValidationProductRunFlags(cmd *cobra.Command, options *validationProductOptions, includeVault bool) {
	if includeVault {
		cmd.Flags().StringVarP(&options.vaultName, "vault", "v", "", "vault name (uses default if unset)")
	}
	cmd.Flags().IntVar(&options.maxIssues, "max-issues", defaultValidationMaxIssues, "maximum issues to list per check (0 for unlimited)")
	cmd.Flags().BoolVar(&options.skipAnchors, "skip-anchors", false, "skip wikilinks with anchors for broken-links check")
	cmd.Flags().BoolVar(&options.skipEmbeds, "skip-embeds", false, "skip embedded wikilinks for broken-links check")
	cmd.Flags().BoolVar(&options.includeImages, "include-images", false, "include image links for broken-links check")
	cmd.Flags().StringVar(&options.scopeNote, "scope-note", "", "check only this note, the same as naming its path")
	cmd.Flags().StringVar(&options.scopeTarget, "scope-target", "", "limit fragile-external check to one target note")
	cmd.Flags().StringVar(&options.scopeRef, "scope-ref", "", "limit fragile-external check to one candidate node ref")
}

func (options validationProductOptions) request(args []string, surface validate.ExecutionSurface, repair, nonInteractive bool) validationProductRequest {
	selectors, scope := actions.SplitValidationArgs(args)
	return validationProductRequest{
		Selectors:       selectors,
		Paths:           scope,
		Surface:         surface,
		VaultName:       options.vaultName,
		ApplyCommand:    buildValidationProductApplyCommand(args, surface, options),
		MaxIssues:       options.maxIssues,
		SkipAnchors:     options.skipAnchors,
		SkipEmbeds:      options.skipEmbeds,
		IncludeImages:   options.includeImages,
		ScopeNote:       options.scopeNote,
		ScopeTarget:     options.scopeTarget,
		ScopeRef:        options.scopeRef,
		Repair:          repair,
		Apply:           repair && options.apply,
		AllowHistorical: repair && options.allowHistorical,
		NonInteractive:  nonInteractive,
	}
}

func buildValidationProductApplyCommand(args []string, surface validate.ExecutionSurface, options validationProductOptions) string {
	selectors, scope := actions.SplitValidationArgs(args)
	return actions.BuildValidationProductApplyCommand(validationProductRequest{
		Selectors: selectors, Paths: scope, Surface: surface, VaultName: options.vaultName,
		SkipAnchors: options.skipAnchors, SkipEmbeds: options.skipEmbeds, IncludeImages: options.includeImages,
		ScopeNote: options.scopeNote, ScopeTarget: options.scopeTarget, ScopeRef: options.scopeRef,
		AllowHistorical: options.allowHistorical,
	})
}

const validationProductLong = `Run the default suite, or the suite or check named first (see "validate list").

Any paths limit every check to issues about those notes, files or folders, and
count the issues elsewhere. Paths start at the vault root:

  rzm validate docs/guide.md
  rzm validate broken-links docs/guide.md docs/reference/`

type validationProductRenderer int

const (
	validationProductRenderHuman validationProductRenderer = iota
	validationProductRenderJSON
)

func validationProductOutput(asJSON bool) (validate.ExecutionSurface, validationProductRenderer) {
	if asJSON {
		return validate.SurfaceAgent, validationProductRenderJSON
	}
	return validate.SurfaceLocal, validationProductRenderHuman
}

func executeValidationProduct(cmd *cobra.Command, runner validationProductRunner, request validationProductRequest, renderer validationProductRenderer) error {
	for _, name := range []string{"scope-note", "scope-target", "scope-ref"} {
		if flag := cmd.Flags().Lookup(name); flag != nil && flag.Changed {
			if err := actions.CheckScopeOption("--"+name, flag.Value.String()); err != nil {
				return renderValidationProductError(cmd, renderer, err)
			}
		}
	}
	result, err := runValidationProduct(cmd.Context(), runner, request)
	if err != nil {
		return renderValidationProductError(cmd, renderer, err)
	}
	if renderer == validationProductRenderJSON {
		if err := actions.RenderCI(cmd.OutOrStdout(), actions.CIFormatJSON, result); err != nil {
			return err
		}
	} else {
		if err := actions.RenderValidationResultHuman(cmd.OutOrStdout(), result); err != nil {
			return err
		}
	}
	return validationProductExit(result.ExitCode())
}

func runValidationProduct(ctx context.Context, runner validationProductRunner, request validationProductRequest) (actions.ValidationResult, error) {
	return actions.RunValidationProduct(ctx, runner, request)
}

func renderValidationProductError(cmd *cobra.Command, renderer validationProductRenderer, err error) error {
	if renderer == validationProductRenderJSON {
		_ = actions.RenderCIError(cmd.ErrOrStderr(), actions.CIFormatJSON, err)
	} else {
		fmt.Fprintf(cmd.ErrOrStderr(), "Validation failed: %v\n", err)
	}
	return silentExitError{code: actions.ValidationExitFailure}
}

func renderCIProductError(cmd *cobra.Command, format actions.CIFormat, err error) error {
	_ = actions.RenderCIError(cmd.OutOrStdout(), format, err)
	return silentExitError{code: actions.ValidationExitFailure}
}

func validationProductExit(code int) error {
	if code == actions.ValidationExitClean {
		return nil
	}
	return silentExitError{code: code}
}
