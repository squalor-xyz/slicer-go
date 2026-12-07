package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Found is one directory DiscoverAll reports: a project root, or, when Err is
// set, a directory that may hold a project but could not be searched.
type Found struct {
	Path string
	Err  error
}

// Resolve makes path absolute and follows symlinks, as the paths Discover
// returns; an empty path is the working directory.
func Resolve(path string) (string, error) { return resolve(path) }

// DiscoverAll returns every project root at or below start, never walking up,
// as Python's discover_all. An empty start is the working directory. The
// search keeps descending inside a project, so a nested project is found too.
// It enters no symlinked directory and, below start, no dot-directory and no
// node_modules. A directory that cannot be listed, or whose config cannot be
// examined for a reason other than being absent, comes back with its error. A
// start that is missing or not a directory yields nothing. The result is
// ordered by path relative to start, component by component, start first.
func DiscoverAll(start string) ([]Found, error) {
	top, err := resolve(start)
	if err != nil {
		return nil, err
	}
	var found []Found
	var walk func(dir string)
	walk = func(dir string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if !absent(err) {
				found = append(found, Found{Path: dir, Err: err})
			}
			return
		}
		switch info, err := os.Stat(filepath.Join(dir, DirName, ConfigName)); {
		case err == nil:
			if info.Mode().IsRegular() {
				found = append(found, Found{Path: dir})
			}
		case !absent(err):
			found = append(found, Found{Path: dir, Err: err})
		}
		// ReadDir sorts by name and a directory is reported before its own
		// entries, so this order is already the order by path components. A
		// symlink is not a directory entry, so none is followed.
		for _, e := range entries {
			if e.IsDir() && !strings.HasPrefix(e.Name(), ".") && e.Name() != "node_modules" {
				walk(filepath.Join(dir, e.Name()))
			}
		}
	}
	walk(top)
	return found, nil
}

// absent reports whether err says the path is not there: missing, or below
// something that is not a directory.
func absent(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}
