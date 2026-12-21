package verify

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/graph"
	"github.com/squalor-xyz/slicer-go/internal/ids"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/queries"
	"github.com/squalor-xyz/slicer-go/internal/store"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
)

// The catalog record statuses, Python's CATALOG_ACTIVE and CATALOG_RETIRED.
const (
	catalogActive  = "active"
	catalogRetired = "retired"
)

// rolesName is the relay-roles matrix under .slicer/, Python's
// store.ROLES_NAME.
const rolesName = "relay-roles.json"

// Python's default limits for vcs.subjects, vcs.adding_commits and
// vcs.tips_outside.
const (
	subjectLimit = 2000
	addingLimit  = 2000
	tipLimit     = 1000
)

// Finding is one verify line: level "error", "warn" or "info", the item it
// is about ("" for the project) and the message.
type Finding struct{ Level, Item, Message string }

// ToDict returns {level, item, message}, in Python's order.
func (f Finding) ToDict() jsonio.Object {
	return jsonio.Object{
		{Key: "level", Value: jsonio.String(f.Level)},
		{Key: "item", Value: jsonio.String(f.Item)},
		{Key: "message", Value: jsonio.String(f.Message)},
	}
}

// Report is what a verify pass found, how many items it checked and whether
// git history was read.
type Report struct {
	Findings []Finding
	Checked  int
	Git      bool
}

// Problems returns the error-level findings: those make `slicer verify`
// exit 1.
func (r *Report) Problems() []Finding {
	var out []Finding
	for _, f := range r.Findings {
		if f.Level == "error" {
			out = append(out, f)
		}
	}
	return out
}

// ToDict returns {checked, git, errors, findings}, in Python's order.
func (r *Report) ToDict() jsonio.Object {
	findings := jsonio.Array{}
	for _, f := range r.Findings {
		findings = append(findings, f.ToDict())
	}
	return jsonio.Object{
		{Key: "checked", Value: jsonio.Int(r.Checked)},
		{Key: "git", Value: jsonio.Bool(r.Git)},
		{Key: "errors", Value: jsonio.Int(len(r.Problems()))},
		{Key: "findings", Value: findings},
	}
}

func (r *Report) add(level, item, format string, args ...any) {
	r.Findings = append(r.Findings, Finding{level, item, fmt.Sprintf(format, args...)})
}

// LandedReport answers "is this item's done state reachable from Ref?".
// Reason is the stable word an agent branches on (not_done,
// working_tree_only, other_branch), empty when the item landed. Commit is
// the commit that put the done slice file in place, when one is known.
type LandedReport struct {
	ID, Ref, RefCommit string
	Landed             bool
	Reason, Message    string
	Commit             string
}

// ToDict returns {id, ref, ref_commit, landed, reason, message, commit}, in
// Python's order.
func (l *LandedReport) ToDict() jsonio.Object {
	return jsonio.Object{
		{Key: "id", Value: jsonio.String(l.ID)},
		{Key: "ref", Value: jsonio.String(l.Ref)},
		{Key: "ref_commit", Value: jsonio.String(l.RefCommit)},
		{Key: "landed", Value: jsonio.Bool(l.Landed)},
		{Key: "reason", Value: jsonio.String(l.Reason)},
		{Key: "message", Value: jsonio.String(l.Message)},
		{Key: "commit", Value: jsonio.String(l.Commit)},
	}
}

