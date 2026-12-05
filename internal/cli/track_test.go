package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// TestAdd_KeyRetry_ReturnsExisting: a second `add --key K` finds the item
// the first filed under K, prints `existing ID TITLE`, exits 0 and adds
// nothing: index.json and the history stay byte for byte as they were.
func TestAdd_KeyRetry_ReturnsExisting(t *testing.T) {
	root := t.TempDir()
	writeProject(t, root)
	if code, out, errOut := run(t, "add", "First", "--key", "K", "--root", root); code != 0 || out != "added S10  First\n" {
		t.Fatalf("first add = %d, %q, %q", code, out, errOut)
	}
	dir := filepath.Join(root, store.DirName)
	index := readFile(t, filepath.Join(dir, store.IndexName))
	history := readFile(t, filepath.Join(dir, store.LogName))
	code, out, errOut := run(t, "add", "Second", "--key", "K", "--root", root)
	if code != 0 || out != "existing S10  First\n" || errOut != "" {
		t.Errorf("retry = %d, %q, %q; want 0, %q, no stderr", code, out, errOut, "existing S10  First\n")
	}
	if got := readFile(t, filepath.Join(dir, store.IndexName)); got != index {
		t.Errorf("the retry changed index.json:\n%s", got)
	}
	if got := readFile(t, filepath.Join(dir, store.LogName)); got != history {
		t.Errorf("the retry changed the history:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(dir, store.RenderDirName)); err == nil {
		t.Error("add without --render rendered")
	}
}

// trackProject is a project with three open items, S01 to S03.
func trackProject(t *testing.T, items ...model.Item) string {
	t.Helper()
	root := t.TempDir()
	if len(items) == 0 {
		items = []model.Item{
			{ID: "S01", Title: "One", ShortTitle: jsonio.String("One"), Status: "open", Importance: 2, Urgency: 2},
			{ID: "S02", Title: "Two", ShortTitle: jsonio.String("Two"), Status: "open", Importance: 2, Urgency: 2},
			{ID: "S03", Title: "Three", ShortTitle: jsonio.String("Three"), Status: "open", Importance: 2, Urgency: 2},
		}
	}
	writeProject(t, root, items...)
	for _, name := range render.TemplateNames {
		writeFile(t, filepath.Join(root, store.DirName, store.TemplatesDirName, name), render.Default(name))
	}
	return root
}

func history(t *testing.T, root string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, store.DirName, store.LogName))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

// TestMutating_RenderSummary: after a wrapped mutation renders, the
// dispatcher prints "rendered N file(s)": to stdout, to stderr under
// --print-id, and not at all under --json.
func TestMutating_RenderSummary(t *testing.T) {
	root := trackProject(t)
	code, out, errOut := run(t, "add", "Four", "--importance", "3", "--render", "--root", root)
	if code != 0 || out != "added S10  Four\nrendered 2 file(s)\n" || errOut != "" {
		t.Errorf("add --render = %d, %q, %q", code, out, errOut)
	}
	code, out, errOut = run(t, "add", "Five", "--importance", "3", "--print-id", "--render", "--root", root)
	if code != 0 || out != "S11\n" || errOut != "rendered 2 file(s)\n" {
		t.Errorf("add --print-id --render = %d, %q, %q", code, out, errOut)
	}
	code, out, errOut = run(t, "sort", "--json", "--render", "--root", root)
	if code != 0 || strings.Contains(out+errOut, "rendered") {
		t.Errorf("sort --json --render = %d, %q, %q; want no rendered line", code, out, errOut)
	}
	// --strict renders first and reports the count the same way.
	code, out, errOut = run(t, "move", "S11", "--to", "1", "--render", "--strict", "--root", root)
	if code != 0 || out != "S11 is now at position 1\nrendered 2 file(s)\n" || errOut != "" {
		t.Errorf("move --render --strict = %d, %q, %q", code, out, errOut)
	}
	// Without --render nothing renders and no count prints.
	code, out, _ = run(t, "move", "S11", "--to", "2", "--root", root)
	if code != 0 || out != "S11 is now at position 2\n" {
		t.Errorf("move = %d, %q", code, out)
	}
}

