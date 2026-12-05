package validationrun

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/vault/assetroots"
)

type hashWriter interface {
	Write([]byte) (int, error)
}

func hashOntologySchemaFiles(root string) (string, error) {
	h := sha256.New()
	_, _ = h.Write([]byte("ontology-files:v1\n"))
	buf := make([]byte, 32*1024)
	roots, rootsErr := assetroots.Roots(root, assetroots.Ontology)
	if rootsErr != nil {
		writeFingerprintField(h, "roots-err", sanitizeRootError(root, rootsErr))
	}
	for _, assetRoot := range roots {
		writeFingerprintField(h, "root", assetRoot.Rel)
		if err := hashMatchingTree(h, root, assetRoot.Abs(root), buf, func(_ string, d fs.DirEntry) (bool, error) {
			if d.IsDir() {
				if strings.HasPrefix(d.Name(), ".") {
					return false, filepath.SkipDir
				}
				return false, nil
			}
			return strings.EqualFold(filepath.Ext(d.Name()), ".graphql"), nil
		}); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("sha256:%x", h.Sum(nil)), nil
}

func hashSingleFile(h hashWriter, root, rel string, buf []byte) {
	abs := filepath.Join(root, filepath.FromSlash(rel))
	hashStreamedFile(h, "file", rel, abs, root, buf)
}

func hashStreamedFile(h hashWriter, key, rel, abs, root string, buf []byte) {
	f, err := os.Open(abs)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			writeFingerprintField(h, key+"-absent", rel)
			return
		}
		writeFingerprintField(h, key+"-err", rel+":"+sanitizeRootError(root, err))
		return
	}
	defer func() { _ = f.Close() }()
	sum := sha256.New()
	if _, err := io.CopyBuffer(sum, f, buf); err != nil {
		writeFingerprintField(h, key+"-err", rel+":"+sanitizeRootError(root, err))
		return
	}
	writeFingerprintField(h, key, fmt.Sprintf("%s:%x", rel, sum.Sum(nil)))
}

func hashMatchingTree(h hashWriter, vaultRoot, dirAbs string, buf []byte, include func(rel string, d fs.DirEntry) (bool, error)) error {
	var files []string
	var errs []string
	walkErr := filepath.WalkDir(dirAbs, func(p string, d fs.DirEntry, err error) error {
		rel, relErr := filepath.Rel(vaultRoot, p)
		if relErr != nil {
			rel = filepath.Base(p)
		}
		rel = filepath.ToSlash(rel)
		if err != nil {
			errs = append(errs, rel+":"+sanitizeRootError(vaultRoot, err))
			return nil
		}
		if p == dirAbs {
			return nil
		}
		keep, decisionErr := include(rel, d)
		if decisionErr != nil {
			return decisionErr
		}
		if keep {
			files = append(files, rel)
		}
		return nil
	})
	if walkErr != nil {
		errs = append(errs, sanitizeRootError(vaultRoot, walkErr))
	}
	sort.Strings(errs)
	for _, msg := range errs {
		writeFingerprintField(h, "walk-err", msg)
	}
	sort.Strings(files)
	for _, rel := range files {
		hashSingleFile(h, vaultRoot, rel, buf)
	}
	return nil
}

func sanitizeRootError(root string, err error) string {
	if err == nil {
		return ""
	}
	return strings.ReplaceAll(err.Error(), root, "<vault>")
}

func writeFingerprintField(h hashWriter, key, value string) {
	_, _ = fmt.Fprintf(h, "%s=%d:%s\n", key, len(value), value)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return fmt.Sprintf("sha256:%x", sum[:])
}
