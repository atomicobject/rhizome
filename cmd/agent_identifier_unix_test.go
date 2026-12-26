//go:build unix

package cmd

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/stretchr/testify/require"
)

func TestAgentIdentifiersRejectIncompleteDiscovery(t *testing.T) {
	vault := setupAgentTestVault(t, nextIDFixtureFiles())
	indexOntologyTestVault(t, vault.path)
	dir := filepath.Join(vault.path, "specs")
	require.NoError(t, os.Chmod(dir, 0))
	t.Cleanup(func() { require.NoError(t, os.Chmod(dir, 0o755)) })
	if _, err := os.ReadDir(dir); err == nil {
		t.Skip("user can read mode 000 directories")
	}
	ctx := vaultconfig.WithEnv(t.Context(), vault.env)
	opts := newRuntimeOptionsForTest(t)
	opts.vaultName = vault.name
	result, err := opts.allocateAgentNextID(ctx, "Spec", 1, nil)
	require.ErrorIs(t, err, os.ErrPermission)
	require.ErrorContains(t, err, "discover current projection: ")
	require.Nil(t, result)
	stdout, stderr, err := runRootCLI(t, ctx, []string{"agent", "ontology-authoring-guide", "--vault", vault.name, "--type", "Spec"})
	require.NoError(t, err, stderr)
	require.Contains(t, stdout, "## Spec")
	require.NotContains(t, stdout, "next available id:")
}

func TestAgentNextIDSkipsNamedPipe(t *testing.T) {
	vault := setupAgentTestVault(t, nextIDFixtureFiles())
	path := filepath.Join(vault.path, "specs", "pipe.md")
	require.NoError(t, syscall.Mkfifo(path, 0o600))
	hold, err := os.OpenFile(path, os.O_RDWR, 0)
	require.NoError(t, err)
	defer hold.Close()
	ctx, cancel := context.WithTimeout(vaultconfig.WithEnv(t.Context(), vault.env), 5*time.Second)
	defer cancel()
	// Release a blocked read if discovery ever admits the pipe again.
	stop := context.AfterFunc(ctx, func() { _ = hold.Close() })
	defer stop()
	opts := newRuntimeOptionsForTest(t)
	opts.vaultName = vault.name
	result, err := opts.allocateAgentNextID(ctx, "Spec", 1, nil)
	require.NoError(t, err)
	require.Equal(t, "SPEC-0008", result.Next)
}