// TestMutating_RenderFailure_SavedExitsOne: when --render fails after the
// save, the handler's result still prints, stderr says the change was saved
// and names `slicer render`, and the exit is 1.
func TestMutating_RenderFailure_SavedExitsOne(t *testing.T) {
	root := trackProject(t)
	writeFile(t, filepath.Join(root, store.DirName, store.TemplatesDirName, "roadmap.md"), "{{nope}}\n")
	code, out, errOut := run(t, "set", "S01", "--title", "Renamed", "--render", "--root", root)
	want := "slicer: saved, but render failed: template uses {{nope}}, which is not a known placeholder; run `slicer render`\n"
	if code != 1 || out != "updated S01\n" || errOut != want {
		t.Errorf("set --render = %d, %q, %q; want 1, %q, %q", code, out, errOut, "updated S01\n", want)
	}
	if !strings.Contains(readFile(t, filepath.Join(root, store.DirName, store.IndexName)), `"title": "Renamed"`) {
		t.Error("the change was not saved")
	}
	// Under --strict the same failure saves nothing and is the error.
	code, out, errOut = run(t, "set", "S02", "--title", "Kept", "--render", "--strict", "--root", root)
	if code != 2 || out != "" || errOut != "slicer: template uses {{nope}}, which is not a known placeholder\n" {
		t.Errorf("set --render --strict = %d, %q, %q", code, out, errOut)
	}
	if strings.Contains(readFile(t, filepath.Join(root, store.DirName, store.IndexName)), `"title": "Kept"`) {
		t.Error("a failed --strict render saved the change")
	}
}

// TestSet_FieldsHistoryAndShortTitle: set records what changed, in the
// order given, and a short title that still matched the title follows it.
func TestSet_FieldsHistoryAndShortTitle(t *testing.T) {
	root := trackProject(t)
	code, out, errOut := run(t, "set", "S01", "--title", "Uno", "--status", "started", "--effort", "2", "--root", root)
	if code != 0 || out != "updated S01\n" || errOut != "" {
		t.Fatalf("set = %d, %q, %q", code, out, errOut)
	}
	want := `"item": "S01", "action": "set", "from": "open", "to": "started", ` +
		`"note": "title One→Uno; status open→started; effort -→2; short_title One→Uno"}`
	if h := history(t, root); !strings.Contains(h, want) {
		t.Errorf("history = %s; want %s", h, want)
	}
	// A set to the same value records the field names.
	run(t, "set", "S01", "--group", "", "--root", root)
	if h := history(t, root); !strings.Contains(h, `"from": "", "to": "", "note": "group"}`) {
		t.Errorf("no-op history = %s", h)
	}
}

// TestSet_AdjustFlags: --add-flag and --remove-flag change the list in
// place, and an adjustment every item already matches saves and records
// nothing.
func TestSet_AdjustFlags(t *testing.T) {
	root := trackProject(t)
	if code, _, errOut := run(t, "set", "S01", "S02", "--add-flag", "x", "--root", root); code != 0 {
		t.Fatalf("add-flag = %d, %q", code, errOut)
	}
	before := history(t, root)
	if !strings.Contains(before, `"note": "flags -→x"`) {
		t.Errorf("history = %s", before)
	}
	index := readFile(t, filepath.Join(root, store.DirName, store.IndexName))
	code, out, _ := run(t, "set", "S01", "S02", "--add-flag", "x", "--root", root)
	if code != 0 || out != "updated S01\nupdated S02\n" {
		t.Errorf("repeat add-flag = %d, %q", code, out)
	}
	if history(t, root) != before || readFile(t, filepath.Join(root, store.DirName, store.IndexName)) != index {
		t.Error("a no-op flag adjustment saved or recorded")
	}
	// In a batch, only the items whose flags changed get a history line.
	run(t, "set", "S01", "--add-flag", "y", "--root", root)
	before = history(t, root)
	run(t, "set", "S01", "S02", "--add-flag", "y", "--root", root)
	if added := strings.TrimPrefix(history(t, root), before); strings.Contains(added, `"S01"`) ||
		!strings.Contains(added, `"item": "S02", "action": "set", "from": "", "to": "", "note": "flags x→x,y"`) {
		t.Errorf("batch flag history = %s; want only S02's line", added)
	}
	if code, _, errOut := run(t, "set", "S01", "--add-flag", "y", "--flag", "z", "--root", root); code != 2 ||
		errOut != "slicer: cannot combine --add-flag or --remove-flag with --flag or --no-flags\n" {
		t.Errorf("--add-flag with --flag = %d, %q", code, errOut)
	}
}

