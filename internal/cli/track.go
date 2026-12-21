package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/squalor-xyz/slicer-go/internal/check"
	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	idlib "github.com/squalor-xyz/slicer-go/internal/ids"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/outline"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/queries"
	"github.com/squalor-xyz/slicer-go/internal/refs"
	"github.com/squalor-xyz/slicer-go/internal/relayrun"
	"github.com/squalor-xyz/slicer-go/internal/store"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
)

// The filing, editing and lifecycle commands of Python cli_track.py: import,
// add, promote, set, move, sort, edit, decide, ready, note, start, release,
// handoff, reject, park, unpark, done, note-verify, note-attest and
// note-retract are wrapped as Python's _mutating;
// land prints its own render count before the git commands. Each always runs
// under the project lock. refs (Python cli_report.py) reads unless --fix,
// and renders itself.
func init() {
	for name, run := range map[string]func(*Context) (int, error){
		"add": runAdd, "promote": runPromote, "set": runSet, "move": runMove, "sort": runSort,
		"edit": runEdit, "decide": runDecide, "ready": runReady, "note": runNote,
		"start": runStart, "release": runRelease, "handoff": runHandoff, "reject": runReject,
		"park": runPark, "unpark": runUnpark, "done": runDone,
		"note-verify": runNoteVerify, "note-attest": runNoteAttest, "note-retract": runNoteRetract,
	} {
		handlers[name] = Handler{Run: run, Locks: alwaysLocks, Mutating: true, ChangesState: alwaysChanges}
	}
	// Python's _changes_state leaves out import --dry-run and --skeleton: they
	// still take the lock, but no merge refusal or heal runs.
	handlers["import"] = Handler{Run: runImport, Locks: alwaysLocks, Mutating: true,
		ChangesState: func(a *Args) bool { return !a.Bool("dry_run") && !a.Bool("skeleton") }}
	// remove and retire lock for a --dry-run too, which changes nothing and so
	// is no merge refusal or heal.
	for _, name := range []string{"remove", "retire"} {
		handlers[name] = Handler{Run: runRemove, Locks: alwaysLocks, Mutating: true,
			ChangesState: func(a *Args) bool { return !a.Bool("dry_run") }}
	}
	handlers["land"] = Handler{Run: runLand, Locks: alwaysLocks}
	handlers["refs"] = Handler{Run: runRefs, Locks: func(a *Args) bool { return a.Bool("fix") }}
	handlers["next-id"] = Handler{Run: runNextID}
	// id-prefix locks even to read, but only a real change is a state change.
	handlers["id-prefix"] = Handler{Run: runIDPrefix, Locks: alwaysLocks, Mutating: true,
		ChangesState: func(a *Args) bool { return a.Has("prefix") && !a.Bool("dry_run") }}
	// renumber locks even for a --dry-run, which changes nothing and so is no
	// merge refusal or heal.
	handlers["renumber"] = Handler{Run: runRenumber, Locks: alwaysLocks, Mutating: true,
		ChangesState: func(a *Args) bool { return !a.Bool("dry_run") }}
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

// runNextID prints the next official id, as Python cmd_next_id. In a linked
// worktree add files a provisional id instead, so it does not take this one.
func runNextID(ctx *Context) (int, error) {
	st, err := store.Load(ctx.Args.String("root"))
	if err != nil {
		return 0, err
	}
	id, err := idlib.FormatNext(st.Index, ops.IDFloor(st))
	if err != nil {
		return 0, err
	}
	return emit(ctx, jsonio.Object{{Key: "id", Value: jsonio.String(id)}}, id)
}

// runIDPrefix prints the id prefix, or changes its case, as Python
// cmd_id_prefix. --render renders in every form but a --dry-run.
func runIDPrefix(ctx *Context) (int, error) {
	a := ctx.Args
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	if !a.Has("prefix") {
		if err := ctx.Mutate(st, func() error { return nil }); err != nil {
			return 0, err
		}
		prefix := st.Index.IDPrefix
		return emit(ctx, jsonio.Object{{Key: "prefix", Value: jsonio.String(prefix)}}, prefix)
	}
	prefix, dryRun := a.String("prefix"), a.Bool("dry_run")
	var old string
	var changed bool
	if dryRun {
		if err := idlib.CheckPrefixChange(st.Index, prefix); err != nil {
			return 0, err
		}
		old = st.Index.IDPrefix
		changed = old != prefix || st.Config.IDPrefix != prefix
	} else if err := ctx.Mutate(st, func() error {
		var err error
		old, changed, err = ops.SetIDPrefix(st, prefix)
		return err
	}); err != nil {
		return 0, err
	}
	nextID := idlib.FormatID(prefix, st.Index.NextID, st.Index.IDWidth)
	payload := jsonio.Object{{Key: "from", Value: jsonio.String(old)}, {Key: "to", Value: jsonio.String(prefix)},
		{Key: "changed", Value: jsonio.Bool(changed)}, {Key: "next_id", Value: jsonio.String(nextID)}}
	verb := "changed"
	if dryRun {
		payload = append(payload, jsonio.Member{Key: "dry_run", Value: jsonio.Bool(true)})
		verb = "would change"
	}
	text := fmt.Sprintf("id prefix %s %s -> %s; next id %s", verb, old, prefix, nextID)
	if !changed {
		text = fmt.Sprintf("id prefix is already %s; next id %s", prefix, nextID)
	}
	return emit(ctx, payload, text)
}

// runRenumber gives each provisional id the next free official id and rewrites
// the references to it inside .slicer/, as ops.Renumber does. --dry-run lists
// the pairs and runs outside the render gate, so it changes and renders nothing.
func runRenumber(ctx *Context) (int, error) {
	a := ctx.Args
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	dryRun := a.Bool("dry_run")
	var result *ops.RenumberResult
	if dryRun {
		result, err = ops.Renumber(st, true)
	} else {
		err = ctx.Mutate(st, func() error {
			var err error
			result, err = ops.Renumber(st, false)
			return err
		})
	}
	if err != nil {
		return 0, err
	}
	pairs := jsonio.Array{}
	lines := make([]string, 0, len(result.Renumbered))
	for _, p := range result.Renumbered {
		pairs = append(pairs, jsonio.Object{{Key: "from", Value: jsonio.String(p.From)}, {Key: "to", Value: jsonio.String(p.To)}})
		lines = append(lines, p.From+" -> "+p.To)
	}
	payload := jsonio.Object{{Key: "renumbered", Value: pairs}}
	if dryRun {
		payload = append(payload, jsonio.Member{Key: "dry_run", Value: jsonio.Bool(true)})
	}
	text := "no provisional ids"
	if len(lines) > 0 {
		text = strings.Join(lines, "\n")
	}
	return emit(ctx, payload, text)
}

// renderHint is the reminder to render, "" when --render already did, as
// Python _render_hint.
func renderHint(a *Args) string {
	if a.Bool("render") {
		return ""
	}
	return "run `slicer render`"
}

// hinted is text followed by "; " and the render hint, when there is one.
func hinted(a *Args, text string) string {
	if hint := renderHint(a); hint != "" {
		return text + "; " + hint
	}
	return text
}

// oneValue is the value of dest for a flag given at most once. edit's
// --section, --text and --file are repeatable, so they hold a list, which
// runEdit has already checked has at most one entry; the other flags hold a
// string.
func oneValue(a *Args, dest string) string {
	if list := a.Strings(dest); len(list) > 0 {
		return list[0]
	}
	return a.String(dest)
}

// bodySources counts the body sources given: --text, --file and --stdin.
func bodySources(a *Args) int {
	n := 0
	for _, has := range []bool{a.Has("text"), a.Has("file"), a.Bool("stdin")} {
		if has {
			n++
		}
	}
	return n
}

// viaEditor opens $EDITOR (vi when unset) on initial in a new temporary .md
// file, as Python _via_editor, and returns the file's text with trailing
// newlines stripped, or nil when the editor exits non-zero. The editor gets
// the process's own terminal streams. The file is removed on every path.
func viaEditor(initial string) (*string, error) {
	f, err := os.CreateTemp("", "*.md")
	if err != nil {
		return nil, err
	}
	path := f.Name()
	defer os.Remove(path)
	_, writeErr := f.WriteString(initial + "\n")
	if err := f.Close(); writeErr == nil {
		writeErr = err
	}
	if writeErr != nil {
		return nil, writeErr
	}
	editor, ok := os.LookupEnv("EDITOR")
	if !ok {
		editor = "vi"
	}
	argv := append(pytext.Fields(editor), path)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return nil, nil
		}
		return nil, err
	}
	text, err := readUserFile(path)
	if err != nil {
		return nil, err
	}
	text = strings.TrimRight(text, "\n")
	return &text, nil
}

