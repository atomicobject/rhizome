package bootstrap

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/vault/assetroots"
	"github.com/atomicobject/rhizome/pkg/vault/ignore"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/watchhub"
)

// internalWatchSnapshot records content hashes of watched internal inputs and
// the effective ignore digest so pathless/overflow resyncs can detect and
// report missed edits to config, ignore rules, schemas, recipes, tasks, and
// actions without false positives.
type internalWatchSnapshot struct {
	files        map[string]string
	ignoreDigest string
}

type internalFileState struct {
	hash    string
	present bool
}

func captureInternalWatchSnapshot(vaultPath string, vaultDef obsidian.VaultDefinition) *internalWatchSnapshot {
	snap := &internalWatchSnapshot{
		files: map[string]string{},
	}
	if strings.TrimSpace(vaultPath) == "" {
		return snap
	}
	snap.ignoreDigest = ignore.SelectionIgnoreDigest(vaultPath, vaultDef.Excludes)
	for _, rel := range []string{
		".rhizome/config.yml",
		".rhizome/ignore",
		".obsidianignore",
	} {
		hashInternalFileInto(vaultPath, rel, snap.files)
	}
	for rel, hash := range captureInternalAssetFiles(vaultPath, assetroots.Ontology, isOntologySchemaPath) {
		snap.files[rel] = hash
	}
	for rel, hash := range captureInternalAssetFiles(vaultPath, assetroots.Recipes, watchhub.IsRecipeFile) {
		snap.files[rel] = hash
	}
	return snap
}

func isOntologySchemaPath(rel string) bool {
	return filepath.Ext(rel) == ".graphql"
}

func captureInternalAssetFiles(vaultPath string, kind assetroots.Kind, match func(string) bool) map[string]string {
	out := map[string]string{}
	if strings.TrimSpace(vaultPath) == "" {
		return out
	}
	roots, err := assetroots.Roots(vaultPath, kind)
	if err != nil {
		return out
	}
	for _, r := range roots {
		absRoot := r.Abs(vaultPath)
		_ = filepath.WalkDir(absRoot, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			if d.IsDir() {
				if p != absRoot && strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			rel, err := filepath.Rel(vaultPath, p)
			if err != nil {
				return nil
			}
			relSlash := filepath.ToSlash(rel)
			if !match(relSlash) {
				return nil
			}
			hashInternalFileInto(vaultPath, relSlash, out)
			return nil
		})
	}
	return out
}

func hashInternalFile(vaultPath, rel string) internalFileState {
	if strings.TrimSpace(vaultPath) == "" {
		return internalFileState{}
	}
	data, err := os.ReadFile(filepath.Join(vaultPath, filepath.FromSlash(rel)))
	if err != nil {
		return internalFileState{}
	}
	sum := sha256.Sum256(data)
	return internalFileState{hash: hex.EncodeToString(sum[:]), present: true}
}

func hashInternalFileInto(vaultPath, rel string, out map[string]string) {
	if st := hashInternalFile(vaultPath, rel); st.present {
		out[rel] = st.hash
	}
}

func cloneInternalWatchSnapshot(snap *internalWatchSnapshot) *internalWatchSnapshot {
	if snap == nil {
		return nil
	}
	files := make(map[string]string, len(snap.files))
	for k, v := range snap.files {
		files[k] = v
	}
	return &internalWatchSnapshot{
		files:        files,
		ignoreDigest: snap.ignoreDigest,
	}
}

func replaceInternalAssetKind(files map[string]string, kind assetroots.Kind, updated map[string]string) {
	for rel := range files {
		if assetroots.IsAssetPath(rel, kind) {
			delete(files, rel)
		}
	}
	for rel, hash := range updated {
		files[rel] = hash
	}
}

func isTrackedInternalFile(rel string) bool {
	rel = filepath.ToSlash(strings.TrimSpace(rel))
	switch {
	case rel == ".rhizome/config.yml", rel == ".rhizome/ignore", rel == ".obsidianignore":
		return true
	case assetroots.IsAssetPath(rel, assetroots.Ontology) && isOntologySchemaPath(rel):
		return true
	case assetroots.IsAssetPath(rel, assetroots.Recipes) && watchhub.IsRecipeFile(rel):
		return true
	default:
		return false
	}
}

func (w *unifiedSemanticWatcher) advanceInternalWatchSnapshot(
	resyncSnap *internalWatchSnapshot,
	appliedFiles map[string]internalFileState,
	appliedOntology map[string]string,
	appliedRecipes map[string]string,
	selectionChanged bool,
	appliedIgnoreDigest string,
) {
	if resyncSnap != nil {
		next := cloneInternalWatchSnapshot(resyncSnap)
		if selectionChanged && appliedIgnoreDigest != "" {
			next.ignoreDigest = appliedIgnoreDigest
		}
		w.internalMu.Lock()
		w.internalSnapshot = next
		w.internalMu.Unlock()
		return
	}
	if len(appliedFiles) == 0 && appliedOntology == nil && appliedRecipes == nil && !selectionChanged {
		return
	}
	w.internalMu.Lock()
	defer w.internalMu.Unlock()
	if w.internalSnapshot == nil {
		return
	}
	next := cloneInternalWatchSnapshot(w.internalSnapshot)
	for rel, st := range appliedFiles {
		if st.present {
			next.files[rel] = st.hash
		} else {
			delete(next.files, rel)
		}
	}
	if appliedOntology != nil {
		replaceInternalAssetKind(next.files, assetroots.Ontology, appliedOntology)
	}
	if appliedRecipes != nil {
		replaceInternalAssetKind(next.files, assetroots.Recipes, appliedRecipes)
	}
	if selectionChanged && appliedIgnoreDigest != "" {
		next.ignoreDigest = appliedIgnoreDigest
	}
	w.internalSnapshot = next
}

func diffInternalWatchSnapshots(prev, curr *internalWatchSnapshot) (changed []string, ignoreDigestChanged bool) {
	if prev == nil || curr == nil {
		return nil, false
	}
	ignoreDigestChanged = prev.ignoreDigest != curr.ignoreDigest
	seen := map[string]struct{}{}
	for path, prevHash := range prev.files {
		if currHash, ok := curr.files[path]; !ok || currHash != prevHash {
			seen[path] = struct{}{}
		}
	}
	for path, currHash := range curr.files {
		if prevHash, ok := prev.files[path]; !ok || prevHash != currHash {
			seen[path] = struct{}{}
		}
	}
	if len(seen) == 0 {
		return nil, ignoreDigestChanged
	}
	changed = make([]string, 0, len(seen))
	for path := range seen {
		changed = append(changed, path)
	}
	sort.Strings(changed)
	return changed, ignoreDigestChanged
}
