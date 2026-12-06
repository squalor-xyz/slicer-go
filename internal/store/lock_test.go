package store

import (
	"bytes"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/squalor-xyz/slicer-go/internal/vcs"
)

func needFlock(t *testing.T) {
	t.Helper()
	if !flockSupported {
		t.Skip("no flock on this platform; locking is a no-op, as in Python")
	}
}

// captureNotice sends the lock's waiting notice to a buffer for the test.
func captureNotice(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := lockNotice
	lockNotice = &buf
	t.Cleanup(func() { lockNotice = old })
	return &buf
}

// TestLock_SecondWriter_TimesOutLocked: while one writer holds the lock, a
// second waits for its timeout, says once that it is waiting, then fails with
// code locked; once the first releases, the lock is free.
func TestLock_SecondWriter_TimesOutLocked(t *testing.T) {
	needFlock(t)
	notice := captureNotice(t)
	path := filepath.Join(t.TempDir(), ".slicer", "lock")
	release, err := FileLock(path, 5)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err = FileLock(path, 0.2)
	waited := time.Since(start)
	want := "another slicer is writing this project; the lock timed out after 0.2s. Wait for it to finish, or remove " + path + " if no slicer is running."
	if code(err) != "locked" || err.Error() != want {
		t.Fatalf("second FileLock = %v (code %q)\nwant %q", err, code(err), want)
	}
	if waited < 200*time.Millisecond {
		t.Fatalf("gave up after %v, before the 0.2s timeout", waited)
	}
	if got := notice.String(); got != "waiting for another slicer to finish...\n" {
		t.Fatalf("notice = %q", got)
	}

	notice.Reset()
	if _, err := FileLock(path, 0); code(err) != "locked" || notice.Len() != 0 {
		t.Fatalf("zero timeout = %v, notice %q; want locked at once, silently", err, notice.String())
	}
	release()
	again, err := FileLock(path, 0)
	if err != nil {
		t.Fatalf("after release: %v", err)
	}
	again()
}

// TestLock_Waiter_GetsLockAfterRelease: a waiting writer takes the lock as
// soon as the holder releases it, within its timeout.
func TestLock_Waiter_GetsLockAfterRelease(t *testing.T) {
	needFlock(t)
	captureNotice(t)
	path := filepath.Join(t.TempDir(), "lock")
	release, err := FileLock(path, 5)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		time.Sleep(100 * time.Millisecond)
		release()
		close(done)
	}()
	start := time.Now()
	second, err := FileLock(path, 5)
	waited := time.Since(start)
	<-done
	if err != nil {
		t.Fatalf("waiting writer: %v", err)
	}
	second()
	if waited < 100*time.Millisecond {
		t.Fatalf("second writer took the lock after %v, while the first still held it", waited)
	}
}

// TestProjectLock_LocksDiscoveredRoot: the project lock is .slicer/lock of
// the discovered root; without a project there is nothing to lock.
func TestProjectLock_LocksDiscoveredRoot(t *testing.T) {
	needFlock(t)
	captureNotice(t)
	root := newProject(t)
	nested := filepath.Join(root, "sub")
	if err := os.Mkdir(nested, 0o777); err != nil {
		t.Fatal(err)
	}
	release, err := ProjectLock(nested, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := FileLock(filepath.Join(resolved(t, root), ".slicer", "lock"), 0); code(err) != "locked" {
		t.Fatalf("project lock not held on .slicer/lock: %v", err)
	}
	release()

	empty := t.TempDir()
	if _, err := Discover(empty); err == nil {
		t.Skip("a project encloses the temp directory")
	}
	noop, err := ProjectLock(empty, 5)
	if err != nil {
		t.Fatalf("ProjectLock without a project = %v", err)
	}
	noop()
	if _, err := os.Stat(filepath.Join(empty, ".slicer")); !os.IsNotExist(err) {
		t.Fatalf("ProjectLock without a project created .slicer/: %v", err)
	}
}

// lockOnce takes and releases the project lock of the project at start.
func lockOnce(t *testing.T, start string) {
	t.Helper()
	release, err := ProjectLock(start, 5)
	if err != nil {
		t.Fatalf("ProjectLock(%s): %v", start, err)
	}
	release()
}

// TestProjectLock_AddsGitignoreEntry: taking the project lock in a project
// without .slicer/.gitignore creates it holding the lock line, as Python's
// project_lock does through ensure_gitignore; taking it again leaves the file
// byte for byte as it was.
func TestProjectLock_AddsGitignoreEntry(t *testing.T) {
	needFlock(t)
	captureNotice(t)
	root := newProject(t)
	path := filepath.Join(root, ".slicer", ".gitignore")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("fixture already has a .gitignore: %v", err)
	}
	lockOnce(t, root)
	if got := readText(t, path); got != "lock\n" {
		t.Fatalf(".gitignore after the first lock = %q; want %q", got, "lock\n")
	}
	lockOnce(t, root)
	if got := readText(t, path); got != "lock\n" {
		t.Fatalf(".gitignore after the second lock = %q; want it unchanged", got)
	}
}

