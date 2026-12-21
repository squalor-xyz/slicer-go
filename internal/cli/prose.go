package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/config"
	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/output"
	"github.com/squalor-xyz/slicer-go/internal/prose"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// Goals, roadmap prose, the catalog, templates, prompt overrides, config and
// the recommended workflow (Python cli_prose.py, and the prompt commands of
// cli_ai.py). The reads take no lock. prose edit, the catalog writes,
// template set/reset and ai set/reset are wrapped as Python's _mutating and
// always run under the project lock; config locks and is wrapped only when
// it writes, and checks its own flags.
func init() {
	handlers["goals"] = Handler{Run: runGoals}
	handlers["prose/list"] = Handler{Run: runProseList}
	handlers["prose/show"] = Handler{Run: runProseShow}
	handlers["catalog/list"] = Handler{Run: runCatalogList}
	handlers["catalog/show"] = Handler{Run: runCatalogShow}
	handlers["config"] = Handler{Run: runConfig, Locks: configWrites, Mutating: true, ChangesState: configWrites, LockFirst: true, OwnFlagChecks: true}
	handlers["recommended-workflow"] = Handler{Run: runRecommendedWorkflow}
	handlers["template/list"] = Handler{Run: runTemplateList}
	handlers["template/show"] = Handler{Run: runTemplateShow}
	handlers["ai/show"] = Handler{Run: runAiShow}
	for name, run := range map[string]func(*Context) (int, error){
		"prose/edit": runProseEdit, "prose/add-pass": runProseAddPass, "prose/drop-pass": runProseDropPass, "catalog/add": runCatalogAdd, "catalog/edit": runCatalogEdit,
		"catalog/retire": runCatalogRetire, "catalog/move": runCatalogMove, "catalog/cite": runCatalogCite,
		"catalog/uncite": runCatalogUncite, "template/set": runTemplateSet, "template/reset": runTemplateReset,
		"ai/set": runAiSet, "ai/reset": runAiReset,
	} {
		handlers[name] = Handler{Run: run, Locks: alwaysLocks, Mutating: true, ChangesState: alwaysChanges}
	}
}

// configWrites reports whether a config invocation writes: a KEY with a
// VALUE or with --unset, but not both.
func configWrites(a *Args) bool {
	return a.Has("key") && a.Has("value") != a.Bool("unset")
}

// emit writes payload under --json (lean with --lean), else text with the
// newline print adds; empty text writes nothing. Lean output keeps the
// top-level keepEmpty fields even when empty. A collecting context gets the
// shaped payload, or the text, instead.
func emit(ctx *Context, payload jsonio.Value, text string, keepEmpty ...string) (int, error) {
	options := output.Options{JSON: ctx.Args.Bool("json"), Lean: ctx.Args.Bool("lean"), KeepEmpty: keepEmpty}
	if ctx.collect != nil {
		if options.JSON {
			ctx.collect(output.Shape(payload, options))
		} else {
			ctx.collect(jsonio.String(text))
		}
		return 0, nil
	}
	b, err := output.Emit(payload, text, options)
	if err != nil {
		return 0, err
	}
	_, err = ctx.Stdout.Write(b)
	return 0, err
}

func recordsValue(records []model.CatalogRecord) jsonio.Array {
	out := jsonio.Array{}
	for _, r := range records {
		out = append(out, r.ToDict())
	}
	return out
}

// runGoals prints the goals and non-goals prose with the active goal and
// non_goal records, and the retired ones too under --retired.
func runGoals(ctx *Context) (int, error) {
	st, err := ctx.load()
	if err != nil {
		return 0, err
	}
	ix, retired := st.Index, ctx.Args.Bool("retired")
	records := jsonio.Object{}
	var sections []string
	for _, part := range []struct{ label, text, kind string }{
		{"Goals", ix.Goals, "goal"},
		{"Non-goals", ix.NonGoals, "non_goal"},
	} {
		recs := prose.Records(&ix.Catalog, part.kind, retired)
		records = append(records, jsonio.Member{Key: part.kind, Value: recordsValue(recs)})
		lines := []string{part.label + ":"}
		body := prose.GoalsText(part.text)
		if body != "" {
			lines = append(lines, body)
		}
		if len(recs) > 0 {
			if body != "" {
				lines = append(lines, "")
			}
			for _, r := range recs {
				lines = append(lines, prose.RecordLines(r)...)
			}
		}
		if body == "" && len(recs) == 0 {
			lines = append(lines, "  (none set)")
		}
		sections = append(sections, strings.Join(lines, "\n"))
	}
	payload := jsonio.Object{
		{Key: "goals", Value: jsonio.String(ix.Goals)},
		{Key: "non_goals", Value: jsonio.String(ix.NonGoals)},
		{Key: "records", Value: records},
	}
	return emit(ctx, payload, strings.Join(sections, "\n\n"))
}

