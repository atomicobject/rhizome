package init

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	appupdate "github.com/atomicobject/rhizome/pkg/app/update"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/atomicobject/rhizome/pkg/vault/version"
	"github.com/stretchr/testify/require"
)

func TestDevBuildInitNeverAutoPinsReleaseOrDownloadsPinnedBinary(t *testing.T) {
	setTestChannel(t, "dev")
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv

	originalInstall := installPinnedBinary
	installPinnedBinary = func(context.Context, appupdate.EnsureOptions) error {
		t.Fatal("dev build must never download a release binary into .rhizome/bin")
		return nil
	}
	t.Cleanup(func() { installPinnedBinary = originalInstall })

	root := machineRunRepo(t)
	res, err := Apply(RunOptions{Env: env, Dir: root, Workflow: "agentic-engineering", Addons: "none", Search: "off"})
	require.NoError(t, err)
	require.Empty(t, res.Pin.Version, "dev build must not write rhizome.version on first run")

	cfg, err := repoconfig.LoadLocalConfig(root)
	require.NoError(t, err)
	require.Empty(t, cfg.Rhizome.Version)

	// Rerun on an unpinned configured repo also leaves rhizome.version unset.
	res2, err := Apply(RunOptions{Env: env, Dir: root})
	require.NoError(t, err)
	require.Empty(t, res2.Pin.Version)
	cfg, err = repoconfig.LoadLocalConfig(root)
	require.NoError(t, err)
	require.Empty(t, cfg.Rhizome.Version)

	// Existing release pin stays intact (not overwritten, not cleared, and not downloaded).
	cfg.Rhizome.Version = "v0.56.0"
	require.NoError(t, repoconfig.SaveLocalConfig(root, *cfg))
	res3, err := Apply(RunOptions{Env: env, Dir: root})
	require.NoError(t, err)
	require.Equal(t, "v0.56.0", res3.Pin.Version)
	cfg, err = repoconfig.LoadLocalConfig(root)
	require.NoError(t, err)
	require.Equal(t, "v0.56.0", cfg.Rhizome.Version)
}

func TestGeneratedFilesWrittenByBlocksDowngradeUntilExplicitlyAllowed(t *testing.T) {
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv
	root := machineRunRepo(t)

	// Write files with a dev build on top of v0.56.0.
	prevVersion, prevChannel, prevCommit := version.Version, version.Channel, version.Commit
	t.Cleanup(func() {
		version.Version, version.Channel, version.Commit = prevVersion, prevChannel, prevCommit
	})
	version.Version, version.Channel, version.Commit = "v0.56.0", "dev", "abc123456"
	_, err := Apply(RunOptions{Env: env, Dir: root, Workflow: "agentic-engineering", Addons: "none", Search: "off"})
	require.NoError(t, err)

	writer, ok := ReadGeneratedFilesWriter(root)
	require.True(t, ok)
	require.Equal(t, "v0.56.0", writer.Version)
	require.Equal(t, "dev", writer.Channel)
	require.Equal(t, "abc123456", writer.Commit)

	// A different dev commit with identical templates stays clean (idempotent).
	version.Commit = "def678901"
	planDev, err := Plan(RunOptions{Env: env, Dir: root})
	require.NoError(t, err)
	require.Empty(t, planDev.Writes.Files, "dev build with identical templates must not churn generated-files.yml")

	// A release build at v0.56.0 is strictly older than dev v0.56.0 -> blocked!
	version.Channel = "release"
	version.Commit = ""
	_, err = Plan(RunOptions{Env: env, Dir: root})
	require.ErrorIs(t, err, ErrDowngradeBlocked)
	_, err = Apply(RunOptions{Env: env, Dir: root})
	require.ErrorIs(t, err, ErrDowngradeBlocked)

	// Explicit --allow-downgrade unblocks.
	_, err = Apply(RunOptions{Env: env, Dir: root, AllowDowngrade: true})
	require.NoError(t, err)
}

