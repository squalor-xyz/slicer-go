package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/store"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
)

// The filing, editing and lifecycle commands of Python cli_track.py: add,
// set, move, sort, start, release, handoff, reject, park, unpark and done are
// wrapped as Python's _mutating; land prints its own render count before the
// git commands. Each always runs under the project lock.
func init() {
	for name, run := range map[string]func(*Context) (int, error){
		"add": runAdd, "set": runSet, "move": runMove, "sort": runSort,
		"start": runStart, "release": runRelease, "handoff": runHandoff, "reject": runReject,
		"park": runPark, "unpark": runUnpark, "done": runDone,
	} {
		handlers[name] = Handler{Run: run, Locks: alwaysLocks, Mutating: true}
	}
	handlers["land"] = Handler{Run: runLand, Locks: alwaysLocks}
}

func alwaysLocks(*Args) bool { return true }

// optional returns dest's text when the flag was given, else nil.
func optional(a *Args, dest string) *string {
	if !a.Has(dest) {
		return nil
	}
	s := a.String(dest)
	return &s
}

func optionalInt(a *Args, dest string) *int {
	if n, ok := a.Int(dest); ok {
		return &n
	}
	return nil
}

// readUserFile reads a file the user named, as Python _read_user_file: text
// that is not UTF-8 is code io.
func readUserFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if detail := jsonio.UTF8Error(data); detail != "" {
		return "", &serr.SlicerError{Code: "io", Message: path + ": not valid UTF-8: " + detail}
	}
	return jsonio.UniversalNewlines(string(data)), nil
}

// addSectionBody is the body `add --section` fills, or nil without one, as
// Python _add_section_body; every refusal comes before the project loads.
func addSectionBody(ctx *Context) (*string, error) {
	a := ctx.Args
	given := 0
	for _, has := range []bool{a.Has("text"), a.Has("file"), a.Bool("stdin")} {
		if has {
			given++
		}
	}
	if !a.Has("section") {
		if given > 0 {
			return nil, usageError("--text, --file and --stdin need --section NAME")
		}
		return nil, nil
	}
	if section := a.String("section"); pytext.Strip(section) == "" || strings.Contains(section, "\n") {
		return nil, usageError("--section needs a heading on one line, not empty")
	}
	if given == 0 {
		return nil, usageError("--section needs --text, --file or --stdin; add does not open an editor")
	}
	if given > 1 {
		return nil, usageError("choose only one of --text, --file, or --stdin")
	}
	var body string
	switch {
	case a.Has("text"):
		body = a.String("text")
	case a.Has("file"):
		text, err := readUserFile(a.String("file"))
		if err != nil {
			return nil, err
		}
		body = strings.TrimRight(text, "\n")
	default:
		data, err := io.ReadAll(ctx.Stdin)
		if err != nil {
			return nil, err
		}
		body = strings.TrimRight(jsonio.UniversalNewlines(string(data)), "\n")
	}
	return &body, nil
}

// undeclaredPassLine is the stderr line for a release target no
// `prose add-pass` declared.
func undeclaredPassLine(key string) string {
	return "slicer: release target " + key + " is not declared, so the queue orders its items by score " +
		"among other undeclared release targets; declare it with " +
		"`slicer prose add-pass " + key + " --after <release target>`."
}

// undeclaredPassKeys lists the non-empty release targets items name that no
// declared pass heads, first-seen order, each once.
func undeclaredPassKeys(ix *model.Index, items []*model.Item) []string {
	var out []string
	for _, it := range items {
		if it.PassKey == "" || ix.PassInfo(it.PassKey) != nil {
			continue
		}
		if !contains(out, it.PassKey) {
			out = append(out, it.PassKey)
		}
	}
	return out
}

// withExisting is an item's JSON with the "existing" marker add prints.
func withExisting(it *model.Item, existing bool) jsonio.Object {
	return append(it.ToDict(), jsonio.Member{Key: "existing", Value: jsonio.Bool(existing)})
}

