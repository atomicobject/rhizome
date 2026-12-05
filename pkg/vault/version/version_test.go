package version

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCompareBuildsOrdering(t *testing.T) {
	rel56 := BuildIdentity{Version: "v0.56.0", Channel: "release"}
	rel57 := BuildIdentity{Version: "v0.57.0", Channel: "release"}
	dev56a := BuildIdentity{Version: "v0.56.0", Channel: "dev", Commit: "aaaaaaaaa"}
	dev56b := BuildIdentity{Version: "v0.56.0", Channel: "dev", Commit: "bbbbbbbbb", Dirty: true}

	order, ok := CompareBuilds(dev56a, rel56)
	require.True(t, ok)
	require.Equal(t, 1, order, "dev build on top of v0.56.0 is strictly newer than release v0.56.0")

	order, ok = CompareBuilds(rel56, dev56a)
	require.True(t, ok)
	require.Equal(t, -1, order, "release v0.56.0 is strictly older than dev v0.56.0")

	order, ok = CompareBuilds(rel57, dev56a)
	require.True(t, ok)
	require.Equal(t, 1, order, "release v0.57.0 is newer than dev v0.56.0")

	order, ok = CompareBuilds(rel56, rel56)
	require.True(t, ok)
	require.Equal(t, 0, order)

	_, ok = CompareBuilds(dev56a, dev56b)
	require.False(t, ok, "two dev builds at the same base semver are incomparable")
}

func TestBuildIdentityDisplay(t *testing.T) {
	require.Equal(t, "v0.56.0", (BuildIdentity{Version: "v0.56.0", Channel: "release"}).Display())
	require.Equal(t, "v0.56.0 (dev abc123456)", (BuildIdentity{Version: "v0.56.0", Channel: "dev", Commit: "abc123456"}).Display())
	require.Equal(t, "v0.56.0 (dev abc123456+dirty, feat/x)", (BuildIdentity{Version: "v0.56.0", Channel: "dev", Commit: "abc123456", Dirty: true, Branch: "feat/x"}).Display())
}
