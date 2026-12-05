package cli

import (
	"path/filepath"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// syncProject writes a project with one open item and two sync targets, A.md
// (stale) and B.md (current), and returns its root.
func syncProject(t *testing.T) string {
	t.Helper()
	root := nextProject(t, model.Item{ID: "S01", Title: "One", Status: "open", Importance: 2, Urgency: 2})
	writeFile(t, filepath.Join(root, store.DirName, store.ConfigName), `{"sync": {"targets": [`+
		`{"name": "a", "path": "A.md", "match": "^Next: .*$", "template": "Next: {{next}}"}, `+
		`{"name": "b", "path": "B.md", "match": "^Next: .*$", "template": "Next: {{next}}"}]}}`)
	writeFile(t, filepath.Join(root, "A.md"), "Next: old\n")
	writeFile(t, filepath.Join(root, "B.md"), "Next: **S01** One\n")
	return root
}

const syncStaleJSON = "[\n  {\n    \"target\": \"a\",\n    \"path\": \"A.md\",\n    \"stale\": true,\n    \"detail\": \"line is stale\"\n  },\n" +
	"  {\n    \"target\": \"b\",\n    \"path\": \"B.md\",\n    \"stale\": false,\n    \"detail\": \"\"\n  }\n]\n"

// sync --check prints one "stale PATH: DETAIL" line per stale target and
// exits 1 (DRIFT) without writing; --json prints every target.
func TestSyncCommand_Check_Drift(t *testing.T) {
	root := syncProject(t)
	code, out, errOut := run(t, "sync", "--check", "--root", root)
	if code != 1 || out != "stale A.md: line is stale\n" || errOut != "" {
		t.Errorf("sync --check = %d, %q, %q", code, out, errOut)
	}
	code, out, _ = run(t, "sync", "--check", "--json", "--root", root)
	if code != 1 || out != syncStaleJSON {
		t.Errorf("sync --check --json = %d, %q", code, out)
	}
	code, out, _ = run(t, "sync", "--check", "--json", "--lean", "--root", root)
	want := `[{"target":"a","path":"A.md","stale":true,"detail":"line is stale"},{"target":"b","path":"B.md","stale":false}]` + "\n"
	if code != 1 || out != want {
		t.Errorf("sync --check --json --lean = %d, %q", code, out)
	}
	if got := readFile(t, filepath.Join(root, "A.md")); got != "Next: old\n" {
		t.Errorf("sync --check wrote A.md: %q", got)
	}
}

// sync writes the stale targets, prints "wrote PATH" for each and exits 0;
// its JSON is the plans it acted on. A second run finds everything current.
func TestSyncCommand_Write(t *testing.T) {
	root := syncProject(t)
	code, out, errOut := run(t, "sync", "--json", "--root", root)
	if code != 0 || out != syncStaleJSON || errOut != "" {
		t.Errorf("sync --json = %d, %q, %q", code, out, errOut)
	}
	if got := readFile(t, filepath.Join(root, "A.md")); got != "Next: **S01** One\n" {
		t.Errorf("A.md = %q", got)
	}
	writeFile(t, filepath.Join(root, "A.md"), "Next: old\n")
	if code, out, _ := run(t, "sync", "--root", root); code != 0 || out != "wrote A.md\n" {
		t.Errorf("sync = %d, %q", code, out)
	}
	if code, out, _ := run(t, "sync", "--root", root); code != 0 || out != "sync targets already current\n" {
		t.Errorf("sync when current = %d, %q", code, out)
	}
	if code, out, _ := run(t, "sync", "--check", "--root", root); code != 0 || out != "sync targets are current\n" {
		t.Errorf("sync --check when current = %d, %q", code, out)
	}
}

// With no targets sync prints that everything is current, or [].
func TestSyncCommand_NoTargets(t *testing.T) {
	root := nextProject(t)
	if code, out, _ := run(t, "sync", "--json", "--root", root); code != 0 || out != "[]\n" {
		t.Errorf("sync --json = %d, %q", code, out)
	}
}

// A planning error is the command's error: a count mismatch is code config
// (exit 3).
func TestSyncCommand_CountMismatch(t *testing.T) {
	root := syncProject(t)
	writeFile(t, filepath.Join(root, "A.md"), "nothing\n")
	code, out, errOut := run(t, "sync", "--check", "--root", root)
	if code != 3 || out != "" || errOut != "slicer: sync target 'a': pattern '^Next: .*$' matched 0 lines in A.md, expected 1\n" {
		t.Errorf("sync --check = %d, %q, %q", code, out, errOut)
	}
}