// runProseList lists every prose block with its line count and preview.
func runProseList(ctx *Context) (int, error) {
	st, err := store.Load(ctx.Args.String("root"))
	if err != nil {
		return 0, err
	}
	payload := jsonio.Array{}
	var lines []string
	for _, b := range prose.Blocks(st.Index) {
		n, preview := prose.Lines(b.Text), prose.Preview(b.Text)
		payload = append(payload, jsonio.Object{
			{Key: "ref", Value: jsonio.String(b.Ref)},
			{Key: "lines", Value: jsonio.Int(n)},
			{Key: "preview", Value: jsonio.String(preview)},
		})
		word := "lines"
		if n == 1 {
			word = "line"
		}
		lines = append(lines, fmt.Sprintf("  %-22s %3d %-5s  %s", b.Ref, n, word, preview))
	}
	return emit(ctx, payload, strings.Join(lines, "\n"))
}

// runProseShow prints one prose block's text.
func runProseShow(ctx *Context) (int, error) {
	st, err := store.Load(ctx.Args.String("root"))
	if err != nil {
		return 0, err
	}
	ref := ctx.Args.String("ref")
	text, err := prose.Resolve(st.Index, ref)
	if err != nil {
		return 0, err
	}
	payload := jsonio.Object{{Key: "ref", Value: jsonio.String(ref)}, {Key: "text", Value: jsonio.String(text)}}
	return emit(ctx, payload, text)
}

// runCatalogList lists the active catalog records grouped by kind, then the
// retired ones of each kind under --retired, optionally of one --kind.
func runCatalogList(ctx *Context) (int, error) {
	st, err := store.Load(ctx.Args.String("root"))
	if err != nil {
		return 0, err
	}
	kind, err := prose.NormalizeKind(ctx.Args.String("kind"))
	if err != nil {
		return 0, err
	}
	records := prose.Records(&st.Index.Catalog, kind, ctx.Args.Bool("retired"))
	text := "no catalog records"
	if len(records) > 0 {
		text = strings.Join(prose.GroupedLines(records), "\n")
	}
	return emit(ctx, recordsValue(records), text)
}

// runCatalogShow prints one record and the items that cite it.
func runCatalogShow(ctx *Context) (int, error) {
	st, err := store.Load(ctx.Args.String("root"))
	if err != nil {
		return 0, err
	}
	record, err := prose.Find(&st.Index.Catalog, ctx.Args.String("id"))
	if err != nil {
		return 0, err
	}
	citedBy := prose.CitedBy(st.Index, record.ID)
	cited := jsonio.Array{}
	for _, id := range citedBy {
		cited = append(cited, jsonio.String(id))
	}
	payload := append(record.ToDict(), jsonio.Member{Key: "cited_by", Value: cited})
	lines := prose.GroupedLines([]model.CatalogRecord{record})
	if len(citedBy) > 0 {
		lines = append(lines, "  cited by: "+strings.Join(citedBy, ", "))
	}
	return emit(ctx, payload, strings.Join(lines, "\n"))
}

func usageError(message string) error { return &serr.SlicerError{Code: "usage", Message: message} }