// runAdd files an item, as Python cmd_add. A key another item was filed
// under prints that item as existing and changes nothing.
func runAdd(ctx *Context) (int, error) {
	a := ctx.Args
	printID := a.Bool("print_id")
	if printID && a.Bool("json") {
		return 0, usageError("--print-id cannot be combined with --json")
	}
	body, err := addSectionBody(ctx)
	if err != nil {
		return 0, err
	}
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	key, err := ops.FilingKey(optional(a, "key"))
	if err != nil {
		return 0, err
	}
	if existing := ops.KeyedItem(st, key); existing != nil {
		text := "existing " + existing.ID + "  " + existing.DisplayTitle()
		if printID {
			text = existing.ID
		}
		return emit(ctx, withExisting(existing, true), text)
	}
	opts := ops.AddOptions{
		ID: optional(a, "id"), Section: optional(a, "section"), Key: optional(a, "key"),
		ShortTitle: optional(a, "short_title"), PassKey: optional(a, "pass_key"), Status: optional(a, "status"),
		Size: a.String("size"), Findings: a.String("findings"), Trees: a.Strings("tree"),
		DependsOn: a.Strings("depends_on"), DiscoveredFrom: a.String("discovered_from"), Parent: a.String("parent"),
		Wave: optional(a, "wave"), Importance: optionalInt(a, "importance"), Urgency: optionalInt(a, "urgency"),
		Effort: optionalInt(a, "effort"), IDFloor: ops.IDFloor(st),
	}
	if body != nil {
		opts.Body = *body
	}
	var it *model.Item
	if err := ctx.Mutate(st, func() error {
		var err error
		it, err = ops.Add(st, a.String("title"), opts)
		return err
	}); err != nil {
		return 0, err
	}
	text := it.ID
	if !printID {
		text = "added " + it.ID + "  " + it.DisplayTitle()
		if it.PassKey != "" {
			text += " (release target: " + it.PassKey + ")"
		}
		if opts.Section != nil {
			text += " (slice: " + *opts.Section + ")"
		}
	}
	if _, err := emit(ctx, withExisting(it, false), text); err != nil {
		return 0, err
	}
	cfg := st.Config
	if it.Importance == 2 && it.Urgency == 2 && it.Effort == nil && (it.Status == cfg.OpenStatus || it.Status == cfg.StartedStatus) {
		fmt.Fprintf(ctx.Stderr, "slicer: %s is unscored (importance 2, urgency 2, no effort), so it ranks on "+
			"nothing; pass --importance, --urgency and --effort, or `slicer set %s` later.\n", it.ID, it.ID)
	}
	for _, k := range undeclaredPassKeys(st.Index, []*model.Item{it}) {
		fmt.Fprintln(ctx.Stderr, undeclaredPassLine(k))
	}
	return 0, nil
}