// TestSet_BatchFromStdin: "-" reads the ids from stdin and prints a JSON
// array, even for one id.
func TestSet_BatchFromStdin(t *testing.T) {
	root := trackProject(t)
	var stdout, stderr bytes.Buffer
	d := &Dispatcher{Root: Root(), Handlers: handlers, Stdin: strings.NewReader(" S02\nS03 S02\n")}
	code := d.Run([]string{"set", "-", "--size", "S", "--json", "--lean", "--root", root}, &stdout, &stderr)
	if code != 0 || !strings.HasPrefix(stdout.String(), `[{"id":"S02"`) || strings.Count(stdout.String(), `"id":`) != 2 {
		t.Errorf("set - = %d, %q, %q", code, stdout.String(), stderr.String())
	}
}

// TestSet_CatalogRecordHint: an id that is a catalog record names
// `slicer catalog show`; the code stays no_such_item.
func TestSet_CatalogRecordHint(t *testing.T) {
	root := trackProject(t)
	path := filepath.Join(root, store.DirName, store.IndexName)
	ix := &model.Index{Version: model.SchemaVersion, IDPrefix: "S", IDWidth: 2, NextID: 10,
		Items: []model.Item{{ID: "S01", Title: "One", Status: "open", Importance: 2, Urgency: 2}},
		Catalog: model.Catalog{NextID: 2, IDPrefix: "C", IDWidth: 2,
			Records: []model.CatalogRecord{{ID: "C01", Kind: "decision", Title: "D", Status: "active"}}}}
	if err := jsonio.WriteJSON(path, ix.ToDict()); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run(t, "set", "C01", "--size", "S", "--json", "--root", root)
	want := "no such item: C01 is a decision catalog record, not a roadmap item; run `slicer catalog show C01`"
	if code != 2 || errOut != "slicer: "+want+"\n" || !strings.Contains(out, `"code": "no_such_item"`) {
		t.Errorf("set C01 = %d, %q, %q", code, out, errOut)
	}
}

