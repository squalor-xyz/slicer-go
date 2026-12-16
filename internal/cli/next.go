package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/squalor-xyz/slicer-go/internal/config"
	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/graph"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/queries"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// `slicer next` reads without the project lock. Its one write, --start,
// takes the lock and renders like a wrapped command. Python's next is not
// wrapped, so runNext makes its own --strict check, in Python's order
// (OwnFlagChecks).
func init() {
	handlers["next"] = Handler{Run: runNext, Locks: func(a *Args) bool { return a.Bool("start") }, Mutating: true,
		OwnFlagChecks: true, HealsOnLock: true}
}

// packNow is the clock a note pack judges stale_after against.
var packNow = func() time.Time { return time.Now().UTC() }

// preparePack checks --notes-budget and returns the note pack the call asked
// for with --min-trust or --notes-budget, judged at one time, or nil (Python
// _prepare_note_pack).
func preparePack(a *Args) (*queries.PackOptions, error) {
	budget, bounded := a.Int("notes_budget")
	if bounded && budget < 0 {
		return nil, usageError("--notes-budget must be a nonnegative integer")
	}
	if !bounded && !a.Has("min_trust") {
		return nil, nil
	}
	pack := &queries.PackOptions{Now: packNow(), MinTrust: "unverified"}
	if a.Has("min_trust") {
		pack.MinTrust = a.String("min_trust")
	}
	if bounded {
		pack.Budget = &budget
	}
	if a.Has("notes_kind") {
		pack.Kinds = a.Strings("notes_kind")
	}
	return pack, nil
}

// runNext is Python cli_queue.cmd_next: the flag checks, then one pickup,
// a batch, or the null item with what was skipped (exit 2).
func runNext(ctx *Context) (int, error) {
	a := ctx.Args
	pack, err := preparePack(a)
	if err != nil {
		return 0, err
	}
	ready := a.Bool("ready")
	_, batch := a.Int("batch")
	switch {
	case pack != nil && !ready:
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
	}
	return selectNext(ctx, pack)
}

