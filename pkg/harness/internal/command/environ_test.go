package command

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEnvironSetsAndRemovesInOrder(t *testing.T) {
	base := []string{"KEEP=1", "DROP=parent", "RESET=old"}
	env := Environ(base, []string{"DROP", "RESET", "RESET=new", "ADDED=a=b", "MISSING"})
	require.Equal(t, []string{"KEEP=1", "RESET=new", "ADDED=a=b"}, env)
	require.Equal(t, []string{"KEEP=1", "DROP=parent", "RESET=old"}, base, "base is not modified")
}

func TestRunnerRemovesBareNamesFromTheChild(t *testing.T) {
	t.Setenv("HARNESS_HELPER_PARENT", "inherited")
	spec := commandHelperSpec(t, "env", "")
	spec.Env = []string{"HARNESS_HELPER_PARENT", "HARNESS_HELPER_ADDED=yes"}
	result, err := (OSRunner{Label: "fixture command"}).Run(t.Context(), spec)
	require.NoError(t, err)
	require.Equal(t, "command stdout parent=false: added=yes", result.Stdout)
}
