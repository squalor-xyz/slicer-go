package store

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/config"
	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/ids"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/roles"
)

// The .slicer/ layout.
const (
	DirName          = ".slicer"
	ConfigName       = "config.json"
	IndexName        = "index.json"
	ItemsDirName     = "items"
	LogName          = "log.jsonl"
	LockName         = "lock"
	SlicesDirName    = "slices"
	RenderDirName    = "render"
	TemplatesDirName = "templates"
	PromptsDirName   = "prompts"
)

// IndexConflictHint follows the corrupt error for an index a merge left
// conflict markers in.
const IndexConflictHint = "Resolve them by hand; `slicer setup-git` prints the merge drivers that keep a merge from leaving them"

func stateError(code, format string, args ...any) error {
	return &serr.SlicerError{Code: code, Message: fmt.Sprintf(format, args...)}
}

// sliceGone is the corrupt error for a slice file that vanished after the
// roadmap loaded.
func sliceGone(path string) error {
	return stateError("corrupt", "%s: slice file is gone; it was moved or removed after the roadmap loaded (reload and run `slicer verify`)", path)
}

// usable runs a model decoder and names the file when the JSON has the wrong
// shape, as Python's _from_dict does. Other codes, such as schema_too_new,
// pass through.
func usable[T any](path string, decode func() (*T, error)) (*T, error) {
	v, err := decode()
	var se *serr.SlicerError
	if errors.As(err, &se) && se.Code == "corrupt" {
		return nil, stateError("corrupt", "%s: not usable, a required field is missing or malformed: %s", path, se.Message)
	}
	return v, err
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// stem is Python's Path.stem: the last component without its final suffix.
func stem(path string) string {
	name := filepath.Base(path)
	if i := strings.LastIndex(name, "."); i > 0 && i < len(name)-1 {
		return name[:i]
	}
	return name
}

// resolve makes path absolute and follows symlinks, as Python's
// Path.resolve() does. When the path does not exist, the nearest existing
// ancestor is resolved and the missing remainder is joined back on. Any other
// failure leaves the path absolute and clean.
func resolve(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err == nil {
		return real, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return abs, nil
	}
	if missing, ok := resolveMissing(abs, 0); ok {
		return missing, nil
	}
	return abs, nil
}

// maxLinkHops bounds the dangling symlinks resolveMissing follows; it matches
// the limit filepath.EvalSymlinks applies.
const maxLinkHops = 255

// resolveMissing resolves abs, which does not exist: the nearest existing
// ancestor is resolved and the missing remainder joined back on. A component
// that is a symlink to a missing target is read and followed, as Python's
// non-strict Path.resolve() does. It reports false on a link loop, on the hop
// limit and on any error other than "does not exist".
func resolveMissing(abs string, hops int) (string, bool) {
	rest := ""
	for here := abs; ; {
		real, err := filepath.EvalSymlinks(here)
		if err == nil {
			return filepath.Join(real, rest), true
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", false
		}
		if info, err := os.Lstat(here); err == nil && info.Mode()&fs.ModeSymlink != 0 {
			if hops >= maxLinkHops {
				return "", false
			}
			target, err := os.Readlink(here)
			if err != nil {
				return "", false
			}
			start := filepath.VolumeName(target) + string(filepath.Separator)
			if !filepath.IsAbs(target) {
				start, err = filepath.EvalSymlinks(filepath.Dir(here))
				if err != nil {
					return "", false
				}
			}
			walked, ok := walkTarget(start, target)
			if !ok {
				return "", false
			}
			return resolveMissing(filepath.Join(walked, rest), hops+1)
		}
		parent := filepath.Dir(here)
		if parent == here {
			return "", false
		}
		rest = filepath.Join(filepath.Base(here), rest)
		here = parent
	}
}

// walkTarget follows a symlink target from start, which is an absolute,
// symlink-free directory, one component at a time. A "." is skipped; a ".." is
// the parent of the path resolved so far, so it applies after the earlier
// components' symlinks are followed, as posixpath.realpath does; any other
// component is appended and, when it exists, replaced by its real path. A
// missing component stays as text. It reports false on any error other than
// "does not exist".
func walkTarget(start, target string) (string, bool) {
	cur := start
	isSep := func(r rune) bool { return r < 0x80 && os.IsPathSeparator(uint8(r)) }
	for _, part := range strings.FieldsFunc(target[len(filepath.VolumeName(target)):], isSep) {
		switch part {
		case ".":
			continue
		case "..":
			cur = filepath.Dir(cur)
			continue
		}
		next := filepath.Join(cur, part)
		real, err := filepath.EvalSymlinks(next)
		switch {
		case err == nil:
			cur = real
		case errors.Is(err, fs.ErrNotExist):
			cur = next
		default:
			return "", false
		}
	}
	return cur, true
}

// Discover returns the project root: the nearest directory, from start
// upward, holding .slicer/config.json. An empty start is the working
// directory; a --root value is passed as start.
func Discover(start string) (string, error) {
	if start == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		start = wd
	}
	here, err := resolve(start)
	if err != nil {
		return "", err
	}
	for candidate := here; ; {
		if isFile(filepath.Join(candidate, DirName, ConfigName)) {
			return candidate, nil
		}
		parent := filepath.Dir(candidate)
		if parent == candidate {
			break
		}
		candidate = parent
	}
	return "", stateError("state", "no %s/ found in %s or any parent; run `slicer init` in the project root", DirName, here)
}

