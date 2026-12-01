package agentchat

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/harnesstest"
	"github.com/stretchr/testify/require"
)

type blockingSkillHarness struct {
	harnesstest.Harness
	calls   atomic.Int32
	started chan struct{}
	release chan struct{}
	skills  []harness.Skill
}

func (b *blockingSkillHarness) ListSkills(ctx context.Context, dir string) ([]harness.Skill, error) {
	b.calls.Add(1)
	select {
	case b.started <- struct{}{}:
	default:
	}
	select {
	case <-b.release:
		return b.skills, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestServiceSkillsPerProviderAndCaching(t *testing.T) {
	vaultDir := t.TempDir()
	claudeFake := &harnesstest.Harness{
		StatusResult: harness.Status{Installed: true, LoggedIn: true},
		Skills: []harness.Skill{
			{Name: "claude-only", Description: "Claude skill", Scope: "user"},
			{Name: "rhizome", Description: "Project skill", Scope: "project"},
		},
	}
	codexFake := &harnesstest.Harness{
		StatusResult: harness.Status{Installed: true, LoggedIn: true},
		Skills: []harness.Skill{
			{Name: "codex-only", Description: "Codex skill", Scope: "user"},
		},
	}
	service, err := NewService(context.Background(), vaultDir, map[harness.Kind]harness.Harness{
		harness.KindClaude: claudeFake,
		harness.KindCodex:  codexFake,
	})
	require.NoError(t, err)
	defer service.Close()

	claudeResp, err := service.Skills(context.Background(), harness.KindClaude)
	require.NoError(t, err)
	require.Equal(t, harness.KindClaude, claudeResp.Harness)
	require.Equal(t, []harness.Skill{
		{Name: "claude-only", Description: "Claude skill", Scope: "user"},
		{Name: "rhizome", Description: "Project skill", Scope: "project"},
	}, claudeResp.Skills)
	require.Equal(t, []string{vaultDir}, claudeFake.ListedSkillsDirs)

	// Cached hit does not probe again.
	_, err = service.Skills(context.Background(), harness.KindClaude)
	require.NoError(t, err)
	require.Len(t, claudeFake.ListedSkillsDirs, 1)

	// Codex returns only Codex's skills.
	codexResp, err := service.Skills(context.Background(), harness.KindCodex)
	require.NoError(t, err)
	require.Equal(t, harness.KindCodex, codexResp.Harness)
	require.Equal(t, []harness.Skill{
		{Name: "codex-only", Description: "Codex skill", Scope: "user"},
	}, codexResp.Skills)

	// ForgetHarnessStatus invalidates the cache.
	service.ForgetHarnessStatus()
	_, err = service.Skills(context.Background(), harness.KindClaude)
	require.NoError(t, err)
	require.Len(t, claudeFake.ListedSkillsDirs, 2)

	// Errors report non-fatally with an empty skill list.
	codexFake.SkillsError = errors.New("probe failed")
	service.ForgetHarnessStatus()
	errResp, err := service.Skills(context.Background(), harness.KindCodex)
	require.NoError(t, err)
	require.Empty(t, errResp.Skills)
	require.Contains(t, errResp.Error, "probe failed")

	// Unknown harness is rejected.
	_, err = service.Skills(context.Background(), harness.Kind("unknown"))
	require.Error(t, err)
}

func TestServiceSkillsDeduplicatesConcurrentProbes(t *testing.T) {
	vaultDir := t.TempDir()
	driver := &blockingSkillHarness{
		started: make(chan struct{}, 1),
		release: make(chan struct{}),
		skills:  []harness.Skill{{Name: "rhizome", Description: "Shared"}},
	}
	service, err := NewService(context.Background(), vaultDir, map[harness.Kind]harness.Harness{
		harness.KindClaude: driver,
	})
	require.NoError(t, err)
	defer service.Close()

	var wg sync.WaitGroup
	results := make([]SkillsResponse, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = service.Skills(context.Background(), harness.KindClaude)
		}(i)
	}
	<-driver.started
	close(driver.release)
	wg.Wait()

	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	require.Equal(t, int32(1), driver.calls.Load())
	require.Equal(t, results[0].Skills, results[1].Skills)
}

func TestServiceCloseCancelsInFlightSkillsProbe(t *testing.T) {
	vaultDir := t.TempDir()
	driver := &blockingSkillHarness{
		started: make(chan struct{}, 1),
		release: make(chan struct{}),
	}
	service, err := NewService(context.Background(), vaultDir, map[harness.Kind]harness.Harness{
		harness.KindClaude: driver,
	})
	require.NoError(t, err)

	done := make(chan SkillsResponse, 1)
	go func() {
		resp, _ := service.Skills(context.Background(), harness.KindClaude)
		done <- resp
	}()
	<-driver.started
	require.NoError(t, service.Close())
	resp := <-done
	require.Empty(t, resp.Skills)
	require.Contains(t, resp.Error, "context canceled")
}