func TestPlanDigestRejectsStaleApplyWhenFilesChangeAfterPreview(t *testing.T) {
	setTestChannel(t, "dev")
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv
	root := machineRunRepo(t)

	_, err := Apply(RunOptions{Env: env, Dir: root, Workflow: "agentic-engineering", Addons: "none", Search: "off"})
	require.NoError(t, err)

	plan, err := Plan(RunOptions{Env: env, Dir: root})
	require.NoError(t, err)
	require.NotEmpty(t, plan.Writes.PlanDigest)

	// Remove a generated file between preview and apply so automatic writes change.
	require.NoError(t, os.Remove(filepath.Join(root, ".agents", "skills", "rhizome", "SKILL.md")))

	_, err = Apply(RunOptions{Env: env, Dir: root, PlanDigest: plan.Writes.PlanDigest})
	require.ErrorIs(t, err, ErrPlanStale)
}

func TestPlanDigestAcceptsTakeAndKeepChoicesFromReviewedPreview(t *testing.T) {
	setTestChannel(t, "dev")
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv
	root := machineRunRepo(t)

	_, err := Apply(RunOptions{Env: env, Dir: root, Workflow: "agentic-engineering", Addons: "none", Search: "off"})
	require.NoError(t, err)

	// Modify a managed generated file and its recorded hash so init surfaces a Take/Keep decision.
	skillRel := ".agents/skills/rhizome/SKILL.md"
	skillPath := filepath.Join(root, filepath.FromSlash(skillRel))
	require.NoError(t, os.WriteFile(skillPath, []byte("# user customized skill\n"), 0o644))
	gfPath := filepath.Join(root, ".rhizome", "generated-files.yml")
	gfBytes, err := os.ReadFile(gfPath)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(gfPath, []byte(string(gfBytes)+"\n"), 0o644))
	// Corrupt recorded hash for skillRel to trigger an edited-file decision.
	rec, ok := loadGeneratedFiles(root)
	require.True(t, ok)
	rec.Written[skillRel] = "0000000000000000000000000000000000000000000000000000000000000000"
	require.NoError(t, rec.save(root))

	preview, err := Plan(RunOptions{Env: env, Dir: root})
	require.NoError(t, err)
	require.NotEmpty(t, preview.Writes.PlanDigest)
	require.NotEmpty(t, preview.Writes.Decisions)
	require.NotEmpty(t, preview.Writes.DecisionSnapshot)

	// Applying with --take and the exact preview PlanDigest must succeed (not ErrPlanStale).
	res, err := Apply(RunOptions{
		Env:              env,
		Dir:              root,
		PlanDigest:       preview.Writes.PlanDigest,
		DecisionSnapshot: preview.Writes.DecisionSnapshot,
		Take:             []string{skillRel},
	})
	require.NoError(t, err)
	require.Contains(t, res.Updated, skillRel)
}

func TestPlanDigestReleaseIgnoresBuildIDWhileDevDistinguishesIt(t *testing.T) {
	t.Parallel()
	plan := rerunPlan{}
	relA := version.BuildIdentity{Version: "v0.56.0", Channel: "release", BuildID: "bundled-mtime-1"}
	relB := version.BuildIdentity{Version: "v0.56.0", Channel: "release", BuildID: "installed-mtime-2"}
	require.Equal(t, computePlanDigest(plan, relA), computePlanDigest(plan, relB))

	devA := version.BuildIdentity{Version: "v0.56.0", Channel: "dev", Commit: "abc1234", BuildID: "dev-mtime-1"}
	devB := version.BuildIdentity{Version: "v0.56.0", Channel: "dev", Commit: "abc1234", BuildID: "dev-mtime-2"}
	require.NotEqual(t, computePlanDigest(plan, devA), computePlanDigest(plan, devB))
}

func TestPlanDigestRejectsApplyWhenConfigRemovedAfterPreview(t *testing.T) {
	setTestChannel(t, "dev")
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv
	root := machineRunRepo(t)

	_, err := Apply(RunOptions{Env: env, Dir: root, Workflow: "agentic-engineering", Addons: "none", Search: "off"})
	require.NoError(t, err)
	preview, err := Plan(RunOptions{Env: env, Dir: root})
	require.NoError(t, err)
	require.NotEmpty(t, preview.Writes.PlanDigest)

	// Remove .rhizome/config.yml after preview; Apply must fail with ErrPlanStale and not re-create it.
	cfgPath := filepath.Join(root, ".rhizome", "config.yml")
	require.NoError(t, os.Remove(cfgPath))
	_, err = Apply(RunOptions{Env: env, Dir: root, PlanDigest: preview.Writes.PlanDigest})
	require.ErrorIs(t, err, ErrPlanStale)
	require.NoFileExists(t, cfgPath)
}