// TestSet_StatusMovesSliceAndClearsClaim: a done status moves the slice
// file into the done folder, keeps it in step with the item and drops the
// claim.
func TestSet_StatusMovesSliceAndClearsClaim(t *testing.T) {
	root := trackProject(t, model.Item{ID: "S01", Title: "One", Status: "started", HasSlice: true,
		ClaimOwner: "kim", ClaimAt: "2026-01-01T00:00:00Z", Importance: 2, Urgency: 2})
	b, err := jsonio.Encode((&model.Slice{ID: "S01", Title: "One"}).ToDict())
	if err != nil {
		t.Fatal(err)
	}
	slices := filepath.Join(root, store.DirName, store.SlicesDirName)
	writeFile(t, filepath.Join(slices, "S01.json"), string(b))
	if code, _, errOut := run(t, "set", "S01", "--status", "done", "--size", "M", "--root", root); code != 0 {
		t.Fatalf("set = %d, %q", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(slices, "S01.json")); err == nil {
		t.Error("the slice stayed in the open folder")
	}
	if moved := readFile(t, filepath.Join(slices, "done", "S01.json")); !strings.Contains(moved, `"size": "M"`) {
		t.Errorf("done/S01.json = %s; want the synced size", moved)
	}
	index := readFile(t, filepath.Join(root, store.DirName, store.IndexName))
	if !strings.Contains(index, `"claim": null`) {
		t.Errorf("the claim was kept: %s", index)
	}
	if h := history(t, root); !strings.Contains(h, `"from": "started", "to": "done"`) {
		t.Errorf("history = %s", h)
	}
}

// TestMove_Positions: --to, --before and --after place the item and record
// the move; an out-of-range position is a usage error.
func TestMove_Positions(t *testing.T) {
	root := trackProject(t)
	for _, c := range []struct {
		args []string
		out  string
	}{
		{[]string{"S03", "--to", "1"}, "S03 is now at position 1\n"},
		{[]string{"S03", "--after", "S02"}, "S03 is now at position 3\n"},
		{[]string{"S01", "--before", "S01"}, "S01 is now at position 1\n"},
		{[]string{"S01", "--before", "S03"}, "S01 is now at position 2\n"},
	} {
		code, out, errOut := run(t, append(append([]string{"move"}, c.args...), "--root", root)...)
		if code != 0 || out != c.out {
			t.Errorf("move %v = %d, %q, %q; want %q", c.args, code, out, errOut, c.out)
		}
	}
	if h := history(t, root); !strings.Contains(h, `"item": "S03", "action": "move", "from": "3", "to": "1"`) {
		t.Errorf("history = %s", h)
	}
	code, _, errOut := run(t, "move", "S01", "--to", "9", "--root", root)
	if code != 2 || errOut != "slicer: position 9 is out of range 1..3\n" {
		t.Errorf("move --to 9 = %d, %q", code, errOut)
	}
	code, _, errOut = run(t, "move", "S01", "--root", root)
	if code != 2 || errOut != "slicer: move needs --before, --after or --to\n" {
		t.Errorf("move without a place = %d, %q", code, errOut)
	}
}

// TestSort_ByScoreAndEffort: sort orders by effective score or by effort,
// stably, and says when nothing moved.
func TestSort_ByScoreAndEffort(t *testing.T) {
	two, three := 2, 3
	root := trackProject(t,
		model.Item{ID: "S01", Title: "Low", Status: "open", Importance: 1, Urgency: 1, Effort: &three},
		model.Item{ID: "S02", Title: "High", Status: "open", Importance: 3, Urgency: 3},
		model.Item{ID: "S03", Title: "Mid", Status: "open", Importance: 2, Urgency: 2, Effort: &two})
	if code, out, _ := run(t, "sort", "--root", root); code != 0 || out != "sorted by score: 3 item(s) moved\n" {
		t.Errorf("sort = %d, %q", code, out)
	}
	if code, out, _ := run(t, "sort", "--root", root); code != 0 || out != "already sorted by score\n" {
		t.Errorf("sort again = %d, %q", code, out)
	}
	if code, out, _ := run(t, "sort", "--by", "effort", "--json", "--root", root); code != 0 ||
		out != "{\n  \"by\": \"effort\",\n  \"moved\": 3\n}\n" {
		t.Errorf("sort --by effort = %d, %q", code, out)
	}
	ix := readFile(t, filepath.Join(root, store.DirName, store.IndexName))
	if a, b, c := strings.Index(ix, `"S03"`), strings.Index(ix, `"S01"`), strings.Index(ix, `"S02"`); !(a < b && b < c) {
		t.Errorf("effort order is not S03, S01, S02:\n%s", ix)
	}
	if h := history(t, root); !strings.Contains(h, `"item": "*", "action": "sort", "from": "", "to": "", "note": "by score (3 moved)"`) {
		t.Errorf("history = %s", h)
	}
}

// TestAdd_SectionFlagsAndWarnings: add files every field flag, seeds the
// slice with --section, records add, promote and edit, and warns about an
// unscored item and an undeclared release target.
func TestAdd_SectionFlagsAndWarnings(t *testing.T) {
	root := trackProject(t)
	code, out, errOut := run(t, "add", "Four", "--short-title", "4", "--release-target", "v2", "--wave", "2",
		"--section", "Why", "--text", "Because.", "--tree", "core", "--tree", "", "--depends-on", "S01",
		"--parent", "S02", "--discovered-from", "S03", "--size", "S", "--root", root)
	if code != 0 || out != "added S10  4 (release target: v2) (slice: Why)\n" {
		t.Fatalf("add = %d, %q, %q", code, out, errOut)
	}
	wantErr := "slicer: S10 is unscored (importance 2, urgency 2, no effort), so it ranks on nothing; " +
		"pass --importance, --urgency and --effort, or `slicer set S10` later.\n" +
		"slicer: release target v2 is not declared, so the queue orders its items by score among other " +
		"undeclared release targets; declare it with `slicer prose add-pass v2 --after <release target>`.\n"
	if errOut != wantErr {
		t.Errorf("stderr = %q; want %q", errOut, wantErr)
	}
	sl := readFile(t, filepath.Join(root, store.DirName, store.SlicesDirName, "S10.json"))
	if !strings.Contains(sl, `"heading": "Why",`+"\n      \"body\": \"Because.\"") || !strings.Contains(sl, `"trees_note": "core"`) {
		t.Errorf("S10.json = %s", sl)
	}
	h := history(t, root)
	for _, want := range []string{`"action": "add", "from": "", "to": "open", "note": "Four"}`,
		`"action": "promote", "from": "", "to": "", "note": ""}`, `"action": "edit", "from": "", "to": "", "note": "Why"}`} {
		if !strings.Contains(h, want) {
			t.Errorf("history lacks %s:\n%s", want, h)
		}
	}
	// An omitted release target inherits the previous item's.
	if code, out, _ := run(t, "add", "Five", "--importance", "3", "--root", root); code != 0 ||
		out != "added S11  Five (release target: v2)\n" {
		t.Errorf("inheriting add = %d, %q", code, out)
	}
}

// TestAdd_SectionBodyFromStdin: --stdin reads the section body as Python's
// text mode does, "\r\n" and "\r" as "\n", without its trailing newlines.
func TestAdd_SectionBodyFromStdin(t *testing.T) {
	root := trackProject(t)
	var stdout, stderr bytes.Buffer
	d := &Dispatcher{Root: Root(), Handlers: handlers, Stdin: strings.NewReader("one\r\ntwo\rthree\r\n\r\n")}
	if code := d.Run([]string{"add", "Four", "--section", "Why", "--stdin", "--importance", "3", "--root", root},
		&stdout, &stderr); code != 0 {
		t.Fatalf("add --stdin = %d, %q, %q", code, stdout.String(), stderr.String())
	}
	sl := readFile(t, filepath.Join(root, store.DirName, store.SlicesDirName, "S10.json"))
	if !strings.Contains(sl, `"body": "one\ntwo\nthree"`) {
		t.Errorf("S10.json = %s; want the body one\\ntwo\\nthree", sl)
	}
}

// TestAdd_Refusals: add's validation codes, each before anything is saved.
func TestAdd_Refusals(t *testing.T) {
	root := trackProject(t)
	sliver := []string{"add", "Kid", "--parent", "S01", "--root", root}
	if code, _, errOut := run(t, sliver...); code != 0 {
		t.Fatalf("sliver add = %d, %q", code, errOut)
	}
	index := readFile(t, filepath.Join(root, store.DirName, store.IndexName))
	for _, c := range []struct {
		args []string
		code string
	}{
		{[]string{"add", "T", "--key", "  "}, "blank_key"},
		{[]string{"add", " "}, "blank_title"},
		{[]string{"add", "T", "--size", "a\nb"}, "newline_in_field"},
		{[]string{"add", "T", "--status", "nope"}, "state"},
		{[]string{"add", "T", "--wave", "0"}, "usage"},
		{[]string{"add", "T", "--importance", "4"}, "state"},
		{[]string{"add", "T", "--parent", "S10"}, "parent_nested"},
		{[]string{"add", "T", "--discovered-from", "S99"}, "no_such_item"},
		{[]string{"add", "T", "--depends-on", "S98"}, "no_such_item"},
		{[]string{"add", "T", "--id", "S01"}, "already_exists"},
		{[]string{"add", "T", "--print-id", "--json"}, "usage"},
		{[]string{"add", "T", "--text", "x"}, "usage"},
	} {
		_, out, _ := run(t, append(c.args, "--json", "--root", root)...)
		if !strings.Contains(out, `"code": "`+c.code+`"`) {
			t.Errorf("%v: %s; want code %s", c.args, out, c.code)
		}
	}
	if readFile(t, filepath.Join(root, store.DirName, store.IndexName)) != index {
		t.Error("a refused add changed index.json")
	}
}