// runConfig prints the effective config, or the value of one key; a VALUE
// or --unset writes the key (runConfigWrite). --render, --strict and
// --check belong only on a write.
func runConfig(ctx *Context) (int, error) {
	a := ctx.Args
	hasKey, hasValue, unset := a.Has("key"), a.Has("value"), a.Bool("unset")
	if unset && !hasKey {
		return 0, usageError("--unset needs a KEY")
	}
	if unset && hasValue {
		return 0, usageError("--unset takes no VALUE; pass one or the other")
	}
	if hasValue || unset {
		return runConfigWrite(ctx)
	}
	for _, flag := range []string{"render", "strict", "check"} {
		if a.Bool(flag) {
			return 0, usageError("--" + flag + " has no effect on a read; pass a VALUE or --unset to write")
		}
	}
	root, err := store.Discover(a.String("root"))
	if err != nil {
		return 0, err
	}
	cfg, err := config.Load(filepath.Join(root, store.DirName, store.ConfigName))
	if err != nil {
		return 0, err
	}
	effective := cfg.ToDict()
	if !hasKey {
		width := 0
		for _, m := range effective {
			width = max(width, len(m.Key))
		}
		lines := make([]string, 0, len(effective))
		for _, m := range effective {
			lines = append(lines, fmt.Sprintf("%-*s  %s", width, m.Key, configText(m.Value, ", ")))
		}
		return emit(ctx, effective, strings.Join(lines, "\n"))
	}
	key := a.String("key")
	value, err := config.Lookup(effective, key)
	if err != nil {
		return 0, err
	}
	if !strings.Contains(key, ".") && key != "commit_render" {
		stored, err := storedTopLevel(filepath.Join(root, store.DirName, store.ConfigName), key)
		if err != nil {
			return 0, err
		}
		if !stored {
			// config.json does not store the key, so it is (unset) even when
			// the effective config has a default for it. Lean output keeps the
			// null value.
			unset := jsonio.Object{{Key: "key", Value: jsonio.String(key)}, {Key: "value", Value: jsonio.Null{}}}
			return emit(ctx, unset, "(unset)", "value")
		}
	}
	payload := jsonio.Object{{Key: "key", Value: jsonio.String(key)}, {Key: "value", Value: value}}
	return emit(ctx, payload, configText(value, "\n"))
}

// storedTopLevel reports whether the config file at path stores key as a
// top-level member, so an absent key is told apart from a stored null or "".
func storedTopLevel(path, key string) (bool, error) {
	raw, err := jsonio.Read(path)
	if err != nil {
		return false, err
	}
	object, ok := raw.(jsonio.Object)
	if !ok {
		return false, nil
	}
	_, stored := lookupMember(object, key)
	return stored, nil
}

// lookupMember returns obj's member key and whether it is there.
func lookupMember(obj jsonio.Object, key string) (jsonio.Value, bool) {
	for _, m := range obj {
		if m.Key == key {
			return m.Value, true
		}
	}
	return nil, false
}

// configText writes a config value as text: a string as it is, a number,
// true or false, null, an object as compact JSON, and a list's items so
// written joined by sep.
func configText(v jsonio.Value, sep string) string {
	switch v := v.(type) {
	case jsonio.String:
		return string(v)
	case jsonio.Bool:
		return strconv.FormatBool(bool(v))
	case jsonio.Null:
		return "null"
	case jsonio.Array:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			parts = append(parts, configText(item, sep))
		}
		return strings.Join(parts, sep)
	}
	b, err := jsonio.EncodeCompact(v)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(string(b), "\n")
}

// runRecommendedWorkflow prints the embedded recommended project workflow
// as it is, adding no newline. It reads no project.
func runRecommendedWorkflow(ctx *Context) (int, error) {
	if !ctx.Args.Bool("json") {
		_, err := io.WriteString(ctx.Stdout, prose.RecommendedWorkflow)
		return 0, err
	}
	return emit(ctx, jsonio.Object{{Key: "workflow", Value: jsonio.String(prose.RecommendedWorkflow)}}, "")
}

// orNull is v, or JSON null for none.
func orNull(v jsonio.Value) jsonio.Value {
	if v == nil {
		return jsonio.Null{}
	}
	return v
}

// configShown is a value in a config write's one-line report: (unset) for
// none, an empty string or list as JSON so it stays visible, anything else
// as a read prints it in the key list.
func configShown(v jsonio.Value) string {
	switch v := v.(type) {
	case nil:
		return "(unset)"
	case jsonio.String:
		if v == "" {
			return `""`
		}
	case jsonio.Array:
		if len(v) == 0 {
			return "[]"
		}
	}
	return configText(v, ", ")
}

