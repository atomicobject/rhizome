package operations

import (
	"context"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/idalloc"
)

// AllocateNextID allocates from the current published identifier pool.
func AllocateNextID(ctx context.Context, runtime *ontology.Runtime, request idalloc.Request) (*idalloc.Result, error) {
	if runtime == nil || !runtime.Ready || runtime.Schema == nil || runtime.Store == nil {
		return nil, idalloc.ErrSchemaMissing
	}
	if request.Count > idalloc.MaxBatchCount {
		request.Count = idalloc.MaxBatchCount
	}
	return idalloc.AllocateRequest(ctx, runtime.Schema, runtime.Store, request)
}
