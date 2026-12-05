package cli

import (
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/config"
	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/output"
	"github.com/squalor-xyz/slicer-go/internal/prose"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// The read side of goals, roadmap prose, the catalog, config and the
// recommended workflow. None of them takes the project lock.
func init() {
	handlers["goals"] = Handler{Run: runGoals}
	handlers["prose/list"] = Handler{Run: runProseList}
	handlers["prose/show"] = Handler{Run: runProseShow}
	handlers["catalog/list"] = Handler{Run: runCatalogList}
	handlers["catalog/show"] = Handler{Run: runCatalogShow}
	handlers["config"] = Handler{Run: runConfig}
	handlers["recommended-workflow"] = Handler{Run: runRecommendedWorkflow}
}

// emit writes payload under --json (lean with --lean), else text with the
// newline print adds; empty text writes nothing. Lean output keeps the
// top-level keepEmpty fields even when empty.
func emit(ctx *Context, payload jsonio.Value, text string, keepEmpty ...string) (int, error) {
	b, err := output.Emit(payload, text, output.Options{JSON: ctx.Args.Bool("json"), Lean: ctx.Args.Bool("lean"),
		KeepEmpty: keepEmpty})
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
	st, err := store.Load(ctx.Args.String("root"))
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

// runConfig prints the effective config, or the value of one key. A VALUE
// or --unset is a write, which slicer-go does not implement yet; --render,
// --strict and --check belong only on a write.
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
		return 0, &serr.SlicerError{Code: "not_implemented",
			Message: "slicer-go does not implement writes through `slicer config` yet"}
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
	payload := jsonio.Object{{Key: "key", Value: jsonio.String(key)}, {Key: "value", Value: value}}
	if _, stored := lookupMember(effective, key); !strings.Contains(key, ".") && !stored {
		// A top-level key the effective config lacks, such as an unset
		// relay_contract: (unset), and lean output keeps its null value.
		return emit(ctx, payload, "(unset)", "value")
	}
	return emit(ctx, payload, configText(value, "\n"))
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
