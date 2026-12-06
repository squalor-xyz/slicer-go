package cli

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/config"
	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/graph"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/queries"
	"github.com/squalor-xyz/slicer-go/internal/store"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
)

// `slicer next` reads without the project lock. Its one write, --start,
// takes the lock and renders like a wrapped command. Python's next is not
// wrapped, so runNext makes its own --strict check, in Python's order
// (OwnFlagChecks).
func init() {
	handlers["next"] = Handler{Run: runNext, Locks: func(a *Args) bool { return a.Bool("start") }, Mutating: true,
		OwnFlagChecks: true, HealsOnLock: true}
}

func notImplemented(what string) error {
	return &serr.SlicerError{Code: "not_implemented", Message: "slicer-go does not implement " + what + " yet"}
}

// runNext is Python cli_queue.cmd_next: the flag checks, then one pickup,
// a batch, or the null item with what was skipped (exit 2).
func runNext(ctx *Context) (int, error) {
	a := ctx.Args
	if a.Bool("recursive") {
		return 0, notImplemented("`slicer next -r`")
	}
	if n, ok := a.Int("notes_budget"); ok && n < 0 {
		return 0, usageError("--notes-budget must be a nonnegative integer")
	}
	packing := a.Has("min_trust") || a.Has("notes_budget")
	ready := a.Bool("ready")
	_, batch := a.Int("batch")
	switch {
	case packing && !ready:
		return 0, usageError("--min-trust and --notes-budget on next require --ready")
	case ready && a.Bool("show"):
		return 0, usageError("--ready and --show are separate output profiles; pass only one")
	case a.Has("notes_kind") && !ready:
		return 0, usageError("--notes-kind on next requires --ready")
	case len(a.Strings("section")) > 0 && !ready:
		return 0, usageError("--section on next requires --ready")
	case a.Has("owner") && !a.Bool("start"):
		return 0, usageError("--owner on next requires --start")
	case batch && (a.Bool("show") || a.Has("n")):
		return 0, usageError("--batch cannot be combined with --show or -n")
	case batch && a.Has("status"):
		return 0, usageError("--batch cannot be combined with --status")
	case a.Bool("disjoint") && !batch:
		return 0, usageError("--disjoint on next requires --batch")
	case a.Has("start_to") && !(a.Bool("start") && a.Has("status")):
		return 0, usageError("--start-to on next requires --start and --status")
	case a.Bool("render") && !a.Bool("start"):
		return 0, usageError("--render on next requires --start")
	case a.Bool("strict") && !a.Bool("render"):
		return 0, usageError("--strict has no effect without --render")
	case a.Has("start_to"):
		return 0, notImplemented("`slicer next --start-to`")
	case packing:
		return 0, notImplemented("note packs (--min-trust, --notes-budget)")
	case a.Bool("show"):
		return 0, notImplemented("`slicer next --show`")
	}
	return selectNext(ctx)
}