// readStateJSON is jsonio.Read, with hint added when a merge left conflict
// markers in the file.
func readStateJSON(path, hint string) (jsonio.Value, error) {
	v, err := jsonio.Read(path)
	var se *serr.SlicerError
	if errors.As(err, &se) && se.Code == "corrupt" && jsonio.HasConflictMarkers(path) {
		return nil, stateError("corrupt", "%s. %s", se.Message, hint)
	}
	return v, err
}

// ReadIndex reads only root's index, without discovering or loading slices.
// A split index's items are read from their files too.
func ReadIndex(root string) (*model.Index, error) {
	path := filepath.Join(root, DirName, IndexName)
	v, err := readStateJSON(path, IndexConflictHint)
	if err != nil {
		return nil, err
	}
	index, err := usable(path, func() (*model.Index, error) { return model.IndexFromDict(v) })
	if err != nil {
		return nil, err
	}
	if err := LoadItems(root, index); err != nil {
		return nil, err
	}
	return index, nil
}

// LoadItems replaces each item of a split index, which names only its id, with
// the row in that item's file. An id that cannot be a file name has no file, so
// its item stays a bare id for verify to name; a save refuses it.
func LoadItems(root string, index *model.Index) error {
	if !index.Split() {
		return nil
	}
	for n := range index.Items {
		id := index.Items[n].ID
		if !ids.IsValid(id) {
			continue
		}
		item, err := readItem(root, id)
		if err != nil {
			return err
		}
		index.Items[n] = *item
	}
	return nil
}

// readItem reads the row of id from its file, which must hold that item.
func readItem(root, id string) (*model.Item, error) {
	path, err := ItemPath(root, id)
	if err != nil {
		return nil, err
	}
	if !isFile(path) {
		return nil, stateError("corrupt", "%s: item file is missing; the index lists %s", path, id)
	}
	v, err := readStateJSON(path, IndexConflictHint)
	if err != nil {
		return nil, err
	}
	item, err := usable(path, func() (*model.Item, error) { return model.ItemFromDict(v) })
	if err != nil {
		return nil, err
	}
	if item.ID != id {
		return nil, stateError("corrupt", "%s: holds item %s, not %s", path, item.ID, id)
	}
	return item, nil
}

