package cli

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/squalor-xyz/slicer-go/internal/config"
	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/graph"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/queries"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// The read commands of Python cli_queue.py (list, find, deps, show), with
// sections (cli_prose.py) and log (cli_report.py). None takes the project
// lock or writes.
func init() {
	handlers["list"] = Handler{Run: runList}
	handlers["find"] = Handler{Run: runFind}
	handlers["deps"] = Handler{Run: runDeps}
	handlers["show"] = Handler{Run: runShow}
	handlers["sections"] = Handler{Run: runSections}
	handlers["log"] = Handler{Run: runLog}
}

// ljust pads s with spaces to w code points, as Python's {s:<w} does.
func ljust(s string, w int) string {
	if n := utf8.RuneCountInString(s); n < w {
		return s + strings.Repeat(" ", w-n)
	}
	return s
}

// valueText is an unchecked field (size) as Python formats it: a string as
// it is, nothing as "", a number in decimal, anything else as compact JSON.
func valueText(v jsonio.Value) string {
	switch x := v.(type) {
	case nil:
		return ""
	case jsonio.String:
		return string(x)
	case jsonio.Int:
		return strconv.Itoa(int(x))
	}
	b, err := jsonio.EncodeCompact(v)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(string(b), "\n")
}

// rowWidths are the column widths of the shared queue table; pass and wave
// are 0 when the table has no such column.
type rowWidths struct{ claim, status, pass, wave int }

// tableWidths sizes the columns for items (Python _claim_width,
// _status_width, _pass_width and _wave_width). The target column appears
// only when the roadmap names a release target, the wave column only when
// some item has a planned wave.
func tableWidths(st *store.State, items []*model.Item, elsewhere map[string][]queries.Sibling) rowWidths {
	cfg := st.Config
	w := rowWidths{claim: len("CLAIM"), status: 7}
	for _, it := range items {
		w.claim = max(w.claim, utf8.RuneCountInString(queries.ClaimCell(cfg, it, elsewhere[it.ID])))
		label := cfg.StatusLabel(queries.DisplayedStatus(cfg, it, elsewhere[it.ID]))
		w.status = max(w.status, utf8.RuneCountInString(label))
	}
	if slices.ContainsFunc(st.Index.PassKeys(), func(k string) bool { return k != "" }) {
		w.pass = len("TARGET")
		for _, it := range items {
			w.pass = max(w.pass, utf8.RuneCountInString(dashed(it.PassKey)))
		}
	}
	if slices.ContainsFunc(st.Index.Items, func(it model.Item) bool { return it.Wave != nil }) {
		w.wave = len("WAVE")
		for _, it := range items {
			w.wave = max(w.wave, len(waveText(it)))
		}
	}
	return w
}

