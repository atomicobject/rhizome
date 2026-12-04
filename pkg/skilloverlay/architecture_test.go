package skilloverlay_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestApplicationImportBoundaries(t *testing.T) {
	const module = "github.com/atomicobject/rhizome/pkg/"
	for _, rule := range []struct {
		root      string
		forbidden []string
	}{
		{".", []string{"app"}},
		{"../validate", []string{"app"}},
		{"../app/bootstrap", []string{"app/cli/init"}},
		{"../app/unifiedsearch", []string{"app/oneshotruntime", "app/bootstrap", "app/mcp"}},
	} {
		err := filepath.WalkDir(rule.root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, spec := range file.Imports {
				imported, err := strconv.Unquote(spec.Path.Value)
				if err != nil {
					return err
				}
				for _, pkg := range rule.forbidden {
					prefix := module + pkg
					if imported == prefix || strings.HasPrefix(imported, prefix+"/") {
						t.Errorf("%s imports %s across the %s boundary", path, imported, rule.root)
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