// ItemPath is the file of id's row under root. An id that cannot be a single
// path component is bad_id.
func ItemPath(root, id string) (string, error) {
	if err := ids.RequireValid(id); err != nil {
		return "", err
	}
	return filepath.Join(root, DirName, ItemsDirName, id+".json"), nil
}

// CheckIndexIDs refuses an index whose ids are not one file each: a second copy
// of an id would overwrite the first one's file, and an id that is no file name
// has none. A save stamps the split schema, so every index save, and every move
// a mutation makes before its index save, asks first. A refusal writes no index
// and moves no slice file; an unstaged slice body written before the save is not
// covered by this check.
func CheckIndexIDs(root string, index *model.Index) error {
	listed := map[string]bool{}
	for _, it := range index.Items {
		if _, err := ItemPath(root, it.ID); err != nil {
			return err
		}
		if listed[it.ID] {
			return stateError("state", "%s: item %s is listed twice; each id needs one item file", filepath.Join(root, DirName, IndexName), it.ID)
		}
		listed[it.ID] = true
	}
	return nil
}

// WriteIndex saves index under root in its layout and returns the files it
// wrote, as paths relative to root with forward slashes, in write order. A split
// index writes each item's row to its own file, and the header with the ids in
// order; a file whose bytes would not change is left alone, so one edit rewrites
// only what it touched. Item files of ids the index no longer names are removed.
// An inline index is written whole, as the header alone.
func WriteIndex(root string, index *model.Index) ([]string, error) {
	path := filepath.Join(root, DirName, IndexName)
	header := DirName + "/" + IndexName
	if !index.Split() {
		if err := jsonio.WriteJSON(path, index.ToDict()); err != nil {
			return nil, err
		}
		return []string{header}, nil
	}
	if err := CheckIndexIDs(root, index); err != nil {
		return nil, err
	}
	listed := map[string]bool{}
	for _, it := range index.Items {
		listed[it.ID] = true
	}
	previous := listedBefore(root)
	var written []string
	for n := range index.Items {
		it := &index.Items[n]
		file, err := ItemPath(root, it.ID)
		if err != nil {
			return written, err
		}
		data, err := jsonio.Encode(it.PersistedDict())
		if err != nil {
			return written, err
		}
		changed, err := writeIfChanged(file, data)
		if err != nil {
			return written, err
		}
		if changed {
			written = append(written, DirName+"/"+ItemsDirName+"/"+it.ID+".json")
		}
	}
	data, err := jsonio.Encode(index.ToDict())
	if err != nil {
		return written, err
	}
	changed, err := writeIfChanged(path, data)
	if err != nil {
		return written, err
	}
	if changed {
		written = append(written, header)
	}
	return written, removeUnlistedItems(root, listed, previous)
}

// writeIfChanged writes data to path unless the file already holds exactly
// those bytes. It reports whether it wrote.
func writeIfChanged(path string, data []byte) (bool, error) {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return false, nil
	}
	return true, jsonio.WriteAtomic(path, data)
}

// ItemFileIDs returns the ids of the item files in the items folder, sorted. A
// folder, or a file whose name is no id with .json, is not an item and is left out.
func (s *State) ItemFileIDs() ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(s.Dir(), ItemsDirName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var found []string
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !e.IsDir() && ok && ids.IsValid(id) {
			found = append(found, id)
		}
	}
	slices.Sort(found)
	return found, nil
}

// listedBefore returns the ids the index header under root names now, before a
// save replaces it. A header that is missing or unreadable names none, so a save
// deletes nothing.
func listedBefore(root string) map[string]bool {
	ids := map[string]bool{}
	v, err := readStateJSON(filepath.Join(root, DirName, IndexName), IndexConflictHint)
	if err != nil {
		return ids
	}
	index, err := model.IndexFromDict(v)
	if err != nil {
		return ids
	}
	for _, it := range index.Items {
		ids[it.ID] = true
	}
	return ids
}

