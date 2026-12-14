package validationrun

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/ontology/queryrecipe"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/validate"
	"github.com/atomicobject/rhizome/pkg/vault/actiondef"
	"github.com/atomicobject/rhizome/pkg/vault/assetroots"
	"github.com/atomicobject/rhizome/pkg/vault/coderefs"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/atomicobject/rhizome/pkg/vault/taskdef"
	"github.com/bmatcuk/doublestar/v4"
)

func computeInternalFilesDigest(
	ctx context.Context,
	root string,
	vaultDef obsidian.VaultDefinition,
	local *repoconfig.LocalConfig,
	selectedChecks []string,
	noteMetadata notemeta.Indexer,
) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	hasCheck := func(id string) bool {
		return slices.Contains(selectedChecks, id)
	}

	needNonNote := hasCheck(validate.CheckBrokenLinks) || hasCheck(validate.CheckPlaceholderLinks) || hasCheck(validate.CheckFragileExternal) || hasCheck(validate.CheckLinkHygiene)
	needGit := hasCheck(validate.CheckBrokenLinks) || hasCheck(validate.CheckPlaceholderLinks) || hasCheck(validate.CheckIdentifiers)
	needCodeScan := hasCheck(validate.CheckOntology) || hasCheck(validate.CheckOrphanBlockIDs)

	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		coreBuf     bytes.Buffer
		nonNoteBuf  bytes.Buffer
		gitBuf      bytes.Buffer
		codeScanBuf bytes.Buffer
		nonNoteErr  error
		codeScanErr error
		wg          sync.WaitGroup
	)

	wg.Add(1)
	go func() {
		defer wg.Done()
		buf := make([]byte, 32*1024)
		// Core config and ignore files (matches classifyInternalChange).
		for _, rel := range []string{".rhizome/config.yml", ".rhizome/ignore", ".obsidianignore"} {
			hashSingleFile(&coreBuf, root, rel, buf)
		}

		// Pending repair journal evidence blocks ordinary validation.
		hashRepairJournalDir(&coreBuf, root, buf)

		// Module folder inventory (valid + invalid module names).
		validModules, invalidModules, modErr := assetroots.Modules(root)
		if modErr != nil {
			writeFingerprintField(&coreBuf, "modules-err", sanitizeRootError(root, modErr))
		}
		writeFingerprintField(&coreBuf, "modules-valid", strings.Join(validModules, "\x00"))
		writeFingerprintField(&coreBuf, "modules-invalid", strings.Join(invalidModules, "\x00"))

		// Always hash flat + module recipe asset directories.
		hashRecipeAssetRoots(&coreBuf, root, buf)

		if hasCheck(validate.CheckQueryRecipes) || hasCheck(validate.CheckViews) {
			hashDefaultQueryRecipes(&coreBuf, root, buf)
		}
		if hasCheck(validate.CheckViews) {
			hashViewRoots(&coreBuf, root, buf)
		}
		if hasCheck(validate.CheckTasks) {
			hashTaskRoots(&coreBuf, root, buf)
		}
		if hasCheck(validate.CheckActions) {
			hashActionRoots(&coreBuf, root, buf)
		}
		if hasCheck(validate.CheckCompanionDocs) {
			hashCompanionDocTargets(&coreBuf, root)
		}
	}()

	if needNonNote {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, 32*1024)
			starterTemplates, err := hashNonNoteVaultFiles(workCtx, &nonNoteBuf, root, vaultDef, local, noteMetadata, buf)
			if err != nil {
				nonNoteErr = err
				cancel()
				return
			}
			hashStarterTemplateFiles(&nonNoteBuf, root, starterTemplates, buf)
		}()
	}

	if needGit {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, 32*1024)
			hashGitLinkEvidence(workCtx, &gitBuf, root, buf)
		}()
	}

	if needCodeScan {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, 32*1024)
			if err := hashCodeScanFiles(workCtx, &codeScanBuf, root, local, buf); err != nil {
				codeScanErr = err
				cancel()
			}
		}()
	}

	wg.Wait()

	if err := firstFingerprintError(ctx, nonNoteErr, codeScanErr); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}

	h := sha256.New()
	_, _ = h.Write([]byte("internal-files:v2\n"))
	_, _ = h.Write(coreBuf.Bytes())
	_, _ = h.Write(nonNoteBuf.Bytes())
	_, _ = h.Write(gitBuf.Bytes())
	_, _ = h.Write(codeScanBuf.Bytes())
	return fmt.Sprintf("sha256:%x", h.Sum(nil)), nil
}

