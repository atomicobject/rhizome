package validationrun

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/app/noteownership"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/notediscovery"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

// hashNonNoteVaultFiles hashes the non-note files that Obsidian link resolution
// (obsidian.BuildVaultFileIndex) can resolve: attachments and ignored/unselected
// notes outside dot-folders and node_modules.
//
// Selected/authored notes are identified deterministically from disk config via
// noteownership.CompileSelector (independent of whether SQLite is populated yet)
// and skipped because NoteStateDigest covers their exact bytes. Ignored notes
// that match a registered note format are content-hashed because source_links.go
// reads them for fragment checks; starter template.yaml files are content-hashed
// because broken_links.go parses their starter id; binary/other attachments
// record path and size so large media trees are never read into memory while
// copy parity across vault paths is preserved.
//
// Returns the sibling template.yaml paths for any selected `<starter>/agents/AGENTS.md`
// notes so absent->created template transitions are also hashed.
func hashNonNoteVaultFiles(
	ctx context.Context,
	h hashWriter,
	root string,
	vaultDef obsidian.VaultDefinition,
	noteMetadata notemeta.Indexer,
	buf []byte,
) ([]string, error) {
	var registry noteformat.Registry
	var selector noteownership.Selector
	hasRegistry := false
	hasSelector := false
	if noteMetadata.Validate() == nil {
		if formats, err := noteMetadata.FormatRuntime(); err == nil {
			registry = formats.Registry()
			hasRegistry = true
			if compiled, selErr := noteownership.CompileSelector(noteownership.SelectorInput{
				VaultDefinition: vaultDef,
				Registry:        registry,
			}); selErr == nil {
				selector = compiled
				hasSelector = true
			}
		}
	}

	type fileEntry struct {
		rel string
		abs string
		d   fs.DirEntry
	}
	var entries []fileEntry
	var errs []string
	starterSeen := make(map[string]struct{})
	var starterTemplates []string
	recordStarterTemplate := func(noteRel string) {
		clean := path.Clean(filepath.ToSlash(noteRel))
		if path.Base(clean) != "AGENTS.md" || path.Base(path.Dir(clean)) != "agents" {
			return
		}
		starterDir := path.Dir(path.Dir(clean))
		if starterDir == "." || starterDir == "" {
			return
		}
		tpl := path.Join(starterDir, "template.yaml")
		if _, ok := starterSeen[tpl]; ok {
			return
		}
		starterSeen[tpl] = struct{}{}
		starterTemplates = append(starterTemplates, tpl)
	}
	for _, pattern := range vaultDef.Includes {
		recordStarterTemplate(pattern)
	}

	links := paths.NewSymlinkCache()
	walkErr := filepath.WalkDir(root, func(abs string, d fs.DirEntry, err error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err != nil {
			if abs == root {
				return err
			}
			rel, relErr := filepath.Rel(root, abs)
			if relErr != nil {
				rel = filepath.Base(abs)
			}
			errs = append(errs, filepath.ToSlash(rel)+":"+sanitizeRootError(root, err))
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if abs != root && (strings.HasPrefix(name, ".") || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") {
			return nil
		}
		rel, relErr := filepath.Rel(root, abs)
		if relErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if hasSelector {
			if decision, selErr := selector.SelectCached(paths.RelPath(rel), links); selErr == nil && decision.Owner == notediscovery.Note {
				recordStarterTemplate(rel)
				return nil
			}
		}
		entries = append(entries, fileEntry{rel: rel, abs: abs, d: d})
		return nil
	})
	if walkErr != nil {
		if errors.Is(walkErr, context.Canceled) || errors.Is(walkErr, context.DeadlineExceeded) {
			return nil, walkErr
		}
		errs = append(errs, sanitizeRootError(root, walkErr))
	}
	sort.Strings(errs)
	for _, msg := range errs {
		writeFingerprintField(h, "vault-file-err", msg)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].rel < entries[j].rel })
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if hasRegistry {
			if _, isNote := registry.ProviderForPath(paths.RelPath(entry.rel)); isNote {
				hashStreamedFile(h, "ignored-note", entry.rel, entry.abs, root, buf)
				continue
			}
		}
		if filepath.Base(entry.rel) == "template.yaml" {
			hashStreamedFile(h, "starter-template", entry.rel, entry.abs, root, buf)
			continue
		}
		info, err := entry.d.Info()
		if err != nil {
			writeFingerprintField(h, "vault-file-stat-err", entry.rel+":"+sanitizeRootError(root, err))
			continue
		}
		writeFingerprintField(h, "vault-file", fmt.Sprintf("%s:%d", entry.rel, info.Size()))
	}
	sort.Strings(starterTemplates)
	return starterTemplates, nil
}

