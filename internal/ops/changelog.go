package ops

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/changelog"
	"github.com/squalor-xyz/slicer-go/internal/config"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/queries"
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

// entryPath is an entry file on disk: the project root and EntryRel.
func entryPath(st *store.State, name string) string {
	return filepath.Join(st.Root, filepath.FromSlash(EntryRel(st.Config, name)))
}

// entryFile is an entry file that scanEntries found named for an item (or
// `entry-NNN`) and that parsed.
type entryFile struct {
	path  string
	entry changelog.Entry
}

// ChangelogProblems is what check reports about the entry files: nothing
// while the feature is off (changelog_path unset). A file is a problem when it
// is not named for an item (or `entry-NNN`), when two files name one item in
// different case, and when its text does not parse. Only `*.md` files that do
// not start with a dot are entries; anything else in the folder is left alone.
// The doubled-case lines come first, then the file lines in name order.
func ChangelogProblems(st *store.State) ([]string, error) {
	if st.Config.ChangelogPath == "" {
		return nil, nil
	}
	_, problems, err := scanEntries(st)
	return problems, err
}

// scanEntries is every entry file that is usable, and every problem with the
// folder as `FILE:LINE: message` (see ChangelogProblems), as Python's
// ops._scan_entries.
func scanEntries(st *store.State) ([]entryFile, []string, error) {
	cfg := st.Config
	folder := entriesDir(st)
	listing, err := os.ReadDir(folder)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrInvalid) {
			return nil, nil, nil
		}
		if info, serr := os.Stat(folder); serr == nil && !info.IsDir() {
			return nil, nil, nil // not a directory
		}
		return nil, nil, err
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
	var found []entryFile
	for _, stem := range stems {
		if doubled[stem] {
			continue
		}
		rel := EntryRel(cfg, stem)
		named := known[stem] || changelog.IsImportedName(stem, nil)
		if !named {
			problems = append(problems, rel+": names no item; an entry file is named for its item id, or "+
				"`entry-NNN` when `slicer changelog import` made it")
		}
		path := filepath.Join(folder, stem+changelog.EntrySuffix)
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, err
		}
		if bad := jsonio.UTF8Error(data); bad != "" {
			problems = append(problems, rel+": not valid UTF-8: "+bad)
			continue
		}
		text := strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\r", "\n") // universal newlines
		entry, err := changelog.ParseEntry(stem, text, cfg.ChangelogCategories, rel)
		if err != nil {
			problems = append(problems, err.Error())
		} else if named {
			found = append(found, entryFile{path, entry})
		}
	}
	return found, problems, nil
}

// The changelog commands (Python ops.changelog_*). They write files outside
// .slicer/, the entry files and the changelog, through jsonio.WriteAtomic, and
// keep no history. The caller holds the project lock. The text of an entry and
// of the Unreleased section is built by the pure internal/changelog.

// ChangelogAdded is what `changelog add` wrote.
type ChangelogAdded struct {
	ID, Path, Category string
	Replaced           bool
}

// ChangelogFile is an entry file and its category.
type ChangelogFile struct{ File, Category string }

// ChangelogRun is what `changelog assemble` or `import` did, or with a dry run
// would do: the changelog's path, the entry files in the order the command
// acts, and the changelog's text after the change.
type ChangelogRun struct {
	Changelog string
	DryRun    bool
	Entries   []ChangelogFile
	Text      string
}

// changelogConfig is the config, or code changelog_off while changelog_path
// is unset.
func changelogConfig(st *store.State) (*config.Config, error) {
	if st.Config.ChangelogPath == "" {
		return nil, stateErr("changelog_off", "the changelog entries are off for this project; set changelog_path to turn them on, "+
			"for example `slicer config changelog_path CHANGELOG.md`")
	}
	return st.Config, nil
}

