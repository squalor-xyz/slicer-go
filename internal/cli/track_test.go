package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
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

// assertEditRefused runs edit S01 with args and checks that it is refused as
// a usage error naming the one-section-per-call rule, and that S01.json is
// byte for byte what it was.
func assertEditRefused(t *testing.T, root string, args ...string) {
	t.Helper()
	slicePath := filepath.Join(root, store.DirName, store.SlicesDirName, "S01.json")
	before := readFile(t, slicePath)
	code, out, _ := run(t, append(append([]string{"edit", "S01"}, args...), "--json", "--root", root)...)
	var envelope struct {
		Error struct{ Code, Message string }
	}
	json.Unmarshal([]byte(out), &envelope)
	const want = "give one --section (and one body) per slicer edit call; run slicer edit once per section"
	if code != 2 || envelope.Error.Code != "usage" || envelope.Error.Message != want {
		t.Errorf("edit S01 %v = %d, %s; want usage %q", args, code, out, want)
	}
	if got := readFile(t, slicePath); got != before {
		t.Errorf("a refused edit %v wrote S01.json:\n%s", args, got)
	}
}

// TestEdit_RefusesRepeatedSection: a second --section, with its own body, is
// refused before anything is read or saved, so both sections keep their text.
func TestEdit_RefusesRepeatedSection(t *testing.T) {
	root := sliceProject(t)
	mustRun(t, "promote", "S01", "--root", root)
	mustRun(t, "edit", "S01", "--section", "Implement", "--text", "old implement", "--root", root)
	mustRun(t, "edit", "S01", "--section", "Check", "--text", "old check", "--root", root)
	assertEditRefused(t, root, "--section", "Implement", "--text", "a", "--section", "Check", "--text", "b")
	sl := readSlice(t, root, "S01")
	if sl.Section("Implement").Body != "old implement" || sl.Section("Check").Body != "old check" {
		t.Errorf("sections after refusal: Implement %q Check %q", sl.Section("Implement").Body, sl.Section("Check").Body)
	}
}

// TestEdit_RefusesRepeatedText: two --text flags with one --section are
// refused the same way, and write nothing.
func TestEdit_RefusesRepeatedText(t *testing.T) {
	root := sliceProject(t)
	mustRun(t, "promote", "S01", "--root", root)
	mustRun(t, "edit", "S01", "--section", "Why", "--text", "old why", "--root", root)
	assertEditRefused(t, root, "--section", "Why", "--text", "a", "--text", "b")
	if body := readSlice(t, root, "S01").Section("Why").Body; body != "old why" {
		t.Errorf("Why after refusal = %q; want %q", body, "old why")
	}
}

// TestEdit_RefusesRepeatedFile: two --file flags are refused before either
// file is read, so the missing paths never surface.
func TestEdit_RefusesRepeatedFile(t *testing.T) {
	root := sliceProject(t)
	mustRun(t, "promote", "S01", "--root", root)
	assertEditRefused(t, root, "--section", "Why", "--file", filepath.Join(root, "a.md"), "--file", filepath.Join(root, "b.md"))
}

// mergeProject is trackProject inside a git repository with a merge to
// finish: .git/MERGE_HEAD holds a commit id, as git leaves it.
func mergeProject(t *testing.T) string {
	t.Helper()
	root := trackProject(t)
	gitT(t, root, "init", "-q")
	writeFile(t, filepath.Join(root, ".git", "MERGE_HEAD"), "0123456789abcdef0123456789abcdef01234567\n")
	return root
}

// TestMutating_DuringMerge_Refused: with MERGE_HEAD present, a write that
// changes state fails with code merge_in_progress and leaves index.json
// byte-identical.
func TestMutating_DuringMerge_Refused(t *testing.T) {
	root := mergeProject(t)
	indexPath := filepath.Join(root, store.DirName, store.IndexName)
	index := readFile(t, indexPath)
	for _, args := range [][]string{
		{"add", "X"},
		{"set", "S01", "--size", "M"},
		{"move", "S02", "--to", "1"},
		{"sort"},
		{"start", "S01"},
		{"config", "boundary", "x"},
		{"init", "--force"},
	} {
		code, out, errOut := run(t, append(args, "--json", "--root", root)...)
		if code != 2 || !strings.Contains(out, `"code": "merge_in_progress"`) {
			t.Errorf("%v during a merge = %d, %q, %q; want exit 2 and code merge_in_progress", args, code, out, errOut)
		}
		if got := readFile(t, indexPath); got != index {
			t.Errorf("%v changed index.json during a merge", args)
		}
	}
	if code, out, errOut := run(t, "add", "X", "--root", root); code != 2 || out != "" ||
		!strings.Contains(errOut, "Git merge in progress") {
		t.Errorf("add during a merge = %d, %q, %q; want exit 2 and the merge message on stderr", code, out, errOut)
	}
}