// TestProjectLock_GitignoreAddsOnlyWhenLineMissing: a .gitignore that lacks
// the line gets it after a newline; one that lists it, whole and at
// splitlines boundaries after universal newlines, is not rewritten; one that
// is not UTF-8 is left alone and does not block the lock.
func TestProjectLock_GitignoreAddsOnlyWhenLineMissing(t *testing.T) {
	needFlock(t)
	captureNotice(t)
	for _, c := range []struct{ name, before, after string }{
		{"no final newline", "feedback.md", "feedback.md\nlock\n"},
		{"other lines", "feedback.md\nrelay-runs.jsonl\n", "feedback.md\nrelay-runs.jsonl\nlock\n"},
		{"empty file", "", "lock\n"},
		{"CRLF is read as LF", "feedback.md\r\n", "feedback.md\nlock\n"},
		{"substring is not the line", "lock-file\n unlock\n", "lock-file\n unlock\nlock\n"},
		{"line present", "lock\n", "lock\n"},
		{"line present with CRLF", "feedback.md\r\nlock\r\n", "feedback.md\r\nlock\r\n"},
		{"line present without final newline", "lock", "lock"},
		{"line present after a form feed", "feedback.md\flock\n", "feedback.md\flock\n"},
		{"not UTF-8", "\xff\n", "\xff\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := newProject(t)
			path := filepath.Join(root, ".slicer", ".gitignore")
			writeText(t, path, c.before)
			lockOnce(t, root)
			if got := readText(t, path); got != c.after {
				t.Errorf(".gitignore = %q; want %q", got, c.after)
			}
		})
	}
}

// gitRun runs git in dir with no user or system configuration.
func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+filepath.Join(dir, ".no-global-gitconfig"),
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.invalid")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
}

