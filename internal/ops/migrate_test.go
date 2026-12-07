package ops_test

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/config"
	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/ops"
)

// put writes text at the slash path rel below dir.
func put(t *testing.T, dir, rel, text string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
		t.Fatal(err)
	}
}

// listing maps everything below dir to its content, "/" for a folder.
func listing(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := fs.WalkDir(os.DirFS(dir), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == "." {
			return err
		}
		if d.IsDir() {
			out[path] = "/"
			return nil
		}
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(path)))
		out[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// change rewrites, removes and adds files and folders below dir, and takes the
// lock file as a running command would.
func change(t *testing.T, dir string) {
	t.Helper()
	put(t, dir, "index.json", "new")
	if err := os.RemoveAll(filepath.Join(dir, "slices")); err != nil {
		t.Fatal(err)
	}
	put(t, dir, "added/deeper/file", "x")
	put(t, dir, "top", "x")
	put(t, dir, "lock", "held")
}

func TestRestoring_Failure_PutsTheDirectoryBack(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "index.json", "old")
	put(t, dir, "slices/done/S1.json", "one")
	if err := os.MkdirAll(filepath.Join(dir, "empty"), 0o777); err != nil {
		t.Fatal(err)
	}
	want := listing(t, dir)
	want["lock"] = "held"
	boom := errors.New("boom")
	if err := ops.Restoring(dir, func() error { change(t, dir); return boom }); err != boom {
		t.Errorf("error %v", err)
	}
	if got := listing(t, dir); !maps.Equal(got, want) {
		t.Errorf("after %q\nwant %q", got, want)
	}
}

func TestRestoring_Panic_PutsTheDirectoryBack(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "index.json", "old")
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the panic was swallowed")
			}
		}()
		_ = ops.Restoring(dir, func() error { put(t, dir, "index.json", "new"); panic("boom") })
	}()
	if got := listing(t, dir); !maps.Equal(got, map[string]string{"index.json": "old"}) {
		t.Errorf("after %q", got)
	}
}

func TestRestoring_Success_KeepsTheChanges(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "index.json", "old")
	if err := ops.Restoring(dir, func() error { put(t, dir, "index.json", "new"); return nil }); err != nil {
		t.Fatal(err)
	}
	if got := listing(t, dir); got["index.json"] != "new" {
		t.Errorf("after %q", got)
	}
}

func TestRestoring_NewDirectory_IsRemoved(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new")
	boom := errors.New("boom")
	if err := ops.Restoring(dir, func() error { put(t, dir, "a/b", "x"); return boom }); err != boom {
		t.Errorf("error %v", err)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Errorf("the directory stayed: %v", err)
	}
}

func TestRestoring_SymlinkedDirectory(t *testing.T) {
	real := t.TempDir()
	put(t, real, "index.json", "old")
	dir := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, dir); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	_ = ops.Restoring(dir, func() error {
		put(t, dir, "index.json", "new")
		put(t, dir, "added", "x")
		return errors.New("boom")
	})
	if got := listing(t, real); !maps.Equal(got, map[string]string{"index.json": "old"}) {
		t.Errorf("after %q", got)
	}
}

// A slice id becomes a filename, so Migrate checks it itself.
func TestMigrate_UnusableSliceID_Refused(t *testing.T) {
	root := t.TempDir()
	_, err := ops.Migrate(root, config.New(), &model.Index{}, []model.Slice{{ID: "../x"}})
	var se *serr.SlicerError
	if !errors.As(err, &se) || se.Code != "bad_id" {
		t.Errorf("error %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, ".slicer", "x.json")); !os.IsNotExist(err) {
		t.Errorf("a file was written outside slices/: %v", err)
	}
}