// TestMutating_DuringMerge_NamesRoot: the refusal names the project root:
// --root as given, or the working directory when --root is not given, as
// Python's Path(args.root) if args.root else Path.cwd().
func TestMutating_DuringMerge_NamesRoot(t *testing.T) {
	root := mergeProject(t)
	_, _, errOut := run(t, "add", "X", "--root", root)
	if want := "Git merge in progress in " + root + "; finish or abort it"; !strings.Contains(errOut, want) {
		t.Errorf("with --root: stderr = %q; want it to contain %q", errOut, want)
	}
	t.Chdir(root)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	_, _, errOut = run(t, "add", "X")
	if want := "Git merge in progress in " + cwd + "; finish or abort it"; !strings.Contains(errOut, want) {
		t.Errorf("without --root: stderr = %q; want it to contain %q", errOut, want)
	}
}

// TestMutating_DuringMerge_ConfigWriteTakesLockFirst: a config write takes
// the project lock itself in Python and refuses the merge under it, so the
// lock file exists afterwards; the wrapped writes refuse before the lock and
// leave none. Both are refused with merge_in_progress.
func TestMutating_DuringMerge_ConfigWriteTakesLockFirst(t *testing.T) {
	lock := func(root string) string { return filepath.Join(root, store.DirName, store.LockName) }
	root := mergeProject(t)
	if code, out, errOut := run(t, "add", "X", "--json", "--root", root); code != 2 ||
		!strings.Contains(out, `"code": "merge_in_progress"`) {
		t.Fatalf("add during a merge = %d, %q, %q", code, out, errOut)
	}
	if _, err := os.Stat(lock(root)); err == nil {
		t.Error("add was refused before the lock, yet .slicer/lock exists")
	}
	code, out, errOut := run(t, "config", "boundary", "x", "--json", "--root", root)
	if code != 2 || !strings.Contains(out, `"code": "merge_in_progress"`) {
		t.Fatalf("config write during a merge = %d, %q, %q", code, out, errOut)
	}
	// Windows has no flock, so there the project lock is a no-op (as in Python)
	// and leaves no lock file.
	if _, err := os.Stat(lock(root)); err != nil && runtime.GOOS != "windows" {
		t.Errorf("config write was refused without taking the lock first: %v", err)
	}
}

// TestBeginWriteScenarios_IndependentOfDirectoryName: the parity harness runs
// each implementation in its own directory ("a" for Python, "b" for Go), and
// an unnamed claim owner falls back to the directory name. A scenario that
// claims without --owner would differ between the two sides whatever the
// code does, so running the begin-write scenarios in two directories with
// different names must leave the same state (timestamps aside).
func TestBeginWriteScenarios_IndependentOfDirectoryName(t *testing.T) {
	// The owner must come from the scenario, not from the environment.
	t.Setenv("SLICER_CLAIM_OWNER", "")
	// ... and not from a git identity either, as in the harness, whose HOME
	// is the working directory.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "none"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	stamp := regexp.MustCompile(`"(at|when)": "[0-9T:Z-]+"`)
	for _, name := range []string{"begin-write", "begin-write-heal"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "parity", "scenarios", name+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var sc struct {
			Fixture  map[string]string `json:"fixture"`
			Commands [][]string        `json:"commands"`
		}
		if err := json.Unmarshal(data, &sc); err != nil {
			t.Fatal(err)
		}
		var states [2]string
		for i, dirName := range []string{"a", "b"} {
			root := filepath.Join(t.TempDir(), dirName)
			for rel, content := range sc.Fixture {
				writeFile(t, filepath.Join(root, filepath.FromSlash(rel)), content)
			}
			for _, args := range sc.Commands {
				run(t, append(slices.Clone(args), "--root", root)...)
			}
			for _, file := range []string{store.IndexName, store.LogName} {
				states[i] += file + ":\n" + stamp.ReplaceAllString(readFile(t, filepath.Join(root, store.DirName, file)), `"$1": "<T>"`)
			}
		}
		if states[0] != states[1] {
			t.Errorf("%s: the state depends on the directory name:\n--- a\n%s\n--- b\n%s", name, states[0], states[1])
		}
	}
}