func hashRepairJournalDir(h hashWriter, root string, buf []byte) {
	rel := ".rhizome/repair-journal/v1"
	abs := filepath.Join(root, filepath.FromSlash(rel))
	entries, err := os.ReadDir(abs)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			writeFingerprintField(h, "repair-journal", "absent")
			return
		}
		writeFingerprintField(h, "repair-journal-err", sanitizeRootError(root, err))
		return
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	writeFingerprintField(h, "repair-journal-entries", strings.Join(names, "\x00"))
	_ = hashMatchingTree(h, root, abs, buf, func(_ string, d fs.DirEntry) (bool, error) {
		return !d.IsDir(), nil
	})
}

func hashRecipeAssetRoots(h hashWriter, root string, buf []byte) {
	roots, rootsErr := assetroots.Roots(root, assetroots.Recipes)
	if rootsErr != nil {
		writeFingerprintField(h, "recipe-roots-err", sanitizeRootError(root, rootsErr))
	}
	for _, assetRoot := range roots {
		writeFingerprintField(h, "recipe-root", assetRoot.Rel)
		_ = hashMatchingTree(h, root, assetRoot.Abs(root), buf, func(_ string, d fs.DirEntry) (bool, error) {
			if d.IsDir() {
				if strings.HasPrefix(d.Name(), ".") {
					return false, filepath.SkipDir
				}
				return false, nil
			}
			return true, nil
		})
	}
}