// runConfigWrite sets one key, or removes it under --unset, as Python's
// config write: --strict and --check need --render (usage), then the change
// is planned (ops.PlanConfigSet). A write that leaves config.json as it is
// writes, logs and renders nothing and says the key already has its value;
// otherwise it reports the old and new effective values, with "(default)"
// after an --unset that left a default. JSON is {key, value, previous}.
func runConfigWrite(ctx *Context) (int, error) {
	a := ctx.Args
	for _, flag := range []string{"strict", "check"} {
		if a.Bool(flag) && !a.Bool("render") {
			return 0, usageError("--" + flag + " has no effect without --render")
		}
	}
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	key := a.String("key")
	change, err := ops.PlanConfigSet(st, key, optional(a, "value"))
	if err != nil {
		return 0, err
	}
	text := key + " is already " + configShown(change.Value)
	if change.Changed {
		if err := ctx.Mutate(st, func() error { return change.Apply(st) }); err != nil {
			return 0, err
		}
		text = key + ": " + configShown(change.Previous) + " -> " + configShown(change.Value)
		if a.Bool("unset") && change.Value != nil {
			text += " (default)"
		}
	}
	payload := jsonio.Object{
		{Key: "key", Value: jsonio.String(key)},
		{Key: "value", Value: orNull(change.Value)},
		{Key: "previous", Value: orNull(change.Previous)},
	}
	return emit(ctx, payload, text)
}

// runProseEdit replaces one roadmap prose block, as Python cmd_prose_edit:
// an unknown block is refused before the body is read; with no body source
// the editor opens on the current text. The same text is reported unchanged
// and saves nothing.
func runProseEdit(ctx *Context) (int, error) {
	a := ctx.Args
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	ref := a.String("ref")
	current, err := prose.Resolve(st.Index, ref)
	if err != nil {
		return 0, err
	}
	body, err := bodyFrom(ctx, current)
	if err != nil {
		return 0, err
	}
	if body == nil {
		return 0, &serr.SlicerError{Code: "editor_aborted", Message: "editor exited non-zero; roadmap unchanged"}
	}
	changed := *body != current
	if err := ctx.Mutate(st, func() error {
		if !changed {
			return nil
		}
		return ops.EditProse(st, ref, *body)
	}); err != nil {
		return 0, err
	}
	payload := jsonio.Object{{Key: "ref", Value: jsonio.String(ref)}, {Key: "changed", Value: jsonio.Bool(changed)}}
	if !changed {
		return emit(ctx, payload, ref+" unchanged")
	}
	return emit(ctx, payload, hinted(a, "updated "+ref))
}

// runProseAddPass declares a release target (Python cmd_prose_add_pass).
func runProseAddPass(ctx *Context) (int, error) {
	a := ctx.Args
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	var after *string
	if a.Has("after") {
		value := a.String("after")
		after = &value
	}
	var info *model.PassInfo
	if err := ctx.Mutate(st, func() error {
		info, err = ops.AddPass(st, a.String("key"), a.String("heading"), after)
		return err
	}); err != nil {
		return 0, err
	}
	count := 0
	for n := range st.Index.Items {
		if st.Index.Items[n].PassKey == info.Key {
			count++
		}
	}
	text := fmt.Sprintf("created pass %s for %d existing item(s)", info.Key, count)
	if count == 0 {
		text = fmt.Sprintf("created pass %s (no items yet); file items with `slicer add --release-target %s`", info.Key, info.Key)
	}
	return emit(ctx, info.ToDict(), text)
}

// runProseDropPass removes an empty release target (Python
// cmd_prose_drop_pass).
func runProseDropPass(ctx *Context) (int, error) {
	a := ctx.Args
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	key := a.String("key")
	if err := ctx.Mutate(st, func() error { return ops.DropPass(st, key) }); err != nil {
		return 0, err
	}
	return emit(ctx, jsonio.Object{{Key: "key", Value: jsonio.String(key)}, {Key: "dropped", Value: jsonio.Bool(true)}},
		"dropped pass "+key)
}

// catalogBody is a record body from at most one of --body, --file and
// --stdin, with trailing newlines stripped from a file or stdin; none is an
// empty body.
func catalogBody(ctx *Context) (string, error) {
	a := ctx.Args
	given := 0
	for _, has := range []bool{a.Has("body"), a.Has("file"), a.Bool("stdin")} {
		if has {
			given++
		}
	}
	if given > 1 {
		return "", usageError("choose only one of --body, --file, or --stdin")
	}
	switch {
	case a.Has("body"):
		return a.String("body"), nil
	case a.String("file") != "":
		text, err := readUserFile(a.String("file"))
		return strings.TrimRight(text, "\n"), err
	case a.Bool("stdin"):
		data, err := io.ReadAll(ctx.Stdin)
		return strings.TrimRight(jsonio.UniversalNewlines(string(data)), "\n"), err
	}
	return "", nil
}

