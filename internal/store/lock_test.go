package store

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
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