// bodyFrom is the body of edit, note and decide, as Python _body_from:
// --text exactly, --file or --stdin with trailing newlines stripped, and
// with none of them the editor on initial (nil when it fails). More than one
// source is code usage. An empty --file names no file, as in Python, so the
// body comes from the next source.
func bodyFrom(ctx *Context, initial string) (*string, error) {
	a := ctx.Args
	if bodySources(a) > 1 {
		return nil, usageError("choose only one of --text, --file, or --stdin")
	}
	switch {
	case a.Has("text"):
		text := oneValue(a, "text")
		return &text, nil
	case oneValue(a, "file") != "":
		text, err := readUserFile(oneValue(a, "file"))
		if err != nil {
			return nil, err
		}
		text = strings.TrimRight(text, "\n")
		return &text, nil
	case a.Bool("stdin"):
		data, err := io.ReadAll(ctx.Stdin)
		if err != nil {
			return nil, err
		}
		text := strings.TrimRight(jsonio.UniversalNewlines(string(data)), "\n")
		return &text, nil
	}
	return viaEditor(initial)
}

// runPromote gives an item a slice file, as Python cmd_promote: --file or
// --stdin is a one-item outline whose sections and lead fill it, and
// --boundary replaces its scope boundary. Python then prints `warn:` lines
// from the check module for the new slice, in this order: vague acceptance
// (check.VagueAcceptance), Check-line targets, changelog spec lines
// (check.ChangelogSpecWarnings), Check-line commands, Check lines that hold more
// than one command (check.CheckLineMultiCommand) and unittest counts
// (check.CheckLineCounts).
func runPromote(ctx *Context) (int, error) {
	a := ctx.Args
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	opts := ops.PromoteOptions{Force: a.Bool("force"), SourcePath: "<promote>", Boundary: optional(a, "boundary")}
	switch {
	case a.String("file") != "":
		text, err := readUserFile(a.String("file"))
		if err != nil {
			return 0, err
		}
		opts.Source, opts.SourcePath = &text, a.String("file")
	case a.Bool("stdin"):
		data, err := io.ReadAll(ctx.Stdin)
		if err != nil {
			return 0, err
		}
		text := jsonio.UniversalNewlines(string(data))
		opts.Source, opts.SourcePath = &text, "<stdin>"
	}
	var sl *model.Slice
	if err := ctx.Mutate(st, func() error {
		var err error
		sl, err = ops.Promote(st, a.String("id"), opts)
		return err
	}); err != nil {
		return 0, err
	}
	path, err := st.SlicePath(sl.ID)
	if err != nil {
		return 0, err
	}
	if _, err := emit(ctx, sl.ToDict(), "promoted "+sl.ID+" -> "+path); err != nil {
		return 0, err
	}
	if !a.Bool("json") {
		// Advisory, and only in the text: the JSON stays the slice object.
		// Under --render the warnings follow the rendered file count, so they
		// end the output.
		ids := []string{sl.ID}
		vague, err := check.VagueAcceptance(st, sl.ID)
		if err != nil {
			return 0, err
		}
		targets, err := check.CheckLineTargets(st, ids)
		if err != nil {
			return 0, err
		}
		commands, err := check.CheckLineCommands(st, ids)
		if err != nil {
			return 0, err
		}
		multi, err := check.CheckLineMultiCommand(st, ids)
		if err != nil {
			return 0, err
		}
		changelog, err := check.ChangelogSpecWarnings(st, ids)
		if err != nil {
			return 0, err
		}
		counts, err := check.CheckLineCounts(st, ids)
		if err != nil {
			return 0, err
		}
		for _, line := range slices.Concat(vague, targets, changelog, commands, multi, counts) {
			ctx.WriteLast("warn: " + line)
		}
	}
	return serr.OK, nil
}