// selectNext loads the project and answers the pickup (Python _select_next
// without the claim).
func selectNext(ctx *Context) (int, error) {
	a := ctx.Args
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	cfg := st.Config
	status, hasStatus := a.String("status"), a.Has("status")
	review := cfg.ReviewStatus != "" && hasStatus && status == cfg.ReviewStatus
	var queue *string
	if hasStatus && !review {
		queue = &status
		if err := queries.CustomQueue(cfg, status); err != nil {
			return 0, err
		}
	}
	o := queries.Options{
		Elsewhere: inWorkElsewhere(st), Review: review, Queue: queue, Owner: a.String("owner"),
		Flags: a.Strings("flag"), NoFlags: a.Strings("no_flag"), PreferReady: a.Bool("ready"),
	}
	if a.Has("tree") {
		tree := a.String("tree")
		o.Tree = &tree
	}
	if a.Has("size") {
		size := a.String("size")
		o.Size = &size
	}
	if n, ok := a.Int("max_attempts"); ok {
		o.MaxAttempts = &n
	}
	if k, ok := a.Int("batch"); ok {
		o.Disjoint = a.Bool("disjoint")
		return nextBatch(ctx, st, k, o)
	}
	offset, _ := a.Int("n")
	res, err := queries.NextItem(st, offset, o)
	if err != nil {
		return 0, err
	}
	if res.Item == nil {
		payload := jsonio.Object{{Key: "item", Value: jsonio.Null{}}, {Key: "blocked", Value: blockedValue(res.Blocked)}}
		parts := blockedParts(res.Blocked)
		noteSkips(&payload, &parts, res.Skips, nil)
		empty := "nothing unmarked"
		switch {
		case queue != nil:
			empty = "nothing in " + *queue
		case review:
			empty = "nothing in review"
		}
		text := strings.Join(parts, "\n")
		if len(parts) == 0 {
			text = empty
		}
		if offset > 0 {
			text = fmt.Sprintf("no eligible item at offset %d", offset)
			if len(parts) > 0 {
				text += "\n" + strings.Join(parts, "\n")
			}
		}
		if _, err := emit(ctx, payload, text); err != nil {
			return 0, err
		}
		return serr.Usage, nil
	}
	if err := rejectUnknownSections(a, st, []*model.Item{res.Item}); err != nil {
		return 0, err
	}
	if err := startPicks(ctx, st, []*model.Item{res.Item}); err != nil {
		return 0, err
	}
	var payload jsonio.Object
	var lines []string
	if a.Bool("ready") {
		if payload, lines, err = readyEntry(a, st, res.Item); err != nil {
			return 0, err
		}
		blocked := blockedValue(res.Blocked)
		payload = append(payload, jsonio.Member{Key: "blocked", Value: blocked})
		lines = appendBlocked(lines, res.Blocked)
	} else if payload, lines, err = nextFields(st, res.Item, a.Bool("path")); err != nil {
		return 0, err
	}
	noteSkips(&payload, &lines, res.Skips, nil)
	return emit(ctx, payload, strings.Join(lines, "\n"))
}

// nextBatch answers `next --batch K` (Python _cmd_next_batch without the
// claim).
func nextBatch(ctx *Context, st *store.State, count int, o queries.Options) (int, error) {
	a := ctx.Args
	res, err := queries.NextBatch(st, count, o)
	if err != nil {
		return 0, err
	}
	if o.Disjoint {
		warning, err := queries.FilesSectionWarning(st)
		if err != nil {
			return 0, err
		}
		if warning != "" {
			fmt.Fprintf(ctx.Stderr, "slicer: warning: %s\n", warning)
		}
	}
	blocked := blockedValue(res.Blocked)
	if len(res.Items) == 0 {
		payload := jsonio.Object{{Key: "items", Value: jsonio.Array{}}, {Key: "blocked", Value: blocked}}
		parts := blockedParts(res.Blocked)
		noteSkips(&payload, &parts, res.Skips, res.UnknownFiles)
		text := strings.Join(parts, "\n")
		if len(parts) == 0 {
			text = "nothing unmarked"
		}
		if _, err := emit(ctx, payload, text); err != nil {
			return 0, err
		}
		return serr.Usage, nil
	}
	if err := rejectUnknownSections(a, st, res.Items); err != nil {
		return 0, err
	}
	if err := startPicks(ctx, st, res.Items); err != nil {
		return 0, err
	}
	entries := jsonio.Array{}
	var lines []string
	for _, it := range res.Items {
		var entry jsonio.Object
		var itemLines []string
		if a.Bool("ready") {
			entry, itemLines, err = readyEntry(a, st, it)
		} else {
			entry, itemLines, err = nextFields(st, it, a.Bool("path"))
		}
		if err != nil {
			return 0, err
		}
		entries = append(entries, entry)
		lines = append(lines, itemLines...)
	}
	payload := jsonio.Object{{Key: "items", Value: entries}, {Key: "blocked", Value: blocked}}
	lines = appendBlocked(lines, res.Blocked)
	noteSkips(&payload, &lines, res.Skips, res.UnknownFiles)
	return emit(ctx, payload, strings.Join(lines, "\n"))
}

