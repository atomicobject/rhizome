package indexcore_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	"github.com/atomicobject/rhizome/pkg/app/indexcore"
	"github.com/atomicobject/rhizome/pkg/app/indexwriter"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/stretchr/testify/require"
)

type persistedCodeSnapshot struct {
	anchors       []string
	edges         []string
	goDerived     []string
	symbolRefs    []string
	moduleDefs    []string
	goPkgStateCnt int
}

func capturePersistedCodeSnapshot(t *testing.T, f *fixture) persistedCodeSnapshot {
	t.Helper()
	ctx := context.Background()
	queryLines := func(q string) []string {
		rows, err := f.store.DB().QueryContext(ctx, q)
		require.NoError(t, err)
		defer rows.Close()
		var out []string
		for rows.Next() {
			var line string
			require.NoError(t, rows.Scan(&line))
			out = append(out, line)
		}
		require.NoError(t, rows.Err())
		return out
	}
	var stateCnt int
	require.NoError(t, f.store.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM intel_go_package_relationship_state WHERE valid = 1`).Scan(&stateCnt))
	return persistedCodeSnapshot{
		anchors: queryLines(`
			SELECT lang || '|' || kind || '|' || path || '|' || symbol || '|' || fqn
			FROM intel_code_anchors
			ORDER BY lang, kind, path, symbol, fqn
		`),
		edges: queryLines(`
			SELECT src.path || '|' || src.fqn || '->' || dst.path || '|' || dst.fqn || '|' || e.kind
			FROM intel_edges e
			JOIN intel_code_anchors src ON src.id = e.src_row_id AND e.src_type = 'anchor'
			JOIN intel_code_anchors dst ON dst.id = e.dst_row_id AND e.dst_type = 'anchor'
			ORDER BY src.path, src.fqn, dst.path, dst.fqn, e.kind
		`),
		goDerived: queryLines(`
			SELECT r.kind || '|' || r.source_path || '|' || r.source_fqn || '->' || r.target_fqn || '|' || r.pointer_only
			FROM intel_go_derived_relationships r
			JOIN intel_go_package_relationship_state st ON st.package_key = r.package_key AND st.valid = 1
			ORDER BY r.kind, r.source_path, r.source_fqn, r.target_fqn, r.pointer_only
		`),
		symbolRefs: queryLines(`
			SELECT sf.path || '|' || r.owner_fqn || '|' || r.ref_kind || '|' || t.dst_lang || '|' || t.dst_pkg || '|' || t.dst_name || '|' || t.dst_fqn || '|' || t.dst_member
			FROM intel_symbol_refs r
			JOIN intel_symbol_ref_files sf ON sf.file_id = r.src_file_id
			JOIN intel_symbol_ref_targets t ON t.target_id = r.dst_target_id
			ORDER BY sf.path, r.owner_fqn, r.ref_kind, t.dst_lang, t.dst_pkg, t.dst_name, t.dst_fqn, t.dst_member
		`),
		moduleDefs: queryLines(`
			SELECT src_path || '|' || lang || '|' || module
			FROM intel_module_defs
			ORDER BY src_path, lang, module
		`),
		goPkgStateCnt: stateCnt,
	}
}

func newCrossPackageGoFixture(t *testing.T, files map[string]string) *fixture {
	t.Helper()
	ctx := context.Background()
	f := newFixtureWithContext(t, ctx)
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "go.mod"), []byte("module example.com/tiny\n\ngo 1.24\n"), 0o600))
	for rel, content := range files {
		abs := filepath.Join(f.root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
		require.NoError(t, os.WriteFile(abs, []byte(content), 0o600))
	}
	require.NoError(t, f.writer.Close())
	f.request.CodeConfig.Enabled = true
	f.request.CodeConfig.GoRoots = []string{"pkg"}
	f.request.ParserConfigHash = f.request.CodeConfig.ParserConfigHash()
	f.request.ScopeConfigHash = "scope-go-crosspkg-v1"
	f.service, _ = codeintel.NewCodeAnchorService(codeintel.CodeAnchorServiceConfig{
		VaultPath:       f.root,
		CodeCfg:         f.request.CodeConfig,
		Store:           f.store,
		IncludeIndexers: true,
		WriteAccess:     true,
	})
	f.writer = indexwriter.New(ctx, indexcore.BindWriterHandlers(indexwriter.Handlers{}, f.service, f.store))
	t.Cleanup(func() { _ = f.writer.Close() })
	return f
}

func assertParityWithFreshRebuild(t *testing.T, inc *fixture, files map[string]string, label string) {
	t.Helper()
	fresh := newCrossPackageGoFixture(t, files)
	fresh.publish(t, fresh.request)
	require.Equal(t, capturePersistedCodeSnapshot(t, fresh), capturePersistedCodeSnapshot(t, inc), label)
}

func TestGoMethodEditInvalidationParityAndWorkReduction(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	files := map[string]string{
		"pkg/alpha/base.go": `package alpha
type Base struct{}
`,
		"pkg/alpha/embed.go": `package alpha
type Runner interface { Run() }
type Child struct { *Base }
`,
		"pkg/alpha/ambiguous.go": `package alpha
type Other struct{}
func (*Other) Run() {}
`,
		"pkg/alpha/caller.go": `package alpha
func CallAll(c *Child, r Runner, o *Other, b *Base) {
	c.Run()
	r.Run()
	o.Run()
	b.Close()
	b.helper()
}
`,
		"pkg/alpha/alpha_test.go": `package alpha_test
import "example.com/tiny/pkg/alpha"
func TestChild() {
	c := &alpha.Child{}
	c.Run()
}
`,
		"pkg/alpha/func_top.go": `package alpha
func TopRun() {}
`,
		"pkg/alpha/qualified_beta.go": `package alpha
import "example.com/tiny/pkg/beta"
func CallBetaOpen() { beta.Open() }
`,
		"pkg/beta/beta.go": `package beta
func Open() {}
type Worker struct{}
func (*Worker) Run() {}
func (*Worker) Open() {}
func (*Worker) Close() error { return nil }
func Work(w *Worker) {
	w.Run()
	w.Open()
	_ = w.Close()
}
`,
		"pkg/beta/importer.go": `package beta
import "example.com/tiny/pkg/alpha"
func UseAlpha() {
	alpha.TopRun()
	b := &alpha.Base{}
	b.Run()
}
`,
		"pkg/gamma/gamma.go": `package gamma
type Job struct{}
func (*Job) Run() {}
func Exec(j *Job) { j.Run() }
`,
		"pkg/delta/delta.go": `package delta
type Store struct{}
func (*Store) Open() {}
func Boot(s *Store) { s.Open() }
`,
	}

	f := newCrossPackageGoFixture(t, files)
	initRes := f.publish(t, f.request)
	ackAll(t, f, initRes.DerivedWork)

	writeAndPublish := func(rel, content string) indexcore.Result {
		files[rel] = content
		require.NoError(t, os.WriteFile(filepath.Join(f.root, filepath.FromSlash(rel)), []byte(content), 0o600))
		req := f.request
		req.Paths = []paths.RelPath{paths.RelPath(rel)}
		res := f.publish(t, req)
		ackAll(t, f, res.DerivedWork)
		return res
	}

	// 1. Add exported Run() on embedded Base in pkg/alpha:
	//    - Must invalidate ONLY pkg/alpha/{alpha_test,base,caller}.go (3 items),
	//      skipping pkg/beta/*, pkg/gamma/*, pkg/delta/*, and pkg/alpha/qualified_beta.go.
	//    - Must publish Child implements Runner and Base.Run edges matching fresh rebuild.
	resAddRun := writeAndPublish("pkg/alpha/base.go", `package alpha
type Base struct{}
func (*Base) Run() {}
`)
	require.False(t, resAddRun.CodeContextGlobalFallback)
	require.Equal(t, []string{
		"pkg/alpha/alpha_test.go",
		"pkg/alpha/base.go",
		"pkg/alpha/caller.go",
	}, derivedCodePaths(resAddRun.DerivedWork))
	impls, err := f.store.GoDerivedRelationshipsByTargets(ctx, anchors.GoRelationshipImplements, []string{"example.com/tiny/pkg/alpha.Runner"})
	require.NoError(t, err)
	require.Len(t, impls["example.com/tiny/pkg/alpha.Runner"], 3, "Base, embedded Child, and Other must all implement Runner")
	assertParityWithFreshRebuild(t, f, files, "after adding Base.Run")

	// 2. Delete Base.Run():
	//    - Again scopes DerivedCode to the 3 same-package paths, removes Child->Runner
	//      and Base.Run edges while preserving Other.Run edges.
	resDelRun := writeAndPublish("pkg/alpha/base.go", `package alpha
type Base struct{}
`)
	require.False(t, resDelRun.CodeContextGlobalFallback)
	require.Equal(t, []string{
		"pkg/alpha/alpha_test.go",
		"pkg/alpha/base.go",
		"pkg/alpha/caller.go",
	}, derivedCodePaths(resDelRun.DerivedWork))
	impls, err = f.store.GoDerivedRelationshipsByTargets(ctx, anchors.GoRelationshipImplements, []string{"example.com/tiny/pkg/alpha.Runner"})
	require.NoError(t, err)
	require.Len(t, impls["example.com/tiny/pkg/alpha.Runner"], 1, "removing Base.Run must drop Child->Runner while retaining Other->Runner")
	assertParityWithFreshRebuild(t, f, files, "after deleting Base.Run")

	// 3. Add Open() in pkg/alpha:
	//    - pkg/alpha/qualified_beta.go calls beta.Open() (qualified), NOT bare .Open().
	//    - pkg/beta and pkg/delta have bare .Open() in other packages.
	//    - Only pkg/alpha/base.go itself should be invalidated.
	resAddOpen := writeAndPublish("pkg/alpha/base.go", `package alpha
type Base struct{}
func (*Base) Open() {}
`)
	require.False(t, resAddOpen.CodeContextGlobalFallback)
	require.Equal(t, []string{"pkg/alpha/base.go"}, derivedCodePaths(resAddOpen.DerivedWork))
	assertParityWithFreshRebuild(t, f, files, "after adding Base.Open")

	// 4. Add common Close() and unexported helper() in pkg/alpha:
	//    - Must preserve same-package caller (pkg/alpha/caller.go) in DerivedCode
	//      because Go derived relationships resolve both calls for CallAnchorsByPaths.
	//    - Must NOT invalidate pkg/beta/beta.go even though it calls w.Close().
	resAddCloseAndHelper := writeAndPublish("pkg/alpha/base.go", `package alpha
type Base struct{}
func (*Base) Open() {}
func (*Base) Close() error { return nil }
func (*Base) helper() {}
`)
	require.False(t, resAddCloseAndHelper.CodeContextGlobalFallback)
	require.Equal(t, []string{
		"pkg/alpha/base.go",
		"pkg/alpha/caller.go",
	}, derivedCodePaths(resAddCloseAndHelper.DerivedWork))
	closeCalls, err := f.store.GoDerivedRelationshipsByTargets(ctx, anchors.GoRelationshipCalls, []string{"example.com/tiny/pkg/alpha.Base.Close"})
	require.NoError(t, err)
	require.Len(t, closeCalls["example.com/tiny/pkg/alpha.Base.Close"], 1)
	helperCalls, err := f.store.GoDerivedRelationshipsByTargets(ctx, anchors.GoRelationshipCalls, []string{"example.com/tiny/pkg/alpha.Base.helper"})
	require.NoError(t, err)
	require.Len(t, helperCalls["example.com/tiny/pkg/alpha.Base.helper"], 1)
	assertParityWithFreshRebuild(t, f, files, "after adding Base.Close and Base.helper")

	// 5. Remove imported top-level function TopRun() in pkg/alpha:
	//    - Cross-package importer pkg/beta/importer.go MUST be invalidated via exact ref.
	//    - Unrelated packages pkg/gamma and pkg/delta remain untouched.
	resDelTop := writeAndPublish("pkg/alpha/func_top.go", `package alpha
`)
	require.False(t, resDelTop.CodeContextGlobalFallback)
	require.Equal(t, []string{
		"pkg/alpha/func_top.go",
		"pkg/beta/importer.go",
	}, derivedCodePaths(resDelTop.DerivedWork))
	assertParityWithFreshRebuild(t, f, files, "after deleting imported TopRun")
}

func newSlashlessGoRootFixture(t *testing.T, files map[string]string) *fixture {
	t.Helper()
	ctx := context.Background()
	f := newFixtureWithContext(t, ctx)
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "go.mod"), []byte("module app\n\ngo 1.24\n"), 0o600))
	for rel, content := range files {
		abs := filepath.Join(f.root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
		require.NoError(t, os.WriteFile(abs, []byte(content), 0o600))
	}
	require.NoError(t, f.writer.Close())
	f.request.CodeConfig.Enabled = true
	f.request.CodeConfig.GoRoots = []string{"."}
	f.request.ParserConfigHash = f.request.CodeConfig.ParserConfigHash()
	f.request.ScopeConfigHash = "scope-go-slashless-v1"
	f.service, _ = codeintel.NewCodeAnchorService(codeintel.CodeAnchorServiceConfig{
		VaultPath:       f.root,
		CodeCfg:         f.request.CodeConfig,
		Store:           f.store,
		IncludeIndexers: true,
		WriteAccess:     true,
	})
	f.writer = indexwriter.New(ctx, indexcore.BindWriterHandlers(indexwriter.Handlers{}, f.service, f.store))
	t.Cleanup(func() { _ = f.writer.Close() })
	return f
}

func TestGoMethodEditSlashlessModuleRootMatchesFreshRebuild(t *testing.T) {
	t.Parallel()

	// Method-only files in a slashless module root (`module app`) persist
	// receiver-qualified module keys (e.g. `app.Service`, `app.Other`) in
	// intel_module_defs. Adding or deleting `Service.Run` must still update
	// those callers and match a fresh rebuild.
	files := map[string]string{
		"types.go": `package app
type Service struct{}
type Other struct{}
`,
		"start.go": `package app
func (s *Service) Start() { s.Run() }
`,
		"other.go": `package app
func (o *Other) Kick(s *Service) { s.Run() }
`,
		"run.go": `package app
`,
	}

	f := newSlashlessGoRootFixture(t, files)
	initRes := f.publish(t, f.request)
	ackAll(t, f, initRes.DerivedWork)

	writeAndPublish := func(rel, content string) indexcore.Result {
		files[rel] = content
		require.NoError(t, os.WriteFile(filepath.Join(f.root, filepath.FromSlash(rel)), []byte(content), 0o600))
		req := f.request
		req.Paths = []paths.RelPath{paths.RelPath(rel)}
		res := f.publish(t, req)
		ackAll(t, f, res.DerivedWork)
		return res
	}

	assertSlashlessParity := func(label string) {
		t.Helper()
		fresh := newSlashlessGoRootFixture(t, files)
		fresh.publish(t, fresh.request)
		require.Equal(t, capturePersistedCodeSnapshot(t, fresh), capturePersistedCodeSnapshot(t, f), label)
	}

	resAdd := writeAndPublish("run.go", `package app
func (*Service) Run() {}
`)
	require.False(t, resAdd.CodeContextGlobalFallback)
	require.Equal(t, []string{"other.go", "run.go", "start.go"}, derivedCodePaths(resAdd.DerivedWork))
	assertSlashlessParity("after adding Service.Run in slashless module root")

	resDel := writeAndPublish("run.go", `package app
`)
	require.False(t, resDel.CodeContextGlobalFallback)
	require.Equal(t, []string{"other.go", "run.go", "start.go"}, derivedCodePaths(resDel.DerivedWork))
	assertSlashlessParity("after deleting Service.Run in slashless module root")
}
