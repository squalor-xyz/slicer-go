package ops

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/squalor-xyz/slicer-go/internal/config"
	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/ids"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// Mode is how a mutation renders .slicer/render/ after it saves.
type Mode int

const (
	// SaveOnly saves the mutation and renders nothing (no --render).
	SaveOnly Mode = iota
	// SaveThenRender saves the mutation, then renders (--render). A render
	// failure comes back after the state is saved.
	SaveThenRender
	// RenderFirst holds every write of the mutation, renders from the
	// mutated state, and saves only when the render succeeds (--render
	// --strict, and done --render). A render failure leaves state and
	// render/ untouched.
	RenderFirst
)

// ModeFor returns the mode of a mutating command's --render and --strict
// flags. done --render passes strict true: it is always render-first.
func ModeFor(renderOn, strict bool) Mode {
	switch {
	case renderOn && strict:
		return RenderFirst
	case renderOn:
		return SaveThenRender
	}
	return SaveOnly
}

// RenderGated is the single path a roadmap mutation takes: it runs mutate,
// whose index and slice saves, slice moves and history lines go through st,
// and renders as mode says. It returns the render files it wrote or
// deleted, relative to .slicer/render/ (nil under SaveOnly).
//
// Under SaveThenRender the render is written as `slicer render` writes it,
// not atomically, after the state is saved. Under RenderFirst the mutation
// is staged: the render is planned from the mutated state and written
// atomically before the staged writes are committed, so when mutate, the
// plan or the render write fails, nothing is saved, render/ is left as it
// was, and the error comes back.
func RenderGated(st *store.State, mode Mode, mutate func() error) ([]string, error) {
	if mode != RenderFirst {
		if err := mutate(); err != nil {
			return nil, err
		}
		if mode == SaveOnly {
			return nil, nil
		}
		return writeRender(st, render.Write)
	}
	var touched []string
	err := st.Staged(func() error {
		if err := mutate(); err != nil {
			return err
		}
		var err error
		touched, err = writeRender(st, render.WriteAtomic)
		return err
	})
	if err != nil {
		return nil, err
	}
	return touched, nil
}

// writeRender plans the render from st's current state, compares it with
// render/ and writes the files that changed, deleting orphans, with write.
func writeRender(st *store.State, write func(map[string][]byte, string, *render.Diff) ([]string, error)) ([]string, error) {
	expected, err := render.Plan(st)
	if err != nil {
		return nil, err
	}
	diff, err := render.Compare(expected, st.RenderDir())
	if err != nil {
		return nil, err
	}
	return write(expected, st.RenderDir(), diff)
}

// gitattributes is the .slicer/.gitattributes `slicer init` writes.
//
//go:embed gitattributes.txt
var gitattributes []byte

// gitignoreLines are the .slicer/.gitignore lines init makes sure exist, in
// the order it appends the missing ones.
var gitignoreLines = []string{"feedback.md", "feedback-reported.json", "relay-runs.jsonl", "lock"}

// InitOptions are the flags of `slicer init`. A nil field was not given.
type InitOptions struct {
	Force      bool
	IDPrefix   *string
	IDWidth    *int
	StartID    *string
	RelayRoles bool
}

// InitResult is what Init did: the project root and its .slicer directory,
// the starting id when one was given, and whether a relay-roles.json
// exists. Under --relay-roles, RelayRolesPath is the matrix and
// RelayRolesWritten says whether this call wrote it.
type InitResult struct {
	Root, Dir         string
	StartID           string
	RelayRoles        bool
	RelayRolesPath    string
	RelayRolesWritten bool
}

func initError(code, format string, args ...any) error {
	return &serr.SlicerError{Code: code, Message: fmt.Sprintf(format, args...)}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// isFile is Python's Path.is_file: a regular file, following symlinks.
func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// resolve makes path absolute and resolves the symlinks of the part of it
// that exists, as Python's Path.resolve() does.
func resolve(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	rest := ""
	for dir := abs; ; dir = filepath.Dir(dir) {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(real, rest), nil
		}
		if filepath.Dir(dir) == dir {
			return abs, nil
		}
		rest = filepath.Join(filepath.Base(dir), rest)
	}
}