// startPicks is next --start: it starts the picked items for --owner, as
// `slicer start` does, before they are printed. Without --start it does
// nothing.
func startPicks(ctx *Context, st *store.State, picks []*model.Item) error {
	if !ctx.Args.Bool("start") {
		return nil
	}
	ids := make([]string, len(picks))
	for n, it := range picks {
		ids[n] = it.ID
	}
	return ctx.Mutate(st, func() error {
		_, err := ops.Start(st, ids, ctx.Args.String("owner"), "")
		return err
	})
}

func blockedValue(blocked []queries.Blocked) jsonio.Array {
	out := jsonio.Array{}
	for _, b := range blocked {
		out = append(out, jsonio.Object{{Key: "id", Value: jsonio.String(b.ID)}, {Key: "waiting_on", Value: stringArray(b.WaitingOn)}})
	}
	return out
}

func blockedParts(blocked []queries.Blocked) []string {
	parts := []string{}
	for _, b := range blocked {
		parts = append(parts, fmt.Sprintf("blocked %s waits on %s", b.ID, strings.Join(b.WaitingOn, ", ")))
	}
	return parts
}

// appendBlocked adds the Blocked block of a pickup, or "Blocked   none".
func appendBlocked(lines []string, blocked []queries.Blocked) []string {
	if len(blocked) == 0 {
		return append(lines, "Blocked   none")
	}
	lines = append(lines, "Blocked")
	for _, b := range blocked {
		lines = append(lines, fmt.Sprintf("  %s waits on %s", b.ID, strings.Join(b.WaitingOn, ", ")))
	}
	return lines
}

func stringArray(ss []string) jsonio.Array {
	out := jsonio.Array{}
	for _, s := range ss {
		out = append(out, jsonio.String(s))
	}
	return out
}

// noteSkips adds why candidates were skipped, each kind only when it has
// rows (Python _note_skips).
func noteSkips(payload *jsonio.Object, lines *[]string, sk queries.Skips, unknownFiles []string) {
	add := func(key string, v jsonio.Value) { *payload = append(*payload, jsonio.Member{Key: key, Value: v}) }
	if len(sk.Held) > 0 {
		rows := jsonio.Array{}
		*lines = append(*lines, "Held")
		for _, h := range sk.Held {
			rows = append(rows, jsonio.Object{{Key: "id", Value: jsonio.String(h.ID)},
				{Key: "title", Value: jsonio.String(h.Title)}, {Key: "flags", Value: stringArray(h.Flags)}})
			*lines = append(*lines, fmt.Sprintf("  %s %s [%s]", h.ID, h.Title, strings.Join(h.Flags, ", ")))
		}
		add("held", rows)
	}
	if len(sk.Capped) > 0 {
		rows := jsonio.Array{}
		for _, c := range sk.Capped {
			rows = append(rows, jsonio.Object{{Key: "id", Value: jsonio.String(c.ID)},
				{Key: "attempts", Value: jsonio.Int(c.Attempts)}, {Key: "max_attempts", Value: jsonio.Int(c.MaxAttempts)}})
			*lines = append(*lines, fmt.Sprintf("skipped %s (attempts %d >= max_attempts %d)", c.ID, c.Attempts, c.MaxAttempts))
		}
		add("capped", rows)
	}
	if len(unknownFiles) > 0 {
		add("unknown_files", stringArray(unknownFiles))
		for _, id := range unknownFiles {
			*lines = append(*lines, fmt.Sprintf("skipped %s (its files section names no path)", id))
		}
	}
	if len(sk.Unspecified) > 0 {
		rows := jsonio.Array{}
		for _, u := range sk.Unspecified {
			rows = append(rows, jsonio.Object{{Key: "id", Value: jsonio.String(u.ID)}, {Key: "missing", Value: stringArray(u.Missing)}})
			what, edits := specGapWords(u.ID, u.Missing, u.Placeholders)
			*lines = append(*lines, fmt.Sprintf("skipped %s: %s. Fill them with %s.", u.ID, what, edits))
		}
		add("unspecified", rows)
	}
	if len(sk.Elsewhere) > 0 {
		rows := jsonio.Array{}
		for _, e := range sk.Elsewhere {
			var trees []string
			for _, s := range e.Siblings {
				rows = append(rows, jsonio.Object{{Key: "id", Value: jsonio.String(e.ID)},
					{Key: "worktree", Value: jsonio.String(s.Worktree)}, {Key: "owner", Value: jsonio.String(s.Owner)},
					{Key: "status", Value: jsonio.String(s.Status)}})
				trees = append(trees, "wt:"+s.Worktree)
			}
			*lines = append(*lines, fmt.Sprintf("skipped %s (in work in %s)", e.ID, strings.Join(trees, ", ")))
		}
		if len(rows) > 0 {
			add("in_work_elsewhere", rows)
		}
	}
	if len(sk.ClaimedElsewhere) > 0 {
		rows := jsonio.Array{}
		for _, c := range sk.ClaimedElsewhere {
			rows = append(rows, jsonio.Object{{Key: "id", Value: jsonio.String(c.ID)}, {Key: "owner", Value: jsonio.String(c.Owner)}})
			*lines = append(*lines, fmt.Sprintf("skipped %s (claimed by %s)", c.ID, c.Owner))
		}
		add("claimed_elsewhere", rows)
	}
}