// runCatalogAdd files a catalog record under the catalog's own next id, as
// Python cmd_catalog_add.
func runCatalogAdd(ctx *Context) (int, error) {
	a := ctx.Args
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	body, err := catalogBody(ctx)
	if err != nil {
		return 0, err
	}
	floor := ops.CatalogIDFloor(st)
	var record *model.CatalogRecord
	if err := ctx.Mutate(st, func() error {
		var err error
		record, err = ops.CatalogAdd(st, a.String("kind"), a.String("title"), body, floor)
		return err
	}); err != nil {
		return 0, err
	}
	return emit(ctx, record.ToDict(), "added "+record.ID+"  "+record.Kind+"  "+record.Title)
}

// runCatalogEdit replaces an active record's title, body or both, as Python
// cmd_catalog_edit; with neither given the editor opens on the body.
func runCatalogEdit(ctx *Context) (int, error) {
	a := ctx.Args
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	id := a.String("id")
	record, err := prose.Find(&st.Index.Catalog, id)
	if err != nil {
		return 0, err
	}
	if record.Status != "active" {
		return 0, &serr.SlicerError{Code: "state", Message: record.ID + " is retired; a retired record stays as it was"}
	}
	title := optional(a, "title")
	var body *string
	switch {
	case a.Has("body") || a.Has("file") || a.Bool("stdin"):
		text, err := catalogBody(ctx)
		if err != nil {
			return 0, err
		}
		body = &text
	case title == nil:
		if body, err = viaEditor(record.Body); err != nil {
			return 0, err
		}
		if body == nil {
			return 0, &serr.SlicerError{Code: "editor_aborted", Message: "editor exited non-zero; catalog unchanged"}
		}
	}
	var updated *model.CatalogRecord
	if err := ctx.Mutate(st, func() error {
		var err error
		updated, err = ops.CatalogEdit(st, id, title, body)
		return err
	}); err != nil {
		return 0, err
	}
	return emit(ctx, updated.ToDict(), "updated "+updated.ID)
}

// runCatalogRetire retires a record in place, as Python cmd_catalog_retire.
func runCatalogRetire(ctx *Context) (int, error) {
	a := ctx.Args
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	var record *model.CatalogRecord
	if err := ctx.Mutate(st, func() error {
		var err error
		record, err = ops.CatalogRetire(st, a.String("id"), a.String("reason"), a.String("successor"))
		return err
	}); err != nil {
		return 0, err
	}
	return emit(ctx, record.ToDict(), "retired "+record.ID)
}

// runCatalogMove moves a record within its kind, as Python cmd_catalog_move.
func runCatalogMove(ctx *Context) (int, error) {
	a := ctx.Args
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	var record *model.CatalogRecord
	if err := ctx.Mutate(st, func() error {
		var err error
		record, err = ops.CatalogMove(st, a.String("id"), optional(a, "before"), optional(a, "after"))
		return err
	}); err != nil {
		return 0, err
	}
	return emit(ctx, record.ToDict(), "moved "+record.ID)
}

// citedText is "ID cites C01, C02", or "ID cites nothing".
func citedText(it *model.Item) string {
	cited := "nothing"
	if len(it.Cites) > 0 {
		cited = strings.Join(it.Cites, ", ")
	}
	return it.ID + " cites " + cited
}

// withChanged is an item's JSON with the "changed" marker cite and uncite
// print.
func withChanged(it *model.Item, changed bool) jsonio.Object {
	return append(it.ToDict(), jsonio.Member{Key: "changed", Value: jsonio.Bool(changed)})
}

// runCatalogCite adds catalog citations to an item, as Python
// cmd_catalog_cite. Ids the item already cites change nothing, and then
// nothing is written or rendered.
func runCatalogCite(ctx *Context) (int, error) {
	a := ctx.Args
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	itemID, recordIDs := a.String("item"), a.Strings("ids")
	added, err := ops.CitesToAdd(st, itemID, recordIDs)
	if err != nil {
		return 0, err
	}
	if len(added) == 0 {
		it := st.Index.Get(itemID)
		return emit(ctx, withChanged(it, false), it.ID+" unchanged")
	}
	var it *model.Item
	if err := ctx.Mutate(st, func() error {
		var err error
		it, err = ops.CatalogCite(st, itemID, recordIDs)
		return err
	}); err != nil {
		return 0, err
	}
	return emit(ctx, withChanged(it, true), citedText(it))
}

