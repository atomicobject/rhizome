package validationrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/ontology"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

func readOntologySchemaState(
	ctx context.Context,
	store *semdb.Store,
	noteMetadata notemeta.Indexer,
) (semdb.OntologySchemaState, bool, error) {
	if store == nil {
		return semdb.OntologySchemaState{}, false, nil
	}
	providerHash := ""
	if noteMetadata.Validate() == nil {
		if formats, err := noteMetadata.FormatRuntime(); err == nil {
			providerHash = ontology.OntologyProviderHash(formats)
		}
	}
	if providerHash != "" {
		readiness, err := store.GetOntologyReadiness(ctx, providerHash)
		if err != nil {
			return semdb.OntologySchemaState{}, false, fmt.Errorf("read ontology readiness: %w", err)
		}
		return readiness.SchemaState, readiness.Ready, nil
	}
	schemaState, err := store.GetOntologySchemaState(ctx)
	if err != nil {
		return semdb.OntologySchemaState{}, false, fmt.Errorf("read ontology schema state: %w", err)
	}
	return schemaState, false, nil
}

func assembleSchemaDigest(
	schemaState semdb.OntologySchemaState,
	readinessReady bool,
	runtime *ontology.Runtime,
	metadataState semdb.NoteMetadataState,
	onDiskDigest string,
) (string, string, error) {
	schemaIdentity := schemaState.SchemaHash
	if schemaIdentity == "" && runtime != nil && runtime.Schema != nil {
		schemaIdentity = runtime.Schema.Hash
	}
	syncedToNotes := schemaState.NotesHash != "" && schemaState.NotesHash == metadataState.NotesHash
	payload, err := json.Marshal(struct {
		SchemaHash             string `json:"schemaHash,omitempty"`
		Ready                  bool   `json:"ready"`
		ReadinessReady         bool   `json:"readinessReady"`
		MaterializationVersion int    `json:"materializationVersion"`
		ErrorJSON              string `json:"errorJson,omitempty"`
		SyncedToNotes          bool   `json:"syncedToNotes"`
		OnDiskDigest           string `json:"onDiskDigest"`
	}{
		SchemaHash:             schemaIdentity,
		Ready:                  schemaState.Ready,
		ReadinessReady:         readinessReady,
		MaterializationVersion: schemaState.MaterializationVersion,
		ErrorJSON:              schemaState.ErrorJSON,
		SyncedToNotes:          syncedToNotes,
		OnDiskDigest:           onDiskDigest,
	})
	if err != nil {
		return "", "", err
	}
	return schemaIdentity, sha256Hex(payload), nil
}

// firstFingerprintError selects the first deterministic error from concurrent
// fingerprint tasks. When the parent context is not canceled, it prefers real
// failures over cascade context.Canceled errors from sibling cancellation.
func firstFingerprintError(parentCtx context.Context, errs ...error) error {
	if parentCtx.Err() == nil {
		for _, err := range errs {
			if err != nil && !errors.Is(err, context.Canceled) {
				return err
			}
		}
	}
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
