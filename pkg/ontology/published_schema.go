package ontology

import (
	"context"
	"errors"
	"fmt"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

// ErrNoPublishedSchema reports that the index holds no schema this binary can
// use to read the published rows: none was saved, another materialization
// version wrote it, or it no longer compiles to the hash it was saved under.
var ErrNoPublishedSchema = errors.New("the index has no usable published schema")

// LoadPublishedSchema compiles the authored schema saved with the published
// rows. The result is worth caching by identity.
func LoadPublishedSchema(ctx context.Context, vaultPath string, store *semdb.Store, identity semdb.OntologySchemaIdentity) (*ontoschema.Schema, error) {
	if identity.SchemaHash == "" || identity.MaterializationVersion != OntologyMaterializationVersion {
		return nil, ErrNoPublishedSchema
	}
	saved, err := store.PublishedOntologySchemaFiles(ctx, identity)
	if err != nil {
		return nil, err
	}
	if len(saved) == 0 {
		return nil, ErrNoPublishedSchema
	}
	files := make([]ontoschema.AuthoredFile, len(saved))
	for i, file := range saved {
		files[i] = ontoschema.AuthoredFile{Path: file.Path, SDL: file.SDL}
	}
	schema, err := ontoschema.Compile(vaultPath, files)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoPublishedSchema, err)
	}
	if schema.Hash != identity.SchemaHash || schema.SourceHash != identity.SourceHash {
		return nil, fmt.Errorf("%w: this Rhizome hashes it differently", ErrNoPublishedSchema)
	}
	return schema, nil
}

// SavePublishedSchema saves schema's authored files when the current index has
// none, or has the text from before a documentation or label edit. It writes
// no ontology row.
func SavePublishedSchema(ctx context.Context, store *semdb.Store, writeQueue DeltaWriteQueue, schema *ontoschema.Schema) error {
	var delta semdb.OntologyDelta
	if err := attachPublishedSchema(ctx, store, schema, &delta); err != nil || delta.PublishedSchema == nil {
		return err
	}
	return writeQueue.SubmitOntologyDelta(ctx, delta)
}

// attachPublishedSchema adds schema's authored files to delta unless the index
// already holds them.
func attachPublishedSchema(ctx context.Context, store *semdb.Store, schema *ontoschema.Schema, delta *semdb.OntologyDelta) error {
	identity := semdb.OntologySchemaIdentity{SchemaHash: schema.Hash, SourceHash: schema.SourceHash, MaterializationVersion: OntologyMaterializationVersion}
	if !delta.FullRebuild {
		published, err := store.GetOntologyPublication(ctx)
		if err != nil {
			return err
		}
		if published.Saved == identity {
			return nil
		}
	}
	files := make([]semdb.OntologySchemaFile, len(schema.Authored))
	for i, file := range schema.Authored {
		files[i] = semdb.OntologySchemaFile{Path: file.Path, SDL: file.SDL}
	}
	delta.PublishedSchema = &semdb.PublishedOntologySchema{OntologySchemaIdentity: identity, Files: files}
	return nil
}