// Offline checks everything that needs no git, as Python verify.offline. It
// reads and never writes. A slice body that cannot be read fails the whole
// pass with the store's error (corrupt).
func Offline(st *store.State) (*Report, error) {
	cfg, index := st.Config, st.Index
	r := &Report{Checked: len(index.Items)}

	if len(index.Items) > 0 && (index.IDPrefix != cfg.IDPrefix || index.IDWidth != cfg.IDWidth) {
		fix := "Restore the config, or start a new project."
		if index.IDWidth == cfg.IDWidth && queries.Casefold(index.IDPrefix) == queries.Casefold(cfg.IDPrefix) {
			fix = fmt.Sprintf("Restore the config, or run `slicer id-prefix %s` to change the case of the prefix in both.", cfg.IDPrefix)
		}
		r.add("error", "", "id scheme in config (%s width %d) does not match the index (%s width %d); "+
			"the index wins, because ids are never reused. %s",
			pytext.Repr(cfg.IDPrefix), cfg.IDWidth, pytext.Repr(index.IDPrefix), index.IDWidth, fix)
	}

	itemIDs := make([]string, len(index.Items))
	for n, it := range index.Items {
		itemIDs[n] = it.ID
	}
	if water := ids.HighWater(itemIDs, index.IDPrefix); index.NextID < water {
		r.add("error", "", "next_id is %d, at or below an id already in use (it should be at least %d); "+
			"the next `add` would reuse an id. Set next_id to %d in index.json.", index.NextID, water, water)
	}

	statuses := map[string]bool{}
	for _, s := range cfg.Statuses {
		statuses[s.Key] = true
	}
	seen, keys := map[string]bool{}, map[string]bool{}
	for n := range index.Items {
		it := &index.Items[n]
		if seen[it.ID] {
			r.add("error", it.ID, "duplicate id in the index")
		}
		seen[it.ID] = true
		if it.Key != "" {
			if keys[it.Key] {
				r.add("error", it.ID, "duplicate filing key %s", pytext.Repr(it.Key))
			}
			keys[it.Key] = true
		}
		if !ids.IsValid(it.ID) {
			// An error, not a warning: nothing can promote, move or retire
			// this item. Everything below needs the id as a path.
			r.add("error", it.ID, "id cannot be used as a filename; it must start with a letter or digit "+
				"and contain only letters, digits, '.', '-' and '_'. An id is never "+
				"renamed, so the fix is `slicer remove --purge` and add it again")
			continue
		}
		if !statuses[it.Status] {
			r.add("error", it.ID, "unknown status %s", pytext.Repr(it.Status))
		}
		path := st.FindSliceFile(it.ID)
		if it.HasSlice && path == "" {
			r.add("error", it.ID, "marked as having a slice, but no file exists")
		}
		if !it.HasSlice && path != "" {
			r.add("error", it.ID, "has a slice file on disk but is not marked as having a slice")
		}
		if path != "" {
			want, err := st.SlicePath(it.ID)
			if err != nil {
				return nil, err
			}
			if path != want {
				old, now := relative(st, path), relative(st, want)
				r.add("error", it.ID, "slice file is in the wrong folder for status %s: %s belongs at %s; "+
					"move it with git mv %s %s (or move the file by hand outside git)",
					pytext.Repr(it.Status), old, now, old, now)
			}
		}
		sl, ok, err := st.Slices.Get(it.ID)
		if err != nil {
			return nil, err
		}
		if ok && cfg.Boundary != "" && sl.Boundary == "" {
			r.add("warn", it.ID, "no %s boundary; scope is unbounded", cfg.Boundary)
		}
	}

	for n := range index.Items {
		it := &index.Items[n]
		if it.DiscoveredFrom != "" && index.Get(it.DiscoveredFrom) == nil {
			r.add("error", it.ID, "discovered_from unknown id %s", it.DiscoveredFrom)
		}
		if it.Parent != "" {
			parent := index.Get(it.Parent)
			switch {
			case it.Parent == it.ID:
				r.add("error", it.ID, "parent is itself")
			case parent == nil:
				r.add("error", it.ID, "parent unknown id %s", it.Parent)
			case parent.Parent != "":
				r.add("error", it.ID, "parent %s has a parent (%s); a sliver cannot have slivers", parent.ID, parent.Parent)
			}
		}
		for _, cited := range it.Cites {
			if index.Catalog.Get(cited) == nil {
				r.add("error", it.ID, "cites unknown id %s", cited)
			}
		}
	}

	for _, pair := range graph.Dangling(index) {
		r.add("error", pair[0], "depends on unknown id %s", pair[1])
	}
	if cfg.RetiredStatus != "" && !cfg.SatisfyingStatuses()[cfg.RetiredStatus] {
		// A retired or done dependent will not be started, so an edge onto a
		// retired item is history. Live work is still an error.
		settled := cfg.FinishedStatuses()
		for _, it := range index.Items {
			if settled[it.Status] {
				continue
			}
			for _, dep := range it.DependsOn {
				if other := index.Get(dep); other != nil && other.Status == cfg.RetiredStatus {
					r.add("error", it.ID, "depends on %s, which is retired and can never be done -- this item "+
						"can never be started; drop the dependency or restore %s", dep, dep)
				}
			}
		}
	}
	for _, cycle := range graph.Cycles(index) {
		r.add("error", cycle[0], "dependency cycle: %s", strings.Join(cycle, " -> "))
	}

	loaded, err := st.Slices.Keys()
	if err != nil {
		return nil, err
	}
	var rowless []string
	for _, id := range loaded {
		if !seen[id] {
			rowless = append(rowless, id)
		}
	}
	slices.Sort(rowless)
	for _, id := range rowless {
		r.add("error", id, "slice file has no index row")
	}

	files := st.SliceFiles()
	contained, err := files.Keys()
	if err != nil {
		return nil, err
	}
	slices.Sort(contained)
	for _, id := range contained {
		path, _, err := files.Get(id)
		if err != nil {
			return nil, err
		}
		if stem(path) != id {
			r.add("error", id, "slice file %s contains id %s; the name and the id disagree",
				filepath.Base(path), pytext.Repr(id))
		}
	}

	if index.Split() {
		// A save deletes only the item files the index named, so one it never
		// named stays on disk until someone removes it.
		files, err := st.ItemFileIDs()
		if err != nil {
			return nil, err
		}
		for _, id := range files {
			if !seen[id] {
				r.add("error", id, "item file has no index row")
			}
		}
	}

	r.Findings = append(r.Findings, catalogFindings(index)...)
	r.Findings = append(r.Findings, undeclaredPassFindings(st)...)
	r.Findings = append(r.Findings, waveFindings(st)...)
	return r, nil
}

