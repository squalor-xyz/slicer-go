package tui

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestTui_Libraries_OnlyTheTuiImportsThem: the core stays standard library
// only. This package alone imports third-party code, and only the three
// libraries the owner allowed.
//
// ork:passes-on-base
func TestTui_Libraries_OnlyTheTuiImportsThem(t *testing.T) {
	allowed := []string{"charm.land/bubbletea/v2", "charm.land/bubbles/v2", "charm.land/lipgloss/v2"}
	root := filepath.Join("..", "..")
	parsed := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		parsed++
		inTui := filepath.Dir(path) == filepath.Join(root, "internal", "tui")
		for _, spec := range file.Imports {
			name, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			first, _, _ := strings.Cut(name, "/")
			if !strings.Contains(first, ".") || strings.HasPrefix(name, "github.com/squalor-xyz/slicer-go/") {
				continue
			}
			library := slices.ContainsFunc(allowed, func(module string) bool {
				return name == module || strings.HasPrefix(name, module+"/")
			})
			if !inTui || !library {
				t.Errorf("%s imports %s", path, name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if parsed < 50 {
		t.Errorf("parsed %d Go files, want the whole module", parsed)
	}
}