// TestMutating_DuringMerge_RefusedBeforeLock: Python's main refuses a state
// change during a merge before it takes the lock, so a project whose lock is
// held reports the merge, not the lock.
func TestMutating_DuringMerge_RefusedBeforeLock(t *testing.T) {
	root := mergeProject(t)
	t.Setenv(store.LockTimeoutEnv, "0")
	if !lockingWorks(t, root) {
		t.Skip("no flock on this platform; locking is a no-op, as in Python")
	}
	release, err := store.FileLock(filepath.Join(root, store.DirName, store.LockName), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	code, out, errOut := run(t, "add", "X", "--json", "--root", root)
	if code != 2 || !strings.Contains(out, `"code": "merge_in_progress"`) {
		t.Errorf("add during a merge with the lock held = %d, %q, %q; want code merge_in_progress", code, out, errOut)
	}
}

// TestMutating_DuringMerge_ReadsAndNextStart: a read, a config read, a dry
// run that changes no state and next --start (Python's next --start runs no
// merge refusal) are not refused during a merge.
// ork:passes-on-base
func TestMutating_DuringMerge_ReadsAndNextStart(t *testing.T) {
	root := mergeProject(t)
	for _, args := range [][]string{
		{"show", "S01"},
		{"config", "boundary"},
		{"import", "--skeleton"},
		{"next", "--start"},
	} {
		if code, out, errOut := run(t, append(args, "--root", root)...); code != 0 {
			t.Errorf("%v during a merge = %d, %q, %q; want success", args, code, out, errOut)
		}
	}
}

// TestMutating_StaleRender_HealedFirst: with a stale render, a write prints
// the heal line on stderr, regenerates the render before it runs and leaves
// it current.
func TestMutating_StaleRender_HealedFirst(t *testing.T) {
	root := trackProject(t)
	if code, out, errOut := run(t, "render", "--root", root); code != 0 {
		t.Fatalf("render = %d, %q, %q", code, out, errOut)
	}
	roadmap := filepath.Join(root, store.DirName, store.RenderDirName, "ROADMAP.md")
	current := readFile(t, roadmap)
	writeFile(t, roadmap, "stale\n")
	code, out, errOut := run(t, "set", "S01", "--size", "M", "--root", root)
	if code != 0 {
		t.Fatalf("set = %d, %q, %q", code, out, errOut)
	}
	if !strings.Contains(errOut, "regenerated stale render files before this write") ||
		!strings.Contains(errOut, "ROADMAP.md") {
		t.Errorf("stderr = %q; want the heal line naming ROADMAP.md", errOut)
	}
	// set did not --render, so only the heal can have restored the file; the
	// size change is not in it yet, so it equals the render of the old state.
	if got := readFile(t, roadmap); got != current {
		t.Errorf("render is not current after the heal:\n%s", got)
	}
}

// staleRoadmap renders root and makes ROADMAP.md stale; it returns the path
// and the current content.
func staleRoadmap(t *testing.T, root string) (path, current string) {
	t.Helper()
	if code, out, errOut := run(t, "render", "--root", root); code != 0 {
		t.Fatalf("render = %d, %q, %q", code, out, errOut)
	}
	path = filepath.Join(root, store.DirName, store.RenderDirName, "ROADMAP.md")
	current = readFile(t, path)
	writeFile(t, path, "stale\n")
	return path, current
}

// TestMutating_StaleRender_HealedFromSubdir: --root may name a subdirectory
// of the project; the heal finds the render directory of the project that
// store.Load discovers, as Python's heal_render does.
func TestMutating_StaleRender_HealedFromSubdir(t *testing.T) {
	root := trackProject(t)
	roadmap, current := staleRoadmap(t, root)
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o777); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run(t, "set", "S01", "--size", "M", "--root", sub)
	if code != 0 {
		t.Fatalf("set = %d, %q, %q", code, out, errOut)
	}
	if !strings.Contains(errOut, "regenerated stale render files before this write: ROADMAP.md") {
		t.Errorf("stderr = %q; want the heal line naming ROADMAP.md", errOut)
	}
	if got := readFile(t, roadmap); got != current {
		t.Errorf("render is not current after the heal:\n%s", got)
	}
}