// batchIDs is the ids a batch command names, as Python _batch_ids: "-" alone
// reads whitespace-separated ids from stdin. Repeats are dropped; batch
// says whether the result is a JSON array.
func batchIDs(ctx *Context) ([]string, bool, error) {
	raw := ctx.Args.Strings("id")
	var ids []string
	batch := len(raw) > 1
	if contains(raw, "-") {
		if len(raw) != 1 {
			return nil, false, usageError("use '-' alone to read ids from stdin")
		}
		data, err := io.ReadAll(ctx.Stdin)
		if err != nil {
			return nil, false, err
		}
		if raw = pytext.Fields(jsonio.UniversalNewlines(string(data))); len(raw) == 0 {
			return nil, false, usageError("stdin contains no item ids")
		}
		batch = true
	}
	for _, id := range raw {
		if !contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids, batch, nil
}

// catalogHint names `slicer catalog show` when a no_such_item error is about
// an id that is a catalog record, as Python _item_lookup; the code stays
// no_such_item.
func catalogHint(st *store.State, ids []string, err error) error {
	var se *serr.SlicerError
	if !errors.As(err, &se) || se.Code != "no_such_item" {
		return err
	}
	for _, id := range ids {
		if st.Index.Get(id) != nil {
			continue
		}
		record := st.Index.Catalog.Get(id)
		if record == nil {
			return err
		}
		return &serr.SlicerError{Code: "no_such_item", Message: fmt.Sprintf(
			"no such item: %s is a %s catalog record, not a roadmap item; run `slicer catalog show %s`", id, record.Kind, id)}
	}
	return err
}

// emitItems prints one item's JSON, or an array for a batch, and lines.
func emitItems(ctx *Context, items []*model.Item, batch bool, lines []string) (int, error) {
	payload := jsonio.Array{}
	for _, it := range items {
		payload = append(payload, it.ToDict())
	}
	var value jsonio.Value = payload
	if !batch {
		value = payload[0]
	}
	return emit(ctx, value, strings.Join(lines, "\n"))
}

// runSet changes fields of one or more items, as Python cmd_set.
func runSet(ctx *Context) (int, error) {
	a := ctx.Args
	ids, batch, err := batchIDs(ctx)
	if err != nil {
		return 0, err
	}
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	if a.Bool("no_effort") && a.Has("effort") {
		return 0, usageError("--effort and --no-effort cannot be combined")
	}
	addFlags, removeFlags := a.Strings("add_flag"), a.Strings("remove_flag")
	if (addFlags != nil || removeFlags != nil) && (a.Has("flag") || a.Bool("no_flags")) {
		return 0, usageError("cannot combine --add-flag or --remove-flag with --flag or --no-flags")
	}
	var fields []ops.Field
	text := func(key, dest string) {
		if a.Has(dest) {
			fields = append(fields, ops.Field{Key: key, Value: a.String(dest)})
		}
	}
	list := func(key, dest string) {
		if a.Has(dest) {
			fields = append(fields, ops.Field{Key: key, Value: a.Strings(dest)})
		}
	}
	number := func(key string) {
		if n, ok := a.Int(key); ok {
			fields = append(fields, ops.Field{Key: key, Value: n})
		}
	}
	text("title", "title")
	text("short_title", "short_title")
	text("status", "status")
	text("size", "size")
	list("trees", "tree")
	text("findings", "findings")
	list("depends_on", "depends_on")
	text("pass_key", "pass_key")
	text("wave", "wave")
	if a.Bool("no_flags") {
		fields = append(fields, ops.Field{Key: "flags", Value: []string{}})
	} else {
		list("flags", "flag")
	}
	text("group", "group")
	text("parent", "parent")
	text("discovered_from", "discovered_from")
	number("importance")
	number("urgency")
	number("effort")
	number("attempts")
	if a.Bool("no_effort") {
		fields = append(fields, ops.Field{Key: "effort", Value: nil})
	}
	var items []*model.Item
	if err := ctx.Mutate(st, func() error {
		var err error
		items, err = ops.SetFieldsMany(st, ids, fields, addFlags, removeFlags)
		return err
	}); err != nil {
		return 0, catalogHint(st, ids, err)
	}
	lines := make([]string, len(items))
	for n, it := range items {
		lines[n] = "updated " + it.ID
	}
	if _, err := emitItems(ctx, items, batch, lines); err != nil {
		return 0, err
	}
	if a.String("pass_key") != "" {
		for _, k := range undeclaredPassKeys(st.Index, items) {
			fmt.Fprintln(ctx.Stderr, undeclaredPassLine(k))
		}
	}
	return 0, nil
}

// runMove reorders the queue, as Python cmd_move.
func runMove(ctx *Context) (int, error) {
	a := ctx.Args
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	id := a.String("id")
	var at int
	if err := ctx.Mutate(st, func() error {
		var err error
		at, err = ops.Move(st, id, optional(a, "before"), optional(a, "after"), optionalInt(a, "to"))
		return err
	}); err != nil {
		return 0, err
	}
	payload := jsonio.Object{{Key: "id", Value: jsonio.String(id)}, {Key: "position", Value: jsonio.Int(at)}}
	return emit(ctx, payload, fmt.Sprintf("%s is now at position %d", id, at))
}

// runSort reorders the whole queue by score (the default) or effort, as
// Python cmd_sort.
func runSort(ctx *Context) (int, error) {
	a := ctx.Args
	by := a.String("by")
	if by == "" {
		by = "score"
	}
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	var moved int
	if err := ctx.Mutate(st, func() error {
		var err error
		moved, err = ops.SortQueue(st, by)
		return err
	}); err != nil {
		return 0, err
	}
	text := "already sorted by " + by
	if moved > 0 {
		text = fmt.Sprintf("sorted by %s: %d item(s) moved", by, moved)
	}
	payload := jsonio.Object{{Key: "by", Value: jsonio.String(by)}, {Key: "moved", Value: jsonio.Int(moved)}}
	return emit(ctx, payload, text)
}

// lifecycleOp is one lifecycle mutation over the ids a command names.
type lifecycleOp func(st *store.State, ids []string) ([]*model.Item, error)

// runLifecycle runs op on the command's ids in mode and prints each item, as
// a JSON object for one id or an array for several, with line as its text.
func runLifecycle(ctx *Context, mode ops.Mode, op lifecycleOp, line func(*store.State, *model.Item) string) (int, error) {
	ids, batch, err := batchIDs(ctx)
	if err != nil {
		return 0, err
	}
	st, err := store.Load(ctx.Args.String("root"))
	if err != nil {
		return 0, err
	}
	var items []*model.Item
	if err := ctx.MutateIn(st, mode, func() error {
		var err error
		items, err = op(st, ids)
		return err
	}); err != nil {
		return 0, catalogHint(st, ids, err)
	}
	lines := make([]string, len(items))
	for n, it := range items {
		lines[n] = line(st, it)
	}
	return emitItems(ctx, items, batch, lines)
}

// movedLine is "ID -> LABEL".
func movedLine(st *store.State, it *model.Item) string {
	return it.ID + " -> " + st.Config.StatusLabel(it.Status)
}

// unclaimedLine is "ID -> LABEL, unclaimed".
func unclaimedLine(st *store.State, it *model.Item) string { return movedLine(st, it) + ", unclaimed" }

// runStart claims items, as Python cmd_start, then warns on stderr for each
// id another worktree or branch already names. The warning never refuses the
// start, a failed start does not warn, and under --strict it is held with
// the rest of the output.
func runStart(ctx *Context) (int, error) {
	a := ctx.Args
	var root string
	var started []string
	code, err := runLifecycle(ctx, ctx.RenderMode(), func(st *store.State, ids []string) ([]*model.Item, error) {
		root, started = st.Root, ids
		return ops.Start(st, ids, a.String("owner"), a.String("note"))
	}, movedLine)
	if err != nil {
		return code, err
	}
	for _, id := range started {
		if names := vcs.Elsewhere(root, id); len(names) > 0 {
			fmt.Fprintf(ctx.Stderr, "slicer: %s is also named by %s\n", id, strings.Join(names, ", "))
		}
	}
	return code, nil
}

// runRelease clears claims, as Python cmd_release.
func runRelease(ctx *Context) (int, error) {
	return runLifecycle(ctx, ctx.RenderMode(), func(st *store.State, ids []string) ([]*model.Item, error) {
		return ops.Release(st, ids, ctx.Args.String("owner"))
	}, func(_ *store.State, it *model.Item) string { return it.ID + " released" })
}

// runHandoff hands started work to review, as Python cmd_handoff.
func runHandoff(ctx *Context) (int, error) {
	a := ctx.Args
	return runLifecycle(ctx, ctx.RenderMode(), func(st *store.State, ids []string) ([]*model.Item, error) {
		return ops.Handoff(st, ids, a.String("owner"), a.String("note"))
	}, unclaimedLine)
}

// runReject sends a review back, as Python cmd_reject.
func runReject(ctx *Context) (int, error) {
	a := ctx.Args
	return runLifecycle(ctx, ctx.RenderMode(), func(st *store.State, ids []string) ([]*model.Item, error) {
		return ops.Reject(st, ids, a.String("note"), a.String("to"), a.String("owner"))
	}, unclaimedLine)
}

// runPark sets items aside, as Python cmd_park.
func runPark(ctx *Context) (int, error) {
	return runLifecycle(ctx, ctx.RenderMode(), func(st *store.State, ids []string) ([]*model.Item, error) {
		return ops.Park(st, ids, ctx.Args.String("note"))
	}, movedLine)
}

// runUnpark returns items to the queue, as Python cmd_unpark.
func runUnpark(ctx *Context) (int, error) {
	return runLifecycle(ctx, ctx.RenderMode(), func(st *store.State, ids []string) ([]*model.Item, error) {
		return ops.Unpark(st, ids, ctx.Args.String("note"))
	}, movedLine)
}

// runDone marks items done, as Python cmd_done. done --render is always
// render-first, as Python's done uses render_gated.
func runDone(ctx *Context) (int, error) {
	a := ctx.Args
	return runLifecycle(ctx, ops.ModeFor(a.Bool("render"), true), func(st *store.State, ids []string) ([]*model.Item, error) {
		return ops.Done(st, ids, a.String("owner"), a.String("note"))
	}, movedLine)
}

// runLand marks a merged slice done, renders render-first, and prints the git
// commands left to run without running them, as Python cmd_land. The actor
// is resolved first, before the git checks, as Python's cmd_land does.
// Python's land then runs `slicer check`; slicer-go does not run it until the
// check port (S28) lands.
func runLand(ctx *Context) (int, error) {
	a := ctx.Args
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	if _, err := ops.Actor(st, a.String("owner")); err != nil {
		return 0, err
	}
	id := a.String("id")
	landing, err := ops.CheckLanding(st, id, a.String("branch"))
	if err != nil {
		return 0, err
	}
	var items []*model.Item
	touched, err := ops.RenderGated(st, ops.RenderFirst, func() error {
		var err error
		items, err = ops.Done(st, []string{id}, a.String("owner"), a.String("note"))
		return err
	})
	if err != nil {
		return 0, catalogHint(st, []string{id}, err)
	}
	it := items[0]
	var worktree jsonio.Value = jsonio.Null{}
	if landing.Worktree != "" {
		worktree = jsonio.String(landing.Worktree)
	}
	payload := jsonio.Object{
		{Key: "item", Value: it.ToDict()},
		{Key: "branch", Value: jsonio.String(landing.Branch)},
		{Key: "tip", Value: jsonio.String(landing.Tip)},
		{Key: "worktree", Value: worktree},
		{Key: "commands", Value: stringArray(landing.Commands)},
	}
	lines := append([]string{movedLine(st, it), fmt.Sprintf("rendered %d file(s)", len(touched)),
		"git commands left to run:"}, landing.Commands...)
	return emit(ctx, payload, strings.Join(lines, "\n"))
}