// undeclaredPassFindings warns once per undeclared release target that holds
// an item neither done nor retired. A key holding only finished items is
// history, not a queue the owner must order.
func undeclaredPassFindings(st *store.State) []Finding {
	finished := st.Config.FinishedStatuses()
	var live []*model.Item
	for n := range st.Index.Items {
		if !finished[st.Index.Items[n].Status] {
			live = append(live, &st.Index.Items[n])
		}
	}
	declared := map[string]bool{}
	for _, p := range st.Index.Passes {
		declared[p.Key] = true
	}
	var keys []string
	for _, it := range live {
		if it.PassKey != "" && !declared[it.PassKey] && !slices.Contains(keys, it.PassKey) {
			keys = append(keys, it.PassKey)
		}
	}
	var out []Finding
	for _, key := range keys {
		count := 0
		for _, it := range live {
			if it.PassKey == key {
				count++
			}
		}
		out = append(out, Finding{"warn", "", fmt.Sprintf(
			"release target %s is not declared, and %d item(s) not done or retired sit in it; "+
				"the queue orders its items by score among other undeclared release targets; declare it with "+
				"`slicer prose add-pass %s --after <release target>`.", key, count, key)})
	}
	return out
}

// waveFindings warns about an item planned in an earlier wave than a
// dependency it waits on in the same release target, and about a wave on a
// live item with no release target, which nothing groups by.
func waveFindings(st *store.State) []Finding {
	var out []Finding
	for _, c := range graph.WaveConflicts(st.Index, st.Config) {
		out = append(out, Finding{"warn", c.ID, fmt.Sprintf(
			"planned in wave %d but depends on %s, planned in wave %d of the same release target; "+
				"`plan-parallel` lists it under wave_conflicts. Move one of them with `slicer set <id> --wave N`.",
			c.Wave, c.DependsOn, c.DependsWave)})
	}
	finished := st.Config.FinishedStatuses()
	for _, it := range st.Index.Items {
		if it.Wave != nil && it.PassKey == "" && !finished[it.Status] {
			out = append(out, Finding{"warn", it.ID, fmt.Sprintf(
				"has wave %d but no release target, so no listing groups it by wave; "+
					"set one with `slicer set %s --release-target <key>`.", *it.Wave, it.ID)})
		}
	}
	return out
}