// runEdit edits one slice section, the scope boundary or the lead, as
// Python cmd_edit. The flag checks that need no project come first; an
// unknown item is no_such_item before a missing slice is no_slice. With no
// body source the editor opens on the current text. A repeated --section,
// --text or --file is refused first: each edit call takes one section.
func runEdit(ctx *Context) (int, error) {
	a := ctx.Args
	for _, dest := range []string{"section", "text", "file"} {
		if len(a.Strings(dest)) > 1 {
			return 0, usageError("give one --section (and one body) per slicer edit call; run slicer edit once per section")
		}
	}
	section, boundary, lead, appending := a.Has("section"), a.Bool("boundary"), a.Bool("lead"), a.Bool("append")
	targets := 0
	for _, on := range []bool{section, boundary, lead} {
		if on {
			targets++
		}
	}
	if targets != 1 {
		return 0, usageError("choose exactly one of --section, --boundary, or --lead")
	}
	if lead && appending {
		return 0, usageError("--append cannot be used with --lead")
	}
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	id := a.String("id")
	if _, err := queries.Require(st.Index, id); err != nil {
		return 0, catalogHint(st, []string{id}, err)
	}
	sl, err := ops.RequireSlice(st, id)
	if err != nil {
		return 0, err
	}
	if boundary && appending {
		return 0, usageError("--append cannot be used with --boundary")
	}
	if appending && bodySources(a) == 0 {
		return 0, usageError("--append requires --text, --file, or --stdin")
	}
	heading := oneValue(a, "section")
	initial := ""
	switch {
	case lead:
		initial = strings.Join(sl.Lead, "\n\n")
	case boundary:
		initial = sl.Boundary
	case sl.Section(heading) != nil:
		initial = sl.Section(heading).Body
	}
	body, err := bodyFrom(ctx, initial)
	if err != nil {
		return 0, err
	}
	if body == nil {
		return 0, &serr.SlicerError{Code: "editor_aborted", Message: "editor exited non-zero; slice unchanged"}
	}
	idValue := jsonio.Member{Key: "id", Value: jsonio.String(id)}
	switch {
	case lead:
		// The blank-line split promote gives a lead; an empty body clears it.
		paragraphs := outline.Blocks(strings.Split(*body, "\n"))
		if err := ctx.Mutate(st, func() error { _, err := ops.EditLead(st, id, paragraphs); return err }); err != nil {
			return 0, err
		}
		return emit(ctx, jsonio.Object{idValue, {Key: "lead", Value: stringArray(paragraphs)}}, "updated "+id+" / lead")
	case boundary:
		if err := ctx.Mutate(st, func() error { _, err := ops.EditBoundary(st, id, *body); return err }); err != nil {
			return 0, err
		}
		return emit(ctx, jsonio.Object{idValue, {Key: "boundary", Value: jsonio.String(*body)}}, "updated "+id+" / boundary")
	}
	if err := ctx.Mutate(st, func() error { _, err := ops.EditSection(st, id, heading, *body, appending); return err }); err != nil {
		return 0, err
	}
	return emit(ctx, jsonio.Object{idValue, {Key: "section", Value: jsonio.String(heading)}}, "updated "+id+" / "+heading)
}

// runDecide records an owner's answer and clears the hold flags, as Python
// cmd_decide. Exactly one body source is required. The text adds a line when
// the slice is still unspecified; the JSON stays the item.
func runDecide(ctx *Context) (int, error) {
	a := ctx.Args
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	if bodySources(a) != 1 {
		return 0, usageError("give the answer with exactly one of --text, --file, or --stdin")
	}
	body, err := bodyFrom(ctx, "")
	if err != nil {
		return 0, err
	}
	answer := ""
	if body != nil {
		// Reached only through an empty --file and a failed editor, which
		// Python does not handle; the answer is then blank.
		answer = *body
	}
	var it *model.Item
	if err := ctx.Mutate(st, func() error {
		var err error
		it, err = ops.Decide(st, a.String("id"), answer)
		return err
	}); err != nil {
		return 0, err
	}
	lines := []string{hinted(a, "recorded decision for "+it.ID)}
	empty, placeholders, err := queries.SpecGaps(st, it)
	if err != nil {
		return 0, err
	}
	if missing := append(slices.Clone(empty), placeholders...); len(missing) > 0 {
		what, edits := specGapWords(it.ID, missing, placeholders)
		lines = append(lines, it.ID+" is still unspecified: "+what+"; fill with "+edits)
	}
	return emit(ctx, it.ToDict(), strings.Join(lines, "\n"))
}

