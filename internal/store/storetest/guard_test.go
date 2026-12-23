package storetest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A test file without the integration tag is a unit test, and a unit test never opens SQLite: it
// gets a storetest.Mock instead. Real databases are exercised by the files tagged
// //go:build integration, which CI runs as its own job.
func TestUnitTestsOpenNoDatabase(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	opens := map[string]bool{"store": true, "memory": true, "sql": true}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "apps", "testdata", "vendor":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if integration(raw) {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, raw, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "Open" {
				if x, ok := sel.X.(*ast.Ident); ok && opens[x.Name] {
					rel, _ := filepath.Rel(root, path)
					t.Errorf("%s opens a database with %s.Open; use storetest.New(), or tag the file //go:build integration", rel, x.Name)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// integration reports whether the file's build constraint asks for the integration tag.
func integration(src []byte) bool {
	for _, line := range strings.Split(string(src), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "//go:build") {
			return strings.Contains(line, "integration")
		}
		if strings.HasPrefix(line, "package ") {
			return false
		}
	}
	return false
}