func dashed(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func waveText(it *model.Item) string {
	if it.Wave == nil {
		return "-"
	}
	return strconv.Itoa(*it.Wave)
}

// tableHeader is the queue table's header line.
func tableHeader(w rowWidths) string {
	passHead := ""
	if w.pass > 0 {
		passHead = ljust("TARGET", w.pass) + " "
	}
	if w.wave > 0 {
		passHead += ljust("WAVE", w.wave) + " "
	}
	return fmt.Sprintf("%3s  %s %s %s %s%s %s %s %s TITLE", "#", ljust("ID", 5), ljust("STATUS", w.status),
		ljust("CLAIM", w.claim), passHead, ljust("SIZE", 4), ljust("EFFORT", 6), ljust("SCORE", 5), ljust("QUADRANT", 9))
}

// itemRows are the queue table rows list, find and deps share (Python
// _item_rows): `!` after the number marks an item that waits on an unmet
// dependency or an open sliver, and `^` an effective score lifted by a
// dependent.
func itemRows(st *store.State, items []*model.Item, elsewhere map[string][]queries.Sibling, w rowWidths) []string {
	cfg := st.Config
	eff := graph.EffectiveScores(st.Index)
	rows := []string{}
	for n, it := range items {
		score := strconv.Itoa(eff[it.ID])
		if eff[it.ID] > it.Score() {
			score += "^"
		}
		effort := "-"
		if it.Effort != nil {
			effort = strconv.Itoa(*it.Effort)
		}
		passCell := ""
		if w.pass > 0 {
			passCell = ljust(dashed(it.PassKey), w.pass) + " "
		}
		if w.wave > 0 {
			passCell += ljust(waveText(it), w.wave) + " "
		}
		mark := " "
		if len(graph.Pending(st.Index, it, cfg)) > 0 {
			mark = "!"
		}
		label := cfg.StatusLabel(queries.DisplayedStatus(cfg, it, elsewhere[it.ID]))
		rows = append(rows, fmt.Sprintf("%3d%s %s %s %s %s%s %s %s %s %s", n+1, mark, ljust(it.ID, 5),
			ljust(label, w.status), ljust(queries.ClaimCell(cfg, it, elsewhere[it.ID]), w.claim), passCell,
			ljust(valueText(it.Size), 4), ljust(effort, 6), ljust(score, 5), ljust(it.Quadrant(), 9), it.DisplayTitle()))
	}
	return rows
}

// blockedLegend says what `!` means, naming each marked item with what it
// still waits on, or nothing when no row carries it.
func blockedLegend(st *store.State, items []*model.Item) []string {
	var waits []string
	for _, it := range items {
		if pending := graph.Pending(st.Index, it, st.Config); len(pending) > 0 {
			waits = append(waits, it.ID+" ("+strings.Join(pending, ", ")+")")
		}
	}
	if len(waits) == 0 {
		return nil
	}
	return []string{"! waits on a dependency not yet met: " + strings.Join(waits, ", ")}
}

func siblingsValue(rows []queries.Sibling) jsonio.Array {
	out := jsonio.Array{}
	for _, s := range rows {
		out = append(out, jsonio.Object{{Key: "worktree", Value: jsonio.String(s.Worktree)},
			{Key: "owner", Value: jsonio.String(s.Owner)}, {Key: "status", Value: jsonio.String(s.Status)}})
	}
	return out
}

// siblingOnlyLines is the "Only in a sibling" block, or nothing.
func siblingOnlyLines(rows []queries.SiblingOnly) []string {
	if len(rows) == 0 {
		return nil
	}
	idW, treeW := 0, 0
	for _, r := range rows {
		idW = max(idW, utf8.RuneCountInString(r.ID))
		treeW = max(treeW, utf8.RuneCountInString(r.Worktree))
	}
	lines := []string{"Only in a sibling"}
	for _, r := range rows {
		lines = append(lines, "  "+ljust(r.ID, idW)+"  "+ljust(r.Worktree, treeW)+"  "+r.Title)
	}
	return lines
}

// listStatusView is the status set --in-work or --review keeps, or nil for
// the default view.
func listStatusView(a *Args, cfg *config.Config) (map[string]bool, error) {
	var chosen []string
	for _, f := range []struct {
		flag string
		on   bool
	}{
		{"--in-work", a.Bool("in_work")}, {"--review", a.Bool("review")},
		{"--status", len(a.Strings("status")) > 0}, {"--all", a.Bool("all")},
	} {
		if f.on {
			chosen = append(chosen, f.flag)
		}
	}
	if (a.Bool("in_work") || a.Bool("review")) && len(chosen) > 1 {
		return nil, usageError(strings.Join(chosen, " and ") + " cannot be combined")
	}
	if a.Bool("in_work") {
		wanted := cfg.InWork()
		if len(wanted) == 0 {
			return nil, usageError("this project has no in-work status; set started_status or reviewing_status")
		}
		return wanted, nil
	}
	if a.Bool("review") {
		if cfg.ReviewStatus == "" {
			return nil, usageError("this project has no review status; set review_status before using --review")
		}
		return map[string]bool{cfg.ReviewStatus: true}, nil
	}
	return nil, nil
}

var asciiDigits = regexp.MustCompile(`^[0-9]+$`)

// filterWave checks --wave as Python ops.valid_wave does and returns the
// wave to keep; ok is false for a wave too large to plan, which no item has.
func filterWave(value string) (wave int, ok bool, err error) {
	if value == "" {
		return 0, false, usageError("--wave needs an integer >= 1 to filter by")
	}
	if !asciiDigits.MatchString(value) {
		return 0, false, usageError("wave must be an integer >= 1, not " + pytext.Repr(value) + "; '' clears it")
	}
	n, convErr := strconv.Atoi(value)
	if convErr != nil {
		return 0, false, nil
	}
	if n < 1 {
		return 0, false, usageError(fmt.Sprintf("wave must be an integer >= 1, not %d; '' clears it", n))
	}
	return n, true, nil
}

func anyShared(a, b []string) bool {
	return slices.ContainsFunc(a, func(s string) bool { return slices.Contains(b, s) })
}

// runList is Python cmd_list: the filtered queue in priority order (or by
// --sort), with the blocked legend, the hidden count and sibling-only rows.
func runList(ctx *Context) (int, error) {
	a := ctx.Args
	if a.Bool("recursive") {
		return 0, notImplemented("`slicer list -r`")
	}
	if a.Bool("envelope") && !a.Bool("json") {
		return 0, usageError("--envelope requires --json; use list --json --envelope")
	}
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	cfg, ix := st.Config, st.Index
	view, err := listStatusView(a, cfg)
	if err != nil {
		return 0, err
	}
	statuses := a.Strings("status")
	if a.Bool("all") && len(statuses) > 0 {
		return 0, usageError("--all and --status cannot be combined; --status already chooses which statuses to show")
	}
	for _, dest := range []string{"discovered_from", "parent"} {
		if a.Has(dest) {
			if _, err := queries.Require(ix, a.String(dest)); err != nil {
				return 0, err
			}
		}
	}
	keep := func(items []*model.Item, ok func(*model.Item) bool) []*model.Item {
		var out []*model.Item
		for _, it := range items {
			if ok(it) {
				out = append(out, it)
			}
		}
		return out
	}
	items := make([]*model.Item, 0, len(ix.Items))
	for n := range ix.Items {
		items = append(items, &ix.Items[n])
	}
	if a.Has("discovered_from") {
		items = keep(items, func(it *model.Item) bool { return it.DiscoveredFrom == a.String("discovered_from") })
	}
	if a.Has("parent") {
		items = keep(items, func(it *model.Item) bool { return it.Parent == a.String("parent") })
	}
	if trees := a.Strings("tree"); len(trees) > 0 {
		items = keep(items, func(it *model.Item) bool { return anyShared(trees, it.Trees) })
	}
	if key := a.String("pass_key"); key != "" {
		items = keep(items, func(it *model.Item) bool { return it.PassKey == key })
	}
	if a.Has("wave") {
		wave, ok, err := filterWave(a.String("wave"))
		if err != nil {
			return 0, err
		}
		items = keep(items, func(it *model.Item) bool { return ok && it.Wave != nil && *it.Wave == wave })
	}
	if flags := a.Strings("flag"); len(flags) > 0 {
		items = keep(items, func(it *model.Item) bool { return anyShared(flags, it.Flags) })
	}
	if a.Bool("held") {
		items = keep(items, func(it *model.Item) bool { return len(queries.HeldFlags(cfg, it)) > 0 })
	}
	elsewhere, onlySibling := queries.SiblingWork(st)
	shown := func(it *model.Item, wanted func(string) bool) bool {
		return wanted(it.Status) || wanted(queries.DisplayedStatus(cfg, it, elsewhere[it.ID]))
	}
	hiddenCount := 0
	switch {
	case view != nil:
		items = keep(items, func(it *model.Item) bool { return shown(it, func(s string) bool { return view[s] }) })
	case len(statuses) > 0:
		items = keep(items, func(it *model.Item) bool {
			return shown(it, func(s string) bool { return slices.Contains(statuses, s) })
		})
	case !a.Bool("all"):
		hidden := func(it *model.Item) bool {
			return it.Status == cfg.DoneStatus || (cfg.RetiredStatus != "" && it.Status == cfg.RetiredStatus)
		}
		for _, it := range items {
			if hidden(it) {
				hiddenCount++
			}
		}
		items = keep(items, func(it *model.Item) bool { return !hidden(it) })
	}
	switch a.String("sort") {
	case "score":
		eff := graph.EffectiveScores(ix)
		items = slices.Clone(items)
		slices.SortStableFunc(items, func(x, y *model.Item) int { return eff[y.ID] - eff[x.ID] })
	case "effort":
		items = slices.Clone(items)
		slices.SortStableFunc(items, model.CompareEffort)
	default:
		items = queries.RankedOrder(ix, cfg, items, true, true)
	}
	w := tableWidths(st, items, elsewhere)
	lines := append([]string{tableHeader(w)}, itemRows(st, items, elsewhere, w)...)
	if len(items) == 0 {
		lines = []string{"no matching items"}
	}
	lines = append(lines, blockedLegend(st, items)...)
	if hiddenCount > 0 {
		noun := "items"
		if hiddenCount == 1 {
			noun = "item"
		}
		lines = append(lines, fmt.Sprintf("%d %s hidden (done or retired); use --all to show them", hiddenCount, noun))
	}
	lines = append(lines, siblingOnlyLines(onlySibling)...)
	rows := jsonio.Array{}
	for _, it := range items {
		ready, err := queries.ReadyState(st, it)
		if err != nil {
			return 0, err
		}
		reason, err := queries.ReadyReason(st, it)
		if err != nil {
			return 0, err
		}
		rows = append(rows, append(it.ToDict(),
			jsonio.Member{Key: "ready", Value: readyValue(ready)},
			jsonio.Member{Key: "ready_reason", Value: jsonio.String(reason)},
			jsonio.Member{Key: "in_work_elsewhere", Value: siblingsValue(elsewhere[it.ID])}))
	}
	text := strings.Join(lines, "\n")
	if a.Bool("envelope") {
		only := jsonio.Array{}
		for _, r := range onlySibling {
			only = append(only, r.ToDict())
		}
		return emit(ctx, jsonio.Object{{Key: "items", Value: rows}, {Key: "only_in_sibling", Value: only}}, text,
			"items", "only_in_sibling")
	}
	return emit(ctx, rows, text)
}

// runFind is Python cmd_find: items with a field holding the pattern, or
// with a title equal to --title-exact.
func runFind(ctx *Context) (int, error) {
	a := ctx.Args
	if a.Has("title_exact") {
		if a.Has("pattern") || a.Has("fields") {
			return 0, usageError("--title-exact cannot be combined with a PATTERN or --in; use one search mode")
		}
		st, err := store.Load(a.String("root"))
		if err != nil {
			return 0, err
		}
		return emitFind(ctx, st, queries.TitleExact(st.Index, a.String("title_exact")))
	}
	if !a.Has("pattern") {
		return 0, usageError("find needs a PATTERN or --title-exact TITLE")
	}
	needle := pytext.Strip(a.String("pattern"))
	if needle == "" {
		return 0, usageError("find needs a nonempty pattern")
	}
	fields := queries.FindFields
	if a.Has("fields") {
		fields = nil
		var unknown []string
		for _, f := range strings.Split(a.String("fields"), ",") {
			if f = pytext.Strip(f); f == "" {
				continue
			}
			fields = append(fields, f)
			if !slices.Contains(queries.FindFields, f) {
				unknown = append(unknown, f)
			}
		}
		if len(unknown) > 0 || len(fields) == 0 {
			named := strings.Join(unknown, ", ")
			if named == "" {
				named = "(none given)"
			}
			return 0, usageError(fmt.Sprintf("unknown --in field(s): %s; choose from %s", named,
				strings.Join(queries.FindFields, ", ")))
		}
	}
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	hits, err := queries.Find(st, fields, needle)
	if err != nil {
		return 0, err
	}
	return emitFind(ctx, st, hits)
}

// emitFind prints the find result every search mode shares.
func emitFind(ctx *Context, st *store.State, hits []queries.FindHit) (int, error) {
	a := ctx.Args
	payload := jsonio.Array{}
	items := []*model.Item{}
	for _, h := range hits {
		match := jsonio.Object{{Key: "field", Value: jsonio.String(h.Field)}, {Key: "snippet", Value: jsonio.String(h.Snippet)}}
		if a.Bool("json") && a.Bool("lean") {
			payload = append(payload, jsonio.Object{
				{Key: "id", Value: jsonio.String(h.Item.ID)}, {Key: "title", Value: jsonio.String(h.Item.Title)},
				{Key: "status", Value: jsonio.String(h.Item.Status)}, {Key: "has_slice", Value: jsonio.Bool(h.Item.HasSlice)},
				{Key: "match", Value: match}})
		} else {
			payload = append(payload, append(h.Item.ToDict(), jsonio.Member{Key: "match", Value: match}))
		}
		items = append(items, h.Item)
	}
	if a.Bool("json") {
		return emit(ctx, payload, "")
	}
	elsewhere := inWorkElsewhere(st)
	var lines []string
	for n, row := range itemRows(st, items, elsewhere, tableWidths(st, items, elsewhere)) {
		lines = append(lines, row+"\n      matched in "+hits[n].Field+": "+hits[n].Snippet)
	}
	lines = append(lines, blockedLegend(st, items)...)
	text := strings.Join(lines, "\n")
	if text == "" {
		text = "no matching items"
	}
	return emit(ctx, payload, text)
}

// runDeps is Python cmd_deps: shared paths under --overlap, the mermaid
// graph, one item's dependencies, or the unblocked open items by score.
func runDeps(ctx *Context) (int, error) {
	a := ctx.Args
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	ix, cfg := st.Index, st.Config
	if a.Has("overlap") {
		return depsOverlap(ctx, st)
	}
	id, hasID := a.String("id"), a.Has("id")
	var it *model.Item
	if hasID {
		if it, err = queries.Require(ix, id); err != nil {
			return 0, err
		}
	}
	if a.String("format") == "mermaid" {
		var focus *string
		if hasID {
			focus = &id
		}
		diagram := graph.Mermaid(ix, focus)
		return emit(ctx, jsonio.Object{{Key: "format", Value: jsonio.String("mermaid")},
			{Key: "graph", Value: jsonio.String(diagram)}}, diagram)
	}
	if hasID {
		blocked := graph.Pending(ix, it, cfg)
		dependents := graph.Dependents(ix)[id]
		payload := jsonio.Object{
			{Key: "id", Value: jsonio.String(id)}, {Key: "waits_on", Value: stringArray(it.DependsOn)},
			{Key: "blocked_by", Value: stringArray(blocked)}, {Key: "dependents", Value: stringArray(dependents)},
		}
		var waits []string
		for _, d := range it.DependsOn {
			if slices.Contains(blocked, d) {
				d += " (blocked)"
			}
			waits = append(waits, d)
		}
		lines := []string{id + "  " + it.DisplayTitle(),
			"waits on         " + dashed(strings.Join(waits, ", ")),
			"depended on by   " + dashed(strings.Join(dependents, ", "))}
		if held := graph.OpenSlivers(ix, it, cfg.SettledStatuses()); len(held) > 0 {
			lines = append(lines, "held by slivers  "+strings.Join(held, ", "))
		}
		return emit(ctx, payload, strings.Join(lines, "\n"))
	}
	eff := graph.EffectiveScores(ix)
	var unblocked []*model.Item
	for n := range ix.Items {
		if it := &ix.Items[n]; it.Status == cfg.OpenStatus && len(graph.Pending(ix, it, cfg)) == 0 {
			unblocked = append(unblocked, it)
		}
	}
	slices.SortStableFunc(unblocked, func(x, y *model.Item) int { return eff[y.ID] - eff[x.ID] })
	payload := jsonio.Array{}
	for _, it := range unblocked {
		payload = append(payload, it.ToDict())
	}
	if a.Bool("json") {
		return emit(ctx, payload, "")
	}
	elsewhere := inWorkElsewhere(st)
	text := strings.Join(itemRows(st, unblocked, elsewhere, tableWidths(st, unblocked, elsewhere)), "\n")
	if text == "" {
		text = "nothing unblocked"
	}
	return emit(ctx, payload, text)
}

// depsOverlap prints the paths each pair of the named items shares.
func depsOverlap(ctx *Context, st *store.State) (int, error) {
	a := ctx.Args
	ids := a.Strings("overlap")
	if len(ids) < 2 {
		return 0, usageError("deps --overlap needs at least two item ids")
	}
	if a.Has("id") || a.Has("format") {
		return 0, usageError("deps --overlap cannot be combined with ID or --format")
	}
	pairs, err := queries.PathOverlap(st, ids)
	if err != nil {
		return 0, err
	}
	warning, err := queries.FilesSectionWarning(st)
	if err != nil {
		return 0, err
	}
	if warning != "" {
		fmt.Fprintf(ctx.Stderr, "slicer: warning: %s\n", warning)
	}
	rows := jsonio.Array{}
	var lines []string
	for _, p := range pairs {
		rows = append(rows, p.ToDict())
		lines = append(lines, p.A+" "+p.B+"  "+dashed(strings.Join(p.Shared, ", ")))
	}
	return emit(ctx, jsonio.Object{{Key: "overlap", Value: rows}}, strings.Join(lines, "\n"))
}

// requireItem is the item with id, or code no_such_item; a catalog record's
// id gets a hint to `slicer catalog show` (Python _item_lookup).
func requireItem(ix *model.Index, id string) (*model.Item, error) {
	it, err := queries.Require(ix, id)
	if err == nil {
		return it, nil
	}
	if r := ix.Catalog.Get(id); r != nil {
		return nil, &serr.SlicerError{Code: "no_such_item", Message: fmt.Sprintf(
			"no such item: %s is a %s catalog record, not a roadmap item; run `slicer catalog show %s`", id, r.Kind, id)}
	}
	return nil, err
}

// noteFields are the projected notes the section views add under
// --notes-kind, with the slice's own notes.
func noteFields(payload jsonio.Object, it *model.Item, sl *model.Slice) jsonio.Object {
	records := jsonio.Array{}
	for _, n := range it.NoteRecords {
		records = append(records, n.ToDict())
	}
	return append(payload, jsonio.Member{Key: "notes", Value: stringArray(it.Notes())},
		jsonio.Member{Key: "note_records", Value: records},
		jsonio.Member{Key: "slice_notes", Value: stringArray(sl.Notes)})
}

// runShow is Python cmd_show: named sections (with --context, the item's
// title, dependencies and boundary), or the rendered slice with its slivers,
// spec gaps and readiness.
func runShow(ctx *Context) (int, error) {
	a := ctx.Args
	if n, ok := a.Int("notes_budget"); ok && n < 0 {
		return 0, usageError("--notes-budget must be a nonnegative integer")
	}
	if a.Has("min_trust") || a.Has("notes_budget") {
		return 0, notImplemented("note packs (--min-trust, --notes-budget)")
	}
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	id := a.String("id")
	stored, err := requireItem(st.Index, id)
	if err != nil {
		return 0, err
	}
	loaded, found, err := st.Slices.Get(id)
	if err != nil {
		return 0, err
	}
	if !found {
		loaded = nil
	}
	it, sl := noteProjection(a, stored, loaded)
	if names := a.Strings("section"); len(names) > 0 {
		return showSections(ctx, it, sl, names)
	}
	if a.Bool("context") {
		return 0, usageError("--context requires at least one --section; pass --section NAME, for example " +
			"--section Implement. `slicer sections` lists the names")
	}
	return showItem(ctx, st, it, sl)
}

// showSections prints the --section views.
func showSections(ctx *Context, it *model.Item, sl *model.Slice, names []string) (int, error) {
	a := ctx.Args
	if sl == nil {
		return 0, &serr.SlicerError{Code: "no_slice",
			Message: fmt.Sprintf("%s has no slice; run `slicer promote %s` first", it.ID, it.ID)}
	}
	selected, err := sectionsNamed(sl, names)
	if err != nil {
		return 0, err
	}
	if a.Bool("context") && len(names) == 1 {
		// --context keeps every repeat of the one heading.
		selected = nil
		for n := range sl.Sections {
			if sl.Sections[n].Heading == names[0] {
				selected = append(selected, &sl.Sections[n])
			}
		}
	}
	sections := jsonio.Array{}
	for _, s := range selected {
		sections = append(sections, s.ToDict())
	}
	withNotes := func(payload jsonio.Object) jsonio.Object {
		if a.Has("notes_kind") {
			return noteFields(payload, it, sl)
		}
		return payload
	}
	switch {
	case a.Bool("context"):
		payload := withNotes(jsonio.Object{
			{Key: "id", Value: jsonio.String(it.ID)}, {Key: "title", Value: jsonio.String(it.Title)},
			{Key: "depends_on", Value: stringArray(it.DependsOn)}, {Key: "boundary", Value: jsonio.String(sl.Boundary)},
			{Key: "sections", Value: sections},
		})
		depends := strings.Join(it.DependsOn, ", ")
		if depends == "" {
			depends = "(none)"
		}
		boundary := sl.Boundary
		if boundary == "" {
			boundary = "(none)"
		}
		lines := []string{it.ID + "  " + it.Title, "depends    " + depends, "boundary   " + boundary}
		for _, s := range selected {
			lines = append(lines, "", "## "+s.Heading, s.Body)
		}
		return emit(ctx, payload, strings.Join(lines, "\n"))
	case len(names) == 1:
		s := selected[0]
		payload := withNotes(jsonio.Object{{Key: "id", Value: jsonio.String(it.ID)},
			{Key: "section", Value: jsonio.String(s.Heading)}, {Key: "body", Value: jsonio.String(s.Body)}})
		return emit(ctx, payload, s.Body)
	}
	var blocks []string
	for _, s := range selected {
		blocks = append(blocks, "## "+s.Heading+"\n"+s.Body)
	}
	payload := withNotes(jsonio.Object{{Key: "id", Value: jsonio.String(it.ID)}, {Key: "sections", Value: sections}})
	return emit(ctx, payload, strings.Join(blocks, "\n\n"))
}

// readyLine is the line show adds saying why an item with a slice or a
// readiness record is or is not ready.
func readyLine(reason string, it *model.Item) []string {
	switch reason {
	case "no_slice":
		return nil
	case "not_checked":
		return []string{"Ready: false (no spec check recorded; `slicer ready " + it.ID + " --by NAME` records one)"}
	case "checked":
		return []string{"Ready: true (" + it.Readiness.By + ", " + it.Readiness.At + ")"}
	}
	why := "the slice file is missing"
	if reason == "spec_changed" {
		why = "the spec changed since the check"
	}
	return []string{"Ready: stale (" + it.Readiness.By + ", " + it.Readiness.At + "; " + why + ")"}
}

// showItem prints the whole item: its rendered slice, or its header and the
// promote hint when it has none.
func showItem(ctx *Context, st *store.State, it *model.Item, sl *model.Slice) (int, error) {
	ix := st.Index
	citations := render.Citations(ix, it)
	header := render.HeaderLines(ix, it)
	slivers := jsonio.Array{}
	var sliverLines []string
	if kids := queries.SliversOf(ix, it.ID); len(kids) > 0 {
		sliverLines = append(sliverLines, "Slivers:")
		for _, k := range kids {
			slivers = append(slivers, jsonio.Object{{Key: "id", Value: jsonio.String(k.ID)},
				{Key: "status", Value: jsonio.String(k.Status)}, {Key: "title", Value: jsonio.String(k.Title)}})
			sliverLines = append(sliverLines, "  "+k.ID+"  "+k.Status+"  "+k.DisplayTitle())
		}
	}
	var lines []string
	var gap jsonio.Object
	if sl == nil {
		lines = append([]string{it.ID + "  " + it.DisplayTitle()}, it.RenderedNotes()...)
		if header != "" {
			lines = append(lines, header)
		}
		lines = append(lines, "(no slice yet; run `slicer promote "+it.ID+"`)")
	} else {
		template, err := render.Template(st, "slice.md")
		if err != nil {
			return 0, err
		}
		text, err := render.RenderSlice(sl, template, it.RenderedNotes(), header)
		if err != nil {
			return 0, err
		}
		lines = []string{string(text)}
		empty, placeholders, err := queries.LiveSpecGaps(st, it)
		if err != nil {
			return 0, err
		}
		missing := slices.Clone(empty)
		for _, h := range placeholders {
			if !slices.Contains(empty, h) {
				missing = append(missing, h)
			}
		}
		if len(missing) > 0 {
			gap = jsonio.Object{{Key: "unspecified", Value: stringArray(missing)}}
			what, edits := specGapWords(it.ID, missing, placeholders)
			sliverLines = append(sliverLines, it.ID+" is unspecified: "+what+"; fill with "+edits)
		}
	}
	ready, err := queries.ReadyState(st, it)
	if err != nil {
		return 0, err
	}
	reason, err := queries.ReadyReason(st, it)
	if err != nil {
		return 0, err
	}
	paths, err := queries.ItemFilePaths(st, it.ID)
	if err != nil {
		return 0, err
	}
	payload := append(it.ToDict(), jsonio.Member{Key: "ready", Value: readyValue(ready)},
		jsonio.Member{Key: "ready_reason", Value: jsonio.String(reason)})
	payload = append(payload, gap...)
	if sl != nil {
		payload = append(payload, jsonio.Member{Key: "slice", Value: sl.ToDict()})
	}
	payload = append(payload, jsonio.Member{Key: "paths", Value: stringArray(paths)},
		jsonio.Member{Key: "citations", Value: citations}, jsonio.Member{Key: "slivers", Value: slivers})
	lines = append(append(lines, sliverLines...), readyLine(reason, it)...)
	return emit(ctx, payload, strings.Join(lines, "\n"))
}

// runSections prints the configured section names, marking the required
// ones. It reads the config alone.
func runSections(ctx *Context) (int, error) {
	root, err := store.Discover(ctx.Args.String("root"))
	if err != nil {
		return 0, err
	}
	cfg, err := config.Load(filepath.Join(root, store.DirName, store.ConfigName))
	if err != nil {
		return 0, err
	}
	var lines []string
	for _, name := range cfg.Sections {
		if slices.Contains(cfg.RequiredSections, name) {
			name += "  required"
		}
		lines = append(lines, name)
	}
	payload := jsonio.Object{{Key: "sections", Value: stringArray(cfg.Sections)},
		{Key: "required", Value: stringArray(cfg.RequiredSections)}}
	return emit(ctx, payload, strings.Join(lines, "\n"))
}

// isoTimestamps match the ISO 8601 forms Python's datetime.fromisoformat
// reads with a time zone, extended then basic: a date, one separator, a time
// to the hour, minute, second or fraction, and Z or a numeric offset.
var isoTimestamps = []*regexp.Regexp{
	regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2}).(\d{2})(?::(\d{2})(?::(\d{2})(?:[.,](\d+))?)?)?` + isoOffset),
	regexp.MustCompile(`^(\d{4})(\d{2})(\d{2}).(\d{2})(?:(\d{2})(?:(\d{2})(?:[.,](\d+))?)?)?` + isoOffset),
}

const isoOffset = `(Z|[+-]\d{2}(?::?\d{2}(?::?\d{2}(?:\.\d{1,6})?)?)?)$`

// logTimestamp parses an ISO 8601 timestamp with a time zone into an
// instant; anything else is code, naming where it came from.
func logTimestamp(value, where, code string) (time.Time, error) {
	bad := &serr.SlicerError{Code: code, Message: fmt.Sprintf("%s: invalid timestamp %s; use an ISO8601 timestamp with "+
		"a timezone, for example 2026-10-05T12:00:00Z.", where, pytext.Repr(value))}
	var m []string
	for _, re := range isoTimestamps {
		if m = re.FindStringSubmatch(value); m != nil {
			break
		}
	}
	if m == nil {
		return time.Time{}, bad
	}
	num := func(s string) int { n, _ := strconv.Atoi(s); return n }
	nanos := 0
	if frac := m[7]; frac != "" {
		frac = (frac + "000000000")[:9]
		nanos = num(frac)
		nanos -= nanos % 1000 // Python keeps microseconds
	}
	offset := 0
	if tz := m[8]; tz != "Z" {
		digits := strings.ReplaceAll(tz[1:], ":", "")
		secs := num(digits[:2]) * 3600
		if len(digits) >= 4 {
			secs += num(digits[2:4]) * 60
		}
		if len(digits) >= 6 {
			secs += num(digits[4:6])
		}
		if secs >= 24*3600 {
			return time.Time{}, bad
		}
		if tz[0] == '-' {
			secs = -secs
		}
		offset = secs
	}
	year, month, day := num(m[1]), num(m[2]), num(m[3])
	hour, minute, second := num(m[4]), num(m[5]), num(m[6])
	if month < 1 || month > 12 || day < 1 || hour > 23 || minute > 59 || second > 59 || year < 1 {
		return time.Time{}, bad
	}
	t := time.Date(year, time.Month(month), day, hour, minute, second, nanos, time.FixedZone("", offset))
	if t.Day() != day {
		return time.Time{}, bad
	}
	return t.UTC(), nil
}

// runLog is Python cmd_log: history newest first, filtered by item, action,
// actor and time window, at most --limit entries.
func runLog(ctx *Context) (int, error) {
	a := ctx.Args
	var since, until *time.Time
	for _, w := range []struct {
		dest, flag string
		into       **time.Time
	}{{"since", "--since", &since}, {"until", "--until", &until}} {
		if a.Has(w.dest) {
			t, err := logTimestamp(a.String(w.dest), w.flag, "usage")
			if err != nil {
				return 0, err
			}
			*w.into = &t
		}
	}
	if since != nil && until != nil && since.After(*until) {
		return 0, usageError("--since must be earlier than or equal to --until.")
	}
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	history, err := st.History()
	if err != nil {
		return 0, err
	}
	keep := func(ok func(model.LogEntry) (bool, error)) error {
		var out []model.LogEntry
		for _, e := range history {
			kept, err := ok(e)
			if err != nil {
				return err
			}
			if kept {
				out = append(out, e)
			}
		}
		history = out
		return nil
	}
	items, actions, actors := a.Strings("item"), a.Strings("action"), a.Strings("by")
	if len(items) > 0 {
		keep(func(e model.LogEntry) (bool, error) { return slices.Contains(items, e.Item), nil })
	}
	if len(actions) > 0 {
		keep(func(e model.LogEntry) (bool, error) { return slices.Contains(actions, e.Action), nil })
	}
	if len(actors) > 0 {
		keep(func(e model.LogEntry) (bool, error) { return slices.Contains(actors, e.By), nil })
	}
	if since != nil || until != nil {
		logPath := filepath.Join(st.Dir(), store.LogName)
		err := keep(func(e model.LogEntry) (bool, error) {
			at, err := logTimestamp(e.When, logPath+": item "+e.Item, "corrupt")
			if err != nil {
				return false, err
			}
			return (since == nil || !since.After(at)) && (until == nil || at.Before(*until)), nil
		})
		if err != nil {
			return 0, err
		}
	}
	entries := model.NewestFirst(history)
	limit, ok := a.Int("limit")
	if !ok {
		limit = 20
	}
	// Python's entries[:limit]: a negative limit drops that many from the end.
	if limit < 0 {
		limit = max(0, len(entries)+limit)
	}
	entries = entries[:min(limit, len(entries))]
	filters := append(append(slices.Clone(items), actions...), actors...)
	if a.Has("since") {
		filters = append(filters, "since "+a.String("since"))
	}
	if a.Has("until") {
		filters = append(filters, "until "+a.String("until"))
	}
	payload := jsonio.Array{}
	var lines []string
	for n := range entries {
		payload = append(payload, entries[n].ToDict())
		lines = append(lines, entries[n].Text())
	}
	text := strings.Join(lines, "\n")
	if text == "" {
		text = "no history yet"
		if len(filters) > 0 {
			text = "no history for " + strings.Join(filters, " ")
		}
	}
	return emit(ctx, payload, text)
}
