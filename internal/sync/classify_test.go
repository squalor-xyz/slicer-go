package sync

import (
	"fmt"
	"os"
	"syscall"
	"testing"
)

// isIgnoredStatError is true for the stat errors Python's Path.is_file turns
// into False and false for every other one, so those stay code io.
func TestIsIgnoredStatError(t *testing.T) {
	wrap := func(e error) error {
		return fmt.Errorf("wrapped: %w", &os.PathError{Op: "stat", Path: "p", Err: e})
	}
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"nil":     {nil, false},
		"ENOENT":  {wrap(syscall.ENOENT), true},
		"ENOTDIR": {wrap(syscall.ENOTDIR), true},
		"EBADF":   {wrap(syscall.EBADF), true},
		"ELOOP":   {wrap(syscall.ELOOP), true},
		"EACCES":  {wrap(syscall.EACCES), false},
		"EIO":     {wrap(syscall.EIO), false},
	} {
		if got := isIgnoredStatError(tc.err); got != tc.want {
			t.Errorf("%s: isIgnoredStatError = %v, want %v", name, got, tc.want)
		}
	}
}