// entryStems is the stem of every `*.md` name in the entries folder, dotfiles
// and folders included, as Python's folder.glob("*.md"); none when the folder
// is not there.
func entryStems(st *store.State) ([]string, error) {
	listing, err := os.ReadDir(entriesDir(st))
	if err != nil {
		if info, serr := os.Stat(entriesDir(st)); serr != nil || !info.IsDir() {
			return nil, nil
		}
		return nil, err
	}
	var stems []string
	for _, e := range listing {
		if name := e.Name(); strings.HasSuffix(name, changelog.EntrySuffix) {
			if name == changelog.EntrySuffix {
				stems = append(stems, name) // pathlib: the stem of ".md" is ".md"
			} else {
				stems = append(stems, strings.TrimSuffix(name, changelog.EntrySuffix))
			}
		}
	}
	return stems, nil
}

// ChangelogAdd writes one item's changelog entry. Every refusal comes before
// the write. The text is parsed back the way check reads the file, so a layout
// check would call malformed is never written. An entry that exists is kept
// unless replace; a file for the same id in another case is never replaced,
// because the two would collide on merge. category nil is no --category.
func ChangelogAdd(st *store.State, itemID string, category *string, text string, replace bool) (*ChangelogAdded, error) {
	cfg, err := changelogConfig(st)
	if err != nil {
		return nil, err
	}
	if _, err := queries.Require(st.Index, itemID); err != nil {
		return nil, err
	}
	categories := cfg.ChangelogCategories
	if len(categories) > 0 && (category == nil || !slices.Contains(categories, *category)) {
		shown := "none"
		if category != nil {
			shown = pytext.Repr(*category)
		}
		return nil, stateErr("changelog_category", "changelog category must be one of %s, not %s; pass --category",
			strings.Join(categories, ", "), shown)
	}
	if len(categories) == 0 && category != nil {
		return nil, stateErr("changelog_category", "this project configures no changelog_categories, "+
			"so an entry has no category; leave --category out")
	}
	// Python writes nothing for such text (a strict stdin fails to decode, an
	// undecodable argument fails to encode); an entry file that is not UTF-8
	// would make every later assemble refuse.
	if bad := jsonio.UTF8Error([]byte(text)); bad != "" {
		return nil, stateErr("io", "the entry text is not valid UTF-8: %s", bad)
	}
	body := pytext.Strip(strings.ReplaceAll(text, "\r\n", "\n"))
	rel := EntryRel(cfg, itemID)
	chosen := ""
	if category != nil {
		chosen = *category
	}
	content := changelog.FormatEntry(chosen, body)
	if _, err := changelog.ParseEntry(itemID, content, categories, rel); err != nil {
		return nil, err
	}
	path := entryPath(st, itemID)
	stems, err := entryStems(st)
	if err != nil {
		return nil, err
	}
	for _, stem := range stems {
		if stem != itemID && pytext.Casefold(stem) == pytext.Casefold(itemID) {
			return nil, stateErr("changelog_entry_exists",
				"%s is already the entry for this item in another case; keep one file", EntryRel(cfg, stem))
		}
	}
	replaced := isFile(path)
	if replaced && !replace {
		return nil, stateErr("changelog_entry_exists", "%s already exists; pass --replace to overwrite it", rel)
	}
	if err := jsonio.WriteAtomic(path, []byte(content)); err != nil {
		return nil, err
	}
	return &ChangelogAdded{ID: itemID, Path: rel, Category: chosen, Replaced: replaced}, nil
}

// readChangelog is the changelog file's path and text. A missing file is code
// changelog_missing; bytes that are not UTF-8 are code io.
func readChangelog(st *store.State) (string, string, error) {
	cfg := st.Config
	path := filepath.Join(st.Root, filepath.FromSlash(cfg.ChangelogPath))
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", "", stateErr("changelog_missing", "%s: not found; changelog_path names the file the entries go into", cfg.ChangelogPath)
	}
	if err != nil {
		return "", "", err
	}
	if bad := jsonio.UTF8Error(data); bad != "" {
		return "", "", stateErr("io", "%s: not valid UTF-8: %s", cfg.ChangelogPath, bad)
	}
	return path, string(data), nil
}

// unreleased is the Unreleased body of text and its first file line, or code
// changelog_no_heading.
func unreleased(st *store.State, text string) (string, int, error) {
	cfg := st.Config
	body, first, ok := changelog.UnreleasedBody(text, cfg.ChangelogUnreleasedHeading)
	if !ok {
		return "", 0, stateErr("changelog_no_heading", "%s: no line is exactly %s; add it where the unreleased changes go, "+
			"or set changelog_unreleased_heading", cfg.ChangelogPath, pytext.Repr(cfg.ChangelogUnreleasedHeading))
	}
	return body, first, nil
}