// catalogFindings checks catalog ids, successors and retire reasons.
// Citations are checked with the items.
func catalogFindings(index *model.Index) []Finding {
	catalog := &index.Catalog
	var out []Finding
	add := func(item, format string, args ...any) {
		out = append(out, Finding{"error", item, fmt.Sprintf(format, args...)})
	}
	if queries.Casefold(catalog.IDPrefix) == queries.Casefold(index.IDPrefix) {
		add("", "catalog id prefix %s matches the item prefix %s; catalog ids would collide with item ids",
			pytext.Repr(catalog.IDPrefix), pytext.Repr(index.IDPrefix))
	}
	itemIDs := map[string]string{}
	for _, it := range index.Items {
		// Python's dict comprehension: the last item with a folded id wins.
		itemIDs[queries.Casefold(it.ID)] = it.ID
	}
	var foldOrder []string
	folded := map[string][]string{}
	for _, rec := range catalog.Records {
		key := queries.Casefold(rec.ID)
		if _, ok := folded[key]; !ok {
			foldOrder = append(foldOrder, key)
		}
		folded[key] = append(folded[key], rec.ID)
		if clash, ok := itemIDs[key]; ok {
			add(rec.ID, "catalog id collides with item %s", clash)
		}
		if rec.Successor != "" {
			other := catalog.Get(rec.Successor)
			switch {
			case other == nil:
				add(rec.ID, "successor unknown id %s", rec.Successor)
			case other.Kind != rec.Kind:
				add(rec.ID, "successor %s is a %s; a successor has to be a %s", other.ID, other.Kind, rec.Kind)
			}
		}
		if rec.Status == catalogRetired && pytext.Strip(rec.Reason) == "" {
			add(rec.ID, "retired catalog record has a blank reason")
		}
		if rec.Status == catalogActive && pytext.Strip(rec.Reason) != "" {
			add(rec.ID, "active catalog record has a retire reason")
		}
	}
	for _, key := range foldOrder {
		same := folded[key]
		if len(same) < 2 {
			continue
		}
		distinct := map[string]bool{}
		for _, id := range same {
			distinct[id] = true
		}
		if len(distinct) == 1 {
			add(same[0], "duplicate catalog id")
		} else {
			add(same[0], "catalog ids %s differ only in case", strings.Join(same, " and "))
		}
	}
	for _, cycle := range SuccessorCycles(catalog.Records) {
		add(cycle[0], "successor cycle: %s", strings.Join(cycle, " -> "))
	}
	recordIDs := make([]string, len(catalog.Records))
	for n, rec := range catalog.Records {
		recordIDs[n] = rec.ID
	}
	if water := ids.HighWater(recordIDs, catalog.IDPrefix); catalog.NextID < water {
		add("", "catalog next_id is %d, at or below an id already in use (it should be at least %d); "+
			"the next catalog add would reuse an id", catalog.NextID, water)
	}
	return out
}

// SuccessorCycles returns the stored successor loops, as Python's
// model.successor_cycles: each cycle repeats its first id at the end.
func SuccessorCycles(records []model.CatalogRecord) [][]string {
	var order []string
	byID := map[string]string{}
	for _, rec := range records {
		if _, ok := byID[rec.ID]; !ok {
			order = append(order, rec.ID)
		}
		byID[rec.ID] = rec.Successor
	}
	var found [][]string
	seen := map[string]bool{}
	for _, start := range order {
		if seen[start] {
			continue
		}
		var path []string
		pos := map[string]int{}
		for node := start; node != "" && !seen[node]; node = byID[node] {
			if at, ok := pos[node]; ok {
				found = append(found, append(slices.Clone(path[at:]), node))
				break
			}
			pos[node] = len(path)
			path = append(path, node)
		}
		for _, node := range path {
			seen[node] = true
		}
	}
	return found
}

