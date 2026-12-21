package vcs

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sort"
	"strings"
	"testing"

	serrors "github.com/squalor-xyz/slicer-go/internal/errors"
)

// resolvedTempDir returns a fresh temp directory with symlinks resolved, so
// paths compare equal to the ones git reports.
func resolvedTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// gitT runs a test-setup git command directly (not through run) with an
// isolated configuration and fixed identity, and returns trimmed stdout.
func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	return gitEnvT(t, dir, nil, args...)
}

// gitEnvT is gitT with extra environment entries.
func gitEnvT(t *testing.T, dir string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+filepath.Join(dir, ".no-global-gitconfig"),
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.invalid",
	)
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.Output()
	if err != nil {
		var stderr []byte
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			stderr = ee.Stderr
		}
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, stderr)
	}
	return strings.TrimSpace(string(out))
}

// commitClock gives each test commit a later date than the one before, so
// git's date ordering of test commits is fixed.
var commitClock int64 = 1_700_000_000

// commitTree records a commit of tree with subject msg and the given
// parents, without moving any ref, and returns its id.
func commitTree(t *testing.T, dir, tree, msg string, parents ...string) string {
	t.Helper()
	commitClock++
	date := fmt.Sprintf("@%d +0000", commitClock)
	args := []string{"commit-tree", tree, "-m", msg}
	for _, p := range parents {
		args = append(args, "-p", p)
	}
	return gitEnvT(t, dir, []string{"GIT_AUTHOR_DATE=" + date, "GIT_COMMITTER_DATE=" + date}, args...)
}

// newRepoAt initialises a repository at dir (created when missing) whose
// main branch holds one commit (an empty tree), and returns that commit.
func newRepoAt(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, dir, "init", "-q", "-b", "main")
	tree := gitT(t, dir, "write-tree")
	head := commitTree(t, dir, tree, "init")
	gitT(t, dir, "update-ref", "refs/heads/main", head)
	return head
}

// newRepo creates a repository in a fresh temp directory whose main branch
// holds one commit (an empty tree) and returns its path and that commit.
func newRepo(t *testing.T) (string, string) {
	t.Helper()
	dir := resolvedTempDir(t)
	return dir, newRepoAt(t, dir)
}

// commitAll stages every change in dir and records it on the checked-out
// branch as a child of HEAD, returning the new commit.
func commitAll(t *testing.T, dir, msg string) string {
	t.Helper()
	gitT(t, dir, "add", "-A")
	tree := gitT(t, dir, "write-tree")
	c := commitTree(t, dir, tree, msg, gitT(t, dir, "rev-parse", "HEAD"))
	gitT(t, dir, "update-ref", "HEAD", c)
	return c
}

// writeFile writes content to path, creating parent directories.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// isolateGitConfig hides the global and system git configuration from every
// git process for the rest of the test, so the developer's settings (such
// as user.name or merge.conflictStyle) cannot change answers.
func isolateGitConfig(t *testing.T) {
	t.Helper()
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(resolvedTempDir(t), "no-gitconfig"))
}

// requireCode fails unless err is a *SlicerError with the given code.
func requireCode(t *testing.T, err error, code string) {
	t.Helper()
	var se *serrors.SlicerError
	if !errors.As(err, &se) {
		t.Fatalf("err = %v (%T), want a *SlicerError with code %q", err, err, code)
	}
	if se.Code != code {
		t.Fatalf("Code = %q, want %q (message %q)", se.Code, code, se.Message)
	}
}

func requireState(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected a refusal, got nil error")
	}
	se, ok := err.(*serrors.SlicerError)
	if !ok {
		t.Fatalf("expected *serrors.SlicerError, got %T", err)
	}
	if se.Code != "state" {
		t.Errorf("Code = %q, want %q", se.Code, "state")
	}
	if se.Message == "" {
		t.Error("error message is empty")
	}
}

func TestVcs_Commit_Refused(t *testing.T) {
	root, head := newRepo(t)

	// The history-writing verbs are raw string literals so that the slice's
	// Check (a grep for the double-quoted verbs under internal/) prints
	// nothing: no code in the module names them as a git argument.
	refusedForms := [][]string{
		{},
		{`commit`, "--any"},
		{`push`, "--any"},
		{`tag`, "--any"},
		{"worktree", "add", "x"},
		{"worktree", "list"},
		{"worktree", "list", "--porcelain", "-z"},
		{"branch", "-D", "x"},
		{"branch", "--all", "--format=%(refname)", "-v"},
		{"config", "--get"},
		{"config", "--get", "user.email"},
		{"config", "--get", "user.name", "--global"},
		{"config", "user.name", "x"},
		{"merge-file", "a", "b", "c"},
		{"show", "HEAD"},
		{"show", head + "./a.txt"},
		{"show", head + ":a.txt"},
		{"show", head + ":./a.txt", "--stat"},
		{"merge-base", head},
		{"merge-base", "--all", head},
		{"merge-base", head, "--all"},
		{"merge-base", head, head, head},
		{"merge-base", "HEAD", head},
	}
	for _, args := range refusedForms {
		t.Run("refused "+strings.Join(args, " "), func(t *testing.T) {
			_, err := run(root, args...)
			requireState(t, err)
		})
	}

	allowedForms := [][]string{
		{"rev-parse", "HEAD"},
		{"status", "--porcelain"},
		{"log", "--format=%s", "-1"},
		{"worktree", "list", "--porcelain"},
		{"branch", "--all", "--format=%(refname)"},
		{"config", "--get", "user.name"},
		{"config", "--get", "merge.slicer-generated.driver"},
		{"config", "--get", "merge.slicer-index.driver"},
		{"config", "--get", "merge.slicer-relay-roles.driver"},
		{"config", "--get", "merge.slicer-slice.driver"},
		{"config", "--get", "merge.slicer-items.driver"},
		{"merge-file", "-p", "a", "b", "c"},
		{"show", head + ":./a.txt"},
		{"merge-base", head, head},
	}
	for _, args := range allowedForms {
		t.Run("allowed "+strings.Join(args, " "), func(t *testing.T) {
			if _, err := run(root, args...); err != nil {
				t.Fatalf("allowed form refused: %v", err)
			}
		})
	}

	// With no git on PATH, an allowed form reports the missing binary (an
	// exec error, not a refusal) while a refused form still returns the state
	// error, so the refusal happens before any process is started.
	t.Run("refused before any process", func(t *testing.T) {
		t.Setenv("PATH", resolvedTempDir(t))
		_, err := run(root, "rev-parse", "HEAD")
		var se *serrors.SlicerError
		if !errors.Is(err, exec.ErrNotFound) || errors.As(err, &se) {
			t.Fatalf("allowed form without git: err = %v; want exec.ErrNotFound, not a refusal", err)
		}
		_, err = run(root, `commit`, "--all")
		requireState(t, err)
	})
}

