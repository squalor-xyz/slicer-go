//go:build windows

package sync

import (
	"errors"
	"io/fs"
	"syscall"
)

// The Windows error codes Python's Path.is_file ignores (_IGNORED_WINERRORS).
// The syscall package does not name them, so they are spelled as numbers.
const (
	errorNotReady          = syscall.Errno(21)   // ERROR_NOT_READY
	errorInvalidName       = syscall.Errno(123)  // ERROR_INVALID_NAME
	errorCantResolveFileNm = syscall.Errno(1921) // ERROR_CANT_RESOLVE_FILENAME
)

// isIgnoredStatError reports whether err is a stat error that Python's
// Path.is_file turns into False: ENOENT, ENOTDIR, EBADF or ELOOP, or the
// Windows codes ERROR_NOT_READY (21), ERROR_INVALID_NAME (123) and
// ERROR_CANT_RESOLVE_FILENAME (1921). Any other stat error is not ignored and
// the caller reports it as code io.
func isIgnoredStatError(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, fs.ErrNotExist) ||
		errors.Is(err, syscall.ENOENT) ||
		errors.Is(err, syscall.ENOTDIR) ||
		errors.Is(err, syscall.EBADF) ||
		errors.Is(err, syscall.ELOOP) ||
		errors.Is(err, errorNotReady) ||
		errors.Is(err, errorInvalidName) ||
		errors.Is(err, errorCantResolveFileNm)
}