// removeUnlistedItems deletes the item files in root's items folder whose id the
// previous header listed and the new one does not. A file of any other id, such
// as one a merge added and no index has named yet, is kept for verify to report.
// A name that differs from a listed id only in letter case is kept: on a
// case-insensitive file system it is the same file as the listed item's.
func removeUnlistedItems(root string, listed, previous map[string]bool) error {
	folded := map[string]bool{}
	for id := range listed {
		folded[strings.ToLower(id)] = true
	}
	dir := filepath.Join(root, DirName, ItemsDirName)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if e.IsDir() || !ok || !previous[id] || !ids.IsValid(id) || folded[strings.ToLower(id)] {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// stage holds the writes of a staged mutation until it commits: files maps
// a template or prompt path to its new text, nil to delete it; config is the
// raw config.json to write, nil when unchanged.
type stage struct {
	index  bool
	slices *ordered[*model.Slice]
	logs   []model.LogEntry
	moves  [][2]string
	files  *ordered[*string]
	config jsonio.Object
	roles  bool
}

// State is a loaded project: config, index, and slice bodies and the
// relay-roles matrix read only when requested.
type State struct {
	Root   string
	Config *config.Config
	Index  *model.Index
	Slices *Slices
	stage  *stage
	// written is the tracking files this State's index saves and slice moves
	// have written, in order.
	written []string

	roles       *roles.Matrix
	rolesLoaded bool
}

// Load discovers the project from start and reads its config and index.
// Slice files are found but not read.
func Load(start string) (*State, error) {
	base, err := Discover(start)
	if err != nil {
		return nil, err
	}
	sdir := filepath.Join(base, DirName)
	cfg, err := config.Load(filepath.Join(sdir, ConfigName))
	if err != nil {
		return nil, err
	}
	indexPath := filepath.Join(sdir, IndexName)
	if !isFile(indexPath) {
		return nil, stateError("state", "%s: not found; run `slicer init` first", indexPath)
	}
	index, err := ReadIndex(base)
	if err != nil {
		return nil, err
	}
	if index.IDPrefix == "" {
		return nil, stateError("config", "%s: id_prefix may not be empty", indexPath)
	}
	if index.IDWidth < 1 {
		return nil, stateError("config", "%s: id_width must be at least 1, not %d", indexPath, index.IDWidth)
	}
	// Until the first item exists the config's id scheme still counts; this
	// reaches disk only on the next save.
	if len(index.Items) == 0 {
		index.IDPrefix, index.IDWidth = cfg.IDPrefix, cfg.IDWidth
	}
	files := newOrdered[string]()
	root := filepath.Join(sdir, SlicesDirName)
	for _, folder := range []string{root, filepath.Join(root, cfg.DoneDir), filepath.Join(root, cfg.RetiredDir)} {
		if !isDir(folder) {
			continue
		}
		// Like Python's glob, an unreadable folder yields nothing.
		entries, _ := os.ReadDir(folder)
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".json") {
				files.set(stem(e.Name()), filepath.Join(folder, e.Name()))
			}
		}
	}
	st := &State{Root: base, Config: cfg, Index: index}
	st.Slices = newSlices(files, cfg.Boundary, func(id string) bool {
		// The current index at lookup time: a publish may swap it.
		it := st.item(id)
		return it != nil && it.HasSlice
	})
	return st, nil
}

// item returns the first index row with id, as Python's Index.get does.
func (s *State) item(id string) *model.Item {
	for n := range s.Index.Items {
		if s.Index.Items[n].ID == id {
			return &s.Index.Items[n]
		}
	}
	return nil
}

// SliceFiles maps each loaded slice's contained id to its file.
func (s *State) SliceFiles() SliceFiles { return SliceFiles{s.Slices} }

