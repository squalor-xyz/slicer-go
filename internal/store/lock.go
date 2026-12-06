package store

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
)

// LockTimeoutEnv overrides how long a second writer waits for the lock.
const LockTimeoutEnv = "SLICER_LOCK_TIMEOUT"

// DefaultLockTimeout is the wait, in seconds, when LockTimeoutEnv is unset
// or not a number.
const DefaultLockTimeout = 5.0

// lockPoll is how often a waiting writer retries the lock.
const lockPoll = 50 * time.Millisecond

// lockNotice receives the one waiting notice; a test seam for stderr.
var lockNotice io.Writer = os.Stderr

// LockTimeout returns the lock wait in seconds: LockTimeoutEnv read as
// Python's float(), floored at zero (NaN gives zero), or DefaultLockTimeout
// when the variable is unset or not a number.
func LockTimeout() float64 {
	raw, ok := os.LookupEnv(LockTimeoutEnv)
	if !ok {
		return DefaultLockTimeout
	}
	v, ok := pyFloat(raw)
	if !ok {
		return DefaultLockTimeout
	}
	if !(v > 0) {
		return 0
	}
	return v
}

// pyFloat parses s as Python's float(str) does for the forms an environment
// variable holds: surrounding whitespace, a sign, decimal and exponent
// forms, underscores between digits (strconv's rule is Python's), and inf,
// infinity and nan in any case. Hexadecimal, which Go accepts and Python
// does not, is refused.
func pyFloat(s string) (float64, bool) {
	s = strings.TrimFunc(s, func(r rune) bool { return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f) })
	if strings.ContainsAny(s, "xXpP") {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return 0, false
	}
	return v, true
}

// formatSeconds writes v as Python's f"{v:g}" does.
func formatSeconds(v float64) string { return strconv.FormatFloat(v, 'g', 6, 64) }

// FileLock takes an exclusive flock on path, creating the file and its
// parent directory, and returns the function that releases it. While
// another holder has it, FileLock prints one waiting notice to stderr and
// retries every 50ms until timeout seconds have passed, then fails with code
// locked. Where flock is unavailable it is a no-op, as in Python.
func FileLock(path string, timeout float64) (release func(), err error) {
	if !flockSupported {
		return func() {}, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o666)
	if err != nil {
		return nil, err
	}
	bounded := timeout < float64(math.MaxInt64)/float64(time.Second)
	deadline := time.Now().Add(time.Duration(timeout * float64(time.Second)))
	announced := false
	for flockTry(f) != nil {
		if bounded && !time.Now().Before(deadline) {
			f.Close()
			return nil, &serr.SlicerError{Code: "locked", Message: fmt.Sprintf(
				"another slicer is writing this project; the lock timed out after %ss. Wait for it to finish, or remove %s if no slicer is running.",
				formatSeconds(timeout), path)}
		}
		if !announced {
			fmt.Fprintln(lockNotice, "waiting for another slicer to finish...")
			announced = true
		}
		time.Sleep(lockPoll)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			flockRelease(f)
			f.Close()
		})
	}, nil
}

// ProjectLock serialises writers on the .slicer/lock of the project
// discovered from start, so two mutations cannot interleave. With no project
// there is nothing to serialise against and it is a no-op, as it is where
// flock is unavailable. Once it holds the lock it makes git ignore the lock
// file: a "lock" line in .slicer/.gitignore, or in a linked worktree a
// **/.slicer/lock line in the repository's info/exclude. Nothing is written
// when the line is there, and a failure to write it is ignored.
func ProjectLock(start string, timeout float64) (release func(), err error) {
	if !flockSupported {
		return func() {}, nil
	}
	root, err := Discover(start)
	if err != nil {
		var se *serr.SlicerError
		if errors.As(err, &se) {
			return func() {}, nil
		}
		return nil, err
	}
	release, err = FileLock(filepath.Join(root, DirName, LockName), timeout)
	if err != nil {
		return nil, err
	}
	// Every writer lists the lock, so a project made before init listed it
	// gets the line on its next write. The line is advisory: an unreadable or
	// unwritable .slicer/.gitignore must not block the write, so the error is
	// ignored here, as in Python.
	_ = ensureGitignore(root, LockName)
	return release, nil
}
