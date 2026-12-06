package ops

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/changelog"
	"github.com/squalor-xyz/slicer-go/internal/config"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// EntryRel is a changelog entry file as a project-relative path with forward
// slashes, as Python's ops._entry_rel.
func EntryRel(cfg *config.Config, name string) string {
	folder := strings.Trim(strings.ReplaceAll(cfg.ChangelogEntriesDir, `\`, "/"), "/")
	return folder + "/" + name + changelog.EntrySuffix
}

// entriesDir is the folder the entry files live in.
func entriesDir(st *store.State) string {
	if dir := st.Config.ChangelogEntriesDir; filepath.IsAbs(dir) {
		return dir
	}
	return filepath.Join(st.Root, st.Config.ChangelogEntriesDir)
}

// ChangelogProblems is what check reports about the entry files: nothing
// while the feature is off (changelog_path unset). A file is a problem when it
// is not named for an item (or `entry-NNN`), when two files name one item in
// different case, and when its text does not parse. Only `*.md` files that do
// not start with a dot are entries; anything else in the folder is left alone.
// The doubled-case lines come first, then the file lines in name order.
func ChangelogProblems(st *store.State) ([]string, error) {
	cfg := st.Config
	if cfg.ChangelogPath == "" {
		return nil, nil
	}
	folder := entriesDir(st)
	listing, err := os.ReadDir(folder)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrInvalid) {
			return nil, nil
		}
		if info, serr := os.Stat(folder); serr == nil && !info.IsDir() {
			return nil, nil // not a directory
		}
		return nil, err
	}
	var stems []string
	for _, e := range listing { // ReadDir sorts by name, as Python's sorted paths
		name := e.Name()
		if !strings.HasSuffix(name, changelog.EntrySuffix) || strings.HasPrefix(name, ".") {
			continue
		}
		if info, err := os.Stat(filepath.Join(folder, name)); err != nil || !info.Mode().IsRegular() {
			continue
		}
		stems = append(stems, strings.TrimSuffix(name, changelog.EntrySuffix))
	}
	known := map[string]bool{}
	for n := range st.Index.Items {
		known[st.Index.Items[n].ID] = true
	}
	var problems []string
	var order []string
	byFold := map[string][]string{}
	for _, stem := range stems {
		fold := pytext.Casefold(stem)
		if _, ok := byFold[fold]; !ok {
			order = append(order, fold)
		}
		byFold[fold] = append(byFold[fold], stem)
	}
	doubled := map[string]bool{}
	for _, fold := range order {
		group := byFold[fold]
		if len(group) < 2 {
			continue
		}
		rels := make([]string, len(group))
		for n, stem := range group {
			doubled[stem] = true
			rels[n] = EntryRel(cfg, stem)
		}
		problems = append(problems, strings.Join(rels, " and ")+" are two entries for one item "+
			"(ids that differ only in case); keep one")
	}
	for _, stem := range stems {
		if doubled[stem] {
			continue
		}
		rel := EntryRel(cfg, stem)
		if !known[stem] && !changelog.IsImportedName(stem, nil) {
			problems = append(problems, rel+": names no item; an entry file is named for its item id, or "+
				"`entry-NNN` when `slicer changelog import` made it")
		}
		data, err := os.ReadFile(filepath.Join(folder, stem+changelog.EntrySuffix))
		if err != nil {
			return nil, err
		}
		if bad := jsonio.UTF8Error(data); bad != "" {
			problems = append(problems, rel+": not valid UTF-8: "+bad)
			continue
		}
		text := strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\r", "\n") // universal newlines
		if _, err := changelog.ParseEntry(stem, text, cfg.ChangelogCategories, rel); err != nil {
			problems = append(problems, err.Error())
		}
	}
	return problems, nil
}

// GitignoreLines returns the lines init writes to .slicer/.gitignore, in
// order: files slicer makes that git must not track.
func GitignoreLines() []string { return slices.Clone(gitignoreLines) }

// MissingGitignoreLines returns the GitignoreLines that .slicer/.gitignore
// does not list, in order. A missing file lists none. A line counts only
// whole, at Python's str.splitlines boundaries.
func MissingGitignoreLines(root string) ([]string, error) {
	var have []string
	data, err := os.ReadFile(filepath.Join(root, store.DirName, ".gitignore"))
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		if bad := jsonio.UTF8Error(data); bad != "" {
			return nil, errors.New("not valid UTF-8: " + bad)
		}
		have = splitLines(string(data))
	}
	var missing []string
	for _, name := range gitignoreLines {
		if !slices.Contains(have, name) {
			missing = append(missing, name)
		}
	}
	return missing, nil
}
