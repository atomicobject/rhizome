package indexing

import (
	"context"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/stretchr/testify/require"
)

type reverseIndexStoreStub struct {
	indexerVersion string
	indexerOK      bool
	indexerErr     error

	reverseVersion string
	reverseOK      bool
	reverseErr     error
}

func (s *reverseIndexStoreStub) IndexerVersion(ctx context.Context) (string, bool, error) {
	return s.indexerVersion, s.indexerOK, s.indexerErr
}

func (s *reverseIndexStoreStub) ReverseIndexVersion(ctx context.Context) (string, bool, error) {
	return s.reverseVersion, s.reverseOK, s.reverseErr
}

func TestEnsureReverseIndexReadiness_NoResetWhenVersionsMatch(t *testing.T) {
	t.Parallel()

	store := &reverseIndexStoreStub{
		indexerVersion: codeanchor.IndexerVersion,
		indexerOK:      true,
		reverseVersion: codeanchor.ReverseIndexVersion,
		reverseOK:      true,
	}

	reset := reverseIndexNeedsRebuild(context.Background(), store, nil)
	require.False(t, reset)
}

func TestEnsureReverseIndexReadiness_ResetsExternalTargetFoundationVersions(t *testing.T) {
	t.Parallel()

	store := &reverseIndexStoreStub{
		indexerVersion: "v1.9.0",
		indexerOK:      true,
		reverseVersion: "v1.1.0",
		reverseOK:      true,
	}

	reset := reverseIndexNeedsRebuild(context.Background(), store, nil)
	require.True(t, reset)
}

func TestEnsureReverseIndexReadiness_ResetsPreExtractionIndexerVersion(t *testing.T) {
	t.Parallel()

	store := &reverseIndexStoreStub{
		indexerVersion: "v1.10.0",
		indexerOK:      true,
		reverseVersion: codeanchor.ReverseIndexVersion,
		reverseOK:      true,
	}

	reset := reverseIndexNeedsRebuild(context.Background(), store, nil)
	require.True(t, reset)
}
