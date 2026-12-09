package cli

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// docs/commands.md names every command as the code span `slicer NAME`, a
// nested one as `slicer NAME SUB`. The closing backtick is part of the match,
// so `slicer next-id` does not stand in for `slicer next`.
func TestDocs_CommandsPage_ListsEveryCommand(t *testing.T) {
	page, err := os.ReadFile(filepath.Join("..", "..", "docs", "commands.md"))
	if err != nil {
		t.Fatal(err)
	}
	var missing []string
	for path := range Surface() {
		if path == "__top__" {
			continue
		}
		span := "`slicer " + strings.ReplaceAll(path, "/", " ") + "`"
		if !strings.Contains(string(page), span) {
			missing = append(missing, span)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("docs/commands.md does not list:\n%s", strings.Join(missing, "\n"))
	}
}
