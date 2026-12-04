package jsonio

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
)

// Test seams for the steps of a durable write.
var (
	writeFile  = func(f *os.File, data []byte) (int, error) { return f.Write(data) }
	syncFile   = func(f *os.File) error { return f.Sync() }
	renameFile = os.Rename
	syncDirFd  = func(d *os.File) error { return d.Sync() }
)

// newFileMode is the mode new files are created with; the process umask
// applies, so files get the umask default as Python's open() gives them.
const newFileMode = 0o666

// WriteAtomic replaces path with data, atomically and durably. It creates
// missing parent directories, as Python's write_bytes does, then writes a
// temporary file in the destination directory, flushes it to stable storage
// (os.File.Sync, which uses F_FULLFSYNC on macOS), renames it over path, then
// syncs the directory so the rename persists. The directory sync is skipped on
// Windows, and EINVAL and ENOTSUP from it are ignored, since some file systems
// cannot sync a directory. On any failure before the rename, the temporary
// file is removed and path is left as it was. The new file has the umask
// default mode, whatever mode an earlier file at path had.
func WriteAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return err
	}
	f, err := createTemp(dir, filepath.Base(path))
	if err != nil {
		return err
	}
	tmp := f.Name()
	renamed := false
	defer func() {
		if !renamed {
			os.Remove(tmp)
		}
	}()
	if _, err := writeFile(f, data); err != nil {
		f.Close()
		return err
	}
	if err := syncFile(f); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := renameFile(tmp, path); err != nil {
		return err
	}
	renamed = true
	return syncDir(dir)
}

// createTemp creates a new, empty file named .BASE.RANDOM.tmp in dir.
func createTemp(dir, base string) (*os.File, error) {
	for range 100 {
		name := filepath.Join(dir, "."+base+"."+strconv.FormatUint(rand.Uint64(), 36)+".tmp")
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, newFileMode)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		return f, err
	}
	return nil, fmt.Errorf("jsonio: no free temporary name for %s in %s", base, dir)
}

// syncDir flushes the directory entry changes in dir.
func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = syncDirFd(d)
	if cerr := d.Close(); err == nil {
		err = cerr
	}
	if errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOTSUP) {
		return nil
	}
	return err
}

// WriteJSON writes Encode(v) to path with WriteAtomic. When v cannot be
// encoded, nothing is written.
func WriteJSON(path string, v Value) error {
	data, err := Encode(v)
	if err != nil {
		return err
	}
	return WriteAtomic(path, data)
}

// AppendJSONL appends v to the JSONL log at path as one line, as the Python
// slicer's append_jsonl does: json.dumps(v, ensure_ascii=False) plus a
// newline, in one write to the file opened for appending. Missing parent
// directories are created, and a missing file is created with the umask
// default mode. Like Python, it does not fsync. When v cannot be encoded,
// nothing is created or written.
func AppendJSONL(path string, v Value) error {
	line, err := encodeLine(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, newFileMode)
	if err != nil {
		return err
	}
	if _, err := writeFile(f, line); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