// TestMutating_StaleRender_PlanFails_Warns: when the render cannot be planned
// (a template with an unknown placeholder), the write still runs and stderr
// carries Python's could-not-regenerate warning.
func TestMutating_StaleRender_PlanFails_Warns(t *testing.T) {
	root := trackProject(t)
	roadmap, _ := staleRoadmap(t, root)
	writeFile(t, filepath.Join(root, store.DirName, store.TemplatesDirName, "roadmap.md"), "{{no_such_placeholder}}\n")
	code, out, errOut := run(t, "set", "S01", "--size", "M", "--root", root)
	if code != 0 {
		t.Fatalf("set = %d, %q, %q; the write must still land", code, out, errOut)
	}
	if !strings.HasPrefix(errOut, "slicer: could not regenerate the stale render: ") ||
		!strings.Contains(errOut, "; run `slicer render`\n") {
		t.Errorf("stderr = %q; want the could-not-regenerate warning", errOut)
	}
	if got := readFile(t, roadmap); got != "stale\n" {
		t.Errorf("a failed heal changed the render:\n%s", got)
	}
}

// TestMutating_StaleRender_MissingTemplate_Silent: a missing template is a
// state error, which Python's _heal_render swallows: the write lands, stderr
// stays empty and the render is left as it was.
func TestMutating_StaleRender_MissingTemplate_Silent(t *testing.T) {
	root := trackProject(t)
	roadmap, _ := staleRoadmap(t, root)
	if err := os.Remove(filepath.Join(root, store.DirName, store.TemplatesDirName, "roadmap.md")); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run(t, "set", "S01", "--size", "M", "--root", root)
	if code != 0 || errOut != "" {
		t.Errorf("set = %d, %q, %q; want success and empty stderr", code, out, errOut)
	}
	if got := readFile(t, roadmap); got != "stale\n" {
		t.Errorf("a failed heal changed the render:\n%s", got)
	}
}

// TestHealReport_StateErrorIO_Silent: a template that is not UTF-8 makes the
// plan step fail with a state error of code io. Python's _heal_render is
// silent on every StateError whatever its code, so the write lands, stderr
// stays empty and the render is left as it was.
func TestHealReport_StateErrorIO_Silent(t *testing.T) {
	root := trackProject(t)
	roadmap, _ := staleRoadmap(t, root)
	writeFile(t, filepath.Join(root, store.DirName, store.TemplatesDirName, "roadmap.md"), "\xff\xfe\n")
	var w bytes.Buffer
	healReport(&w, root)
	if w.Len() != 0 {
		t.Errorf("healReport wrote %q; want nothing for a state error of code io", w.String())
	}
	code, out, errOut := run(t, "set", "S01", "--size", "M", "--root", root)
	if code != 0 || errOut != "" {
		t.Errorf("set = %d, %q, %q; want success and empty stderr", code, out, errOut)
	}
	if got := readFile(t, roadmap); got != "stale\n" {
		t.Errorf("a failed heal changed the render:\n%s", got)
	}
}

// TestHealReport_SchemaTooNew_Silent: a relay-roles.json written by a newer
// slicer makes the plan step fail with code schema_too_new, which Python
// raises as a StateError, so the heal says nothing and leaves the render alone.
func TestHealReport_SchemaTooNew_Silent(t *testing.T) {
	root := trackProject(t)
	roadmap, _ := staleRoadmap(t, root)
	writeFile(t, filepath.Join(root, store.DirName, store.RolesName), "{\"version\": 999}\n")
	var w bytes.Buffer
	healReport(&w, root)
	if w.Len() != 0 {
		t.Errorf("healReport wrote %q; want nothing for a state error of code schema_too_new", w.String())
	}
	if got := readFile(t, roadmap); got != "stale\n" {
		t.Errorf("a failed heal changed the render:\n%s", got)
	}
}

