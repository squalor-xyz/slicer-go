// Package merge is the Go port of Python mergeindex.py, mergeslice.py and
// mergeroles.py: the Git merge drivers for the branch-local state files
// index.json, items/*.json, slices/*.json and relay-roles.json. A driver takes
// the base, ours and theirs versions Git hands it and writes its result into
// ours. For the inline layout (schema 11 and older) the drivers give the same
// merges as Python's, so a repository may be merged by either. The split
// layout (schema 12) is merged only by these drivers: the index driver reads
// the item files of the commits the merge names, and the item driver merges
// one file per item.
//
// A driver takes no project lock: Git runs it on temporary files while a merge
// is in progress. Only the split-layout index merge reads the project, to find
// its item files.
package merge

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
)

// NotTextError reports an input that is not UTF-8. Python dies on one with a
// traceback and status 1, leaving ours as it was.
type NotTextError struct{ Path string }

func (e *NotTextError) Error() string { return e.Path + ": not valid UTF-8" }

// readText is Python's path.read_text(encoding="utf-8"). A file that cannot be
// read is code io with the text of Python's OSError.
func readText(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		var errno syscall.Errno
		if !errors.As(err, &errno) {
			return "", err
		}
		return "", &serr.SlicerError{Code: "io", Message: osErrorText(errno, path)}
	}
	if !utf8.Valid(data) {
		return "", &NotTextError{Path: path}
	}
	return jsonio.UniversalNewlines(string(data)), nil
}

// osErrorText is the text of Python's OSError for errno on path. Windows
// Python raises WinError with the system message minus its final period.
func osErrorText(errno syscall.Errno, path string) string {
	reason := errno.Error()
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("[WinError %d] %s: %s", int(errno), strings.TrimSuffix(reason, "."), pytext.Repr(path))
	}
	first, size := utf8.DecodeRuneInString(reason)
	return fmt.Sprintf("[Errno %d] %c%s: %s", int(errno), unicode.ToUpper(first), reason[size:], pytext.Repr(path))
}

func writeJSON(path string, v jsonio.Value) error {
	data, err := jsonio.Encode(v)
	if err != nil {
		return err
	}
	return jsonio.WriteAtomic(path, data)
}

// conflictList words the conflicting paths of a refused merge.
func conflictList(paths []string) string {
	return "conflict at " + strings.Join(paths, ", conflict at ")
}
