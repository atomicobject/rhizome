package validationrun

import (
	"context"
	"os"
	"path/filepath"
	"sort"

	"github.com/atomicobject/rhizome/pkg/vault/coderefs"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/bmatcuk/doublestar/v4"
)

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