// stem is Python's Path.stem: the file name without its final suffix.
func stem(path string) string {
	name := filepath.Base(path)
	if i := strings.LastIndex(name, "."); i > 0 && i < len(name)-1 {
		return name[:i]
	}
	return name
}

// relative is path relative to the project root, with forward slashes.
func relative(st *store.State, path string) string {
	rel, err := filepath.Rel(st.Root, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}

// AgainstGit compares each done item with the commit subjects of every ref,
// as Python verify.against_git. In a checkout with sibling worktrees it first
// warns about each merge driver this clone lacks, unless render_driver_check
// is off. With git_check off it reads no history. Outside a repository, or
// with no commits, it says so in one info line.
func AgainstGit(st *store.State) *Report {
	cfg := st.Config
	r := &Report{Checked: len(st.Index.Items)}
	if cfg.RenderDriverCheck && vcs.IsRepo(st.Root) && len(vcs.SiblingWorktrees(st.Root)) > 0 {
		if !vcs.RenderDriverConfigured(st.Root) {
			r.add("warn", "", "render merge driver not configured in this clone; run `slicer setup-git` so "+
				"merges keep render/ instead of writing conflict markers")
		}
		if !vcs.IndexDriverConfigured(st.Root) {
			r.add("warn", "", "index merge driver not configured in this clone; run `slicer setup-git` so "+
				"a merge that conflicts only on the id counter keeps the larger one")
		}
		// Test the file, not the matrix: loading a malformed one would be an error.
		if _, err := os.Stat(filepath.Join(st.Dir(), rolesName)); err == nil &&
			!vcs.RelayRolesDriverConfigured(st.Root) {
			r.add("warn", "", "relay-roles merge driver not configured in this clone; run `slicer setup-git` so "+
				"merges keep both sides' rows and rules with fresh ids instead of writing conflict "+
				"markers into relay-roles.json")
		}
		if !vcs.ItemDriverConfigured(st.Root) {
			r.add("warn", "", "item merge driver not configured in this clone; run `slicer setup-git` so "+
				"edits to different fields of one item merge instead of conflicting in .slicer/items/")
		}
		if !vcs.SliceDriverConfigured(st.Root) {
			r.add("warn", "", "slice merge driver not configured in this clone; run `slicer setup-git` so "+
				"edits to different sections of one slice merge instead of conflicting in "+
				".slicer/slices/")
		}
	}
	if !cfg.GitCheck {
		return r
	}
	subjects := vcs.Subjects(st.Root, subjectLimit)
	r.Git = len(subjects) > 0
	if !r.Git {
		r.add("info", "", "not a git repository, or no history; git checks skipped")
		return r
	}
	// Only "done but never committed" is reported: "open but a commit
	// mentions it" fires on every commit named after a slice before it is done.
	for _, it := range st.Index.Items {
		if it.Status != cfg.DoneStatus {
			continue
		}
		if !slices.ContainsFunc(subjects, func(s string) bool { return mentions(s, it.ID) }) {
			r.add("warn", it.ID, "recorded done, but no commit subject mentions it")
		}
	}
	return r
}

// mentions reports whether Python's re.search(rf"\b{re.escape(id)}\b", s)
// matches: id occurs in s with a word boundary before and after it. A word
// character is Python's for str patterns: a letter, a number or '_'.
func mentions(s, id string) bool {
	if id == "" {
		return false
	}
	first, _ := utf8.DecodeRuneInString(id)
	last, _ := utf8.DecodeLastRuneInString(id)
	for from := 0; from <= len(s); {
		at := strings.Index(s[from:], id)
		if at < 0 {
			return false
		}
		at += from
		before, after := rune(-1), rune(-1)
		if at > 0 {
			before, _ = utf8.DecodeLastRuneInString(s[:at])
		}
		if end := at + len(id); end < len(s) {
			after, _ = utf8.DecodeRuneInString(s[end:])
		}
		if isWord(before) != isWord(first) && isWord(last) != isWord(after) {
			return true
		}
		_, size := utf8.DecodeRuneInString(s[at:])
		from = at + size
	}
	return false
}

func isWord(r rune) bool {
	return r >= 0 && (r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r))
}