// hashDefaultQueryRecipes delegates recipe discovery to queryrecipe.LoadDefaultSources
// so syntax-neutral validation fingerprinting never hardcodes provider extensions.
func hashDefaultQueryRecipes(h hashWriter, root string, buf []byte) {
	recipes, issues := queryrecipe.LoadDefaultSources(root)
	cleanRel := func(raw string) string {
		if raw == "" {
			return ""
		}
		if rel, err := filepath.Rel(root, raw); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
		return strings.ReplaceAll(filepath.ToSlash(raw), filepath.ToSlash(root), "<vault>")
	}
	type recipeSummary struct {
		ID      string `json:"id"`
		Path    string `json:"path"`
		Line    int    `json:"line"`
		Query   string `json:"query"`
		RowPath string `json:"rowPath"`
	}
	type issueSummary struct {
		Code    string `json:"code"`
		Path    string `json:"path"`
		Line    int    `json:"line"`
		Field   string `json:"field,omitempty"`
		Recipe  string `json:"recipe,omitempty"`
		Message string `json:"message"`
	}
	sourcePaths := map[string]struct{}{}
	rSums := make([]recipeSummary, 0, len(recipes))
	for _, r := range recipes {
		rel := cleanRel(r.Source.Path)
		if rel != "" && !strings.HasPrefix(rel, "<vault>") && !filepath.IsAbs(rel) {
			sourcePaths[rel] = struct{}{}
		}
		rSums = append(rSums, recipeSummary{
			ID: r.ID, Path: rel, Line: r.Source.Line,
			Query: r.Query.GraphQL, RowPath: r.OutputContract.RowPath,
		})
	}
	sort.Slice(rSums, func(i, j int) bool {
		if rSums[i].Path != rSums[j].Path {
			return rSums[i].Path < rSums[j].Path
		}
		if rSums[i].Line != rSums[j].Line {
			return rSums[i].Line < rSums[j].Line
		}
		return rSums[i].ID < rSums[j].ID
	})
	iSums := make([]issueSummary, 0, len(issues))
	for _, issue := range issues {
		rel := cleanRel(issue.Path)
		if rel != "" && !strings.HasPrefix(rel, "<vault>") && !filepath.IsAbs(rel) {
			sourcePaths[rel] = struct{}{}
		}
		iSums = append(iSums, issueSummary{
			Code: issue.Code, Path: rel, Line: issue.Line, Field: issue.Field,
			Recipe: issue.Recipe, Message: strings.ReplaceAll(issue.Message, root, "<vault>"),
		})
	}
	sort.Slice(iSums, func(i, j int) bool {
		if iSums[i].Path != iSums[j].Path {
			return iSums[i].Path < iSums[j].Path
		}
		if iSums[i].Code != iSums[j].Code {
			return iSums[i].Code < iSums[j].Code
		}
		if iSums[i].Line != iSums[j].Line {
			return iSums[i].Line < iSums[j].Line
		}
		return iSums[i].Message < iSums[j].Message
	})
	encoded, _ := json.Marshal(struct {
		Recipes []recipeSummary `json:"recipes"`
		Issues  []issueSummary  `json:"issues"`
	}{Recipes: rSums, Issues: iSums})
	writeFingerprintField(h, "default-recipes", string(encoded))

	rels := make([]string, 0, len(sourcePaths))
	for rel := range sourcePaths {
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	for _, rel := range rels {
		hashSingleFile(h, root, rel, buf)
	}
}

func hashViewRoots(h hashWriter, root string, buf []byte) {
	roots, rootsErr := assetroots.Roots(root, assetroots.Views)
	if rootsErr != nil {
		writeFingerprintField(h, "view-roots-err", sanitizeRootError(root, rootsErr))
	}
	for _, assetRoot := range roots {
		writeFingerprintField(h, "view-root", assetRoot.Rel)
		_ = hashMatchingTree(h, root, assetRoot.Abs(root), buf, func(_ string, d fs.DirEntry) (bool, error) {
			if d.IsDir() {
				if strings.HasPrefix(d.Name(), ".") || strings.HasPrefix(d.Name(), "_") || d.Name() == "node_modules" || d.Name() == "__fixtures__" {
					return false, filepath.SkipDir
				}
				return false, nil
			}
			if strings.Contains(d.Name(), ".test.") {
				return false, nil
			}
			return true, nil
		})
	}
}

func hashTaskRoots(h hashWriter, root string, buf []byte) {
	roots, rootsErr := assetroots.Roots(root, assetroots.Tasks)
	if rootsErr != nil {
		writeFingerprintField(h, "task-roots-err", sanitizeRootError(root, rootsErr))
	}
	for _, assetRoot := range roots {
		writeFingerprintField(h, "task-root", assetRoot.Rel)
		entries, err := os.ReadDir(assetRoot.Abs(root))
		if err != nil {
			writeFingerprintField(h, "task-root-err", assetRoot.Rel+":"+sanitizeRootError(root, err))
			continue
		}
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			rel := path.Join(assetRoot.Rel, entry.Name())
			if taskdef.IsTaskFile(rel) {
				names = append(names, rel)
			}
		}
		sort.Strings(names)
		for _, rel := range names {
			hashSingleFile(h, root, rel, buf)
		}
	}
}

func hashActionRoots(h hashWriter, root string, buf []byte) {
	roots, rootsErr := assetroots.Roots(root, assetroots.Actions)
	if rootsErr != nil {
		writeFingerprintField(h, "action-roots-err", sanitizeRootError(root, rootsErr))
	}
	for _, assetRoot := range roots {
		writeFingerprintField(h, "action-root", assetRoot.Rel)
		entries, err := os.ReadDir(assetRoot.Abs(root))
		if err != nil {
			writeFingerprintField(h, "action-root-err", assetRoot.Rel+":"+sanitizeRootError(root, err))
			continue
		}
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			rel := path.Join(assetRoot.Rel, entry.Name())
			if actiondef.IsActionFile(rel) {
				names = append(names, rel)
			}
		}
		sort.Strings(names)
		for _, rel := range names {
			hashSingleFile(h, root, rel, buf)
		}
	}
	actions, _, loadErr := actiondef.Load(root)
	if loadErr != nil {
		writeFingerprintField(h, "actions-load-err", sanitizeRootError(root, loadErr))
		return
	}
	for _, a := range actions {
		missing := actiondef.MissingPaths(root, a)
		sort.Strings(missing)
		writeFingerprintField(h, "action-missing", a.Path+":"+strings.Join(missing, ","))
	}
}