func (s *State) Dir() string          { return filepath.Join(s.Root, DirName) }
func (s *State) SlicesDir() string    { return filepath.Join(s.Dir(), SlicesDirName) }
func (s *State) DoneDir() string      { return filepath.Join(s.SlicesDir(), s.Config.DoneDir) }
func (s *State) RetiredDir() string   { return filepath.Join(s.SlicesDir(), s.Config.RetiredDir) }
func (s *State) RenderDir() string    { return filepath.Join(s.Dir(), RenderDirName) }
func (s *State) TemplatesDir() string { return filepath.Join(s.Dir(), TemplatesDirName) }
func (s *State) PromptsDir() string   { return filepath.Join(s.Dir(), PromptsDirName) }

// Folders returns every directory a slice file may live in, open first.
func (s *State) Folders() []string {
	return []string{s.SlicesDir(), s.DoneDir(), s.RetiredDir()}
}

// SlicePath returns where a slice's JSON lives, following its recorded
// status: the folder is the status. Done slices sit under the done folder,
// retired ones under the retired folder, every other status and an unknown
// id at the top. An id that cannot be a single path component is bad_id.
func (s *State) SlicePath(id string) (string, error) {
	status := s.Config.OpenStatus
	if it := s.item(id); it != nil {
		status = it.Status
	}
	folder := s.SlicesDir()
	switch {
	case s.Config.DoneStatus != "" && status == s.Config.DoneStatus:
		folder = s.DoneDir()
	case s.Config.RetiredStatus != "" && status == s.Config.RetiredStatus:
		folder = s.RetiredDir()
	}
	if err := ids.RequireValid(id); err != nil {
		return "", err
	}
	return filepath.Join(folder, id+".json"), nil
}

// FindSliceFile returns the first folder's file for id, or "" when there is
// none. A read: an unusable id is reported absent rather than refused.
func (s *State) FindSliceFile(id string) string {
	if !ids.IsValid(id) {
		return ""
	}
	for _, folder := range s.Folders() {
		if candidate := filepath.Join(folder, id+".json"); isFile(candidate) {
			return candidate
		}
	}
	return ""
}

// SaveIndex stamps the index with the schema this build writes and saves
// it, or marks it for the staged commit. Saving an inline index writes it in
// the split layout: that is the migration.
func (s *State) SaveIndex() error {
	s.Index.Version = model.SchemaVersion
	if s.stage != nil {
		s.stage.index = true
		return nil
	}
	files, err := WriteIndex(s.Root, s.Index)
	s.written = append(s.written, files...)
	return err
}

// WrittenFiles returns the tracking files this State's index saves and slice
// moves wrote, relative to the project root with forward slashes, in write
// order. A staged write is counted once its commit writes it.
func (s *State) WrittenFiles() []string { return s.written }

// SaveSlice records sl and writes it at its SlicePath, or holds the write
// for the staged commit. It returns the path.
func (s *State) SaveSlice(sl *model.Slice) (string, error) {
	path, err := s.SlicePath(sl.ID)
	if err != nil {
		return "", err
	}
	s.Slices.Set(sl.ID, sl)
	if s.stage != nil {
		s.stage.slices.set(sl.ID, sl)
		return path, nil
	}
	return path, jsonio.WriteJSON(path, sl.ToDict())
}

// Log appends a history line, or holds it for the staged commit.
func (s *State) Log(entry model.LogEntry) error {
	if s.stage != nil {
		s.stage.logs = append(s.stage.logs, entry)
		return nil
	}
	return jsonio.AppendJSONL(filepath.Join(s.Dir(), LogName), entry.ToDict())
}

// relocate renames a slice file in the worktree only, creating the
// destination folder; a source that vanished since the load is corrupt.
func relocate(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o777); err != nil {
		return err
	}
	err := os.Rename(src, dst)
	if errors.Is(err, fs.ErrNotExist) {
		if _, statErr := os.Stat(src); statErr == nil {
			return err
		}
		return sliceGone(src)
	}
	return err
}

// wroteSlice records a slice file that a move wrote, as a path relative to the
// project root with forward slashes.
func (s *State) wroteSlice(dst string) {
	rel, err := filepath.Rel(s.Root, dst)
	if err != nil {
		rel = dst
	}
	s.written = append(s.written, filepath.ToSlash(rel))
}