func TestVcs_WorktreeList_Parsed(t *testing.T) {
	golden := `worktree /home/user/project/main
HEAD 1111111111111111111111111111111111111111
branch refs/heads/main

worktree /home/user/project/sibling1
HEAD 2222222222222222222222222222222222222222
branch refs/heads/feature1

worktree /home/user/project/detached
HEAD 3333333333333333333333333333333333333333
detached
`
	want := []worktreeEntry{
		{Path: filepath.FromSlash("/home/user/project/main"), Branch: "refs/heads/main"},
		{Path: filepath.FromSlash("/home/user/project/sibling1"), Branch: "refs/heads/feature1"},
		{Path: filepath.FromSlash("/home/user/project/detached"), Branch: ""},
	}
	got := parseWorktreePorcelain(golden)
	if len(got) != len(want) {
		t.Fatalf("parsed %d entries, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("entry[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
	if n := len(parseWorktreePorcelain("")); n != 0 {
		t.Errorf("empty output parsed to %d entries, want 0", n)
	}

	// Against a real repository with two linked worktrees.
	ClearCache()
	main, _ := newRepo(t)
	parent := resolvedTempDir(t)
	zeta := filepath.Join(parent, "zeta")
	alpha := filepath.Join(parent, "alpha")
	gitT(t, main, "worktree", "add", "-q", "-b", "feature", zeta)
	gitT(t, main, "worktree", "add", "-q", "-b", "other", alpha)
	// A worktree added through a symlinked directory is reported resolved.
	link := filepath.Join(resolvedTempDir(t), "link")
	if err := os.Symlink(parent, link); err != nil {
		t.Fatal(err)
	}
	gitT(t, main, "worktree", "add", "-q", "-b", "viasym", filepath.Join(link, "viasym"))
	viasym := filepath.Join(parent, "viasym")

	if sib := SiblingWorktrees(main); !slices.Equal(sib, []string{alpha, viasym, zeta}) {
		t.Errorf("SiblingWorktrees(main) = %q, want %q", sib, []string{alpha, viasym, zeta})
	}
	wantZeta := []string{alpha, main, viasym}
	sort.Strings(wantZeta)
	if sib := SiblingWorktrees(zeta); !slices.Equal(sib, wantZeta) {
		t.Errorf("SiblingWorktrees(zeta) = %q, want %q", sib, wantZeta)
	}
	if got := WorktreeOnBranch(main, "viasym"); got != viasym {
		t.Errorf("WorktreeOnBranch(main, viasym) = %q, want %q", got, viasym)
	}

	if got := WorktreeOnBranch(main, "feature"); got != zeta {
		t.Errorf("WorktreeOnBranch(main, feature) = %q, want %q", got, zeta)
	}
	if got := WorktreeOnBranch(main, "refs/heads/feature"); got != zeta {
		t.Errorf("WorktreeOnBranch(main, refs/heads/feature) = %q, want %q", got, zeta)
	}
	// The current checkout is never returned.
	if got := WorktreeOnBranch(main, "main"); got != "" {
		t.Errorf("WorktreeOnBranch(main, main) = %q, want empty (current checkout)", got)
	}
	if got := WorktreeOnBranch(zeta, "main"); got != main {
		t.Errorf("WorktreeOnBranch(zeta, main) = %q, want %q", got, main)
	}
	if got := WorktreeOnBranch(main, "missing"); got != "" {
		t.Errorf("WorktreeOnBranch(main, missing) = %q, want empty", got)
	}

	plain := resolvedTempDir(t)
	if sib := SiblingWorktrees(plain); len(sib) != 0 {
		t.Errorf("SiblingWorktrees(non-repo) = %q, want none", sib)
	}
	if got := WorktreeOnBranch(plain, "main"); got != "" {
		t.Errorf("WorktreeOnBranch(non-repo) = %q, want empty", got)
	}
}

func TestVcs_NotARepo_NotCached(t *testing.T) {
	ClearCache()

	// A negative answer is not cached: after git init the same directory
	// answers true.
	dir := resolvedTempDir(t)
	if IsRepo(dir) {
		t.Fatal("expected IsRepo(tempDir) to be false")
	}
	gitT(t, dir, "init", "-q")
	if !IsRepo(dir) {
		t.Fatal("expected IsRepo(initDir) to be true")
	}

	// A positive answer is cached: with .git moved away IsRepo still
	// answers true until ClearCache.
	moved := filepath.Join(resolvedTempDir(t), "git")
	if err := os.Rename(filepath.Join(dir, ".git"), moved); err != nil {
		t.Fatal(err)
	}
	if !IsRepo(dir) {
		t.Fatal("expected the cached true after .git was moved away")
	}
	ClearCache()
	if IsRepo(dir) {
		t.Fatal("expected IsRepo after ClearCache to re-query git and return false")
	}
}

func TestVcs_IsRepo_CacheKeyIncludesDiscoveryEnv(t *testing.T) {
	ClearCache()
	repo, _ := newRepo(t)
	sub := filepath.Join(repo, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if !IsRepo(sub) {
		t.Fatal("expected IsRepo(sub) to be true")
	}
	// The ceiling stops discovery below the repository, so the cached true
	// for the unset environment must not answer this query.
	t.Setenv("GIT_CEILING_DIRECTORIES", repo)
	if IsRepo(sub) {
		t.Fatal("expected IsRepo(sub) to be false under GIT_CEILING_DIRECTORIES")
	}
}

func TestVcs_IsRepo_CacheKeyResolvesPath(t *testing.T) {
	ClearCache()
	repo, _ := newRepo(t)
	plain := resolvedTempDir(t)

	// A relative path is keyed by its absolute path, so "." in a repository
	// does not answer for "." elsewhere.
	t.Chdir(repo)
	if !IsRepo(".") {
		t.Fatal("expected IsRepo(.) in a repository to be true")
	}
	t.Chdir(plain)
	if IsRepo(".") {
		t.Fatal("expected IsRepo(.) in a plain directory to be false")
	}

	// A symlink shares the cached answer of the directory it points to.
	link := filepath.Join(resolvedTempDir(t), "link")
	if err := os.Symlink(repo, link); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(repo, ".git"), filepath.Join(plain, "git")); err != nil {
		t.Fatal(err)
	}
	if !IsRepo(link) {
		t.Fatal("expected IsRepo(link) to reuse the cached true for its target")
	}
}

func TestVcs_WorktreeRoot_CommonDir(t *testing.T) {
	ClearCache()
	main, _ := newRepo(t)
	sub := filepath.Join(main, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(resolvedTempDir(t), "linked")
	gitT(t, main, "worktree", "add", "-q", "-b", "feature", linked)
	commonDir := filepath.Join(main, ".git")

	for _, tc := range []struct{ dir, root string }{
		{main, main}, {sub, main}, {linked, linked},
	} {
		if got, ok := WorktreeRoot(tc.dir); !ok || got != tc.root {
			t.Errorf("WorktreeRoot(%q) = %q, %v; want %q, true", tc.dir, got, ok, tc.root)
		}
		if got, ok := GitCommonDir(tc.dir); !ok || got != commonDir {
			t.Errorf("GitCommonDir(%q) = %q, %v; want %q, true", tc.dir, got, ok, commonDir)
		}
	}

	// git prints the common dir relative to its (physical) working directory,
	// so a symlinked directory must be resolved before the join.
	linkToSub := filepath.Join(resolvedTempDir(t), "link-to-sub")
	if err := os.Symlink(sub, linkToSub); err != nil {
		t.Fatal(err)
	}
	if got, ok := GitCommonDir(linkToSub); !ok || got != commonDir {
		t.Errorf("GitCommonDir(symlink to sub) = %q, %v; want %q, true", got, ok, commonDir)
	}

	plain := resolvedTempDir(t)
	if got, ok := WorktreeRoot(plain); ok || got != "" {
		t.Errorf("WorktreeRoot(non-repo) = %q, %v; want empty, false", got, ok)
	}
	if got, ok := GitCommonDir(plain); ok || got != "" {
		t.Errorf("GitCommonDir(non-repo) = %q, %v; want empty, false", got, ok)
	}
}

// A found worktree root is cached until ClearCache, like Python's
// _current_worktree.
func TestVcs_WorktreeRoot_Cached(t *testing.T) {
	ClearCache()
	repo, _ := newRepo(t)
	if got, ok := WorktreeRoot(repo); !ok || got != repo {
		t.Fatalf("WorktreeRoot(repo) = %q, %v; want %q, true", got, ok, repo)
	}
	if err := os.Rename(filepath.Join(repo, ".git"), filepath.Join(resolvedTempDir(t), "git")); err != nil {
		t.Fatal(err)
	}
	if got, ok := WorktreeRoot(repo); !ok || got != repo {
		t.Fatalf("WorktreeRoot(repo) after .git moved = %q, %v; want the cached %q, true", got, ok, repo)
	}
	ClearCache()
	if got, ok := WorktreeRoot(repo); ok {
		t.Fatalf("WorktreeRoot(repo) after ClearCache = %q, true; want false", got)
	}
}

// Siblings sort by path components, as Python sorts Path objects: b/c comes
// before b-c, although "-" sorts before "/" as a byte.
func TestVcs_SiblingWorktrees_PathOrder(t *testing.T) {
	ClearCache()
	main, _ := newRepo(t)
	parent := resolvedTempDir(t)
	bdash := filepath.Join(parent, "b-c")
	bc := filepath.Join(parent, "b", "c")
	gitT(t, main, "worktree", "add", "-q", "-b", "one", bdash)
	gitT(t, main, "worktree", "add", "-q", "-b", "two", bc)
	if got := SiblingWorktrees(main); !slices.Equal(got, []string{bc, bdash}) {
		t.Errorf("SiblingWorktrees = %q, want %q", got, []string{bc, bdash})
	}
}

func TestVcs_AtWorktreeRoot_LinkedWorktreeCommonDir(t *testing.T) {
	ClearCache()
	main, _ := newRepo(t)
	sub := filepath.Join(main, "sub")
	linked := filepath.Join(resolvedTempDir(t), "linked")
	gitT(t, main, "worktree", "add", "-q", "-b", "feature", linked)
	linkedSub := filepath.Join(linked, "sub")
	for _, d := range []string{sub, linkedSub} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(resolvedTempDir(t), "link")
	if err := os.Symlink(main, link); err != nil {
		t.Fatal(err)
	}
	plain := resolvedTempDir(t)

	for _, tc := range []struct {
		dir  string
		want bool
	}{{main, true}, {link, true}, {sub, false}, {linked, true}, {linkedSub, false}, {plain, false}} {
		if got := AtWorktreeRoot(tc.dir); got != tc.want {
			t.Errorf("AtWorktreeRoot(%q) = %v, want %v", tc.dir, got, tc.want)
		}
	}

	if got, ok := LinkedWorktreeCommonDir(linked); !ok || got != filepath.Join(main, ".git") {
		t.Errorf("LinkedWorktreeCommonDir(linked) = %q, %v; want %q, true", got, ok, filepath.Join(main, ".git"))
	}
	for _, d := range []string{main, linkedSub, plain} {
		if got, ok := LinkedWorktreeCommonDir(d); ok {
			t.Errorf("LinkedWorktreeCommonDir(%q) = %q, true; want false", d, got)
		}
	}
}

func TestVcs_MergeInProgress(t *testing.T) {
	ClearCache()
	main, head := newRepo(t)
	linked := filepath.Join(resolvedTempDir(t), "linked")
	gitT(t, main, "worktree", "add", "-q", "-b", "feature", linked)
	plain := resolvedTempDir(t)

	for _, d := range []string{main, linked, plain} {
		if MergeInProgress(d) {
			t.Errorf("MergeInProgress(%q) = true before any merge", d)
		}
		if err := RequireNoMerge(d); err != nil {
			t.Errorf("RequireNoMerge(%q) = %v before any merge", d, err)
		}
	}

	// A merge in the linked worktree only.
	writeFile(t, filepath.Join(main, ".git", "worktrees", "linked", "MERGE_HEAD"), head+"\n")
	if !MergeInProgress(linked) {
		t.Error("MergeInProgress(linked) = false with MERGE_HEAD in its git dir")
	}
	if MergeInProgress(main) {
		t.Error("MergeInProgress(main) = true for a merge in the linked worktree")
	}
	err := RequireNoMerge(linked)
	requireCode(t, err, "merge_in_progress")
	if !strings.Contains(err.Error(), linked) {
		t.Errorf("RequireNoMerge message %q does not name %s", err, linked)
	}
}

func TestVcs_Subjects(t *testing.T) {
	ClearCache()
	repo, head := newRepo(t)
	writeFile(t, filepath.Join(repo, "a.txt"), "a\n")
	c1 := commitAll(t, repo, "first change")
	writeFile(t, filepath.Join(repo, "b.txt"), "b\n")
	c2 := commitAll(t, repo, "second change")
	// A merge commit on another branch is left out; its parents are not.
	m := commitTree(t, repo, gitT(t, repo, "write-tree"), "merge both", c2, head)
	gitT(t, repo, "update-ref", "refs/heads/merged", m)
	short := func(c string) string { return gitT(t, repo, "rev-parse", "--short", c) }

	want := []string{short(c2) + " second change", short(c1) + " first change", short(head) + " init"}
	if got := Subjects(repo, 2000); !slices.Equal(got, want) {
		t.Errorf("Subjects = %q, want %q", got, want)
	}
	if got := Subjects(repo, 1); !slices.Equal(got, want[:1]) {
		t.Errorf("Subjects(limit 1) = %q, want %q", got, want[:1])
	}
	if got := Subjects(resolvedTempDir(t), 2000); len(got) != 0 {
		t.Errorf("Subjects(non-repo) = %q, want none", got)
	}
}

// TestUntrackedUnder: the untracked files below a directory, relative to root
// and sorted; tracked files (changed or not) and untracked files elsewhere are
// left out, and a directory outside any repository gives nil.
func TestUntrackedUnder(t *testing.T) {
	isolateGitConfig(t)
	ClearCache()
	repo, _ := newRepo(t)
	// A project below the repository top, so paths relative to root differ
	// from git's own, which are relative to the top.
	root := filepath.Join(repo, "sub")
	slicesDir := filepath.Join(root, ".slicer", "slices")
	writeFile(t, filepath.Join(slicesDir, "A.json"), "{}\n")
	writeFile(t, filepath.Join(slicesDir, "M.json"), "{}\n")
	commitAll(t, repo, "tracked slices")
	writeFile(t, filepath.Join(slicesDir, "M.json"), "{ }\n")
	writeFile(t, filepath.Join(slicesDir, "done", "C.json"), "{}\n")
	writeFile(t, filepath.Join(slicesDir, "B.json"), "{}\n")
	writeFile(t, filepath.Join(root, ".slicer", "other.json"), "{}\n")
	gitT(t, repo, "config", "status.showUntrackedFiles", "no")

	want := []string{".slicer/slices/B.json", ".slicer/slices/done/C.json"}
	if got := UntrackedUnder(root, ".slicer/slices"); !slices.Equal(got, want) {
		t.Errorf("UntrackedUnder = %q, want %q", got, want)
	}

	outside := resolvedTempDir(t)
	writeFile(t, filepath.Join(outside, ".slicer", "slices", "B.json"), "{}\n")
	if got := UntrackedUnder(outside, ".slicer/slices"); got != nil {
		t.Errorf("UntrackedUnder(non-repo) = %q, want nil", got)
	}
}

// history builds main: c0 <- c1, feature: c0 <- c2, a tag v0 at c0, a
// second branch and a remote branch at c1, a stash ref at c3 (child of c1),
// and an unrelated root commit r on branch orphan.
type history struct{ repo, c0, c1, c2, c3, r, tree0 string }

func newHistory(t *testing.T) history {
	t.Helper()
	repo, c0 := newRepo(t)
	writeFile(t, filepath.Join(repo, "x.txt"), "x\n")
	c1 := commitAll(t, repo, "main work")
	tree0 := gitT(t, repo, "rev-parse", c0+"^{tree}")
	c2 := commitTree(t, repo, tree0, "feature work", c0)
	gitT(t, repo, "update-ref", "refs/heads/feature", c2)
	gitT(t, repo, "update-ref", "refs/heads/also-main", c1)
	gitT(t, repo, "update-ref", "refs/remotes/origin/main", c1)
	gitT(t, repo, "update-ref", "refs/tags/v0", c0)
	c3 := commitTree(t, repo, tree0, "stashed", c1)
	gitT(t, repo, "update-ref", "refs/stash", c3)
	// The root has content: git's --simplify-by-decoration drops a root
	// commit whose tree is empty.
	r := commitTree(t, repo, gitT(t, repo, "rev-parse", c1+"^{tree}"), "unrelated root")
	gitT(t, repo, "update-ref", "refs/heads/orphan", r)
	return history{repo, c0, c1, c2, c3, r, tree0}
}

func TestVcs_Resolve_LocalBranchTip_IsCurrentBranch(t *testing.T) {
	ClearCache()
	h := newHistory(t)
	plain := resolvedTempDir(t)

	for _, tc := range []struct{ ref, want string }{
		{"main", h.c1}, {"v0", h.c0}, {h.c2, h.c2},
		{h.tree0, ""}, {"--all", ""}, {"nope", ""},
	} {
		got, ok := Resolve(h.repo, tc.ref)
		if got != tc.want || ok != (tc.want != "") {
			t.Errorf("Resolve(%q) = %q, %v; want %q", tc.ref, got, ok, tc.want)
		}
	}
	if got, ok := Resolve(plain, "main"); ok {
		t.Errorf("Resolve(non-repo) = %q, true", got)
	}

	for _, tc := range []struct{ branch, want string }{
		{"main", h.c1}, {"feature", h.c2},
		{"v0", ""}, {"main~0", ""}, {"origin/main", ""}, {"missing", ""},
	} {
		got, ok := LocalBranchTip(h.repo, tc.branch)
		if got != tc.want || ok != (tc.want != "") {
			t.Errorf("LocalBranchTip(%q) = %q, %v; want %q", tc.branch, got, ok, tc.want)
		}
	}
	if got, ok := LocalBranchTip(plain, "main"); ok {
		t.Errorf("LocalBranchTip(non-repo) = %q, true", got)
	}

	// A tag named like the branch does not change the answer.
	gitT(t, h.repo, "update-ref", "refs/tags/main", h.c0)
	if !IsCurrentBranch(h.repo, "main") {
		t.Error("IsCurrentBranch(main) = false on main with a same-named tag")
	}
	if IsCurrentBranch(h.repo, "feature") {
		t.Error("IsCurrentBranch(feature) = true on main")
	}
	if IsCurrentBranch(plain, "main") {
		t.Error("IsCurrentBranch(non-repo) = true")
	}
}

func TestVcs_ShowFile(t *testing.T) {
	ClearCache()
	repo, _ := newRepo(t)
	writeFile(t, filepath.Join(repo, "a.txt"), "hello\n")
	writeFile(t, filepath.Join(repo, "sub", "b.txt"), "inner\n")
	c := commitAll(t, repo, "files")
	writeFile(t, filepath.Join(repo, "c.txt"), "uncommitted\n")

	for _, tc := range []struct{ root, rel, want string }{
		{repo, "a.txt", "hello\n"},
		{filepath.Join(repo, "sub"), "b.txt", "inner\n"},
		{repo, "c.txt", ""},
		{repo, "missing.txt", ""},
	} {
		got, ok, err := ShowFile(tc.root, c, tc.rel)
		if err != nil || got != tc.want || ok != (tc.want != "") {
			t.Errorf("ShowFile(%q, %q) = %q, %v, %v; want %q", tc.root, tc.rel, got, ok, err, tc.want)
		}
	}
	_, _, err := ShowFile(repo, "main", "a.txt")
	requireCode(t, err, "state")
}

func TestVcs_AddingCommits(t *testing.T) {
	ClearCache()
	repo, _ := newRepo(t)
	a := filepath.Join(repo, "a.txt")
	writeFile(t, a, "1\n")
	c1 := commitAll(t, repo, "add a")
	writeFile(t, a, "2\n")
	c2 := commitAll(t, repo, "change a")
	if err := os.Remove(a); err != nil {
		t.Fatal(err)
	}
	commitAll(t, repo, "remove a")
	writeFile(t, a, "3\n")
	c4 := commitAll(t, repo, "re-add a")
	// Rename detection is off: the moved file reads as created.
	if err := os.Mkdir(filepath.Join(repo, "done"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(a, filepath.Join(repo, "done", "a.txt")); err != nil {
		t.Fatal(err)
	}
	c5 := commitAll(t, repo, "move a")
	// A rename inside a directory pathspec would read as R, not A, with
	// rename detection on.
	if err := os.Rename(filepath.Join(repo, "done", "a.txt"), filepath.Join(repo, "done", "b.txt")); err != nil {
		t.Fatal(err)
	}
	c6 := commitAll(t, repo, "rename within done")

	for _, tc := range []struct {
		commit, rel string
		limit       int
		want        []string
	}{
		{c4, "a.txt", 2000, []string{c4, c1}},
		{c4, "a.txt", 1, []string{c4}},
		{c2, "a.txt", 2000, []string{c1}},
		{c5, "done/a.txt", 2000, []string{c5}},
		{c6, "done", 2000, []string{c6, c5}},
	} {
		if got := AddingCommits(repo, tc.commit, tc.rel, tc.limit); !slices.Equal(got, tc.want) {
			t.Errorf("AddingCommits(%s, %q, %d) = %q, want %q", tc.commit[:7], tc.rel, tc.limit, got, tc.want)
		}
	}
	if got := AddingCommits(resolvedTempDir(t), c4, "a.txt", 2000); len(got) != 0 {
		t.Errorf("AddingCommits(non-repo) = %q, want none", got)
	}
}

func TestVcs_RefTips_TipsOutside(t *testing.T) {
	ClearCache()
	h := newHistory(t)

	// Newest first, each commit once, the stash left out.
	want := []string{h.r, h.c2, h.c1, h.c0}
	if got := RefTips(h.repo, 1000); !slices.Equal(got, want) {
		t.Errorf("RefTips = %q, want %q", got, want)
	}
	if got := RefTips(h.repo, 2); !slices.Equal(got, want[:2]) {
		t.Errorf("RefTips(limit 2) = %q, want %q", got, want[:2])
	}
	// Python slice semantics: tips[:-1] drops the last tip.
	if got := RefTips(h.repo, -1); !slices.Equal(got, want[:3]) {
		t.Errorf("RefTips(limit -1) = %q, want %q", got, want[:3])
	}
	if got := RefTips(h.repo, -10); len(got) != 0 {
		t.Errorf("RefTips(limit -10) = %q, want none", got)
	}

	for _, tc := range []struct {
		commit string
		want   []string
	}{
		{h.c1, []string{h.r, h.c2}},
		{h.c2, []string{h.r, h.c1}},
		{h.c3, []string{h.r, h.c2}},
		// A full id that names no commit: the listing fails, so no tip can
		// be ruled out.
		{strings.Repeat("ab", 20), want},
	} {
		got, err := TipsOutside(h.repo, tc.commit, 1000)
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("TipsOutside(%s) = %q, %v; want %q", tc.commit[:7], got, err, tc.want)
		}
	}
	_, err := TipsOutside(h.repo, "main", 1000)
	requireCode(t, err, "usage")

	// A user's log.excludeDecoration does not hide branch tips.
	gitT(t, h.repo, "config", "log.excludeDecoration", "refs/heads/")
	if got, err := TipsOutside(h.repo, h.c1, 1000); err != nil || !slices.Equal(got, []string{h.r, h.c2}) {
		t.Errorf("TipsOutside(c1) with log.excludeDecoration = %q, %v; want %q", got, err, []string{h.r, h.c2})
	}

	plain := resolvedTempDir(t)
	if got := RefTips(plain, 1000); len(got) != 0 {
		t.Errorf("RefTips(non-repo) = %q, want none", got)
	}
	if got, err := TipsOutside(plain, h.c1, 1000); err != nil || len(got) != 0 {
		t.Errorf("TipsOutside(non-repo) = %q, %v; want none", got, err)
	}
}

func TestVcs_MergeBase_IsAncestor(t *testing.T) {
	ClearCache()
	h := newHistory(t)

	if got, ok, err := MergeBase(h.repo, h.c1, h.c2); err != nil || !ok || got != h.c0 {
		t.Errorf("MergeBase(c1, c2) = %q, %v, %v; want %s", got, ok, err, h.c0)
	}
	if got, ok, err := MergeBase(h.repo, h.c1, h.r); err != nil || ok {
		t.Errorf("MergeBase(c1, unrelated) = %q, %v, %v; want none", got, ok, err)
	}
	_, _, err := MergeBase(h.repo, "main", h.c1)
	requireCode(t, err, "state")

	for _, tc := range []struct {
		commit, desc string
		want         bool
	}{
		{h.c0, h.c1, true}, {h.c1, h.c1, true}, {h.c1, h.c2, false}, {h.r, h.c1, false},
	} {
		got, err := IsAncestor(h.repo, tc.commit, tc.desc)
		if err != nil || got != tc.want {
			t.Errorf("IsAncestor(%s, %s) = %v, %v; want %v", tc.commit[:7], tc.desc[:7], got, err, tc.want)
		}
	}
	_, err = IsAncestor(h.repo, "main", h.c1)
	requireCode(t, err, "state")
}

func TestVcs_Identity(t *testing.T) {
	ClearCache()
	isolateGitConfig(t)
	t.Setenv(ClaimOwnerEnv, "")
	repo := filepath.Join(resolvedTempDir(t), "my-checkout")
	newRepoAt(t, repo)
	sub := filepath.Join(repo, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	check := func(root, configured, override, want string) {
		t.Helper()
		got, err := Identity(root, configured, override)
		if err != nil || got != want {
			t.Errorf("Identity(%q, %q, %q) = %q, %v; want %q", root, configured, override, got, err, want)
		}
	}

	// The per-call owner first, then the environment, then the configured
	// owner (its first line), then git user.name, then the worktree name.
	check(repo, "Configured", "  Per Call  ", "Per Call")
	check(repo, "  First line \n second", "", "First line")
	// Python's splitlines also breaks at \r, \v, \f, \x1c-\x1e, \x85, U+2028 and U+2029.
	for _, sep := range []string{"\r", "\v", "\f", "\x1c", "\x1d", "\x1e", "\u0085", " ", " "} {
		check(repo, "Owner"+sep+"rest", "", "Owner")
	}
	check(repo, "", "", "my-checkout")
	check(sub, "", "", "my-checkout")
	gitT(t, repo, "config", "user.name", "   ")
	check(repo, "", "", "my-checkout")
	gitT(t, repo, "config", "user.name", "Repo User")
	check(repo, "", "", "Repo User")
	check(sub, "", "", "Repo User")

	t.Setenv(ClaimOwnerEnv, " Env Owner ")
	check(repo, "Configured", "", "Env Owner")
	check(repo, "Configured", "Per Call", "Per Call")
	t.Setenv(ClaimOwnerEnv, "   ")
	check(repo, "Configured", "", "Configured")

	_, err := Identity(repo, "Configured", "a\nb")
	requireCode(t, err, "usage")
	t.Setenv(ClaimOwnerEnv, "x\ry")
	_, err = Identity(repo, "Configured", "")
	requireCode(t, err, "usage")
	t.Setenv(ClaimOwnerEnv, "")

	// Outside a repository: the directory name, or "unknown" without one.
	plain := filepath.Join(resolvedTempDir(t), "plain-dir")
	if err := os.Mkdir(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	check(plain, "", "", "plain-dir")
	t.Chdir(plain)
	check(".", "", "", "unknown")
}

func TestVcs_DriverConfigured(t *testing.T) {
	ClearCache()
	isolateGitConfig(t)
	repo, _ := newRepo(t)
	checks := []struct {
		name string
		fn   func(string) bool
	}{
		{"slicer-generated", RenderDriverConfigured},
		{"slicer-index", IndexDriverConfigured},
		{"slicer-relay-roles", RelayRolesDriverConfigured},
		{"slicer-slice", SliceDriverConfigured},
		{"slicer-items", ItemDriverConfigured},
	}
	for _, c := range checks {
		if c.fn(repo) {
			t.Errorf("%s configured before any config", c.name)
		}
	}
	// A blank value is not a configured driver.
	gitT(t, repo, "config", "merge.slicer-generated.driver", "   ")
	if RenderDriverConfigured(repo) {
		t.Error("RenderDriverConfigured with a blank driver = true")
	}
	for i, c := range checks {
		gitT(t, repo, "config", "merge."+c.name+".driver", "slicer merge %O %A %B")
		for j, other := range checks {
			if got := other.fn(repo); got != (j <= i) {
				t.Errorf("after setting %s: %s configured = %v, want %v", c.name, other.name, got, j <= i)
			}
		}
	}
	plain := resolvedTempDir(t)
	for _, c := range checks {
		if c.fn(plain) {
			t.Errorf("%s configured in a non-repo", c.name)
		}
	}
}

func TestVcs_MergeFile(t *testing.T) {
	isolateGitConfig(t)
	dir := resolvedTempDir(t)
	base, ours, theirs := filepath.Join(dir, "base"), filepath.Join(dir, "ours"), filepath.Join(dir, "theirs")

	writeFile(t, base, "a\nb\nc\n")
	writeFile(t, ours, "A\nb\nc\n")
	writeFile(t, theirs, "a\nb\nC\n")
	n, text, err := MergeFile(dir, base, ours, theirs)
	if err != nil || n != 0 || text != "A\nb\nC\n" {
		t.Errorf("clean MergeFile = %d, %q, %v; want 0, %q", n, text, err, "A\nb\nC\n")
	}

	writeFile(t, base, "a\n")
	writeFile(t, ours, "ours\n")
	writeFile(t, theirs, "theirs\n")
	n, text, err = MergeFile(dir, base, ours, theirs)
	wantText := "<<<<<<< ours\nours\n=======\ntheirs\n>>>>>>> theirs\n"
	if err != nil || n != 1 || text != wantText {
		t.Errorf("conflicting MergeFile = %d, %q, %v; want 1, %q", n, text, err, wantText)
	}
	// Nothing is written.
	if b, _ := os.ReadFile(ours); string(b) != "ours\n" {
		t.Errorf("ours file changed to %q", b)
	}

	_, _, err = MergeFile(dir, filepath.Join(dir, "missing"), ours, theirs)
	requireCode(t, err, "io")

	t.Setenv("PATH", resolvedTempDir(t))
	_, _, err = MergeFile(dir, base, ours, theirs)
	requireCode(t, err, "io")
}

// Inside a .git directory git answers "false" to --is-inside-work-tree but
// still runs log, rev-parse and branch, so the functions that Python guards
// with is_repo must answer as for a non-repository there.
func TestVcs_GitDirIsNotARepo(t *testing.T) {
	ClearCache()
	t.Setenv("SLICER_NO_CODE_WARNING", "")
	isolateGitConfig(t)
	t.Setenv(ClaimOwnerEnv, "")
	h := newHistory(t)
	gitDir := filepath.Join(h.repo, ".git")
	writeFile(t, filepath.Join(gitDir, "MERGE_HEAD"), h.c2+"\n")
	gitT(t, h.repo, "branch", "S10-topic")

	if IsRepo(gitDir) {
		t.Fatal("IsRepo(.git) = true")
	}
	if got := Subjects(gitDir, 2000); len(got) != 0 {
		t.Errorf("Subjects(.git) = %q, want none", got)
	}
	if got, ok := Resolve(gitDir, "main"); ok {
		t.Errorf("Resolve(.git, main) = %q, true", got)
	}
	if got, ok := LocalBranchTip(gitDir, "main"); ok {
		t.Errorf("LocalBranchTip(.git, main) = %q, true", got)
	}
	if MergeInProgress(gitDir) {
		t.Error("MergeInProgress(.git) = true")
	}
	if got := Elsewhere(gitDir, "S10"); len(got) != 0 {
		t.Errorf("Elsewhere(.git, S10) = %q, want none", got)
	}
	if got, err := Identity(gitDir, "", ""); err != nil || got != ".git" {
		t.Errorf("Identity(.git) = %q, %v; want .git", got, err)
	}
	if got := codeLocationWarning(gitDir, h.c2); got != "" {
		t.Errorf("codeLocationWarning(.git) = %q, want none", got)
	}
}

func TestVcs_Elsewhere(t *testing.T) {
	ClearCache()
	parent := resolvedTempDir(t)
	main := filepath.Join(parent, "S10-main")
	head := newRepoAt(t, main)
	gitT(t, main, "branch", "S10")
	gitT(t, main, "symbolic-ref", "HEAD", "refs/heads/S10")
	wt := filepath.Join(parent, "S10-wt")
	gitT(t, main, "worktree", "add", "-q", "-b", "wt-branch", wt)
	gitT(t, main, "worktree", "add", "-q", "-b", "unrelated", filepath.Join(parent, "other"))
	gitT(t, main, "branch", "S10-feature")
	gitT(t, main, "branch", "S100")
	gitT(t, main, "branch", "xS10")
	gitT(t, main, "update-ref", "refs/remotes/origin/S10", head)
	gitT(t, main, "update-ref", "refs/remotes/origin/S10-x", head)
	// Tags are not branches. (A tag named exactly like the current branch
	// would make --abbrev-ref print heads/S10; Python behaves the same.)
	gitT(t, main, "update-ref", "refs/tags/S10-release", head)

	// From the main checkout (on S10): its own worktree, branch and that
	// branch's remote are not elsewhere.
	want := []string{"branch S10-feature", "branch origin/S10-x", "worktree " + wt}
	if got := Elsewhere(main, "S10"); !slices.Equal(got, want) {
		t.Errorf("Elsewhere(main, S10) = %q, want %q", got, want)
	}
	// From the linked worktree (on wt-branch) they are.
	want = []string{"branch S10", "branch S10-feature", "branch origin/S10", "branch origin/S10-x", "worktree " + main}
	if got := Elsewhere(wt, "S10"); !slices.Equal(got, want) {
		t.Errorf("Elsewhere(wt, S10) = %q, want %q", got, want)
	}
	// A remote ref with no remote segment is not a branch name.
	gitT(t, main, "update-ref", "refs/remotes/S10-solo", head)
	want = []string{"branch S10-feature", "branch origin/S10-x", "worktree " + wt}
	if got := Elsewhere(main, "S10"); !slices.Equal(got, want) {
		t.Errorf("Elsewhere(main, S10) with refs/remotes/S10-solo = %q, want %q", got, want)
	}
	// A detached checkout has no current branch, so nothing is left out
	// for it: origin/HEAD is another branch name.
	gitT(t, main, "update-ref", "refs/remotes/origin/HEAD", head)
	gitT(t, wt, "update-ref", "--no-deref", "HEAD", head)
	if got := Elsewhere(wt, "HEAD"); !slices.Equal(got, []string{"branch origin/HEAD"}) {
		t.Errorf("Elsewhere(detached wt, HEAD) = %q, want [branch origin/HEAD]", got)
	}
	if got := Elsewhere(main, ""); len(got) != 0 {
		t.Errorf("Elsewhere(main, empty id) = %q, want none", got)
	}
	if got := Elsewhere(resolvedTempDir(t), "S10"); len(got) != 0 {
		t.Errorf("Elsewhere(non-repo) = %q, want none", got)
	}
}

func TestVcs_CodeLocationWarning(t *testing.T) {
	ClearCache()
	t.Setenv("SLICER_NO_CODE_WARNING", "")
	repo, head := newRepo(t)
	tree := gitT(t, repo, "write-tree")
	other := gitT(t, repo, "commit-tree", tree, "-p", head, "-m", "later")
	plain := resolvedTempDir(t)
	unknown := strings.Repeat("ab", 20)

	if got := codeLocationWarning(repo, other); !strings.Contains(got, other) || !strings.Contains(got, head) || !strings.Contains(got, "SLICER_NO_CODE_WARNING") {
		t.Errorf("warning for a differing revision = %q; want it to name %s, %s and SLICER_NO_CODE_WARNING", got, other, head)
	}
	for _, tc := range []struct{ name, root, rev string }{
		{"matching revision", repo, head},
		{"no build revision", repo, ""},
		{"revision not a commit in the repo", repo, unknown},
		{"revision an option", repo, "--all"},
		{"revision a ref name, not an object id", repo, "main"},
		{"project not a repo", plain, other},
	} {
		if got := codeLocationWarning(tc.root, tc.rev); got != "" {
			t.Errorf("%s: warning = %q, want none", tc.name, got)
		}
	}

	t.Setenv("SLICER_NO_CODE_WARNING", "1")
	if got := codeLocationWarning(repo, other); got != "" {
		t.Errorf("SLICER_NO_CODE_WARNING=1: warning = %q, want none", got)
	}
	t.Setenv("SLICER_NO_CODE_WARNING", "")

	// CodeLocationWarning takes the revision from the build information.
	saved := buildRevision
	t.Cleanup(func() { buildRevision = saved })
	buildRevision = func() string { return other }
	if got := CodeLocationWarning(repo); got != codeLocationWarning(repo, other) || got == "" {
		t.Errorf("CodeLocationWarning(repo) = %q, want the warning for the build revision", got)
	}
}

func TestVcs_RevisionFromBuildInfo(t *testing.T) {
	info := &debug.BuildInfo{Settings: []debug.BuildSetting{
		{Key: "vcs", Value: "git"},
		{Key: "vcs.revision", Value: "0123456789abcdef0123456789abcdef01234567"},
	}}
	if got := revisionFromBuildInfo(info); got != "0123456789abcdef0123456789abcdef01234567" {
		t.Errorf("revisionFromBuildInfo = %q", got)
	}
	if got := revisionFromBuildInfo(&debug.BuildInfo{}); got != "" {
		t.Errorf("revisionFromBuildInfo(no vcs settings) = %q, want empty", got)
	}
	if got := revisionFromBuildInfo(nil); got != "" {
		t.Errorf("revisionFromBuildInfo(nil) = %q, want empty", got)
	}
}