func hashCompanionDocTargets(h hashWriter, root string) {
	schema, err := ontoschema.LoadSchema(root)
	if err != nil || schema == nil {
		return
	}
	vaultPaths, err := paths.NewVaultPaths(root)
	if err != nil {
		return
	}
	seen := make(map[string]struct{})
	var docPaths []string
	addDocs := func(docs []ontoschema.CompanionDocRef) {
		for _, doc := range docs {
			p := filepath.ToSlash(strings.TrimSpace(doc.Path))
			if p == "" {
				continue
			}
			if _, ok := seen[p]; ok {
				continue
			}
			seen[p] = struct{}{}
			docPaths = append(docPaths, p)
		}
	}
	for _, noteType := range schema.Types {
		addDocs(noteType.CompanionDocs)
		for _, field := range noteType.Fields {
			addDocs(field.CompanionDocs)
		}
	}
	for _, iface := range schema.Interfaces {
		addDocs(iface.CompanionDocs)
		for _, field := range iface.Fields {
			addDocs(field.CompanionDocs)
		}
	}
	sort.Strings(docPaths)
	for _, docPath := range docPaths {
		rel, relErr := vaultPaths.RelStrict(docPath)
		if relErr != nil || rel == "" {
			writeFingerprintField(h, "companion-doc", docPath+":outside")
			continue
		}
		abs, absErr := vaultPaths.Abs(rel)
		if absErr != nil || abs == "" {
			writeFingerprintField(h, "companion-doc", docPath+":invalid")
			continue
		}
		info, statErr := os.Stat(abs.String())
		if statErr != nil {
			if errors.Is(statErr, fs.ErrNotExist) {
				writeFingerprintField(h, "companion-doc", rel.String()+":missing")
			} else {
				writeFingerprintField(h, "companion-doc", rel.String()+":err")
			}
			continue
		}
		if info.IsDir() {
			writeFingerprintField(h, "companion-doc", rel.String()+":dir")
		} else {
			writeFingerprintField(h, "companion-doc", rel.String()+":file")
		}
	}
}

// hashStarterTemplateFiles hashes the sibling template.yaml read by
// pkg/validate/broken_links.go for any selected `<starter>/agents/AGENTS.md`,
// covering absent->created transitions.
func hashStarterTemplateFiles(h hashWriter, root string, templates []string, buf []byte) {
	for _, rel := range templates {
		hashSingleFile(h, root, rel, buf)
	}
}

// hashCodeScanFiles hashes the live code.scan files read by
// RunIdentifierBlockIDMigration (default ontology check) and orphan-block-ids
// via coderefs.ScanConfigured.
func hashCodeScanFiles(ctx context.Context, h hashWriter, root string, local *repoconfig.LocalConfig, buf []byte) error {
	includes, excludes := repoconfig.NormalizeCodeRefPatterns(*local)
	if len(includes) == 0 {
		writeFingerprintField(h, "code-scan", "none")
		return nil
	}
	seen := make(map[string]struct{})
	var matched []string
	var errs []string
	fsys := os.DirFS(root)
	for _, pattern := range includes {
		if err := ctx.Err(); err != nil {
			return err
		}
		matches, err := doublestar.Glob(fsys, pattern, doublestar.WithFailOnIOErrors())
		if err != nil {
			errs = append(errs, pattern+":"+sanitizeRootError(root, err))
			continue
		}
		for _, match := range matches {
			excluded := false
			for _, excl := range excludes {
				if ok, _ := doublestar.Match(excl, match); ok {
					excluded = true
					break
				}
			}
			if excluded {
				continue
			}
			if _, ok := seen[match]; ok {
				continue
			}
			seen[match] = struct{}{}
			info, statErr := os.Stat(filepath.Join(root, filepath.FromSlash(match)))
			if statErr != nil {
				errs = append(errs, match+":"+sanitizeRootError(root, statErr))
				continue
			}
			if info.IsDir() || info.Size() > coderefs.MaxFileSizeBytes {
				continue
			}
			matched = append(matched, filepath.ToSlash(match))
		}
	}
	sort.Strings(errs)
	for _, msg := range errs {
		writeFingerprintField(h, "code-scan-err", msg)
	}
	sort.Strings(matched)
	for _, rel := range matched {
		if err := ctx.Err(); err != nil {
			return err
		}
		hashStreamedFile(h, "code-scan", rel, filepath.Join(root, filepath.FromSlash(rel)), root, buf)
	}
	return nil
}