// specGapWords words a spec gap: what is wrong, and the edit commands that
// fix it (Python cli_common._spec_gap_words).
func specGapWords(id string, missing, placeholders []string) (string, string) {
	var empty, parts, edits []string
	for _, name := range missing {
		if !slices.Contains(placeholders, name) {
			empty = append(empty, name)
		}
		edits = append(edits, fmt.Sprintf("`slicer edit %s --section %s`", id, pytext.ShlexQuote(name)))
	}
	if len(empty) > 0 {
		verb := "are"
		if len(empty) == 1 {
			verb = "is"
		}
		parts = append(parts, strings.Join(empty, " and ")+" "+verb+" empty")
	}
	if len(placeholders) > 0 {
		parts = append(parts, strings.Join(placeholders, " and ")+" names no backticked test")
	}
	return strings.Join(parts, " and "), strings.Join(edits, " and ")
}

// displayTitle is the short title when it is a non-empty string, else the
// title.
func displayTitle(it *model.Item) string {
	if short, ok := it.ShortTitle.(jsonio.String); ok && short != "" {
		return string(short)
	}
	return it.Title
}

func readyValue(v any) jsonio.Value {
	switch x := v.(type) {
	case bool:
		return jsonio.Bool(x)
	case string:
		return jsonio.String(x)
	}
	return jsonio.Null{}
}

func pathValue(path string) jsonio.Value {
	if path == "" {
		return jsonio.Null{}
	}
	return jsonio.String(path)
}

// scoreLines are an item's first two text lines: id and title, then the
// effective score (^ when inherited) and status label.
func scoreLines(cfg *config.Config, it *model.Item, eff int) []string {
	inherited := ""
	if eff > it.Importance*10+it.Urgency {
		inherited = "^"
	}
	return []string{
		it.ID + "  " + displayTitle(it),
		fmt.Sprintf("     score %d%s · %s", eff, inherited, cfg.StatusLabel(it.Status)),
	}
}

// sliceHint points text at `show`; the path line is opt-in.
func sliceHint(lines []string, it *model.Item, path string, showPath bool) []string {
	if path == "" {
		return lines
	}
	lines = append(lines, "     (run `slicer show "+it.ID+"`)")
	if showPath {
		lines = append(lines, "     "+path)
	}
	return lines
}