func itemIDSet(st *store.State) map[string]bool {
	ids := map[string]bool{}
	for n := range st.Index.Items {
		ids[st.Index.Items[n].ID] = true
	}
	return ids
}

// ChangelogAssemble writes every entry file into the Unreleased section in one
// layout, then deletes the files. It refuses, before writing anything, a
// changelog with no Unreleased heading, an entry file that is a problem, and an
// Unreleased section that already holds text (import first). The changelog is
// replaced before the files go, so a failure part way leaves entries to
// assemble again, never lost. With dryRun it writes nothing. No entry files is
// no change.
func ChangelogAssemble(st *store.State, dryRun bool) (*ChangelogRun, error) {
	cfg, err := changelogConfig(st)
	if err != nil {
		return nil, err
	}
	path, text, err := readChangelog(st)
	if err != nil {
		return nil, err
	}
	body, _, err := unreleased(st, text)
	if err != nil {
		return nil, err
	}
	found, problems, err := scanEntries(st)
	if err != nil {
		return nil, err
	}
	if len(problems) > 0 {
		return nil, stateErr("changelog_entry", "%s. Nothing was changed.", strings.Join(problems, "; "))
	}
	if len(found) == 0 {
		return &ChangelogRun{Changelog: cfg.ChangelogPath, DryRun: dryRun, Text: text}, nil
	}
	if pytext.Strip(body) != "" {
		return nil, stateErr("changelog_unreleased_not_empty", "%s: the Unreleased section already holds text; run "+
			"`slicer changelog import` to turn it into entry files first. Nothing was changed.", cfg.ChangelogPath)
	}
	entries := make([]changelog.Entry, len(found))
	for n, f := range found {
		entries[n] = f.entry
	}
	ids := itemIDSet(st)
	ordered, err := changelog.Ordered(entries, cfg.ChangelogCategories, ids)
	if err != nil {
		return nil, err
	}
	section, err := changelog.FormatUnreleased(entries, cfg.ChangelogCategories, ids)
	if err != nil {
		return nil, err
	}
	newText, err := changelog.ReplaceUnreleased(text, cfg.ChangelogUnreleasedHeading, section)
	if err != nil {
		return nil, err
	}
	listed := make([]ChangelogFile, len(ordered))
	for n, e := range ordered {
		listed[n] = ChangelogFile{EntryRel(cfg, e.Name), e.Category}
	}
	if !dryRun {
		if err := jsonio.WriteAtomic(path, []byte(newText)); err != nil {
			return nil, err
		}
		for _, f := range found {
			if err := os.Remove(f.path); err != nil {
				return nil, err
			}
		}
	}
	return &ChangelogRun{Changelog: cfg.ChangelogPath, DryRun: dryRun, Entries: listed, Text: newText}, nil
}