// runCatalogUncite drops catalog citations from an item, as Python
// cmd_catalog_uncite.
func runCatalogUncite(ctx *Context) (int, error) {
	a := ctx.Args
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	var it *model.Item
	if err := ctx.Mutate(st, func() error {
		var err error
		it, err = ops.CatalogUncite(st, a.String("item"), a.Strings("ids"))
		return err
	}); err != nil {
		return 0, err
	}
	return emit(ctx, withChanged(it, true), citedText(it))
}

// textSource is the exact text of a template or prompt write: the bytes of
// --file or of stdin, exactly one of them, as UTF-8 (else code io).
func textSource(ctx *Context, noun string) (string, error) {
	a := ctx.Args
	if a.Has("file") == a.Bool("stdin") {
		return "", usageError("give the " + noun + " text with exactly one of --file FILE or --stdin")
	}
	path := a.String("file")
	var data []byte
	var err error
	if a.Bool("stdin") {
		path = "<stdin>"
		data, err = io.ReadAll(ctx.Stdin)
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return "", &serr.SlicerError{Code: "io", Message: err.Error()}
	}
	if detail := jsonio.UTF8Error(data); detail != "" {
		return "", &serr.SlicerError{Code: "io", Message: path + ": not valid UTF-8: " + detail}
	}
	return string(data), nil
}

// emitRaw prints text as it is under no --json, adding no newline, else
// payload.
func emitRaw(ctx *Context, payload jsonio.Value, text string) (int, error) {
	if !ctx.Args.Bool("json") {
		_, err := io.WriteString(ctx.Stdout, text)
		return 0, err
	}
	return emit(ctx, payload, "")
}

// runTemplateList lists each template and whether the project's copy is
// missing or differs from the built-in one (Python cmd_template_list). It does
// not load the project's state.
func runTemplateList(ctx *Context) (int, error) {
	root, err := store.Discover(ctx.Args.String("root"))
	if err != nil {
		return 0, err
	}
	width := 0
	for _, name := range render.TemplateNames {
		width = max(width, len(name))
	}
	payload := jsonio.Array{}
	var lines []string
	for _, name := range render.TemplateNames {
		text, err := store.ReadTemplateExact(root, name)
		if err != nil {
			return 0, err
		}
		customized, word := render.IsCustomized(name, text), "default"
		switch {
		case text == nil:
			word = "missing"
		case customized:
			word = "customized"
		}
		payload = append(payload, jsonio.Object{
			{Key: "name", Value: jsonio.String(name)},
			{Key: "customized", Value: jsonio.Bool(customized)},
			{Key: "missing", Value: jsonio.Bool(text == nil)},
		})
		lines = append(lines, fmt.Sprintf("%-*s  %s", width, name, word))
	}
	return emit(ctx, payload, strings.Join(lines, "\n"))
}

// runTemplateShow prints a template byte for byte: the project's copy, or
// the built-in one under --default, which needs no project. JSON is
// {name, text}.
func runTemplateShow(ctx *Context) (int, error) {
	a := ctx.Args
	name := a.String("name")
	if err := render.Require(name); err != nil {
		return 0, err
	}
	text := render.Default(name)
	if !a.Bool("default") {
		root, err := store.Discover(a.String("root"))
		if err != nil {
			return 0, err
		}
		if text, err = render.RequireTemplateText(root, name); err != nil {
			return 0, err
		}
	}
	return emitRaw(ctx, jsonio.Object{{Key: "name", Value: jsonio.String(name)}, {Key: "text", Value: jsonio.String(text)}}, text)
}

