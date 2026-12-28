package operations

import (
	"context"
	"errors"
	"testing"

	ontologyquery "github.com/atomicobject/rhizome/pkg/ontology/query"
	"github.com/atomicobject/rhizome/pkg/vault/identity"
	"github.com/stretchr/testify/require"
)

func TestCurrentUserLookupFromQueryResult(t *testing.T) {
	t.Parallel()
	lookup, err := CurrentUserLookupFromQueryResult(ontologyquery.Result{Data: map[string]any{
		"resolve": map[string]any{
			"found":        true,
			"path":         "people/ada.md",
			"title":        "Ada Quist",
			"resolvedType": identity.CurrentUserType,
			"ref":          map[string]any{"ref": "people/ada.md"},
		},
	}})
	require.NoError(t, err)
	require.Equal(t, CurrentUserLookup{
		Found: true, ResolvedRef: "people/ada.md", Path: "people/ada.md", Title: "Ada Quist", TypeName: identity.CurrentUserType,
	}, lookup)
}

func TestCurrentUserServiceShowAndSet(t *testing.T) {
	t.Parallel()
	vaultRoot := t.TempDir()
	service := CurrentUserService{}

	missing, err := service.Show(vaultRoot)
	require.NoError(t, err)
	require.Equal(t, identity.MissingResolution(), missing)

	set, err := service.Set(vaultRoot, "people/ada.md")
	require.NoError(t, err)
	require.Equal(t, identity.Resolution{Configured: true, Ref: "people/ada.md", Source: identity.CurrentUserPath(vaultRoot)}, set)

	shown, err := service.Show(vaultRoot)
	require.NoError(t, err)
	require.Equal(t, set, shown)
}

func TestCurrentUserServiceValidate(t *testing.T) {
	t.Parallel()
	vaultRoot := t.TempDir()
	_, err := identity.WriteCurrentUser(vaultRoot, "people/ada.md")
	require.NoError(t, err)

	service := CurrentUserService{Lookup: func(ctx context.Context, ref string) (CurrentUserLookup, error) {
		require.Equal(t, "people/ada.md", ref)
		return CurrentUserLookup{Found: true, ResolvedRef: ref, Path: ref, Title: "Ada Quist", TypeName: identity.CurrentUserType}, nil
	}}
	result, err := service.Validate(context.Background(), vaultRoot)
	require.NoError(t, err)
	require.Empty(t, result.ErrorCode)
	require.Equal(t, "Ada Quist", result.Title)
}

func TestCurrentUserServiceValidatePropagatesLookupError(t *testing.T) {
	t.Parallel()
	vaultRoot := t.TempDir()
	_, err := identity.WriteCurrentUser(vaultRoot, "people/ada.md")
	require.NoError(t, err)

	service := CurrentUserService{Lookup: func(context.Context, string) (CurrentUserLookup, error) {
		return CurrentUserLookup{}, errors.New("lookup failed")
	}}
	_, err = service.Validate(context.Background(), vaultRoot)
	require.EqualError(t, err, "lookup failed")
}