// selectNext loads the project and answers the pickup, started under --start
// (Python _select_next).
func selectNext(ctx *Context, pack *queries.PackOptions) (int, error) {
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
	if a.Has("start_to") && queue == nil {
		return 0, usageError("--start-to on next requires a custom --status, not the review status")
	}
	var startTo *string
	if a.Has("start_to") {
		to := a.String("start_to")
		startTo = &to
	}
	elsewhere, _ := queries.SiblingWork(st)
	o := queries.Options{
		Elsewhere: elsewhere, Review: review, Queue: queue, Owner: a.String("owner"), StartTo: startTo,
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
		return nextBatch(ctx, st, k, o, pack)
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
	if err := rejectUnknownSections(a, pack, st, []*model.Item{res.Item}); err != nil {
		return 0, err
	}
	if err := startPicks(ctx, st, []*model.Item{res.Item}, o); err != nil {
		return 0, err
	}
	var payload jsonio.Object
	var lines []string
	if a.Bool("ready") {
		if payload, lines, err = readyEntry(a, pack, st, res.Item); err != nil {
			return 0, err
		}
		blocked := blockedValue(res.Blocked)
		payload = append(payload, jsonio.Member{Key: "blocked", Value: blocked})
		lines = appendBlocked(lines, res.Blocked)
	} else if payload, lines, err = nextFields(st, res.Item, a.Bool("path")); err != nil {
		return 0, err
	}
	noteSkips(&payload, &lines, res.Skips, nil)
	if a.Bool("show") {
		if err := showPick(st, res.Item, &payload, &lines); err != nil {
			return 0, err
		}
	}
	return emit(ctx, payload, strings.Join(lines, "\n"))
}

// showPick is next --show: it adds the item's slice to the payload and its
// markdown, without the generated banner, to the text. An item with no slice
// gets a line that names promote.
func showPick(st *store.State, it *model.Item, payload *jsonio.Object, lines *[]string) error {
	sl, found, err := st.Slices.Get(it.ID)
	if err != nil {
		return err
	}
	if !found {
		*lines = append(*lines, "     (no slice yet; run `slicer promote "+it.ID+"`)")
		return nil
	}
	template, err := render.Template(st, "slice.md")
	if err != nil {
		return err
	}
	body, err := render.SliceBody(sl, template, it.RenderedNotes(), "")
	if err != nil {
		return err
	}
	*payload = append(*payload, jsonio.Member{Key: "slice", Value: sl.ToDict()})
	*lines = append(*lines, body)
	return nil
}

// nextBatch answers `next --batch K` (Python _cmd_next_batch without the
// claim).
func nextBatch(ctx *Context, st *store.State, count int, o queries.Options, pack *queries.PackOptions) (int, error) {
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
	if err := rejectUnknownSections(a, pack, st, res.Items); err != nil {
		return 0, err
	}
	if err := startPicks(ctx, st, res.Items, o); err != nil {
		return 0, err
	}
	entries := jsonio.Array{}
	var lines []string
	for _, it := range res.Items {
		var entry jsonio.Object
		var itemLines []string
		if a.Bool("ready") {
			entry, itemLines, err = readyEntry(a, pack, st, it)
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

// errNoChange stops a Mutate whose pickup changed nothing, before the render.
var errNoChange = errors.New("no change")

// startPicks is next --start: before the picked items are printed it starts
// them for --owner, as `slicer start` does, or claims the pick of a custom
// --status queue (ops.ClaimInQueue). When that changes no status and no claim,
// nothing is rendered either. Without --start it does nothing.
func startPicks(ctx *Context, st *store.State, picks []*model.Item, o queries.Options) error {
	if !ctx.Args.Bool("start") {
		return nil
	}
	type mark struct{ status, owner string }
	ids, before := make([]string, len(picks)), make([]mark, len(picks))
	for n, it := range picks {
		ids[n], before[n] = it.ID, mark{it.Status, it.ClaimOwner}
	}
	err := ctx.Mutate(st, func() error {
		var started []*model.Item
		var err error
		if o.Queue != nil {
			var it *model.Item
			it, err = ops.ClaimInQueue(st, ids[0], *o.Queue, o.StartTo, o.Owner)
			started = []*model.Item{it}
		} else {
			started, err = ops.Start(st, ids, o.Owner, "")
		}
		if err != nil {
			return err
		}
		for n, it := range started {
			if before[n] != (mark{it.Status, it.ClaimOwner}) {
				return nil
			}
		}
		return errNoChange
	})
	if errors.Is(err, errNoChange) {
		return nil
	}
	return err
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
		it.ID + "  " + it.DisplayTitle(),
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

// noteProjection applies the note pack, or without one --notes-kind, to
// copies of the item and slice, so the loaded state stays untouched. The
// returned selection is nil without a pack.
func noteProjection(a *Args, pack *queries.PackOptions, it *model.Item, sl *model.Slice) (*model.Item, *model.Slice, *queries.NotePack, error) {
	item := *it
	var body *model.Slice
	if sl != nil {
		copied := *sl
		body = &copied
	}
	if pack != nil {
		var sliceNotes []string
		if body != nil {
			sliceNotes = body.Notes
		}
		selected, err := queries.SelectNotes(it.NoteRecords, sliceNotes, *pack)
		if err != nil {
			return nil, nil, nil, err
		}
		item.NoteRecords = selected.Records
		if body != nil {
			body.Notes = selected.SliceNotes
		}
		return &item, body, &selected, nil
	}
	if !a.Has("notes_kind") {
		return &item, body, nil, nil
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
	return &item, body, nil, nil
}

// packLines are a note pack's text lines (Python _pack_text): the selected
// notes when notes is set, then the manifest. They are nil without a pack.
func packLines(packed *queries.NotePack, notes bool) []string {
	if packed == nil {
		return nil
	}
	var lines []string
	if notes {
		lines = append(lines, packed.Texts...)
	}
	return append(lines, "Note pack  "+pyJSON(packed.Manifest))
}

// readyEntry is one {item, slice?} pickup of --ready and its lines.
func readyEntry(a *Args, pack *queries.PackOptions, st *store.State, it *model.Item) (jsonio.Object, []string, error) {
	eff := graph.EffectiveScores(st.Index)[it.ID]
	path := st.FindSliceFile(it.ID)
	loaded, found, err := st.Slices.Get(it.ID)
	if err != nil {
		return nil, nil, err
	}
	if !found {
		loaded = nil
	}
	item, sl, packed, err := noteProjection(a, pack, it, loaded)
	if err != nil {
		return nil, nil, err
	}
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
	entry := jsonio.Object{
		{Key: "id", Value: jsonio.String(item.ID)},
		{Key: "title", Value: jsonio.String(item.Title)},
		{Key: "status", Value: jsonio.String(item.Status)},
		{Key: "ready", Value: readyValue(ready)},
		{Key: "ready_reason", Value: jsonio.String(reason)},
		{Key: "depends_on", Value: stringArray(item.DependsOn)},
		{Key: "attempts", Value: jsonio.Int(item.Attempts)},
		{Key: "notes", Value: stringArray(item.Notes())},
		{Key: "note_records", Value: records},
	}
	if packed != nil {
		entry = append(entry, jsonio.Member{Key: "note_pack", Value: packed.Manifest})
	}
	entry = append(entry,
		jsonio.Member{Key: "effective_score", Value: jsonio.Int(eff)},
		jsonio.Member{Key: "path", Value: pathValue(path)})
	payload := jsonio.Object{{Key: "item", Value: entry}}
	lines := sliceHint(scoreLines(st.Config, item, eff), item, path, a.Bool("path"))
	if sl == nil {
		lines = append(lines, "     (no slice yet; run `slicer promote "+item.ID+"`)")
		return payload, append(lines, packLines(packed, true)...), nil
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
	lines = append(lines, "     boundary  "+boundary, "     sections  "+heads)
	return payload, append(lines, packLines(packed, true)...), nil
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

// rejectUnknownSections checks each picked item's note pack and --section
// against its slice before anything is claimed or printed.
func rejectUnknownSections(a *Args, pack *queries.PackOptions, st *store.State, items []*model.Item) error {
	names := a.Strings("section")
	sections := a.Bool("ready") && len(names) > 0
	if pack == nil && !sections {
		return nil
	}
	for _, it := range items {
		sl, ok, err := st.Slices.Get(it.ID)
		if err != nil {
			return err
		}
		if !ok {
			sl = nil
		}
		if pack != nil {
			if _, _, _, err := noteProjection(a, pack, it, sl); err != nil {
				return err
			}
		}
		if ok && sections {
			if _, err := sectionsNamed(sl, names); err != nil {
				return err
			}
		}
	}
	return nil
}