// runReady records that a slice's spec check passed, as Python cmd_ready.
func runReady(ctx *Context) (int, error) {
	a := ctx.Args
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	id := a.String("id")
	var it *model.Item
	if err := ctx.Mutate(st, func() error {
		var err error
		it, err = ops.MarkReady(st, id, a.String("by"), a.String("note"))
		return err
	}); err != nil {
		return 0, catalogHint(st, []string{id}, err)
	}
	payload := append(it.ToDict(), jsonio.Member{Key: "ready", Value: jsonio.Bool(true)},
		jsonio.Member{Key: "ready_reason", Value: jsonio.String("checked")})
	return emit(ctx, payload, it.ID+" ready, recorded by "+it.Readiness.By)
}

// runNote appends a dated note to an item, as Python cmd_note. With no body
// source the editor opens on an empty note.
func runNote(ctx *Context) (int, error) {
	a := ctx.Args
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	body, err := bodyFrom(ctx, "")
	if err != nil {
		return 0, err
	}
	if body == nil {
		return 0, &serr.SlicerError{Code: "editor_aborted", Message: "editor exited non-zero; nothing added"}
	}
	id := a.String("id")
	if err := ctx.Mutate(st, func() error {
		_, err := ops.AddNote(st, id, *body, optional(a, "kind"), a.String("owner"), a.String("stale_after"))
		return err
	}); err != nil {
		return 0, catalogHint(st, []string{id}, err)
	}
	payload := jsonio.Object{{Key: "id", Value: jsonio.String(id)}, {Key: "added", Value: jsonio.Bool(true)}}
	return emit(ctx, payload, hinted(a, "added note to "+id))
}

// runNoteVerify is note-verify and note-attest: it sets who vouches for one
// note. A note already verified by the same verifier is left as it is.
func runNoteVerify(ctx *Context) (int, error) { return noteVerify(ctx, false) }

// runNoteAttest is note-attest: note-verify by a named human, whose
// verifier is "human:" plus the name.
func runNoteAttest(ctx *Context) (int, error) { return noteVerify(ctx, true) }

func noteVerify(ctx *Context, attest bool) (int, error) {
	a := ctx.Args
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	id, noteID := a.String("id"), a.String("note_id")
	owner := optional(a, "owner")
	// A repeated verifier saves and renders nothing, as Python's _no_change,
	// so it is decided before the mutation.
	rec, unchanged, err := ops.VerifyUnchanged(st, id, noteID, owner, attest)
	if err != nil {
		return 0, catalogHint(st, []string{id}, err)
	}
	if !unchanged {
		if err := ctx.Mutate(st, func() error {
			var err error
			rec, _, err = ops.VerifyNote(st, id, noteID, owner, attest)
			return err
		}); err != nil {
			return 0, catalogHint(st, []string{id}, err)
		}
	}
	payload := jsonio.Object{{Key: "id", Value: jsonio.String(id)}, {Key: "note_record", Value: rec.ToDict()},
		{Key: "trust", Value: jsonio.String(rec.Trust())}}
	text := id + " note " + rec.ID + ": " + rec.Trust()
	if unchanged {
		text += " (unchanged)"
	}
	return emit(ctx, payload, text)
}

// runNoteRetract is note-retract: it marks one note wrong, with a one-line
// reason.
func runNoteRetract(ctx *Context) (int, error) {
	a := ctx.Args
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	id, noteID := a.String("id"), a.String("note_id")
	var rec *model.NoteRecord
	if err := ctx.Mutate(st, func() error {
		var err error
		rec, err = ops.RetractNote(st, id, noteID, a.String("reason"), optional(a, "owner"))
		return err
	}); err != nil {
		return 0, catalogHint(st, []string{id}, err)
	}
	payload := jsonio.Object{{Key: "id", Value: jsonio.String(id)}, {Key: "note_record", Value: rec.ToDict()}}
	return emit(ctx, payload, id+" note "+rec.ID+": retracted by "+rec.RetractedBy)
}

// refLine is one reference as the refs text lists it: the item, where and
// which line, the anchor, the reference, its status and what the status
// found.
func refLine(loc *refs.Located) string {
	anchor := ""
	if loc.Ref.Anchor != nil {
		anchor = "`" + *loc.Ref.Anchor + "` "
	}
	extra := ""
	switch f := loc.Finding; f.Status {
	case refs.Moved:
		extra = " -> " + loc.Ref.Written(f.Found)
		if loc.Fixed {
			extra += " (fixed)"
		}
	case refs.AmbiguousSymbol:
		numbers := make([]string, len(f.Lines))
		for n, line := range f.Lines {
			numbers[n] = strconv.Itoa(line)
		}
		extra = " (lines " + strings.Join(numbers, ", ") + ")"
	case refs.AmbiguousPath:
		extra = " (" + strings.Join(f.Paths, ", ") + ")"
	}
	return fmt.Sprintf("%-5s %s:%d  %s%s  %s%s", loc.Item, loc.Place.Where, loc.Place.Base+loc.Ref.Line, anchor,
		loc.Ref.Written(nil), loc.Finding.Status, extra)
}