// hashGitLinkEvidence hashes every Git input consumed by pkg/validate/link_history.go:
// repository discovery walking up to the repo root, relative worktree path,
// resolved HEAD, shallow status (.git/shallow), staged/tracked index (.git/index),
// and partial-clone configuration (extensions.partialClone).
func hashGitLinkEvidence(h hashWriter, root string, buf []byte) {
	gitDir, commonDir, relToWorktree := discoverGitRepo(root)
	if gitDir == "" {
		writeFingerprintField(h, "git", "none")
		return
	}
	writeFingerprintField(h, "git-rel", relToWorktree)
	writeFingerprintField(h, "git-head", readGitHeadFromDir(gitDir, commonDir))
	hashGitAuxFile(h, "git-shallow", filepath.Join(gitDir, "shallow"), buf)
	if commonDir != "" && commonDir != gitDir {
		hashGitAuxFile(h, "git-common-shallow", filepath.Join(commonDir, "shallow"), buf)
	}
	hashGitAuxFile(h, "git-index", filepath.Join(gitDir, "index"), buf)
	writeFingerprintField(h, "git-partial-clone", readGitPartialCloneFlag(gitDir, commonDir))
}

func discoverGitRepo(root string) (gitDir, commonDir, relToWorktree string) {
	cleanRoot := filepath.Clean(root)
	dir := cleanRoot
	for {
		if candidate := resolveGitDirAt(dir); candidate != "" {
			common := gitCommonDir(candidate)
			if common == "" {
				common = candidate
			}
			rel, err := filepath.Rel(dir, cleanRoot)
			if err != nil {
				rel = "."
			}
			return candidate, common, filepath.ToSlash(rel)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", "", ""
		}
		dir = parent
	}
}

func resolveGitDirAt(dir string) string {
	dotGit := filepath.Join(dir, ".git")
	info, err := os.Stat(dotGit)
	if err != nil {
		return ""
	}
	if info.IsDir() {
		return dotGit
	}
	data, err := os.ReadFile(dotGit)
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(string(data))
	target, ok := strings.CutPrefix(line, "gitdir:")
	if !ok {
		return ""
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return ""
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(dir, target)
	}
	return filepath.Clean(target)
}

func readGitHeadFromDir(gitDir, commonDir string) string {
	headBytes, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return ""
	}
	head := strings.TrimSpace(string(headBytes))
	if ref, ok := strings.CutPrefix(head, "ref:"); ok {
		ref = strings.TrimSpace(ref)
		if target := resolveGitRef(gitDir, commonDir, ref); target != "" {
			return ref + "=" + target
		}
	}
	return head
}

func resolveGitRef(gitDir, commonDir, ref string) string {
	bases := []string{gitDir}
	if commonDir != "" && commonDir != gitDir {
		bases = append(bases, commonDir)
	}
	for _, base := range bases {
		if raw, err := os.ReadFile(filepath.Join(base, filepath.FromSlash(ref))); err == nil {
			return strings.TrimSpace(string(raw))
		}
		if raw, err := os.ReadFile(filepath.Join(base, "packed-refs")); err == nil {
			for _, line := range bytes.Split(raw, []byte{'\n'}) {
				trimmed := strings.TrimSpace(string(line))
				if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "^") {
					continue
				}
				fields := strings.Fields(trimmed)
				if len(fields) >= 2 && fields[1] == ref {
					return fields[0]
				}
			}
		}
	}
	return ""
}

func gitCommonDir(gitDir string) string {
	raw, err := os.ReadFile(filepath.Join(gitDir, "commondir"))
	if err != nil {
		return ""
	}
	rel := strings.TrimSpace(string(raw))
	if rel == "" {
		return ""
	}
	if filepath.IsAbs(rel) {
		return filepath.Clean(rel)
	}
	return filepath.Clean(filepath.Join(gitDir, rel))
}

func hashGitAuxFile(h hashWriter, key, abs string, buf []byte) {
	f, err := os.Open(abs)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			writeFingerprintField(h, key, "absent")
			return
		}
		writeFingerprintField(h, key, "err:"+err.Error())
		return
	}
	defer func() { _ = f.Close() }()
	sum := sha256.New()
	if _, err := io.CopyBuffer(sum, f, buf); err != nil {
		writeFingerprintField(h, key, "read-err:"+err.Error())
		return
	}
	writeFingerprintField(h, key, fmt.Sprintf("sha256:%x", sum.Sum(nil)))
}

func readGitPartialCloneFlag(gitDir, commonDir string) string {
	bases := []string{gitDir}
	if commonDir != "" && commonDir != gitDir {
		bases = append(bases, commonDir)
	}
	for _, base := range bases {
		raw, err := os.ReadFile(filepath.Join(base, "config"))
		if err != nil {
			continue
		}
		if val := parseGitPartialCloneConfig(raw); val != "" {
			return val
		}
	}
	return ""
}

func parseGitPartialCloneConfig(raw []byte) string {
	inExtensions := false
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
			continue
		}
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			section := strings.ToLower(strings.TrimSpace(trimmed[1 : len(trimmed)-1]))
			inExtensions = section == "extensions"
			continue
		}
		if !inExtensions {
			continue
		}
		k, v, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(k), "partialclone") {
			if idx := strings.IndexAny(v, "#;"); idx >= 0 {
				v = v[:idx]
			}
			return strings.TrimSpace(v)
		}
	}
	return ""
}
