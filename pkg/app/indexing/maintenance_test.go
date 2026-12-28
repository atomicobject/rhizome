package indexing

import (
	"bytes"
	"context"
	"testing"

	"github.com/atomicobject/rhizome/pkg/diagnostics"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	semdb "github.com/atomicobject/rhizome/pkg/store"

	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

func TestVacuumStatsNeedReclaimUsesMeaningfulFreeSpace(t *testing.T) {
	require.False(t, vacuumStatsNeedReclaim(semdb.VacuumStats{
		PageCount:        1000,
		FreelistCount:    100,
		PageSize:         4096,
		ReclaimableBytes: 100 * 4096,
	}))

	require.True(t, vacuumStatsNeedReclaim(semdb.VacuumStats{
		PageCount:        100000,
		FreelistCount:    20000,
		PageSize:         4096,
		ReclaimableBytes: 20000 * 4096,
	}))

	require.True(t, vacuumStatsNeedReclaim(semdb.VacuumStats{
		PageCount:        100000,
		FreelistCount:    4000,
		PageSize:         4096,
		ReclaimableBytes: 64 * 1024 * 1024,
	}))
}

func TestVacuumStatsNeedReclaimRequiresRatioForModerateFreeSpace(t *testing.T) {
	require.False(t, vacuumStatsNeedReclaim(semdb.VacuumStats{
		PageCount:        100000,
		FreelistCount:    5000,
		PageSize:         4096,
		ReclaimableBytes: 5000 * 4096,
	}))

	require.True(t, vacuumStatsNeedReclaim(semdb.VacuumStats{
		PageCount:        10000,
		FreelistCount:    5000,
		PageSize:         4096,
		ReclaimableBytes: 5000 * 4096,
	}))
}

func TestPersistCodeEmbeddingsConfig_PreservesExplicitDisable(t *testing.T) {
	t.Parallel()

	vault := t.TempDir()

	initial := repoconfig.LocalConfig{
		CodeEmbeddings: &embeddings.Config{Enabled: false, Provider: "code", Model: "code-model"},
	}
	if err := repoconfig.SaveLocalConfig(vault, initial); err != nil {
		t.Fatalf("seed config: %v", err)
	}

	codeCfg := embeddings.DefaultConfig(vault)
	codeCfg.Enabled = false
	codeCfg.Provider = "code"
	codeCfg.Model = "code-model"

	if err := repoconfig.SaveCodeEmbeddingsConfig(vault, codeCfg); err != nil {
		t.Fatalf("persist: %v", err)
	}

	reloaded, err := repoconfig.LoadLocalConfig(vault)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reloaded.CodeEmbeddings == nil {
		t.Fatalf("expected code embeddings block to persist")
	}
	if reloaded.CodeEmbeddings.Enabled {
		t.Fatalf("expected explicit disabled code embeddings to remain disabled")
	}
}

func TestReportIntegrityFailureRetainsWarnEvent(t *testing.T) {
	root := t.TempDir()
	var stderr bytes.Buffer
	recorder, err := diagnostics.Open(root, diagnostics.Options{Stderr: &stderr})
	require.NoError(t, err)
	t.Cleanup(func() { _ = recorder.Close() })
	ctx := diagnostics.WithRecorder(context.Background(), recorder)

	reportIntegrityFailure(ctx, sqliteutil.IntegrityCheckFailed{Result: "fts5: corruption in table \"intel_fts\""})

	events, err := diagnostics.ReadEvents(root, diagnostics.Filter{Subsystem: "indexing"})
	require.NoError(t, err)
	require.Len(t, events.Events, 1)
	event := events.Events[0]
	require.Equal(t, "WARN", event.Level)
	require.Equal(t, "integrity.failed", event.Name)
	require.Equal(t, "corrupt", event.Attributes["reason_code"])
	require.Contains(t, event.Message, "intel_fts")
	require.Contains(t, stderr.String(), "integrity.failed")
}
