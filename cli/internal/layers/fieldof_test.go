package layers

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// fieldOfFiles: the production files that walk a document by key (box.FieldOf), only to pass entries on as written.
var fieldOfFiles = map[string]string{
	"internal/cmds/testhooks/providers.go": "a model's lookup as JSON",
	"internal/creds/wizard.go":             "the installer's OpenCode seed",
	"internal/diag/checks_declared.go":     "an extension's plugin record",
	"internal/diag/checks_server.go":       "the harness server's answer",
	"internal/ops/repos.go":                "the admin configuration's repository entries, passed on as written",
}

func walksByKey(t *testing.T, path string, src []byte) bool {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), path, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	ast.Inspect(f, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "FieldOf" {
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "box" {
				found = true
			}
		}
		return !found
	})
	return found
}

func TestOnlyTheseFilesWalkADocumentByKey(t *testing.T) {
	root := moduleRoot(t)
	var walking []string
	for _, top := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if walksByKey(t, path, src) {
				rel, _ := filepath.Rel(root, path)
				walking = append(walking, filepath.ToSlash(rel))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	sort.Strings(walking)
	for _, f := range walking {
		if _, ok := fieldOfFiles[f]; !ok {
			t.Errorf("%s walks a document by key (box.FieldOf): read the configuration through box.Config, or list the file here with the document it walks", f)
		}
	}
	for f := range fieldOfFiles {
		if i := sort.SearchStrings(walking, f); i == len(walking) || walking[i] != f {
			t.Errorf("%s is listed but no longer calls box.FieldOf: drop it from the list", f)
		}
	}
}