// MoveSlice renames a slice file to follow its item's status, or holds the
// rename for the staged commit. The git index is left untouched.
func (s *State) MoveSlice(src, dst string) error {
	if s.stage != nil {
		s.stage.moves = append(s.stage.moves, [2]string{src, dst})
		return nil
	}
	if err := CheckIndexIDs(s.Root, s.Index); err != nil {
		return err
	}
	if err := relocate(src, dst); err != nil {
		return err
	}
	s.Slices.relocated(src, dst)
	s.wroteSlice(dst)
	return nil
}

// Staged runs fn with every index and slice write, history line and move
// held back, then flushes them only when fn returns nil. When fn fails or
// panics nothing is written and the stage ends. Not re-entrant.
func (s *State) Staged(fn func() error) error {
	if err := s.BeginStage(); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			s.DiscardStage()
		}
	}()
	if err := fn(); err != nil {
		return err
	}
	committed = true
	return s.CommitStage()
}

// BeginStage starts holding writes; a stage already in progress is code state.
func (s *State) BeginStage() error {
	if s.stage != nil {
		return stateError("state", "a staged mutation is already in progress")
	}
	s.stage = &stage{slices: newOrdered[*model.Slice](), files: newOrdered[*string]()}
	return nil
}

// DiscardStage drops every held write. Disk was never touched.
func (s *State) DiscardStage() { s.stage = nil }

// CommitStage flushes held writes in the order unstaged mutations use:
// moves, slice bodies, the index, config.json, relay-roles.json, templates,
// prompts and file removals, then history, so a crash mid-flush leaves what
// an unstaged mutation would. A
// failed history append after the rest saved is code io.
func (s *State) CommitStage() error {
	st := s.stage
	s.stage = nil
	if st == nil {
		return nil
	}
	if st.index {
		// Checked again: the index may have changed after SaveIndex marked it.
		if err := CheckIndexIDs(s.Root, s.Index); err != nil {
			return err
		}
	}
	for _, m := range st.moves {
		if err := relocate(m[0], m[1]); err != nil {
			return err
		}
		s.Slices.relocated(m[0], m[1])
		s.wroteSlice(m[1])
	}
	for _, id := range st.slices.keys {
		sl, _ := st.slices.get(id)
		path, err := s.SlicePath(sl.ID)
		if err != nil {
			return err
		}
		if err := jsonio.WriteJSON(path, sl.ToDict()); err != nil {
			return err
		}
	}
	if st.index {
		files, err := WriteIndex(s.Root, s.Index)
		s.written = append(s.written, files...)
		if err != nil {
			return err
		}
	}
	if st.config != nil {
		if err := jsonio.WriteJSON(filepath.Join(s.Dir(), ConfigName), st.config); err != nil {
			return err
		}
	}
	if st.roles {
		if err := jsonio.WriteJSON(s.RolesPath(), s.roles.ToDict()); err != nil {
			return err
		}
	}
	for _, path := range st.files.keys {
		text, _ := st.files.get(path)
		if err := putText(path, text); err != nil {
			return err
		}
	}
	for _, entry := range st.logs {
		if err := jsonio.AppendJSONL(filepath.Join(s.Dir(), LogName), entry.ToDict()); err != nil {
			return stateError("io", "saved, but history could not be written: %v", err)
		}
	}
	return nil
}

// History reads the project's log, oldest first.
func (s *State) History() ([]model.LogEntry, error) {
	path := filepath.Join(s.Dir(), LogName)
	records, err := jsonio.ReadJSONL(path)
	if err != nil {
		return nil, err
	}
	out := make([]model.LogEntry, 0, len(records))
	for _, r := range records {
		e, err := usable(path, func() (*model.LogEntry, error) { return model.LogEntryFromDict(r) })
		if err != nil {
			return nil, err
		}
		out = append(out, *e)
	}
	return out, nil
}