// TestHealReport_RenderError_Warns: a RenderError (an unknown placeholder in
// a template) is not a StateError in Python, so it is not swallowed.
// ork:passes-on-base
func TestHealReport_RenderError_Warns(t *testing.T) {
	root := trackProject(t)
	staleRoadmap(t, root)
	writeFile(t, filepath.Join(root, store.DirName, store.TemplatesDirName, "roadmap.md"), "{{no_such_placeholder}}\n")
	var w bytes.Buffer
	healReport(&w, root)
	if !strings.HasPrefix(w.String(), "slicer: could not regenerate the stale render: ") {
		t.Errorf("healReport wrote %q; want the could-not-regenerate warning", w.String())
	}
}

// TestHealReport_CompareFails_Warns: a failure to read the render directory
// is not a StateError, so the heal says so on w and leaves the render alone.
// ork:passes-on-base
func TestHealReport_CompareFails_Warns(t *testing.T) {
	root := trackProject(t)
	roadmap, _ := staleRoadmap(t, root)
	compareRender = func(map[string][]byte, string) (*render.Diff, error) {
		return nil, errors.New("read denied")
	}
	t.Cleanup(func() { compareRender = render.Compare })
	var w bytes.Buffer
	healReport(&w, root)
	want := "slicer: could not regenerate the stale render: read denied; run `slicer render`\n"
	if w.String() != want {
		t.Errorf("healReport wrote %q; want %q", w.String(), want)
	}
	if got := readFile(t, roadmap); got != "stale\n" {
		t.Errorf("a failed heal changed the render:\n%s", got)
	}
}

// TestHealReport_WriteFails_Warns: a write that fails says so on w, and the
// write the heal was ahead of still runs.
// ork:passes-on-base
func TestHealReport_WriteFails_Warns(t *testing.T) {
	root := trackProject(t)
	roadmap, _ := staleRoadmap(t, root)
	writeRender = func(map[string][]byte, string, *render.Diff) ([]string, error) {
		return nil, errors.New("disk full")
	}
	t.Cleanup(func() { writeRender = render.WriteAtomic })
	code, out, errOut := run(t, "set", "S01", "--size", "M", "--root", root)
	if code != 0 {
		t.Fatalf("set = %d, %q, %q; the write must still land", code, out, errOut)
	}
	want := "slicer: could not regenerate the stale render: disk full; run `slicer render`\n"
	if errOut != want {
		t.Errorf("stderr = %q; want %q", errOut, want)
	}
	if got := readFile(t, roadmap); got != "stale\n" {
		t.Errorf("a failed heal changed the render:\n%s", got)
	}
}

// TestMutate_SecondMergeCheckUnderLock_Refuses: a merge that starts between
// the first merge check and the project lock is refused by the second check
// under the lock, with the message of the first one, before the handler runs.
// The second check already exists; the test covers it.
// ork:passes-on-base
func TestMutate_SecondMergeCheckUnderLock_Refuses(t *testing.T) {
	root := mergeProject(t)
	indexPath := filepath.Join(root, store.DirName, store.IndexName)
	index := readFile(t, indexPath)
	// What the refusal says when the merge is there from the start.
	code, want, _ := run(t, "set", "S01", "--size", "M", "--json", "--root", root)
	if code != 2 || !strings.Contains(want, `"code": "merge_in_progress"`) {
		t.Fatalf("set during a merge = %d, %q; want code merge_in_progress", code, want)
	}
	// Now the first check sees no merge; only the second, under the lock, does.
	calls := 0
	requireNoMerge = func(root string) error {
		calls++
		if calls == 1 {
			return nil
		}
		return vcs.RequireNoMerge(root)
	}
	t.Cleanup(func() { requireNoMerge = vcs.RequireNoMerge })
	code, out, errOut := run(t, "set", "S01", "--size", "M", "--json", "--root", root)
	if calls != 2 {
		t.Errorf("the merge probe ran %d times; want 2 (before the lock and under it)", calls)
	}
	if code != 2 || out != want {
		t.Errorf("set = %d, %q, %q; want the refusal %q", code, out, errOut, want)
	}
	if !strings.HasPrefix(errOut, "slicer: ") || !strings.Contains(errOut, "merge") {
		t.Errorf("stderr = %q; want the merge refusal", errOut)
	}
	if got := readFile(t, indexPath); got != index {
		t.Errorf("a refused write changed index.json:\n%s", got)
	}
}