// ChangelogImport splits the Unreleased section into one entry file per
// bullet, and leaves the section empty. A bullet that ends with the id of an
// item, in parentheses, is named for it, once; every other bullet is
// `entry-NNN` in body order. Every problem (a bullet outside a configured
// category, prose, an entry file that already exists) is collected and refuses
// the whole import before anything is written. A write that fails removes the
// files it made. With dryRun it writes nothing.
func ChangelogImport(st *store.State, dryRun bool) (*ChangelogRun, error) {
	cfg, err := changelogConfig(st)
	if err != nil {
		return nil, err
	}
	path, text, err := readChangelog(st)
	if err != nil {
		return nil, err
	}
	body, firstLine, err := unreleased(st, text)
	if err != nil {
		return nil, err
	}
	entries, found := changelog.SplitUnreleased(body, cfg.ChangelogCategories, firstLine)
	var problems []string
	for _, line := range found {
		problems = append(problems, cfg.ChangelogPath+":"+line)
	}
	stems, err := entryStems(st)
	if err != nil {
		return nil, err
	}
	taken := map[string]bool{}
	for _, stem := range stems {
		taken[pytext.Casefold(stem)] = true
	}
	canonical := map[string]string{}
	for n := range st.Index.Items {
		canonical[pytext.Casefold(st.Index.Items[n].ID)] = st.Index.Items[n].ID
	}
	type plan struct {
		name  string
		entry changelog.Entry
	}
	used := map[string]bool{} // every stem chosen in this run, folded: no two bullets share a file
	number := 0
	var planned []plan
	for _, entry := range entries {
		name := ""
		if entry.Name != "" {
			name = canonical[pytext.Casefold(entry.Name)]
		}
		if name != "" && used[pytext.Casefold(name)] {
			name = ""
		}
		if name != "" {
			if taken[pytext.Casefold(name)] {
				problems = append(problems, EntryRel(cfg, name)+" already exists; import would overwrite it")
			}
		} else {
			// An `entry-NNN` that is an item id belongs to that item, so it is never a fallback.
			for {
				number++
				name = fmt.Sprintf("entry-%03d", number)
				fold := pytext.Casefold(name)
				if _, isItem := canonical[fold]; !taken[fold] && !used[fold] && !isItem {
					break
				}
			}
		}
		used[pytext.Casefold(name)] = true
		planned = append(planned, plan{name, entry})
	}
	if len(problems) > 0 {
		return nil, stateErr("changelog_import", "%s. Nothing was written.", strings.Join(problems, "; "))
	}
	if len(planned) == 0 {
		return &ChangelogRun{Changelog: cfg.ChangelogPath, DryRun: dryRun, Text: text}, nil
	}
	newText, err := changelog.ReplaceUnreleased(text, cfg.ChangelogUnreleasedHeading, "")
	if err != nil {
		return nil, err
	}
	listed := make([]ChangelogFile, len(planned))
	for n, p := range planned {
		listed[n] = ChangelogFile{EntryRel(cfg, p.name), p.entry.Category}
	}
	if !dryRun {
		var made []string
		fail := func(err error) (*ChangelogRun, error) {
			for _, target := range made {
				os.Remove(target)
			}
			return nil, err
		}
		for _, p := range planned {
			target := entryPath(st, p.name)
			if err := jsonio.WriteAtomic(target, []byte(changelog.FormatEntry(p.entry.Category, p.entry.Text))); err != nil {
				return fail(err)
			}
			made = append(made, target)
		}
		if err := jsonio.WriteAtomic(path, []byte(newText)); err != nil {
			return fail(err)
		}
	}
	return &ChangelogRun{Changelog: cfg.ChangelogPath, DryRun: dryRun, Entries: listed, Text: newText}, nil
}

// ChangelogMissingEntries is the stderr lines for the items that have no entry
// file, when changelog_path and changelog_require_entry are both set.
func ChangelogMissingEntries(st *store.State, itemIDs []string) []string {
	cfg := st.Config
	if cfg.ChangelogPath == "" || !cfg.ChangelogRequireEntry {
		return nil
	}
	var lines []string
	for _, id := range itemIDs {
		if isFile(entryPath(st, id)) {
			continue
		}
		category := ""
		if len(cfg.ChangelogCategories) > 0 {
			category = " --category NAME"
		}
		lines = append(lines, fmt.Sprintf("slicer: %s has no changelog entry %s; write it with `slicer changelog add %s%s --text TEXT`",
			id, EntryRel(cfg, id), id, category))
	}
	return lines
}

// GitignoreLines returns the lines init writes to .slicer/.gitignore, in
// order: files slicer makes that git must not track.
func GitignoreLines() []string { return slices.Clone(gitignoreLines) }

// MissingGitignoreLines returns the GitignoreLines that .slicer/.gitignore
// does not list, in order. A missing file lists none. A line counts only
// whole, at Python's str.splitlines boundaries.
// When commitRender is given and false, render/ is wanted too.
func MissingGitignoreLines(root string, commitRender ...bool) ([]string, error) {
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
	wanted := slices.Clone(gitignoreLines)
	if len(commitRender) > 0 && !commitRender[0] {
		wanted = append(wanted, "render/")
	}
	for _, name := range wanted {
		if !slices.Contains(have, name) {
			missing = append(missing, name)
		}
	}
	return missing, nil
}