// nextFields is the plain next object (the item record, path, effective
// score and readiness) and its lines.
func nextFields(st *store.State, it *model.Item, showPath bool) (jsonio.Object, []string, error) {
	eff := graph.EffectiveScores(st.Index)[it.ID]
	path := st.FindSliceFile(it.ID)
	ready, err := queries.ReadyState(st, it)
	if err != nil {
		return nil, nil, err
	}
	reason, err := queries.ReadyReason(st, it)
	if err != nil {
		return nil, nil, err
	}
	payload := append(it.ToDict(),
		jsonio.Member{Key: "path", Value: pathValue(path)},
		jsonio.Member{Key: "effective_score", Value: jsonio.Int(eff)},
		jsonio.Member{Key: "ready", Value: readyValue(ready)},
		jsonio.Member{Key: "ready_reason", Value: jsonio.String(reason)})
	return payload, sliceHint(scoreLines(st.Config, it, eff), it, path, showPath), nil
}

// noteProjection applies --notes-kind to copies of the item and slice, so
// the loaded state stays untouched.
func noteProjection(a *Args, it *model.Item, sl *model.Slice) (*model.Item, *model.Slice) {
	item := *it
	var body *model.Slice
	if sl != nil {
		copied := *sl
		body = &copied
	}
	if !a.Has("notes_kind") {
		return &item, body
	}
	kinds := a.Strings("notes_kind")
	item.NoteRecords = nil
	for _, n := range it.NoteRecords {
		if slices.Contains(kinds, n.Kind) {
			item.NoteRecords = append(item.NoteRecords, n)
		}
	}
	if body != nil && !slices.Contains(kinds, "") {
		body.Notes = []string{}
	}
	return &item, body
}

// readyEntry is one {item, slice?} pickup of --ready and its lines.
func readyEntry(a *Args, st *store.State, it *model.Item) (jsonio.Object, []string, error) {
	eff := graph.EffectiveScores(st.Index)[it.ID]
	path := st.FindSliceFile(it.ID)
	loaded, found, err := st.Slices.Get(it.ID)
	if err != nil {
		return nil, nil, err
	}
	if !found {
		loaded = nil
	}
	item, sl := noteProjection(a, it, loaded)
	ready, err := queries.ReadyState(st, item)
	if err != nil {
		return nil, nil, err
	}
	reason, err := queries.ReadyReason(st, item)
	if err != nil {
		return nil, nil, err
	}
	records := jsonio.Array{}
	for _, n := range item.NoteRecords {
		records = append(records, n.ToDict())
	}
	payload := jsonio.Object{{Key: "item", Value: jsonio.Object{
		{Key: "id", Value: jsonio.String(item.ID)},
		{Key: "title", Value: jsonio.String(item.Title)},
		{Key: "status", Value: jsonio.String(item.Status)},
		{Key: "ready", Value: readyValue(ready)},
		{Key: "ready_reason", Value: jsonio.String(reason)},
		{Key: "depends_on", Value: stringArray(item.DependsOn)},
		{Key: "attempts", Value: jsonio.Int(item.Attempts)},
		{Key: "notes", Value: stringArray(item.Notes())},
		{Key: "note_records", Value: records},
		{Key: "effective_score", Value: jsonio.Int(eff)},
		{Key: "path", Value: pathValue(path)},
	}}}
	lines := sliceHint(scoreLines(st.Config, item, eff), item, path, a.Bool("path"))
	if sl == nil {
		return payload, append(lines, "     (no slice yet; run `slicer promote "+item.ID+"`)"), nil
	}
	if names := a.Strings("section"); len(names) > 0 {
		selected, err := sectionsNamed(sl, names)
		if err != nil {
			return nil, nil, err
		}
		sections := jsonio.Array{}
		for _, s := range selected {
			sections = append(sections, s.ToDict())
		}
		payload = append(payload, jsonio.Member{Key: "slice", Value: jsonio.Object{
			{Key: "boundary", Value: jsonio.String(sl.Boundary)},
			{Key: "notes", Value: stringArray(sl.Notes)},
			{Key: "sections", Value: sections},
		}})
	} else {
		payload = append(payload, jsonio.Member{Key: "slice", Value: sl.ToDict()})
	}
	boundary := strings.Join(pytext.Fields(sl.Boundary), " ")
	if boundary == "" {
		boundary = "(none)"
	}
	var headings []string
	for _, s := range sl.Sections {
		headings = append(headings, s.Heading)
	}
	heads := strings.Join(headings, ", ")
	if heads == "" {
		heads = "(none)"
	}
	return payload, append(lines, "     boundary  "+boundary, "     sections  "+heads), nil
}