// runRefs checks the file:line references in slice text, as Python
// cmd_refs. Named ids are scanned whatever their status; with none, every
// item that is neither done nor retired and whose slice file exists. --fix
// takes the lock and rewrites the moved references; --render and --strict
// apply only with it, and render only when something was fixed. The exit is 1 while any
// reference still needs attention, or when a render after the save failed.
func runRefs(ctx *Context) (int, error) {
	a := ctx.Args
	fix := a.Bool("fix")
	if (a.Bool("render") || a.Bool("strict")) && !fix {
		return 0, usageError("--render and --strict only apply with --fix")
	}
	if a.Bool("strict") && !a.Bool("render") {
		return 0, usageError("--strict has no effect without --render")
	}
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	cfg := st.Config
	var ids []string
	if raw := a.Strings("id"); len(raw) > 0 {
		for _, id := range raw {
			if contains(ids, id) {
				continue
			}
			if _, err := queries.Require(st.Index, id); err != nil {
				return 0, catalogHint(st, []string{id}, err)
			}
			ids = append(ids, id)
		}
	} else {
		for _, it := range st.Index.Items {
			if it.Status == cfg.DoneStatus || (cfg.RetiredStatus != "" && it.Status == cfg.RetiredStatus) {
				continue
			}
			// Python's _refs_items asks whether the slice file exists, not
			// whether the item has_slice.
			if _, ok, err := st.Slices.Get(it.ID); err != nil {
				return 0, err
			} else if ok {
				ids = append(ids, it.ID)
			}
		}
	}
	checker := refs.NewChecker(st.Root)
	located := []*refs.Located{}
	for _, id := range ids {
		sl, _, err := st.Slices.Get(id)
		if err != nil {
			return 0, err
		}
		located = append(located, refs.Scan(st.Index.Get(id), sl, checker)...)
	}
	fixed := 0
	if fix {
		mode := ctx.RenderMode()
		if n, err := ops.Fixable(st, located); err != nil {
			return 0, err
		} else if n == 0 {
			mode = ops.SaveOnly
		}
		if err := ctx.MutateIn(st, mode, func() error {
			var err error
			fixed, err = ops.FixRefs(st, located)
			return err
		}); err != nil {
			return 0, err
		}
	}
	counts := jsonio.Object{}
	for _, status := range refs.Statuses {
		n := 0
		for _, loc := range located {
			if loc.Finding.Status == status {
				n++
			}
		}
		counts = append(counts, jsonio.Member{Key: status, Value: jsonio.Int(n)})
	}
	drift := 0
	references := jsonio.Array{}
	lines := []string{}
	for _, loc := range located {
		if loc.Drift() {
			drift++
		}
		references = append(references, loc.ToDict())
		lines = append(lines, refLine(loc))
	}
	summary := fmt.Sprintf("%d reference(s) in %d item(s)", len(located), len(ids))
	if fixed > 0 {
		summary += fmt.Sprintf("; fixed %d", fixed)
	}
	if drift > 0 {
		summary += fmt.Sprintf("; %d need attention", drift)
	}
	payload := jsonio.Object{
		{Key: "fix", Value: jsonio.Bool(fix)},
		{Key: "items", Value: stringArray(ids)},
		{Key: "references", Value: references},
		{Key: "counts", Value: counts},
		{Key: "fixed", Value: jsonio.Int(fixed)},
		{Key: "drift", Value: jsonio.Int(drift)},
	}
	if _, err := emit(ctx, payload, strings.Join(append(lines, summary), "\n"), "items", "references"); err != nil {
		return 0, err
	}
	code := serr.OK
	if drift > 0 {
		code = serr.CheckFailed
	}
	if fix {
		if tail := renderTail(ctx, ctx.Stdout, ctx.Stderr); tail != serr.OK {
			code = tail
		}
	}
	return code, nil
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

// claimState is an item's status and claim owner.
type claimState struct{ status, owner string }

// runStart claims items, as Python cmd_start, then warns on stderr for each
// id another worktree or branch already names, and for each started id whose
// changelog step is missing or opted out while changelog_path is set. The ids
// are batchIDs, so a repeated id warns once. The warnings never refuse the
// start, a failed start does not warn, a step check that cannot read the slices
// is a warn line too, and under --strict they are held with the rest of the
// output. A start that changes a status or a claim writes the index and
// history, and moves a slice file when its status crosses a folder, so it first
// says on stderr which tracking files it wrote, in write order and with the
// history last, as expected tracking changes; a start that changes nothing says
// nothing.
func runStart(ctx *Context) (int, error) {
	a := ctx.Args
	var root string
	var started []string
	var wrote bool
	var saved *store.State
	code, err := runLifecycle(ctx, ctx.RenderMode(), func(st *store.State, ids []string) ([]*model.Item, error) {
		root, started, saved = st.Root, ids, st
		before := map[string]claimState{}
		for _, id := range ids {
			if it := st.Index.Get(id); it != nil {
				before[id] = claimState{it.Status, it.ClaimOwner}
			}
		}
		items, err := ops.Start(st, ids, a.String("owner"), a.String("note"))
		for _, it := range items {
			if was, ok := before[it.ID]; ok && (was.status != it.Status || was.owner != it.ClaimOwner) {
				wrote = true
			}
		}
		return items, err
	}, movedLine)
	if err != nil {
		return code, err
	}
	if wrote {
		names := append([]string{}, saved.WrittenFiles()...)
		names = append(names, store.DirName+"/"+store.LogName)
		fmt.Fprintf(ctx.Stderr, "slicer: expected tracking changes: %s\n", strings.Join(names, ", "))
	}
	for _, id := range started {
		if names := vcs.Elsewhere(root, id); len(names) > 0 {
			fmt.Fprintf(ctx.Stderr, "slicer: %s is also named by %s\n", id, strings.Join(names, ", "))
		}
	}
	// The items are already claimed, so a failure to check the step is a warn
	// line and the start still exits as it did.
	if err := writeChangelogStepWarnings(ctx, root, started); err != nil {
		fmt.Fprintf(ctx.Stderr, "warn: changelog step not checked: %v\n", err)
	}
	return code, nil
}

// writeChangelogStepWarnings loads the state again, since the start moved a
// done item's slice back to the open folder, and writes the changelog step
// warnings for ids to stderr as warn lines.
func writeChangelogStepWarnings(ctx *Context, root string, ids []string) error {
	st, err := store.Load(root)
	if err != nil {
		return err
	}
	warnings, err := check.ChangelogStepWarnings(st, ids)
	if err != nil {
		return err
	}
	for _, w := range warnings {
		fmt.Fprintf(ctx.Stderr, "warn: %s\n", w)
	}
	return nil
}

// runRelease clears claims, as Python cmd_release.
func runRelease(ctx *Context) (int, error) {
	return runLifecycle(ctx, ctx.RenderMode(), func(st *store.State, ids []string) ([]*model.Item, error) {
		return ops.Release(st, ids, ctx.Args.String("owner"))
	}, func(_ *store.State, it *model.Item) string { return it.ID + " released" })
}

// runHandoff hands started work to review, as Python cmd_handoff, then writes
// to stderr a line for each item with no changelog entry file when
// changelog_require_entry is on (ops.ChangelogMissingEntries). A refused
// handoff does not warn, and under --strict the lines are held with the
// output.
func runHandoff(ctx *Context) (int, error) {
	a := ctx.Args
	var handed *store.State
	var ids []string
	code, err := runLifecycle(ctx, ctx.RenderMode(), func(st *store.State, named []string) ([]*model.Item, error) {
		handed, ids = st, named
		return ops.Handoff(st, named, a.String("owner"), a.String("note"))
	}, unclaimedLine)
	if err != nil {
		return code, err
	}
	for _, line := range ops.ChangelogMissingEntries(handed, ids) {
		fmt.Fprintln(ctx.Stderr, line)
	}
	return code, nil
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

// runRemove is `remove` and `retire`, as Python cmd_remove: a --dry-run
// previews the removal and writes nothing; --purge deletes the item and says
// whether its id came back; otherwise the item is retired. In a Git work tree
// a retire that moved the slice file says on stderr to stage the move, since
// slicer never writes the Git index.
func runRemove(ctx *Context) (int, error) {
	a := ctx.Args
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	id, purge := a.String("id"), a.Bool("purge")
	if a.Bool("dry_run") {
		return emitRemovePreview(ctx, st, id, purge)
	}
	if purge {
		var res *ops.PurgeResult
		if err := ctx.Mutate(st, func() error {
			var err error
			res, err = ops.Purge(st, id, a.Bool("force"))
			return err
		}); err != nil {
			return 0, err
		}
		freed := "kept burned"
		if res.IDFreed {
			freed = "freed"
		}
		payload := jsonio.Object{{Key: "id", Value: jsonio.String(res.ID)}, {Key: "mode", Value: jsonio.String("purge")},
			{Key: "id_freed", Value: jsonio.Bool(res.IDFreed)}, {Key: "reason", Value: jsonio.String(res.Reason)},
			{Key: "file_removed", Value: jsonio.Bool(res.FileRemoved)}}
		return emit(ctx, payload, fmt.Sprintf("%s deleted · id %s: %s", res.ID, freed, res.Reason))
	}
	var before string
	var it *model.Item
	if err := ctx.Mutate(st, func() error {
		before = st.FindSliceFile(id)
		var err error
		it, err = ops.Retire(st, id, a.String("reason"), a.Bool("force"))
		return err
	}); err != nil {
		return 0, err
	}
	after, err := st.SlicePath(id)
	if err != nil {
		return 0, err
	}
	if before != "" && before != after && vcs.IsRepo(st.Root) {
		old, moved, folder := relativeTo(st.Root, before), relativeTo(st.Root, after), relativeTo(st.Root, st.SlicesDir())
		fmt.Fprintf(ctx.Stderr, "slicer: moved %s to %s; git sees a delete and an untracked file until both are "+
			"staged, so stage them before committing: git add -A %s\n", old, moved, folder)
	}
	payload := append(it.ToDict(), jsonio.Member{Key: "mode", Value: jsonio.String("retire")})
	return emit(ctx, payload, fmt.Sprintf("%s retired · %s\n     id stays claimed; still listed as %s",
		it.ID, it.Reason, st.Config.StatusLabel(it.Status)))
}

// relativeTo is path relative to root, with forward slashes.
func relativeTo(root, path string) string {
	if rel, err := filepath.Rel(root, path); err == nil {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(path)
}

// emitRemovePreview prints what a purge or retirement of id would do, as the
// dry-run branch of Python cmd_remove.
func emitRemovePreview(ctx *Context, st *store.State, id string, purge bool) (int, error) {
	p, err := queries.PreviewRemoval(st, id, purge)
	if err != nil {
		return 0, err
	}
	var file jsonio.Value = jsonio.Null{}
	if p.HasFile {
		file = jsonio.String(p.File)
	}
	payload := jsonio.Object{{Key: "id", Value: jsonio.String(p.ID)}, {Key: "mode", Value: jsonio.String(p.Mode)},
		{Key: "dry_run", Value: jsonio.Bool(true)}, {Key: "blockers", Value: pathsValue(p.Blockers)},
		{Key: "file", Value: file}, {Key: "id_freed", Value: jsonio.Bool(p.IDFreed)},
		{Key: "reason", Value: jsonio.String(p.Reason)}}
	verb := "retired"
	lines := []string{}
	if purge {
		verb = "purged"
	}
	lines = append(lines, p.ID+" would be "+verb+" (dry run)")
	if purge {
		if p.HasFile {
			lines = append(lines, "     file: "+p.File)
		} else {
			lines = append(lines, "     no slice file")
		}
		fate := "kept burned"
		if p.IDFreed {
			fate = "freed"
		}
		lines = append(lines, "     id would be "+fate+": "+p.Reason)
	} else {
		lines = append(lines, "     id stays claimed; slice would move to the retired folder")
	}
	if len(p.Blockers) > 0 {
		lines = append(lines, "     blockers: "+strings.Join(p.Blockers, "; ")+" (pass --force)")
	}
	return emit(ctx, payload, strings.Join(lines, "\n"))
}

// refuseActiveRun is Python's refuse_active_run: land does not close an item
// while a relay run that has not ended, and has not gone stale, names it. The
// check reads the ledgers of every worktree and runs before anything is written.
func refuseActiveRun(root, item string) error {
	runs, err := relayrun.ListRuns(root, time.Time{}, true, true)
	if err != nil {
		return err
	}
	for _, run := range runs {
		if slices.Contains(run.Items, item) {
			return &serr.SlicerError{Code: "run_active", Message: fmt.Sprintf(
				"relay run %s is still active on %s; end it with `slicer relay-run end %s --outcome ...`, then run land again",
				run.ID, item, run.ID)}
		}
	}
	return nil
}

// runLand marks a merged slice done, renders render-first, and prints the git
// commands left to run without running them, as Python cmd_land. The actor
// is resolved first, before the git checks, as Python's cmd_land does.
// Python's land then runs check against the landed state (postCheck): silent
// when it passes, exit 1 with the report on stderr when it does not.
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
	if err := refuseActiveRun(st.Root, id); err != nil {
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
	if _, err := emit(ctx, payload, strings.Join(lines, "\n")); err != nil {
		return 0, err
	}
	for _, line := range ops.ChangelogMissingEntries(st, []string{id}) {
		fmt.Fprintln(ctx.Stderr, line)
	}
	return postCheck(ctx, "land")
}

// skeletonHead and skeletonExample are Python's SKELETON_HEAD and
// SKELETON_EXAMPLE; %[1]s is the statuses and %[2]s the sections.
const skeletonHead = "<!--\n" +
	"  A slicer outline. Each `## ` heading is one roadmap item.\n" +
	"\n" +
	"  Optional key lines go directly under the heading:\n" +
	"    key:      case-sensitive filing identity; a retry returns the existing item\n" +
	"    short_title: the roadmap row's short title (default: the heading)\n" +
	"    size:     S, M or L by convention; anything you like\n" +
	"    tree:     which part of the codebase; comma-separated for several\n" +
	"              (`trees:` is the same key)\n" +
	"    findings: a reference back to whatever raised this\n" +
	"    status:   %[1]s\n" +
	"    release_target: the release this item is aimed at, if the project uses them\n" +
	"              (`pass:` is the deprecated name for the same key)\n" +
	"    wave:     the owner's planned wave inside the release target, an integer >= 1\n" +
	"    group:    a phase label rendered above the item\n" +
	"    discovered_from: the ID of the existing item whose work raised this one\n" +
	"    parent:   the ID of an existing item, or the title of another entry here, that\n" +
	"              this one is a child of\n" +
	"    depends:  the title of another item, here or already in the roadmap, or the ID of\n" +
	"              one already there; a title containing commas is matched whole, otherwise\n" +
	"              commas separate several, and repeated lines add more\n" +
	"    importance: 1, 2 or 3; how important (default 2)\n" +
	"    urgency:    1, 2 or 3; how urgent (default 2)\n" +
	"    effort:     1, 2 or 3; optional, omit to leave unset\n" +
	"\n" +
	"  A paragraph after the keys and before the first `###` becomes the slice's\n" +
	"  lead. A lead paragraph that starts with the project's boundary marker is\n" +
	"  the scope boundary, not lead prose; put that paragraph in the lead or in\n" +
	"  one section, not both. Each `### ` heading is a section of the slice; an\n" +
	"  item with no sections is a roadmap row only.\n" +
	"\n" +
	"  Write each Check line as a backticked command with its expected result (or put the\n" +
	"  commands in a fenced code block), or as a `[HUMAN CHECK]` that says what to look at\n" +
	"  and what to see, and name each Failing test in backticks. `slicer check` and `slicer promote` warn when a section has none.\n" +
	"\n" +
	"  This project's configured sections are:\n" +
	"    %[2]s\n" +
	"\n" +
	"  Import with:  slicer import THIS-FILE.md --dry-run\n" +
	"-->\n" +
	"\n" +
	"# Roadmap\n"

const skeletonExample = "\n" +
	"## Parse the config file\n" +
	"size: M\n" +
	"tree: core\n" +
	"findings: G1\n" +
	"importance: 3\n" +
	"urgency: 1\n" +
	"effort: 1\n" +
	"\n" +
	"The loader accepts a missing key and carries on with a zero, so a typo in\n" +
	"the config reads as a deliberate setting.\n" +
	"\n" +
	"%s\n"

// passKeyAliasNote is the stderr line for an outline using the deprecated
// `pass:` key.
const passKeyAliasNote = "slicer: the `pass:` outline key is deprecated; use `release_target:` (same value)."

// pythonPath is str() of a pathlib path: empty and "." components dropped,
// ".." kept, no trailing slash.
func pythonPath(path string) string {
	var parts []string
	for _, part := range strings.Split(path, "/") {
		if part != "" && part != "." {
			parts = append(parts, part)
		}
	}
	joined := strings.Join(parts, "/")
	if strings.HasPrefix(path, "/") {
		return "/" + joined
	}
	if joined == "" {
		return "."
	}
	return joined
}

// outlinePath is where import reads the file the user named: as given when
// absolute, else under --root (or the working directory) with symlinks
// resolved, as Python's Path(root).resolve() / file.
func outlinePath(root, file string) (string, error) {
	if filepath.IsAbs(file) {
		return filepath.FromSlash(pythonPath(filepath.ToSlash(file))), nil
	}
	if root == "" {
		root = "."
	}
	base, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(base); err == nil {
		base = real
	}
	// pathlib prints the platform separator, so join with "/" and convert back.
	return filepath.FromSlash(pythonPath(filepath.ToSlash(base) + "/" + filepath.ToSlash(file))), nil
}

// runImport bulk-loads a markdown outline, as Python cmd_import: --skeleton
// prints a template; --dry-run prints the census and writes nothing; a
// census with problems is printed and refused at exit 1; an outline whose
// every entry is reused by key writes and renders nothing.
func runImport(ctx *Context) (int, error) {
	a := ctx.Args
	if a.Has("legacy_from") {
		return 0, &serr.SlicerError{Code: "wrong_command", Message: "--from belongs to `slicer migrate`, which " +
			"converts an existing markdown slice tree; `slicer import` takes an outline file"}
	}
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	cfg := st.Config
	if a.Bool("skeleton") {
		statuses := make([]string, 0, len(cfg.Statuses))
		for _, s := range cfg.Statuses {
			statuses = append(statuses, s.Key)
		}
		slices.Sort(statuses)
		sections := strings.Join(cfg.Sections, ", ")
		if sections == "" {
			sections = "(none)"
		}
		headings := make([]string, 0, len(cfg.Sections))
		for _, h := range cfg.Sections {
			headings = append(headings, "### "+h)
		}
		text := fmt.Sprintf(skeletonHead, strings.Join(statuses, ", "), sections) +
			fmt.Sprintf(skeletonExample, strings.Join(headings, "\n\n"))
		return emit(ctx, jsonio.Object{{Key: "skeleton", Value: jsonio.String(text)}}, text)
	}
	if !a.Has("file") || a.String("file") == "" {
		return 0, usageError("give an outline file, or --skeleton to print a template")
	}
	path, err := outlinePath(a.String("root"), a.String("file"))
	if err != nil {
		return 0, err
	}
	text, err := readUserFile(path)
	if err != nil {
		return 0, err
	}
	parsed, err := outline.Parse(text, path)
	if err != nil {
		return 0, err
	}
	specs := parsed.Items
	opts := ops.OutlineOptions{Force: a.Bool("force"), IDFloor: ops.IDFloor(st)}
	if parsed.Preamble != "" {
		opts.Preamble = &parsed.Preamble
	}
	aliasUsed := slices.ContainsFunc(specs, func(s *outline.ItemSpec) bool { return s.UsedPassKey })

	dryRun := a.Bool("dry_run")
	report, err := ops.ReportOutline(st, specs, opts)
	if err != nil {
		return 0, err
	}
	// Only an import that files something saves and renders; a refused or
	// all-reused one leaves state and render/ alone, as Python's _no_change.
	if !dryRun && len(report.Problems) == 0 && report.Created > 0 {
		if err := ctx.Mutate(st, func() error {
			var err error
			report, err = ops.ApplyOutline(st, specs, opts)
			return err
		}); err != nil {
			return 0, err
		}
	}

	lines := []string{
		"source     " + path,
		fmt.Sprintf("outline    %d items, %d with slices", report.Items, report.Promoted),
		"status     " + statusTally(st, report.ByStatus),
		fmt.Sprintf("depends    %d edges", report.DependsEdges),
	}
	if report.Preamble != nil {
		lines = append(lines, "preamble   "+strings.ReplaceAll(*report.Preamble, "\n", " "))
	}
	if len(report.OffSchemaSections) > 0 {
		parts := make([]string, 0, len(report.OffSchemaSections))
		for _, c := range report.OffSchemaSections {
			parts = append(parts, fmt.Sprintf("%s %d", c.Key, c.N))
		}
		lines = append(lines, fmt.Sprintf("sections   %d off-schema: %s", len(report.OffSchemaSections), strings.Join(parts, ", ")))
	}
	for _, w := range report.Warnings {
		lines = append(lines, "warn       "+w)
	}
	for _, p := range report.Problems {
		lines = append(lines, "PROBLEM    "+p)
	}
	if len(report.Problems) > 0 {
		lines = append(lines, "refusing to write: fix the problems above, or re-run with --dry-run to inspect")
		if _, err := emit(ctx, report.ToDict(), strings.Join(lines, "\n")); err != nil {
			return 0, err
		}
		return serr.CheckFailed, nil
	}
	lines = append(lines, "added      "+strings.Join(report.IDs, ", "))
	if dryRun {
		lines = append(lines, "nothing written; drop --dry-run to apply")
		if _, err := emit(ctx, report.ToDict(), strings.Join(lines, "\n")); err != nil {
			return 0, err
		}
		if aliasUsed {
			fmt.Fprintln(ctx.Stderr, passKeyAliasNote)
		}
		return 0, nil
	}
	if !a.Bool("render") {
		lines = append(lines, "now run `slicer render`")
	}
	if _, err := emit(ctx, report.ToDict(), strings.Join(lines, "\n")); err != nil {
		return 0, err
	}
	var filed []*model.Item
	for _, e := range report.Entries {
		if !e.Existing {
			filed = append(filed, st.Index.Get(e.ID))
		}
	}
	if aliasUsed {
		fmt.Fprintln(ctx.Stderr, passKeyAliasNote)
	}
	for _, k := range undeclaredPassKeys(st.Index, filed) {
		fmt.Fprintln(ctx.Stderr, undeclaredPassLine(k))
	}
	return 0, nil
}

// statusTally is Python's _status_tally: each status's label and count,
// joined with " · ".
func statusTally(st *store.State, counts []ops.OutlineCount) string {
	parts := make([]string, 0, len(counts))
	for _, c := range counts {
		parts = append(parts, fmt.Sprintf("%s %d", st.Config.StatusLabel(c.Key), c.N))
	}
	return strings.Join(parts, " · ")
}
