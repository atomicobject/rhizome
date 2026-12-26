package cmd

import (
	"context"

	"github.com/atomicobject/rhizome/pkg/app/oneshotruntime"
	actions "github.com/atomicobject/rhizome/pkg/app/operations"
	"github.com/atomicobject/rhizome/pkg/app/validationproduct"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/idalloc"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/spf13/cobra"
)

func (commandOptions *vaultCommandOptions) allocateAgentNextID(ctx context.Context, typeName string, count int, paths []string) (*idalloc.Result, error) {
	vaultDef, err := commandOptions.vaultDefOrDefaultContext(ctx)
	if err != nil {
		return nil, err
	}
	schema, err := ontoschema.LoadSchema(vaultDef.BasePath())
	if err != nil {
		return nil, err
	}
	request := idalloc.Request{Type: typeName, Count: count, Paths: paths}
	if result, err := idalloc.ValidateRequest(schema, request); err != nil {
		return result, err
	}
	runtime, cleanup, err := commandOptions.openAgentIdentifierRuntime(ctx)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	return actions.AllocateNextID(ctx, runtime, request)
}

func (commandOptions *vaultCommandOptions) openAgentIdentifierRuntime(ctx context.Context) (*ontology.Runtime, func(), error) {
	vaultDef, _, err := commandVault(ctx, commandOptions.vaultName).ResolveConfiguration(nil)
	if err != nil {
		return nil, nil, err
	}
	metadata, err := newNoteMetadataIndexer()
	if err != nil {
		return nil, nil, err
	}
	if liveOwnerProjectionCurrent(ctx, vaultDef.BasePath()) {
		runtime, cleanup, err := ontology.OpenPublishedRuntime(ctx, metadata, vaultDef)
		if err == nil && runtime.Ready {
			return runtime, cleanup, nil
		}
		if cleanup != nil {
			cleanup()
		}
	}

	var projection *validationproduct.ValidationProjectionResult
	if oneshotruntime.IdentifierProjectionOwner(vaultDef.Includes) == oneshotruntime.CompositionValidationProduct {
		projection, err = validationproduct.RefreshValidationProjection(ctx, validationproduct.ValidationProjectionRequest{
			VaultDef: vaultDef, NoteMetadata: metadata, Target: validationproduct.ValidationProjectionLive,
		})
		if err != nil {
			// Before the first note, there is no delta to initialize metadata.
			// Only the full publisher can certify that empty inventory.
			notes, listErr := (&obsidian.Note{}).GetNotesListContext(ctx, vaultDef)
			if listErr != nil || len(notes) != 0 {
				return nil, nil, err
			}
		}
	}
	var runtime *ontology.Runtime
	var cleanup func()
	if projection != nil {
		cleanup = func() { _ = projection.Close() }
		runtime, err = ontology.PublishedRuntimeWithStore(ctx, metadata, vaultDef, projection.Runtime.Store)
	} else {
		live, liveErr := commandOptions.buildOntologyQueryLiveRuntime(ctx, oneshotruntime.OntologyQueryPlan(false, false))
		if liveErr != nil {
			return nil, nil, liveErr
		}
		cleanup = func() { _ = live.Close() }
		runtime, err = ontology.PublishedRuntimeWithStore(ctx, live.NoteMetadataIndexer(), live.VaultDef, live.IntelStore())
	}
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	return runtime, cleanup, nil
}

func (commandOptions *vaultCommandOptions) newAgentNextIDCmd() *cobra.Command {
	var typeName string
	var count int
	var paths []string
	cmd := &cobra.Command{
		Use:   "next-id",
		Short: "Allocate the next identifier for a typed note family",
		RunE: func(cmd *cobra.Command, args []string) error {
			result, err := commandOptions.allocateAgentNextID(cmd.Context(), typeName, count, paths)
			if err != nil {
				writeNextIDError(err, result)
				return silentExitError{code: 1}
			}
			if err := writeAgentPayload(cmd, result); err != nil {
				return err
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&typeName, "type", "", "ontology type to allocate the next id for (required)")
	cmd.Flags().IntVar(&count, "count", 1, "number of sequential ids to allocate in one batch")
	cmd.Flags().StringArrayVar(&paths, "path", nil, "prospective vault-relative note path (repeatable for filename-derived ids)")
	_ = cmd.MarkFlagRequired("type")
	return cmd
}

// writeNextIDError emits a stable JSON error envelope so skills can branch on
// the typed code. Falls back to the generic agent error shape for unexpected
// runtime/IO failures.
func writeNextIDError(err error, result *idalloc.Result) {
	code := idalloc.ErrorCode(err)
	if code == "" || code == "internal_error" {
		writeAgentError(err)
		return
	}
	payload := map[string]any{
		"error": err.Error(),
		"code":  code,
	}
	if result != nil {
		payload["type"] = result.Type
		payload["strategy"] = result.Strategy
		if len(result.Paths) > 0 {
			payload["paths"] = result.Paths
		}
	}
	writeAgentJSONError(payload)
}