// IndexAt returns the index as commit recorded it, or nil when that commit
// has no index. A split index comes back with its items as bare ids; ItemAt
// reads one row. An index that cannot be read is code corrupt (a newer
// schema stays schema_too_new), so the caller decides whether it is fatal.
func IndexAt(st *store.State, commit string) (*model.Index, error) {
	text, ok, err := vcs.ShowFile(st.Root, commit, relative(st, filepath.Join(st.Dir(), store.IndexName)))
	if err != nil || !ok {
		return nil, err
	}
	v, err := jsonio.Decode([]byte(text))
	var ix *model.Index
	if err == nil {
		ix, err = model.IndexFromDict(v)
	}
	if err != nil {
		var se *serr.SlicerError
		if errors.As(err, &se) && se.Code == "schema_too_new" {
			return nil, err
		}
		return nil, &serr.SlicerError{Code: "corrupt", Message: fmt.Sprintf(
			"the index at %s cannot be read (%s); check that commit with `git show`", short(commit), err)}
	}
	return ix, nil
}

// ItemAt returns the item id as the index at commit holds it, or nil when that
// index names no such item. A split index names its items by id, so the row is
// read from its own file at commit, and no other row is read.
func ItemAt(st *store.State, commit string, ix *model.Index, id string) (*model.Item, error) {
	if ix == nil {
		return nil, nil
	}
	item := ix.Get(id)
	if item == nil || !ix.Split() {
		return item, nil
	}
	return rowAt(st, commit, id)
}

// rowAt reads the item file of id at commit, one git show of that commit.
func rowAt(st *store.State, commit, id string) (*model.Item, error) {
	path, err := store.ItemPath(st.Root, id)
	if err != nil {
		return nil, err
	}
	text, ok, err := vcs.ShowFile(st.Root, commit, relative(st, path))
	if err != nil {
		return nil, err
	}
	var item *model.Item
	if ok {
		var v jsonio.Value
		if v, err = jsonio.Decode([]byte(text)); err == nil {
			item, err = model.ItemFromDict(v)
		}
	}
	if !ok || err != nil || item.ID != id {
		return nil, &serr.SlicerError{Code: "corrupt", Message: fmt.Sprintf(
			"the item %s at %s cannot be read; check that commit with `git show`", id, short(commit))}
	}
	return item, nil
}

// InheritedIDs returns the ids in the index at the merge base of this
// checkout (at oursHead, "" when it has none) and the checkout at sibling,
// as Python verify.inherited_ids. It is empty when the base cannot be found
// or read, so every id counts as new; the callers decide what a clash means.
func InheritedIDs(st *store.State, oursHead, sibling string) map[string]bool {
	out := map[string]bool{}
	theirsHead, ok := vcs.Resolve(sibling, "HEAD")
	if oursHead == "" || !ok {
		return out
	}
	base, found, err := vcs.MergeBase(st.Root, oursHead, theirsHead)
	if err != nil || !found {
		return out
	}
	ix, err := IndexAt(st, base)
	if err != nil || ix == nil {
		return out
	}
	for _, it := range ix.Items {
		out[it.ID] = true
	}
	return out
}

func short(commit string) string { return commit[:min(12, len(commit))] }

