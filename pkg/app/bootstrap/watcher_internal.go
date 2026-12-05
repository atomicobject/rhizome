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
	"github.com/atomicobject/rhizome/pkg/vault/cache"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

// internalWatchSnapshot records content hashes of watched internal inputs and
// the effective ignore digest so pathless/overflow resyncs can detect and
// report missed edits to config, ignore rules, schemas, recipes, tasks, and
// actions without false positives.
type internalWatchSnapshot struct {
	files        map[string]string
	ignoreDigest string
}

func captureInternalWatchSnapshot(vaultPath string, vaultDef obsidian.VaultDefinition) *internalWatchSnapshot {
	snap := &internalWatchSnapshot{
		files: map[string]string{},
	}
	if strings.TrimSpace(vaultPath) == "" {
		return snap
	}
	snap.ignoreDigest = cache.SelectionIgnoreDigest(vaultPath, vaultDef.Excludes)
	for _, rel := range []string{
		".rhizome/config.yml",
		".rhizome/ignore",
		".obsidianignore",
		".rhizome/workflows.yml",
	} {
		hashInternalFileInto(vaultPath, rel, snap.files)
	}
	walkAssetKind := func(kind assetroots.Kind, match func(string) bool) {
		roots, err := assetroots.Roots(vaultPath, kind)
		if err != nil {
			return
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
				hashInternalFileInto(vaultPath, relSlash, snap.files)
				return nil
			})
		}
	}
	walkAssetKind(assetroots.Ontology, func(rel string) bool {
		return filepath.Ext(rel) == ".graphql"
	})
	walkAssetKind(assetroots.Recipes, isYAMLPath)
	walkAssetKind(assetroots.Tasks, isYAMLPath)
	walkAssetKind(assetroots.Actions, isYAMLPath)
	return snap
}

func hashInternalFileInto(vaultPath, rel string, out map[string]string) {
	data, err := os.ReadFile(filepath.Join(vaultPath, filepath.FromSlash(rel)))
	if err != nil {
		return
	}
	sum := sha256.Sum256(data)
	out[rel] = hex.EncodeToString(sum[:])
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