// sectionsNamed returns the sections for these headings, in slice order. One
// name returns its first match; several keep every repeat. A heading the
// slice lacks is code no_such_section.
func sectionsNamed(sl *model.Slice, names []string) ([]*model.Section, error) {
	var selected []*model.Section
	if len(names) == 1 {
		if found := sl.Section(names[0]); found != nil {
			selected = append(selected, found)
		}
	} else {
		for n := range sl.Sections {
			if slices.Contains(names, sl.Sections[n].Heading) {
				selected = append(selected, &sl.Sections[n])
			}
		}
	}
	for _, name := range names {
		if sl.Section(name) == nil {
			return nil, &serr.SlicerError{Code: "no_such_section",
				Message: fmt.Sprintf("%s has no section %s", sl.ID, pytext.Repr(name))}
		}
	}
	return selected, nil
}

// rejectUnknownSections checks --section against each picked item's slice
// before anything is printed.
func rejectUnknownSections(a *Args, st *store.State, items []*model.Item) error {
	names := a.Strings("section")
	if !a.Bool("ready") || len(names) == 0 {
		return nil
	}
	for _, it := range items {
		sl, ok, err := st.Slices.Get(it.ID)
		if err != nil {
			return err
		}
		if ok {
			if _, err := sectionsNamed(sl, names); err != nil {
				return err
			}
		}
	}
	return nil
}

// inWorkElsewhere is Python store.in_work_elsewhere: for each item, the
// sibling worktrees' rows this checkout should see, ordered by worktree
// path. Claimed and in-work rows always count; review and done count only
// when this checkout's copy has another status and is not done. It reads
// nothing when the root is not the top of a git worktree, and skips a
// sibling whose index or config does not load.
func inWorkElsewhere(st *store.State) map[string][]queries.Sibling {
	found := map[string][]queries.Sibling{}
	if !vcs.AtWorktreeRoot(st.Root) {
		return found
	}
	local := map[string]*model.Item{}
	for n := range st.Index.Items {
		local[st.Index.Items[n].ID] = &st.Index.Items[n]
	}
	for _, sibling := range vcs.SiblingWorktrees(st.Root) {
		ix, err := store.ReadIndex(sibling)
		if err != nil {
			continue
		}
		cfg, err := config.Load(filepath.Join(sibling, store.DirName, store.ConfigName))
		if err != nil {
			continue
		}
		for n := range ix.Items {
			it := &ix.Items[n]
			if !elsewhereCounts(cfg, it, local[it.ID], st.Config.DoneStatus) {
				continue
			}
			found[it.ID] = append(found[it.ID], queries.Sibling{Worktree: filepath.Base(sibling), Owner: it.ClaimOwner, Status: it.Status})
		}
	}
	return found
}

func elsewhereCounts(cfg *config.Config, it, local *model.Item, localDone string) bool {
	if it.ClaimOwner != "" || cfg.InWork()[it.Status] {
		return true
	}
	if local == nil || local.Status == localDone || local.Status == it.Status {
		return false
	}
	if it.Status == cfg.DoneStatus {
		return true
	}
	return cfg.ReviewStatus != "" && it.Status == cfg.ReviewStatus
}
