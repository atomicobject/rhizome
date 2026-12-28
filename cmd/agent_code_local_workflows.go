package cmd

import (
	"context"

	"github.com/atomicobject/rhizome/pkg/app/agentcode"
	actions "github.com/atomicobject/rhizome/pkg/app/operations"
)

func (commandOptions codeLocalService) QueryRecipe(ctx context.Context, input map[string]any) agentcode.CallOutcome {
	service := actions.CodeModeQueryRecipeService{Recipes: commandOptions.newQueryRecipeService(ctx)}
	return codeModeWorkflowOutcome(service.Call(ctx, input))
}

type commandCodeModeViewFactory struct{ *vaultCommandOptions }

func (commandOptions commandCodeModeViewFactory) Open(ctx context.Context, path string) (actions.CodeModeViewRuntime, func(), error) {
	return commandOptions.buildViewService(ctx, path)
}

func (commandOptions *vaultCommandOptions) callAgentCodeView(ctx context.Context, input map[string]any, readWrite bool) agentcode.CallOutcome {
	service := actions.CodeModeViewService{Factory: commandCodeModeViewFactory{vaultCommandOptions: commandOptions}, ReadWrite: readWrite}
	return codeModeWorkflowOutcome(service.Call(ctx, input))
}

func callAgentCodeValidate(ctx context.Context, input map[string]any, readWrite bool) agentcode.CallOutcome {
	service := actions.CodeModeValidationService{Runner: newProductionValidationRunner(), ReadWrite: readWrite}
	return codeModeWorkflowOutcome(service.Call(ctx, input))
}

func codeModeWorkflowOutcome(outcome actions.CodeModeOutcome) agentcode.CallOutcome {
	return agentcode.CallOutcome{
		OK: outcome.OK, ExitCode: outcome.ExitCode, Payload: outcome.Payload,
		Stdout: outcome.Stdout, Stderr: outcome.Stderr, Diagnostic: outcome.Diagnostic,
	}
}