// TestProjectLock_LinkedWorktreeUsesInfoExclude: when the project is at the
// top of a linked worktree, .slicer/.gitignore is tracked and shared with the
// branch, so the lock line goes to the repository's info/exclude as
// **/.slicer/lock and .slicer/.gitignore is not created; a second lock leaves
// the exclude file as it was.
func TestProjectLock_LinkedWorktreeUsesInfoExclude(t *testing.T) {
	needFlock(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	captureNotice(t)
	vcs.ClearCache()
	main := resolved(t, t.TempDir())
	gitRun(t, main, "init", "-q", "-b", "main")
	gitRun(t, main, "commit", "-q", "--allow-empty", "-m", "init")
	linked := filepath.Join(resolved(t, t.TempDir()), "linked")
	gitRun(t, main, "worktree", "add", "-q", "-b", "feature", linked)
	writeConfig(t, linked, nil)
	writeIndex(t, linked, 11)

	exclude := filepath.Join(main, ".git", "info", "exclude")
	before := ""
	if data, err := os.ReadFile(exclude); err == nil {
		before = string(data)
	}
	lockOnce(t, linked)
	want := before
	if want != "" && !strings.HasSuffix(want, "\n") {
		want += "\n"
	}
	want += "**/.slicer/lock\n"
	if got := readText(t, exclude); got != want {
		t.Fatalf("info/exclude = %q; want %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(linked, ".slicer", ".gitignore")); !os.IsNotExist(err) {
		t.Fatalf("a linked worktree got a .slicer/.gitignore: %v", err)
	}
	lockOnce(t, linked)
	if got := readText(t, exclude); got != want {
		t.Fatalf("info/exclude after the second lock = %q; want it unchanged", got)
	}
}

// TestProjectLock_LinkedWorktreeGitignoreAlreadyListsLock: in a linked
// worktree whose .slicer/.gitignore already lists the lock, nothing is
// written to info/exclude.
func TestProjectLock_LinkedWorktreeGitignoreAlreadyListsLock(t *testing.T) {
	needFlock(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	captureNotice(t)
	vcs.ClearCache()
	main := resolved(t, t.TempDir())
	gitRun(t, main, "init", "-q", "-b", "main")
	gitRun(t, main, "commit", "-q", "--allow-empty", "-m", "init")
	linked := filepath.Join(resolved(t, t.TempDir()), "linked")
	gitRun(t, main, "worktree", "add", "-q", "-b", "feature", linked)
	writeConfig(t, linked, nil)
	writeIndex(t, linked, 11)
	writeText(t, filepath.Join(linked, ".slicer", ".gitignore"), "lock\n")
	exclude := filepath.Join(main, ".git", "info", "exclude")
	before := ""
	if data, err := os.ReadFile(exclude); err == nil {
		before = string(data)
	}
	lockOnce(t, linked)
	after := ""
	if data, err := os.ReadFile(exclude); err == nil {
		after = string(data)
	}
	if after != before {
		t.Errorf("info/exclude = %q; want it as it was, %q", after, before)
	}
}

// TestProjectLock_ProjectBelowWorktreeRootUsesGitignore: only a project at the
// top of a linked worktree counts; one below it, or in the main checkout,
// gets the plain .slicer/.gitignore line and no info/exclude entry.
func TestProjectLock_ProjectBelowWorktreeRootUsesGitignore(t *testing.T) {
	needFlock(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	captureNotice(t)
	vcs.ClearCache()
	main := resolved(t, t.TempDir())
	gitRun(t, main, "init", "-q", "-b", "main")
	gitRun(t, main, "commit", "-q", "--allow-empty", "-m", "init")
	linked := filepath.Join(resolved(t, t.TempDir()), "linked")
	gitRun(t, main, "worktree", "add", "-q", "-b", "feature", linked)
	exclude := filepath.Join(main, ".git", "info", "exclude")
	before := ""
	if data, err := os.ReadFile(exclude); err == nil {
		before = string(data)
	}
	for _, root := range []string{main, filepath.Join(linked, "sub")} {
		writeConfig(t, root, nil)
		writeIndex(t, root, 11)
		lockOnce(t, root)
		if got := readText(t, filepath.Join(root, ".slicer", ".gitignore")); got != "lock\n" {
			t.Errorf("%s: .gitignore = %q; want %q", root, got, "lock\n")
		}
	}
	after := ""
	if data, err := os.ReadFile(exclude); err == nil {
		after = string(data)
	}
	if after != before {
		t.Errorf("info/exclude changed to %q; want it as it was, %q", after, before)
	}
}

// TestLockTimeout_Env: SLICER_LOCK_TIMEOUT is read as Python's float(),
// floored at zero; an unset or unparsable value is the 5s default.
func TestLockTimeout_Env(t *testing.T) {
	t.Setenv(LockTimeoutEnv, "")
	os.Unsetenv(LockTimeoutEnv)
	if got := LockTimeout(); got != 5 {
		t.Fatalf("unset = %v, want 5", got)
	}
	for raw, want := range map[string]float64{
		"0.5": 0.5, " 2\n": 2, "-3": 0, "abc": 5, "": 5, "1_0": 10, "1__0": 5, "_1": 5, "1_": 5, "1_.5": 5, "1e1_0": 1e10,
		"0x10": 5, "0x1p4": 5, "nan": 0, "1e1": 10, "+1.5": 1.5, "inf": math.Inf(1), "Infinity": math.Inf(1), "-inf": 0,
	} {
		t.Setenv(LockTimeoutEnv, raw)
		if got := LockTimeout(); got != want {
			t.Errorf("%q = %v, want %v", raw, got, want)
		}
	}
}

// TestFormatSeconds_PythonG: the timeout in the locked message is written as
// Python's f"{timeout:g}".
func TestFormatSeconds_PythonG(t *testing.T) {
	for v, want := range map[float64]string{5: "5", 0: "0", 0.2: "0.2", 1.5: "1.5", 1234567: "1.23457e+06", 0.00001: "1e-05", 123456: "123456"} {
		if got := formatSeconds(v); got != want {
			t.Errorf("formatSeconds(%v) = %q, want %q", v, got, want)
		}
	}
}