// Landed reports whether id is done in the tree ref points at and committed
// there, as Python verify.landed. It reads only: ref's own index and done
// slice file decide, read from the commit, so the working tree and unmerged
// branches cannot satisfy it. When the item has not landed, Reason says why:
// other_branch when the tip of a branch, remote branch or tag outside ref's
// history has it done now; not_done when ref's index says done but its slice
// file is missing there; working_tree_only when only the working tree has it
// done; else not_done. An unusable id (bad_id), a project outside git
// (not_git), a ref that names no commit (bad_ref) and an id nobody knows
// (no_such_item) are errors.
func Landed(st *store.State, id, ref string) (*LandedReport, error) {
	if err := ids.RequireValid(id); err != nil {
		return nil, err
	}
	root := st.Root
	if !vcs.IsRepo(root) {
		return nil, &serr.SlicerError{Code: "not_git", Message: fmt.Sprintf(
			"%s is not inside a git repository; `--landed` reads commits and has nothing to read", root)}
	}
	commit, ok := vcs.Resolve(root, ref)
	if !ok {
		return nil, &serr.SlicerError{Code: "bad_ref", Message: fmt.Sprintf(
			"%s does not name a commit; pass a branch, tag or commit with `--on`", pytext.Repr(ref))}
	}
	thereIndex, err := IndexAt(st, commit)
	if err != nil {
		return nil, err
	}
	here := st.Index.Get(id)
	there, err := ItemAt(st, commit, thereIndex, id)
	if err != nil {
		return nil, err
	}
	done := st.Config.DoneStatus
	slicePath := relative(st, filepath.Join(st.DoneDir(), id+".json"))
	report := func(landed bool, reason, message, introduced string) *LandedReport {
		return &LandedReport{ID: id, Ref: ref, RefCommit: commit, Landed: landed, Reason: reason,
			Message: message, Commit: introduced}
	}

	if there != nil && there.Status == done {
		if !there.HasSlice {
			return report(true, "", fmt.Sprintf("%s is done in the index at %s (%s)", id, ref, short(commit)), ""), nil
		}
		_, found, err := vcs.ShowFile(root, commit, slicePath)
		if err != nil {
			return nil, err
		}
		if found {
			introduced := ""
			if added := vcs.AddingCommits(root, commit, slicePath, addingLimit); len(added) > 0 {
				introduced = added[0]
			}
			return report(true, "", fmt.Sprintf("%s is done and committed on %s (%s)", id, ref, short(commit)),
				introduced), nil
		}
	}
	elsewhere, err := doneOnAnotherTip(st, id, slicePath, commit)
	if err != nil {
		return nil, err
	}
	if elsewhere {
		return report(false, "other_branch", fmt.Sprintf(
			"%s is done on another branch, not on %s; merge that branch into %s and check again", id, ref, ref), ""), nil
	}
	if there != nil && there.Status == done {
		return report(false, "not_done", fmt.Sprintf(
			"%s is not done: the index at %s says done but its slice file is missing from the done folder there; "+
				"run `slicer verify` and fix the folder", id, ref), ""), nil
	}
	if here != nil && here.Status == done {
		return report(false, "working_tree_only", fmt.Sprintf(
			"%s is done only in the working tree; commit it, and merge it into %s if that is another branch", id, ref), ""), nil
	}
	known := here
	if known == nil {
		known = there
	}
	if known == nil {
		return nil, &serr.SlicerError{Code: "no_such_item", Message: fmt.Sprintf(
			"no such item: %s; run `slicer list` for the ids in this project", id)}
	}
	return report(false, "not_done", fmt.Sprintf("%s is not done (status %s)", id, known.Status), ""), nil
}

// doneOnAnotherTip reports whether a branch, remote branch or tag outside
// commit's history has id done: that tip's own index decides, and for an
// item with a slice its done slice file too. A tip whose index, or the row of
// id in it, cannot be read is no evidence either way and is skipped.
func doneOnAnotherTip(st *store.State, id, slicePath, commit string) (bool, error) {
	tips, err := vcs.TipsOutside(st.Root, commit, tipLimit)
	if err != nil {
		return false, err
	}
	for _, tip := range tips {
		seen, err := IndexAt(st, tip)
		if err != nil || seen == nil {
			continue
		}
		recorded, err := ItemAt(st, tip, seen, id)
		if err != nil || recorded == nil || recorded.Status != st.Config.DoneStatus {
			continue
		}
		if !recorded.HasSlice {
			return true, nil
		}
		_, found, err := vcs.ShowFile(st.Root, tip, slicePath)
		if err != nil {
			return false, err
		}
		if found {
			return true, nil
		}
	}
	return false, nil
}
