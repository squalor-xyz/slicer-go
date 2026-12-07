package parity

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The migrate scenario embeds the legacy fixture the migrator tests use. This
// holds the two copies equal byte for byte, and runs without Python.
func TestHarness_MigrateScenario_EmbedsTheLegacyFixture(t *testing.T) {
	s, err := LoadScenario(filepath.Join("scenarios", "migrate.json"))
	if err != nil {
		t.Fatal(err)
	}
	const prefix = "docs/slices/"
	tree := os.DirFS(filepath.Join("..", "internal", "legacy", "testdata", "legacy"))
	files := map[string]bool{}
	err = fs.WalkDir(tree, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(tree, path)
		if err != nil {
			return err
		}
		files[prefix+path] = true
		got, want := s.Fixture[prefix+path], string(data)
		if got != want {
			i := 0
			for i < len(got) && i < len(want) && got[i] == want[i] {
				i++
			}
			t.Errorf("%s differs at byte %d (%d bytes, want %d):\ngot  %q\nwant %q", path, i, len(got), len(want),
				got[i:min(i+60, len(got))], want[i:min(i+60, len(want))])
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for path := range s.Fixture {
		if strings.HasPrefix(path, prefix) && !files[path] {
			t.Errorf("%s is not in the fixture", path)
		}
	}
}
