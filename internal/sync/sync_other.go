//go:build !windows

package sync

import (
	"errors"
	"io/fs"
	"syscall"
)

// isIgnoredStatError reports whether err is a stat error that Python's
// Path.is_file turns into False: ENOENT, ENOTDIR, EBADF or ELOOP. Any other
// stat error (EACCES, for one) is not ignored and the caller reports it as
// code io.
func isIgnoredStatError(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, fs.ErrNotExist) ||
		errors.Is(err, syscall.ENOENT) ||
		errors.Is(err, syscall.ENOTDIR) ||
		errors.Is(err, syscall.EBADF) ||
		errors.Is(err, syscall.ELOOP)
}
