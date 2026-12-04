package jsonio

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"syscall"
	"testing"
)

// setHook replaces *hook with fn for the rest of the test.
func setHook[T any](t *testing.T, hook *T, fn T) {
	t.Helper()
	old := *hook
	*hook = fn
	t.Cleanup(func() { *hook = old })
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func assertFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("%s holds %q, want %q", path, got, want)
	}
}

func TestWrite_Atomic_LeavesNoTempOnFailure(t *testing.T) {
	injected := errors.New("injected")
	cases := []struct {
		name  string
		setup func(t *testing.T)
	}{
		{"write", func(t *testing.T) {
			setHook(t, &writeFile, func(f *os.File, data []byte) (int, error) {
				n, _ := f.Write(data[:len(data)/2])
				return n, injected
			})
		}},
		{"file sync", func(t *testing.T) {
			setHook(t, &syncFile, func(*os.File) error { return injected })
		}},
		{"rename", func(t *testing.T) {
			setHook(t, &renameFile, func(string, string) error { return injected })
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "state.json")
			if err := os.WriteFile(path, []byte("old\n"), 0o666); err != nil {
				t.Fatal(err)
			}
			c.setup(t)
			err := WriteAtomic(path, []byte("new content\n"))
			if !errors.Is(err, injected) {
				t.Fatalf("WriteAtomic error = %v, want the injected error", err)
			}
			if names := dirNames(t, dir); !slices.Equal(names, []string{"state.json"}) {
				t.Fatalf("directory holds %v after a failed write, want only state.json", names)
			}
			assertFile(t, path, "old\n")
		})
	}

	t.Run("destination is a directory", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "state.json")
		if err := os.Mkdir(path, 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "keep"), nil, 0o666); err != nil {
			t.Fatal(err)
		}
		if err := WriteAtomic(path, []byte("x")); err == nil {
			t.Fatal("WriteAtomic over a non-empty directory succeeded")
		}
		if names := dirNames(t, dir); !slices.Equal(names, []string{"state.json"}) {
			t.Fatalf("directory holds %v after a failed write, want only state.json", names)
		}
	})
}

func TestWriteJSON_ReplacesFileWithDefaultMode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	if err := os.WriteFile(path, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteJSON(path, Object{{"b", Int(1)}, {"a", Array{}}}); err != nil {
		t.Fatal(err)
	}
	assertFile(t, path, "{\n  \"b\": 1,\n  \"a\": []\n}\n")

	// A file created with mode 0666 gets the process umask applied; the
	// written file must get the same mode.
	ref := filepath.Join(dir, "ref")
	f, err := os.OpenFile(ref, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	refInfo, err := os.Stat(ref)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode() != refInfo.Mode() {
		t.Fatalf("written file mode %v, want the umask default %v", info.Mode(), refInfo.Mode())
	}
	if names := dirNames(t, dir); !slices.Equal(names, []string{"ref", "state.json"}) {
		t.Fatalf("directory holds %v, want only ref and state.json", names)
	}
}

// TestWriteJSON_EncodeErrorWritesNothing asserts that a value Encode refuses
// leaves no file behind.
// ork:passes-on-base
func TestWriteJSON_CreatesMissingParents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "templates", "nested", "state.json")
	if err := WriteJSON(path, Object{{"a", Int(1)}}); err != nil {
		t.Fatal(err)
	}
	assertFile(t, path, "{\n  \"a\": 1\n}\n")
	if names := dirNames(t, filepath.Dir(path)); !slices.Equal(names, []string{"state.json"}) {
		t.Fatalf("directory holds %v, want only state.json", names)
	}
}

func TestWriteJSON_EncodeErrorWritesNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	if err := WriteJSON(path, String("\xff")); err == nil {
		t.Fatal("WriteJSON of invalid UTF-8 succeeded")
	}
	if names := dirNames(t, dir); len(names) != 0 {
		t.Fatalf("directory holds %v after a failed encode, want nothing", names)
	}
}

func TestWrite_SyncsTempThenRenamesThenSyncsDir(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	data := "full content\n"
	var events []string
	setHook(t, &syncFile, func(f *os.File) error {
		got, err := os.ReadFile(f.Name())
		if err != nil {
			return err
		}
		if filepath.Dir(f.Name()) != dir || f.Name() == path {
			t.Errorf("synced %s, want a temp file beside %s", f.Name(), path)
		}
		events = append(events, "sync file: "+string(got))
		return f.Sync()
	})
	setHook(t, &renameFile, func(from, to string) error {
		events = append(events, "rename to "+filepath.Base(to))
		return os.Rename(from, to)
	})
	setHook(t, &syncDirFd, func(d *os.File) error {
		events = append(events, "sync dir "+d.Name())
		return d.Sync()
	})
	if err := WriteAtomic(path, []byte(data)); err != nil {
		t.Fatal(err)
	}
	want := []string{"sync file: " + data, "rename to state.json", "sync dir " + dir}
	if runtime.GOOS == "windows" {
		want = want[:2]
	}
	if !slices.Equal(events, want) {
		t.Fatalf("events %q, want %q", events, want)
	}
}

func TestWrite_DirSyncIgnoresEINVALAndENOTSUP(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no directory sync on Windows")
	}
	for _, c := range []struct {
		errno   syscall.Errno
		ignored bool
	}{
		{syscall.EINVAL, true},
		{syscall.ENOTSUP, true},
		{syscall.EIO, false},
	} {
		t.Run(c.errno.Error(), func(t *testing.T) {
			setHook(t, &syncDirFd, func(d *os.File) error {
				return &os.PathError{Op: "sync", Path: d.Name(), Err: c.errno}
			})
			path := filepath.Join(t.TempDir(), "state.json")
			err := WriteAtomic(path, []byte("x"))
			if c.ignored && err != nil {
				t.Fatalf("WriteAtomic = %v, want %v ignored", err, c.errno)
			}
			if !c.ignored && !errors.Is(err, c.errno) {
				t.Fatalf("WriteAtomic = %v, want %v", err, c.errno)
			}
			assertFile(t, path, "x")
		})
	}
}

func TestAppendJSONL_CreatesParentsAndAppends(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "b", "log.jsonl")
	if err := AppendJSONL(path, Object{{"a", Int(1)}}); err != nil {
		t.Fatal(err)
	}
	if err := AppendJSONL(path, Object{{"b", Array{Int(2), Null{}}}}); err != nil {
		t.Fatal(err)
	}
	assertFile(t, path, "{\"a\": 1}\n{\"b\": [2, null]}\n")
}

// TestAppendJSONL_EncodeErrorWritesNothing asserts that a value Encode
// refuses creates neither the file nor its directory.
// ork:passes-on-base
func TestAppendJSONL_EncodeErrorWritesNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	if err := AppendJSONL(filepath.Join(dir, "log.jsonl"), String("\xff")); err == nil {
		t.Fatal("AppendJSONL of invalid UTF-8 succeeded")
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused record created %s: %v", dir, err)
	}
}
