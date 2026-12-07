package store

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/vcs"
)

func gitignoreOf(root string) string { return filepath.Join(root, DirName, GitignoreName) }

// TestEnsureGitignore_PlainProject_AddsTheNamedLineOnce: Python's
// feedback.ensure_gitignore(root, name) adds name to .slicer/.gitignore and
// leaves the file alone when it already lists it.
func TestEnsureGitignore_PlainProject_AddsTheNamedLineOnce(t *testing.T) {
	root := resolved(t, t.TempDir())
	writeConfig(t, root, nil)
	if err := os.WriteFile(gitignoreOf(root), []byte("scratch"), 0o644); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := EnsureGitignore(root, "feedback-reported.json"); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := readText(t, gitignoreOf(root)), "scratch\nfeedback-reported.json\n"; got != want {
		t.Fatalf(".gitignore = %q; want %q", got, want)
	}
}

// TestEnsureGitignore_PlainProject_ErrorIsReturned: only the linked-worktree
// branch is advisory; a .slicer/.gitignore that cannot be written is an
// error, as Python's OSError reaches `main`.
func TestEnsureGitignore_PlainProject_ErrorIsReturned(t *testing.T) {
	root := resolved(t, t.TempDir())
	writeConfig(t, root, nil)
	if err := os.Mkdir(gitignoreOf(root), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := EnsureGitignore(root, "feedback.md"); err == nil {
		t.Fatal("EnsureGitignore with an unwritable .gitignore = nil; want its error")
	}
}

func linkedWorktree(t *testing.T) (main, linked string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	vcs.ClearCache()
	main = resolved(t, t.TempDir())
	gitRun(t, main, "init", "-q", "-b", "main")
	gitRun(t, main, "commit", "-q", "--allow-empty", "-m", "init")
	linked = filepath.Join(resolved(t, t.TempDir()), "linked")
	gitRun(t, main, "worktree", "add", "-q", "-b", "feature", linked)
	writeConfig(t, linked, nil)
	if err := os.WriteFile(gitignoreOf(linked), []byte("feedback.md\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return main, linked
}

// TestEnsureGitignore_LinkedWorktree_NamesTheLineItWasAskedFor: in a linked
// worktree the line **/.slicer/NAME goes to the repository's info/exclude and
// the tracked .slicer/.gitignore stays as it was.
func TestEnsureGitignore_LinkedWorktree_NamesTheLineItWasAskedFor(t *testing.T) {
	main, linked := linkedWorktree(t)
	if err := EnsureGitignore(linked, "feedback-reported.json"); err != nil {
		t.Fatal(err)
	}
	if got := readText(t, gitignoreOf(linked)); got != "feedback.md\n" {
		t.Fatalf(".gitignore = %q; want it unchanged", got)
	}
	exclude := filepath.Join(main, ".git", "info", "exclude")
	if got := readText(t, exclude); !containsLine(splitLines(got), "**/.slicer/feedback-reported.json") {
		t.Fatalf("info/exclude = %q; want the sidecar line", got)
	}
}

// TestAddGitignoreLines_LinkedWorktree_WritesTheTrackedFile: setup-git
// --attributes brings .slicer/.gitignore itself up to date, in a linked
// worktree too, and reports only the names the file lacked.
func TestAddGitignoreLines_LinkedWorktree_WritesTheTrackedFile(t *testing.T) {
	_, linked := linkedWorktree(t)
	added, err := AddGitignoreLines(linked, "feedback.md", "relay-runs.jsonl")
	if err != nil || !slices.Equal(added, []string{"relay-runs.jsonl"}) {
		t.Fatalf("AddGitignoreLines = %q, %v; want the one line the file lacked", added, err)
	}
	if got, want := readText(t, gitignoreOf(linked)), "feedback.md\nrelay-runs.jsonl\n"; got != want {
		t.Fatalf(".gitignore = %q; want %q", got, want)
	}
}

// TestEnsureGitignore_LinkedWorktree_ExcludeUnwritableIsAdvisory: the exclude
// file is outside the worktree, where a sandbox may refuse writes, so a
// failure there never blocks the write it guards.
func TestEnsureGitignore_LinkedWorktree_ExcludeUnwritableIsAdvisory(t *testing.T) {
	main, linked := linkedWorktree(t)
	exclude := filepath.Join(main, ".git", "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(exclude), 0o755); err != nil {
		t.Fatal(err)
	}
	os.Remove(exclude)
	if err := os.Mkdir(exclude, 0o755); err != nil { // a directory: replacing it fails
		t.Fatal(err)
	}
	if err := EnsureGitignore(linked, "feedback-reported.json"); err != nil {
		t.Fatalf("EnsureGitignore = %v; want the exclude failure ignored", err)
	}
	if got := readText(t, gitignoreOf(linked)); got != "feedback.md\n" {
		t.Fatalf(".gitignore = %q; want it unchanged", got)
	}
}