// TestMutating_HealScenarioFixture_Heals: the parity fixture
// begin-write-heal.json is a project with its templates and no .gitignore
// yet, so its first write heals the stale
// render, prints the heal line, and the project lock adds the lock line to a
// new .slicer/.gitignore, as Python's does.
func TestMutating_HealScenarioFixture_Heals(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "parity", "scenarios", "begin-write-heal.json"))
	if err != nil {
		t.Fatal(err)
	}
	var sc struct {
		Fixture map[string]string `json:"fixture"`
	}
	if err := json.Unmarshal(data, &sc); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for rel, content := range sc.Fixture {
		writeFile(t, filepath.Join(root, filepath.FromSlash(rel)), content)
	}
	if _, err := os.Stat(filepath.Join(root, store.DirName, ".gitignore")); !os.IsNotExist(err) {
		t.Fatalf("the fixture has a .gitignore: %v", err)
	}
	code, out, errOut := run(t, "set", "S01", "--size", "M", "--root", root)
	if code != 0 {
		t.Fatalf("set = %d, %q, %q", code, out, errOut)
	}
	if !strings.Contains(errOut, "slicer: regenerated stale render files before this write: ") {
		t.Errorf("stderr = %q; want the heal line", errOut)
	}
	// Windows has no flock, so there the project lock is a no-op (as in Python)
	// and adds no .gitignore line.
	if runtime.GOOS == "windows" {
		return
	}
	if got := readFile(t, filepath.Join(root, store.DirName, ".gitignore")); got != "lock\n" {
		t.Errorf(".gitignore = %q; want the lock line Python's project lock adds", got)
	}
}

// TestNextStart_StaleRender_Healed: next --start takes the lock, so it heals
// a stale render first and prints the heal line, as Python's _heal_render
// does at its next --start sites.
func TestNextStart_StaleRender_Healed(t *testing.T) {
	root := trackProject(t)
	roadmap, current := staleRoadmap(t, root)
	code, out, errOut := run(t, "next", "--start", "--root", root)
	if code != 0 {
		t.Fatalf("next --start = %d, %q, %q", code, out, errOut)
	}
	if !strings.Contains(errOut, "regenerated stale render files before this write: ROADMAP.md") {
		t.Errorf("stderr = %q; want the heal line naming ROADMAP.md", errOut)
	}
	if got := readFile(t, roadmap); got != current {
		t.Errorf("render is not current after the heal:\n%s", got)
	}
}

// TestNextStart_DuringMerge_NoHeal: during a merge next --start is neither
// refused nor healed: Python's _heal_render returns while a merge is in
// progress.
func TestNextStart_DuringMerge_NoHeal(t *testing.T) {
	root := mergeProject(t)
	roadmap, _ := staleRoadmap(t, root)
	code, out, errOut := run(t, "next", "--start", "--root", root)
	if code != 0 || strings.Contains(errOut, "regenerated") {
		t.Errorf("next --start during a merge = %d, %q, %q; want success and no heal line", code, out, errOut)
	}
	if got := readFile(t, roadmap); got != "stale\n" {
		t.Errorf("a merge in progress, yet the render was healed:\n%s", got)
	}
}

// TestMutating_FreshRender_NoHealLine: a current render, and a project with
// no render directory, print no heal line.
// ork:passes-on-base
func TestMutating_FreshRender_NoHealLine(t *testing.T) {
	root := trackProject(t)
	if _, _, errOut := run(t, "set", "S01", "--size", "M", "--root", root); errOut != "" {
		t.Errorf("no render dir: stderr = %q", errOut)
	}
	if code, _, _ := run(t, "render", "--root", root); code != 0 {
		t.Fatal("render failed")
	}
	if _, _, errOut := run(t, "set", "S01", "--size", "S", "--root", root); errOut != "" {
		t.Errorf("current render: stderr = %q", errOut)
	}
}
