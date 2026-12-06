package relayrun

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
)

var t0 = time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)

func minutes(n int) time.Time { return t0.Add(time.Duration(n) * time.Minute) }

// tempDir is a fresh directory with symlinks resolved, so paths compare equal
// to the ones git reports.
func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// git runs a test-setup git command with an isolated configuration.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+filepath.Join(dir, ".no-global-gitconfig"),
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.invalid",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// newRepo is a git repository with one commit.
func newRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	dir := tempDir(t)
	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "init")
	return dir
}

// linked adds a linked worktree of repo named name.
func linked(t *testing.T, repo, name string) string {
	t.Helper()
	path := filepath.Join(tempDir(t), name)
	git(t, repo, "worktree", "add", "-q", "-b", name, path)
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

// sandbox makes the shared ledger unwritable as a workspace-write sandbox
// does to the main checkout's .git: the directory and the files in it lose
// their write bits. It returns the function that lifts the refusal.
func sandbox(t *testing.T, shared string) func() {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("file modes do not simulate a sandbox on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores file modes, so the sandbox cannot be simulated")
	}
	entries, err := os.ReadDir(shared)
	if err != nil {
		t.Fatal(err)
	}
	modes := map[string]os.FileMode{}
	info, err := os.Stat(shared)
	if err != nil {
		t.Fatal(err)
	}
	modes[shared] = info.Mode().Perm()
	for _, e := range entries {
		p := filepath.Join(shared, e.Name())
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		modes[p] = fi.Mode().Perm()
		if err := os.Chmod(p, 0o444); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(shared, 0o555); err != nil {
		t.Fatal(err)
	}
	lift := func() {
		_ = os.Chmod(shared, modes[shared]) // the directory first, so its files can be reached
		for p, m := range modes {
			if p != shared {
				_ = os.Chmod(p, m)
			}
		}
	}
	t.Cleanup(lift)
	// A simulation that refuses nothing would make every test below pass for no reason.
	probe := filepath.Join(shared, LedgerName)
	if f, err := os.OpenFile(probe, os.O_WRONLY|os.O_APPEND, 0); err == nil {
		f.Close()
		t.Fatalf("the sandbox simulation still lets %s be written", probe)
	}
	return lift
}

// skipWithoutFlock skips a test that needs the ledger lock to exclude another
// holder: store.FileLock takes no lock where flock is unsupported (Windows).
func skipWithoutFlock(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("store.FileLock is a no-op on Windows, so no second writer is excluded")
	}
}

func mustBegin(t *testing.T, root string, now time.Time, items ...string) *Run {
	t.Helper()
	run, err := Begin(root, items, nil, now, nil)
	if err != nil {
		t.Fatalf("Begin(%s): %v", root, err)
	}
	return run
}

func mustStep(t *testing.T, root, run string, a StepArgs, now time.Time) *Step {
	t.Helper()
	_, step, err := RecordStep(root, run, a, now, nil)
	if err != nil {
		t.Fatalf("RecordStep(%s, %s): %v", root, run, err)
	}
	return step
}

func ptr(s string) *string { return &s }

// code is the error's SlicerError code, or "" when err is nil or another error.
func code(err error) string {
	var se *serr.SlicerError
	if errors.As(err, &se) {
		return se.Code
	}
	return ""
}

func eventsOf(t *testing.T, path string) []Event {
	t.Helper()
	got, err := ReadEvents(path, false)
	if err != nil {
		t.Fatal(err)
	}
	var out []Event
	for _, l := range got {
		out = append(out, l.Event)
	}
	return out
}

// field is a string member of an event, or "".
func field(e Event, key string) string {
	for _, m := range e {
		if m.Key == key {
			s, _ := m.Value.(jsonio.String)
			return string(s)
		}
	}
	return ""
}

// writeLocal replaces the checkout's own ledger with content.
func writeLocal(t *testing.T, root string, content []byte) {
	t.Helper()
	path := LegacyLedgerPath(root)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
}

func fileBytes(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
