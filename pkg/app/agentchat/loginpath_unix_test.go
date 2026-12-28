//go:build !windows

package agentchat

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/harnesstest"
	"github.com/atomicobject/rhizome/pkg/loginpath"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
)

type loginPathHarness struct{ harnesstest.Harness }

func (*loginPathHarness) Status(context.Context) (harness.Status, error) {
	path, err := loginpath.Look("rzm-test-chat-cli")
	return harness.Status{Installed: err == nil, Version: path}, err
}

func TestCheckAgainFindsNewLoginDirectories(t *testing.T) {
	home := t.TempDir()
	shell := filepath.Join(home, "shell")
	require.NoError(t, os.WriteFile(shell, []byte(`#!/bin/sh
echo probe >> "$HOME/probes"
test -f "$HOME/reply" || exit 1
printf '__RZM_LOGIN_PATH__%s' "$(/bin/cat "$HOME/reply")"
`), 0o755))
	t.Setenv("HOME", home)
	t.Setenv("SHELL", shell)
	t.Setenv("PATH", "/usr/bin:/bin")

	ctx := vaultconfig.WithEnv(t.Context(), setTestSettings(t, Settings{}))
	service, err := NewService(ctx, t.TempDir(), map[harness.Kind]harness.Harness{
		harness.KindClaude: &loginPathHarness{},
		harness.KindCodex:  &loginPathHarness{},
	})
	require.NoError(t, err)
	defer service.Close()

	service.ForgetHarnessStatus()
	initial, err := service.Settings(ctx)
	require.NoError(t, err)
	require.False(t, initial.Harnesses[0].Status.Installed)
	for range 2 {
		dir := t.TempDir()
		binary := filepath.Join(dir, "rzm-test-chat-cli")
		require.NoError(t, os.WriteFile(binary, []byte("#!/bin/sh\n"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(home, "reply"), []byte(dir), 0o600))
		service.ForgetHarnessStatus()
		fresh, err := service.Settings(ctx)
		require.NoError(t, err)
		for _, h := range fresh.Harnesses {
			require.True(t, h.Status.Installed, h.Status.LastError)
			require.Equal(t, binary, h.Status.Version)
		}
	}
	probes, err := os.ReadFile(filepath.Join(home, "probes"))
	require.NoError(t, err)
	require.Equal(t, "probe\nprobe\nprobe\n", string(probes))
}
