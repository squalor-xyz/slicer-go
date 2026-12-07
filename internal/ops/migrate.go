package ops

import (
	"cmp"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/config"
	"github.com/squalor-xyz/slicer-go/internal/ids"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// Migrate writes a roadmap built from a legacy tree into root's tracking
// directory, as Python's migrator.write: config.json, the index, the default
// templates and each slice, in the done folder when its item is done. It
// returns how many files it wrote. The caller writes only a build with no
// problems. It records no history.
func Migrate(root string, cfg *config.Config, index *model.Index, specs []model.Slice) (int, error) {
	base := filepath.Join(root, store.DirName)
	written := 0
	write := func(path string, v jsonio.Value) error {
		written++
		return jsonio.WriteJSON(path, v)
	}
	if err := write(filepath.Join(base, store.ConfigName), cfg.ToDict()); err != nil {
		return 0, err
	}
	if err := write(filepath.Join(base, store.IndexName), index.ToDict()); err != nil {
		return 0, err
	}
	for _, name := range render.TemplateNames {
		if err := jsonio.WriteAtomic(filepath.Join(base, store.TemplatesDirName, name), []byte(render.Default(name))); err != nil {
			return 0, err
		}
		written++
	}
	done := map[string]bool{}
	for _, item := range index.Items {
		done[item.ID] = item.Status == cfg.DoneStatus
	}
	for _, s := range specs {
		// This path is not built by the store, so it needs the rule too.
		if err := ids.RequireValid(s.ID); err != nil {
			return 0, err
		}
		folder := filepath.Join(base, store.SlicesDirName)
		if done[s.ID] {
			folder = filepath.Join(folder, cfg.DoneDir)
		}
		if err := write(filepath.Join(folder, s.ID+".json"), s.ToDict()); err != nil {
			return 0, err
		}
	}
	return written, nil
}

// Restoring runs fn and, when it fails or panics, puts the directory dir back
// as it was before: files fn added are removed and the others get their old
// bytes, and a dir that did not exist is removed. The lock file is left alone.
// It is how `migrate --render --strict` lands whole or not at all, since a
// migration replaces config and templates and may create the directory.
func Restoring(dir string, fn func() error) (err error) {
	restore, err := saveDir(dir)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if ok {
			return
		}
		if failed := restore(); failed != nil {
			err = failed
		}
	}()
	if err := fn(); err != nil {
		return err
	}
	ok = true
	return nil
}

// isDir is Python's Path.is_dir: a directory, following symlinks.
func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// walk calls visit for everything below dir, without entering symlinked
// directories.
func walk(dir string, visit func(path string) error) error {
	return filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
		if err != nil || path == dir {
			return err
		}
		return visit(path)
	})
}

// saveDir records dir and returns the function that restores it.
func saveDir(dir string) (func() error, error) {
	if !exists(dir) {
		return func() error {
			if !exists(dir) {
				return nil
			}
			return os.RemoveAll(dir)
		}, nil
	}
	// WalkDir does not enter a root that is itself a symlink.
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	folders := map[string]bool{}
	files := map[string][]byte{}
	err = walk(real, func(path string) error {
		switch {
		case isFile(path) && filepath.Base(path) != store.LockName:
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			files[path] = data
		case isDir(path):
			folders[path] = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return func() error {
		var now []string
		if err := walk(real, func(path string) error {
			now = append(now, path)
			return nil
		}); err != nil {
			return err
		}
		// Deepest first, so a new folder is empty when it is removed.
		depth := func(path string) int { return strings.Count(path, string(filepath.Separator)) }
		slices.SortFunc(now, func(a, b string) int { return cmp.Compare(depth(b), depth(a)) })
		for _, path := range now {
			_, saved := files[path]
			switch {
			case isFile(path) && filepath.Base(path) != store.LockName && !saved:
				if err := os.Remove(path); err != nil {
					return err
				}
			case isDir(path) && !folders[path]:
				// One that is not empty stays.
				_ = os.Remove(path)
			}
		}
		for path, data := range files {
			if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
				return err
			}
			if err := os.WriteFile(path, data, 0o666); err != nil {
				return err
			}
		}
		return nil
	}, nil
}