// Init is `slicer init`: it makes root (the working directory when empty)
// a project, as Python's init does. It refuses an existing config.json
// without Force (already_exists). An existing index file is read as Python
// reads it, with jsonio.Read and model.IndexFromDict (a corrupt one fails),
// and its id scheme is the default the flags override. The config's
// validation of the scheme is code usage when --id-prefix or --id-width was
// given and code config otherwise. Once the index has items, a different
// prefix or width and a starting id are code state. The starting id must be
// of the scheme (ids.StartingNumber). Every check runs before anything is
// written.
//
// Init then writes config.json with the scheme, the default templates and
// .gitattributes (replacing any), and an index: a new one when none exists,
// or the existing one with the new scheme and starting id when a starting id
// is given or the scheme changed, keeping the schema version it was read
// with; otherwise the index is left as it is. It adds to .gitignore the
// gitignoreLines it lacks (store.AddGitignoreLines; a file that is not UTF-8
// fails there, after the writes above), and makes the done folder. With
// RelayRoles it then writes the example relay-roles matrix as Python's init
// --relay-roles does: under the project lock, rendered first (render/ gets
// the roadmap and RELAY-ROLES.md) with its relay-roles init history line,
// unless a relay-roles.json already exists, which is kept. Otherwise history
// is never touched.
func Init(root string, opts InitOptions) (*InitResult, error) {
	// An empty root resolves to the working directory.
	root, err := resolve(root)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(root, store.DirName)
	if exists(filepath.Join(dir, store.ConfigName)) && !opts.Force {
		return nil, initError("already_exists", "%s already exists; pass --force to overwrite its config and templates", dir)
	}
	cfg := config.New()
	var existing *model.Index
	// Python reads the index with jsonio.read and Index.from_dict, without
	// the store's conflict hint or its "not usable" wrapping.
	if indexPath := filepath.Join(dir, store.IndexName); isFile(indexPath) {
		v, err := jsonio.Read(indexPath)
		if err != nil {
			return nil, err
		}
		if existing, err = model.IndexFromDict(v); err != nil {
			return nil, err
		}
		if err := store.LoadItems(root, existing); err != nil {
			return nil, err
		}
		cfg.IDPrefix, cfg.IDWidth = existing.IDPrefix, existing.IDWidth
	}
	if opts.IDPrefix != nil {
		cfg.IDPrefix = *opts.IDPrefix
	}
	if opts.IDWidth != nil {
		cfg.IDWidth = *opts.IDWidth
	}
	// FromDict back-fills the status roles a loaded config gets, then
	// validates; the file written is cfg's own dict.
	if _, err := config.FromDict(cfg.ToDict()); err != nil {
		// A bad flag is a usage error; a bad scheme read from the index
		// stays a config error.
		var se *serr.SlicerError
		if errors.As(err, &se) && (opts.IDPrefix != nil || opts.IDWidth != nil) {
			return nil, initError("usage", "%s", se.Message)
		}
		return nil, err
	}
	hasItems := existing != nil && len(existing.Items) > 0
	if hasItems && (cfg.IDPrefix != existing.IDPrefix || cfg.IDWidth != existing.IDWidth) {
		return nil, initError("state", "%s already has items; its id prefix and width cannot change. "+
			"Use `id-prefix` for a case-only change, or initialize a new queue", dir)
	}
	nextID := 1
	if opts.StartID != nil {
		if nextID, err = ids.StartingNumber(*opts.StartID, cfg.IDPrefix, cfg.IDWidth); err != nil {
			return nil, err
		}
		if hasItems {
			return nil, initError("state", "%s already has items; a starting id would move the counter over live ids. "+
				"Use `add --id` instead", dir)
		}
	}
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return nil, err
	}
	if err := jsonio.WriteJSON(filepath.Join(dir, store.ConfigName), cfg.ToDict()); err != nil {
		return nil, err
	}
	index := existing
	if index == nil {
		if index, err = model.IndexFromDict(jsonio.Object{}); err != nil {
			return nil, err
		}
		index.Version = model.SchemaVersion
	}
	if existing == nil || opts.StartID != nil || cfg.IDPrefix != existing.IDPrefix || cfg.IDWidth != existing.IDWidth {
		// The version stays the one read, as Python's Index.to_dict writes it.
		index.IDPrefix, index.IDWidth = cfg.IDPrefix, cfg.IDWidth
		if existing == nil || opts.StartID != nil {
			index.NextID = nextID
		}
		if _, err := store.WriteIndex(root, index); err != nil {
			return nil, err
		}
	}
	templates := filepath.Join(dir, store.TemplatesDirName)
	if err := os.MkdirAll(templates, 0o777); err != nil {
		return nil, err
	}
	for _, name := range render.TemplateNames {
		if err := jsonio.WriteAtomic(filepath.Join(templates, name), []byte(render.Default(name))); err != nil {
			return nil, err
		}
	}
	if err := jsonio.WriteAtomic(filepath.Join(dir, ".gitattributes"), gitattributes); err != nil {
		return nil, err
	}
	if _, err := store.AddGitignoreLines(root, gitignoreLines...); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(dir, store.SlicesDirName, cfg.DoneDir), 0o777); err != nil {
		return nil, err
	}
	result := &InitResult{Root: root, Dir: dir, RelayRoles: exists(filepath.Join(dir, render.RelayRolesName))}
	if opts.StartID != nil {
		result.StartID = *opts.StartID
	}
	if opts.RelayRoles {
		result.RelayRolesPath = filepath.Join(dir, render.RelayRolesName)
		if result.RelayRolesWritten, err = initRelayRoles(root, result.RelayRolesPath); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// AttributesResult is what RefreshAttributes wrote.
type AttributesResult struct {
	Attributes string   // the path of .slicer/.gitattributes
	Changed    bool     // whether its content changed
	Gitignore  string   // the path of .slicer/.gitignore
	Added      []string // the lines it lacked
}

// RefreshAttributes is setup-git --attributes: it brings the .gitattributes
// and .gitignore of the project discovered from root to what init writes, under
// the project lock, so a project made by an older slicer names every merge
// driver. It reads the config when available. requireNoMerge is asked about the project
// once the lock is held, and its error stops the write.
func RefreshAttributes(root string, requireNoMerge func(string) error) (*AttributesResult, error) {
	project, err := store.Discover(root)
	if err != nil {
		return nil, err
	}
	release, err := store.ProjectLock(project, store.LockTimeout())
	if err != nil {
		return nil, err
	}
	defer release()
	if err := requireNoMerge(project); err != nil {
		return nil, err
	}
	dir := filepath.Join(project, store.DirName)
	res := &AttributesResult{Attributes: filepath.Join(dir, ".gitattributes"), Gitignore: filepath.Join(dir, store.GitignoreName)}
	old, err := os.ReadFile(res.Attributes)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if res.Changed = err != nil || !bytes.Equal(old, gitattributes); res.Changed {
		if err := jsonio.WriteAtomic(res.Attributes, gitattributes); err != nil {
			return nil, err
		}
	}
	commitRender := true
	if cfg, err := config.Load(filepath.Join(dir, store.ConfigName)); err == nil {
		commitRender = cfg.CommitRender
	}
	missing, err := MissingGitignoreLines(project, commitRender)
	if err != nil {
		return nil, err
	}
	res.Added, err = store.AddGitignoreLines(project, missing...)
	if err != nil {
		return nil, err
	}
	return res, nil
}

// initRelayRoles is init --relay-roles: the example matrix relay-roles init
// --render --strict writes, under the project lock. An existing matrix is
// kept, never replaced. It reports whether it wrote one.
func initRelayRoles(root, path string) (bool, error) {
	release, err := store.ProjectLock(root, store.LockTimeout())
	if err != nil {
		return false, err
	}
	defer release()
	st, err := store.Load(root)
	if err != nil {
		return false, err
	}
	if isFile(path) {
		return false, nil
	}
	_, err = RenderGated(st, RenderFirst, func() error {
		_, _, err := RolesInit(st, false, false)
		return err
	})
	return err == nil, err
}

// lineBoundaries are the characters Python's str.splitlines splits at; the
// last two are U+2028 and U+2029, written as their UTF-8 bytes.
const lineBoundaries = "\n\r\v\f\x1c\x1d\x1e\u0085\xe2\x80\xa8\xe2\x80\xa9"

// splitLines splits text at Python's str.splitlines boundaries, dropping
// them ("\r\n" counts as one); "" has no lines and a final boundary ends the
// last line.
func splitLines(text string) []string {
	var lines []string
	for text != "" {
		i := strings.IndexAny(text, lineBoundaries)
		if i < 0 {
			lines = append(lines, text)
			break
		}
		lines = append(lines, text[:i])
		width := 1
		switch {
		case strings.HasPrefix(text[i:], "\r\n"):
			width = 2
		case text[i] >= utf8.RuneSelf:
			_, width = utf8.DecodeRuneInString(text[i:])
		}
		text = text[i+width:]
	}
	return lines
}
