package main

import (
	"context"
	"errors"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
)

func fromStore(src source) restoreFn {
	return func(ctx context.Context, s selection) (readIndex, restoreTimes, error) {
		start := time.Now()
		data, err := src.Get(ctx, s.Object)
		t := restoreTimes{Fetch: time.Since(start)}
		if err != nil {
			return nil, t, errors.New("object retrieval failed")
		}
		reader, stages, err := snapshot.Open(ctx, s.Vault, s.Revision, s.Key, data)
		t.Verify, t.Write, t.Open = stages.Verify, stages.Write, stages.Open
		if err != nil {
			return nil, t, errors.New("revision verification failed")
		}
		return reader, t, nil
	}
}