// templateWrite applies a planned template write and reports it, as Python
// _template_write: a plan that changes nothing writes and renders nothing.
func templateWrite(ctx *Context, st *store.State, change *ops.TemplateChange, verb string) (int, error) {
	text := change.Name + " is already the default"
	if change.Customized {
		text = change.Name + " is already that text"
	}
	if change.Changed {
		if err := ctx.Mutate(st, func() error { return change.Apply(st) }); err != nil {
			return 0, err
		}
		text = hinted(ctx.Args, verb+" "+change.Name)
	}
	return emit(ctx, jsonio.Object{
		{Key: "name", Value: jsonio.String(change.Name)},
		{Key: "changed", Value: jsonio.Bool(change.Changed)},
		{Key: "customized", Value: jsonio.Bool(change.Customized)},
	}, text)
}

// runTemplateSet replaces a project template with the exact text of --file
// or stdin, as Python cmd_template_set.
func runTemplateSet(ctx *Context) (int, error) {
	a := ctx.Args
	name := a.String("name")
	if err := render.Require(name); err != nil {
		return 0, err
	}
	text, err := textSource(ctx, "template")
	if err != nil {
		return 0, err
	}
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	change, err := ops.PlanTemplateSet(st, name, text)
	if err != nil {
		return 0, err
	}
	return templateWrite(ctx, st, change, "replaced")
}

// runTemplateReset restores a template's built-in text, as Python
// cmd_template_reset.
func runTemplateReset(ctx *Context) (int, error) {
	a := ctx.Args
	name := a.String("name")
	if err := render.Require(name); err != nil {
		return 0, err
	}
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	change, err := ops.PlanTemplateReset(st, name)
	if err != nil {
		return 0, err
	}
	return templateWrite(ctx, st, change, "reset")
}

// runAiShow prints a prompt byte for byte: the project's override, else the
// built-in text, which --default always prints. Outside a project, or when
// its config does not load, the built-in is printed without a warning; an
// override that cannot be read is code io. JSON is {name, text, customized}.
func runAiShow(ctx *Context) (int, error) {
	a := ctx.Args
	name := a.String("name")
	if err := ops.RequirePrompt(name); err != nil {
		return 0, err
	}
	text, customized := prose.Prompt(name), false
	if !a.Bool("default") {
		if root, err := store.Discover(a.String("root")); err == nil {
			if _, err := config.Load(filepath.Join(root, store.DirName, store.ConfigName)); err == nil {
				override, err := store.ReadPromptExact(root, name)
				if err != nil {
					return 0, err
				}
				if override != nil {
					text, customized = *override, true
				}
			}
		}
	}
	return emitRaw(ctx, jsonio.Object{
		{Key: "name", Value: jsonio.String(name)},
		{Key: "text", Value: jsonio.String(text)},
		{Key: "customized", Value: jsonio.Bool(customized)},
	}, text)
}

// promptWrite applies a planned prompt write and reports it, as Python
// _prompt_write; a prompt is never rendered, so the text has no render hint.
func promptWrite(ctx *Context, st *store.State, change *ops.PromptChange) (int, error) {
	text := change.Name + " is already the default"
	switch {
	case change.Changed:
		if err := ctx.Mutate(st, func() error { return change.Apply(st) }); err != nil {
			return 0, err
		}
		text = "replaced " + change.Name
		if !change.Customized {
			text = "reset " + change.Name
		}
	case change.Customized:
		text = change.Name + " is already that text"
	}
	return emit(ctx, jsonio.Object{
		{Key: "name", Value: jsonio.String(change.Name)},
		{Key: "changed", Value: jsonio.Bool(change.Changed)},
		{Key: "customized", Value: jsonio.Bool(change.Customized)},
	}, text)
}

// runAiSet overrides a prompt with the exact text of --file or stdin, as
// Python cmd_ai_set.
func runAiSet(ctx *Context) (int, error) {
	a := ctx.Args
	name := a.String("name")
	if err := ops.RequirePrompt(name); err != nil {
		return 0, err
	}
	text, err := textSource(ctx, "prompt")
	if err != nil {
		return 0, err
	}
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	change, err := ops.PlanPromptSet(st, name, text)
	if err != nil {
		return 0, err
	}
	return promptWrite(ctx, st, change)
}

// runAiReset removes a prompt override, as Python cmd_ai_reset.
func runAiReset(ctx *Context) (int, error) {
	a := ctx.Args
	name := a.String("name")
	if err := ops.RequirePrompt(name); err != nil {
		return 0, err
	}
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	change, err := ops.PlanPromptReset(st, name)
	if err != nil {
		return 0, err
	}
	return promptWrite(ctx, st, change)
}
