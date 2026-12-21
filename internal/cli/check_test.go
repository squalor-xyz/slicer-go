package cli

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// The expected text in these tests is what the Python slicer prints for the
// same commands.

const staleLine = "stale render: %s: file is missing; run `slicer render`\n"

// ignoredProject is trackProject with the .slicer/.gitignore that init
// writes, so check has no advice about it.
func ignoredProject(t *testing.T) string {
	t.Helper()
	root := trackProject(t)
	writeFile(t, filepath.Join(root, store.DirName, ".gitignore"), "feedback.md\nfeedback-reported.json\nrelay-runs.jsonl\nlock\n")
	return root
}

// TestCheck_Command_FailedThenPassed: before the first render both roadmap
// files are missing, so check lists each, closes with the count and the
// command that clears them, and exits 1; once rendered it passes.
func TestCheck_Command_FailedThenPassed(t *testing.T) {
	root := ignoredProject(t)
	want := strings.ReplaceAll(staleLine, "%s", "ROADMAP.html") + strings.ReplaceAll(staleLine, "%s", "ROADMAP.md") +
		"check failed: 2 stale renders; run `slicer render`, then re-run\n" + countsLine(2, 0, 1)
	if code, out, errOut := run(t, "check", "--root", root); code != 1 || out != want || errOut != "" {
		t.Fatalf("check = %d, %q, %q; want 1 and %q", code, out, errOut, want)
	}
	if code, _, _ := run(t, "render", "--root", root); code != 0 {
		t.Fatal("render failed")
	}
	if code, out, errOut := run(t, "check", "--root", root); code != 0 || out != "check passed: 3 items, render and sync current\n"+countsLine(0, 0, 0) || errOut != "" {
		t.Errorf("check after render = %d, %q, %q", code, out, errOut)
	}
}

// TestCheck_Json_Payload: --json prints the report in Python's key order.
func TestCheck_Json_Payload(t *testing.T) {
	root := ignoredProject(t)
	run(t, "render", "--root", root)
	want := "{\n  \"ok\": true,\n  \"stale_render\": [],\n  \"stale_render_details\": [],\n  \"orphan_render\": [],\n" +
		"  \"stale_sync\": [],\n  \"problems\": [],\n  \"warnings\": []\n}\n"
	if code, out, _ := run(t, "check", "--json", "--root", root); code != 0 || out != want {
		t.Errorf("check --json = %d, %q; want %q", code, out, want)
	}
}

// TestCheck_Diff_ShowsUnifiedDiff: --diff puts the stale file's diff under its
// stale-render line; the merge's leftover gets the roadmap_only line.
func TestCheck_Diff_ShowsUnifiedDiff(t *testing.T) {
	root := trackProject(t)
	run(t, "render", "--root", root)
	roadmap := filepath.Join(root, store.DirName, store.RenderDirName, "ROADMAP.md")
	writeFile(t, roadmap, readFile(t, roadmap)+"extra line\n")
	code, out, _ := run(t, "check", "--diff", "--root", root)
	if code != 1 {
		t.Fatalf("exit = %d, out %q", code, out)
	}
	for _, want := range []string{
		"stale render: ROADMAP.md: content differs from state at the same render format; run `slicer render`\n--- ROADMAP.md (on disk)\n+++ ROADMAP.md (expected)\n@@ ",
		"\n-extra line\n",
		"only the roadmap render is stale, as a merge leaves it; any slicer write regenerates it, or run slicer render\n",
		"check failed: 1 stale render; run `slicer render`, then re-run\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("check --diff output lacks %q:\n%s", want, out)
		}
	}
	if w, _ := splitWarnings(out); !strings.HasSuffix(out, "\ncheck failed: 1 stale render; run `slicer render`, then re-run\n"+countsLine(1, len(w), 1)) {
		t.Errorf("check --diff does not end with its counts line %q:\n%s", countsLine(1, len(w), 1), out)
	}
	if _, out, _ := run(t, "check", "--root", root); strings.Contains(out, "--- ROADMAP.md") {
		t.Errorf("check without --diff printed a diff:\n%s", out)
	}
}

// TestCheck_SliceFlagProblem: a `slicer ...` example in a live slice whose
// flag the parser rejects is a problem; done slices, fenced blocks and
// commands that fail for another reason are not.
func TestCheck_SliceFlagProblem(t *testing.T) {
	live := model.Item{ID: "S01", Title: "One", Status: "open", HasSlice: true, Importance: 2, Urgency: 2}
	done := model.Item{ID: "S02", Title: "Two", Status: "done", HasSlice: true, Importance: 2, Urgency: 2}
	root := lifecycleProject(t, live, done)
	body := "- `slicer next --nope` and `slicer list --json && slicer show S01 --gone`\n" +
		"- `slicer nosuchcommand --x` and `slicer next --lean`\n```sh\nslicer list --fenced\n```\n- `slicer 'open`"
	for id, folder := range map[string]string{"S01": "", "S02": "done"} {
		b, err := jsonio.Encode((&model.Slice{ID: id, Title: id, Lead: []string{}, Notes: []string{},
			Sections: []model.Section{{Heading: "Check", Body: body}}}).ToDict())
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(root, store.DirName, store.SlicesDirName, folder, id+".json"), string(b))
	}
	run(t, "render", "--root", root)
	code, out, _ := run(t, "check", "--root", root)
	for _, want := range []string{
		"problem: S01 / Check: unknown flag --nope in `slicer next --nope`\n",
		"problem: S01 / Check: unknown flag --gone in `slicer list --json && slicer show S01 --gone`\n",
		"check failed: 2 problems; fix each problem line above, then re-run\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("check output lacks %q:\n%s", want, out)
		}
	}
	for _, not := range []string{"--x", "--fenced", "S02 / Check"} {
		if strings.Contains(out, "problem: ") && strings.Contains(out, "unknown flag "+not) {
			t.Errorf("check judged %q:\n%s", not, out)
		}
	}
	if code != 1 {
		t.Errorf("exit = %d; want 1", code)
	}
}

// TestCheck_SliceUnknownSubcommand: a Check span or code line of a live slice
// that names a slicer subcommand the command table lacks is a warning, once per
// item, parent and unknown name. Valid nested commands, placeholders, Acceptance
// spans, [AFTER LAND] lines, other sections and done slices add none. The
// warning does not fail check.
func TestCheck_SliceUnknownSubcommand(t *testing.T) {
	live := model.Item{ID: "S01", Title: "One", Status: "open", HasSlice: true, Importance: 2, Urgency: 2}
	done := model.Item{ID: "S02", Title: "Two", Status: "done", HasSlice: true, Importance: 2, Urgency: 2}
	root := lifecycleProject(t, live, done)
	// Each exclusion case names its own unknown subcommand: the dedupe would
	// otherwise hide a wrongly judged line behind the first warning.
	check := "- `slicer changelog check S01` and `slicer changelog check S02`\n" +
		"- `slicer changelog add S01` and `slicer changelog <subcommand>`\n" +
		"```sh\nslicer nosuchcommand\nslicer changelog 2>&1\n```\n" +
		"Acceptance: `slicer nosuchacceptance` prints nothing\n\n" +
		"- `slicer nosuchafterland` [AFTER LAND]"
	implement := "- `slicer nosuchsection`"
	for id, folder := range map[string]string{"S01": "", "S02": "done"} {
		b, err := jsonio.Encode((&model.Slice{ID: id, Title: id, Lead: []string{}, Notes: []string{},
			Sections: []model.Section{{Heading: "Check", Body: check}, {Heading: "Implement", Body: implement}}}).ToDict())
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(root, store.DirName, store.SlicesDirName, folder, id+".json"), string(b))
	}
	run(t, "render", "--root", root)
	code, out, _ := run(t, "check", "--root", root)
	warnings, _ := splitWarnings(out)
	var unknown []string
	for _, w := range warnings {
		if strings.Contains(w, "is not a slicer command") {
			unknown = append(unknown, w)
		}
	}
	want := []string{
		"S01 / Check: slicer changelog check is not a slicer command (in `slicer changelog check S01`); slicer changelog takes add, assemble, import",
		"S01 / Check: slicer nosuchcommand is not a slicer command (in `slicer nosuchcommand`); slicer --help lists the commands",
	}
	if !slices.Equal(unknown, want) {
		t.Errorf("unknown-subcommand warnings = %q; want %q\n%s", unknown, want, out)
	}
	if code != 0 || !strings.HasSuffix(out, "\ncheck passed with warnings\n"+countsLine(0, len(warnings), 0)) {
		t.Errorf("check = %d, %q; want 0 ending with the passed-with-warnings line and its counts line", code, out)
	}
}

// failingProject has an open item that depends on an id nothing has, which
// verify reports as a problem, so check fails.
func failingProject(t *testing.T) string {
	t.Helper()
	waits := model.Item{ID: "S02", Title: "Waits", Status: "open", DependsOn: []string{"S99"}, Importance: 2, Urgency: 2}
	return lifecycleProject(t, started("S01"), waits)
}

const checkFailedTail = "slicer: %s landed, but check failed; run `slicer check` for the report\n"

// TestMutating_RenderCheck_RunsGate: --render --check after a wrapped
// mutation runs check on the landed state. It is silent when it passes; when
// it fails the report lines and a closing line go to stderr, stdout keeps the
// handler's own result, and the exit is 1.
func TestMutating_RenderCheck_RunsGate(t *testing.T) {
	root := lifecycleProject(t, started("S01"))
	code, out, errOut := run(t, "done", "S01", "--owner", "kim", "--render", "--check", "--root", root)
	if code != 0 || !strings.HasPrefix(out, "S01 -> done\nrendered ") || errOut != "" {
		t.Errorf("done --render --check on a clean project = %d, %q, %q; want 0 and silence", code, out, errOut)
	}

	root = failingProject(t)
	code, out, errOut = run(t, "done", "S01", "--owner", "kim", "--render", "--check", "--root", root)
	if code != 1 || !strings.HasPrefix(out, "S01 -> done\nrendered ") {
		t.Errorf("done --render --check on a failing project = %d, %q; want 1 and done's own output", code, out)
	}
	if !strings.HasPrefix(errOut, "problem: S02: ") || !strings.HasSuffix(errOut, strings.Replace(checkFailedTail, "%s", "done", 1)) {
		t.Errorf("stderr = %q; want the problem line and the closing line", errOut)
	}
	if got := readIndex(t, root).Get("S01").Status; got != "done" {
		t.Errorf("S01 = %q; the mutation must stay landed", got)
	}

	// --json keeps stdout to the handler's document.
	root = failingProject(t)
	code, out, errOut = run(t, "handoff", "S01", "--owner", "kim", "--note", "ready", "--render", "--strict", "--check", "--json", "--root", root)
	if code != 1 || !strings.HasPrefix(out, "{") || strings.Contains(out, "problem:") ||
		!strings.HasSuffix(errOut, strings.Replace(checkFailedTail, "%s", "handoff", 1)) {
		t.Errorf("handoff --render --strict --check --json = %d, %q, %q", code, out, errOut)
	}
}

// TestMutating_RenderCheck_NoChange_SkipsGate: a wrapped write that changes
// nothing returns before the gate when it is not --strict, as Python's
// _mutating does; --strict runs it.
func TestMutating_RenderCheck_NoChange_SkipsGate(t *testing.T) {
	root := failingProject(t)
	run(t, "config", "boundary", "x", "--root", root)
	code, out, errOut := run(t, "config", "boundary", "x", "--render", "--check", "--root", root)
	if code != 0 || out != "boundary is already x\n" || errOut != "" {
		t.Errorf("config no-op --render --check = %d, %q, %q; want 0 and no gate", code, out, errOut)
	}
	code, _, errOut = run(t, "config", "boundary", "x", "--render", "--strict", "--check", "--root", root)
	if code != 1 || !strings.HasSuffix(errOut, strings.Replace(checkFailedTail, "%s", "config", 1)) {
		t.Errorf("config no-op --render --strict --check = %d, %q; want the gate to run", code, errOut)
	}
}

// TestConfigSet_RenderCheck_RunsGate: config KEY VALUE --render --check was
// refused with not_implemented; it now writes, renders and runs the gate.
func TestConfigSet_RenderCheck_RunsGate(t *testing.T) {
	root := trackProject(t)
	code, out, errOut := run(t, "config", "boundary", "x", "--render", "--check", "--root", root)
	if code != 0 || !strings.HasPrefix(out, "boundary: ") || errOut != "" {
		t.Errorf("config boundary x --render --check = %d, %q, %q", code, out, errOut)
	}
}

// TestPromote_WarnLines: promote prints advisory `warn:` lines for the new
// slice after its own result, in the text only (the JSON stays the slice
// object), and under --render after the rendered-file count so they end the
// output.
func TestPromote_WarnLines(t *testing.T) {
	root := sliceProject(t)
	source := "## T\n\n### Failing tests\nnames to come\n\n### Check\n- `go test ./nope/`\n"
	runStdin(t, source, "promote", "S01", "--stdin", "--root", root)
	code, out, errOut := runStdin(t, source, "promote", "S01", "--stdin", "--force", "--root", root)
	path := filepath.Join(root, store.DirName, store.SlicesDirName, "S01.json")
	want := "promoted S01 -> " + path + "\n" +
		"warn: S01 / Failing tests: no backticked test name\n" +
		"warn: S01 / Check: ./nope/ does not exist in the tree (in `go test ./nope/`); fix the path\n"
	if code != 0 || out != want || errOut != "" {
		t.Errorf("promote = %d, %q, %q; want %q", code, out, errOut, want)
	}

	code, out, _ = runStdin(t, source, "promote", "S01", "--stdin", "--force", "--json", "--root", root)
	if code != 0 || strings.Contains(out, "warn:") {
		t.Errorf("promote --json = %d, %q; want no warn lines", code, out)
	}

	code, out, _ = runStdin(t, source, "promote", "S01", "--stdin", "--force", "--render", "--root", root)
	wantTail := "rendered 3 file(s)\n" +
		"warn: S01 / Failing tests: no backticked test name\n" +
		"warn: S01 / Check: ./nope/ does not exist in the tree (in `go test ./nope/`); fix the path\n"
	if code != 0 || !strings.HasSuffix(out, wantTail) {
		t.Errorf("promote --render = %d, %q; want the warn lines after the rendered count", code, out)
	}
}

// TestPromote_ChangelogAndCountLines: after the vague and target lines and
// before the command lines come the changelog-spec lines, and after the
// command lines the test-count lines, as Python's cmd_promote orders them.
func TestPromote_ChangelogAndCountLines(t *testing.T) {
	root := sliceProject(t)
	writeFile(t, filepath.Join(root, store.DirName, store.ConfigName), `{"changelog_path": "CHANGELOG.md"}`+"\n")
	writeFile(t, filepath.Join(root, "tests", "__init__.py"), "")
	writeFile(t, filepath.Join(root, "tests", "test_a.py"), "import unittest\nclass A(unittest.TestCase):\n    def test_beta(self): pass\n")
	source := "## T\n\n### Check\n- `python -m unittest discover -s tests -t . -k beta` ran 4 tests\n- `notes.md`\n\n" +
		"### Implement\n- CHANGELOG.md: add a line\n"
	code, out, errOut := runStdin(t, source, "promote", "S01", "--stdin", "--root", root)
	path := filepath.Join(root, store.DirName, store.SlicesDirName, "S01.json")
	want := "promoted S01 -> " + path + "\n" +
		"warn: S01 / Implement: a line starts with CHANGELOG.md as a file to edit; this project writes changelog entries " +
		"one file per slice, so name landed-changed/S01.md (written by slicer changelog add S01) instead\n" +
		"warn: S01 / Implement: no `slicer changelog add S01` line, but changelog_path is set; this project needs " +
		"landed-changed/S01.md, so add that line with the entry text\n" +
		"warn: S01 / Check: notes.md is not a command (in `notes.md`); each backticked span and code line in Check is run as a " +
		"command, so write keys, flags and file names in plain words\n" +
		"warn: S01 / Check: -k beta selects 1 tests (1 in the tree, 0 more named in Failing tests), not the 4 this line states " +
		"(in `python -m unittest discover -s tests -t . -k beta`); fix the count or the pattern\n"
	if code != 0 || out != want || errOut != "" {
		t.Errorf("promote = %d, %q, %q; want %q", code, out, errOut, want)
	}
}

// TestPromote_MultiCommandLine (S128 step 3): promote in text mode lists the
// Check line that holds two backticked commands.
func TestPromote_MultiCommandLine(t *testing.T) {
	root := sliceProject(t)
	source := "## T\n\n### Check\n- `go build` and `go vet`\n"
	code, out, errOut := runStdin(t, source, "promote", "S01", "--stdin", "--root", root)
	path := filepath.Join(root, store.DirName, store.SlicesDirName, "S01.json")
	want := "promoted S01 -> " + path + "\n" +
		"warn: S01 / Check: a line holds 2 backticked commands (`go build`, `go vet`); a runner such as ork runs only the first, " +
		"so give each command its own line\n"
	if code != 0 || out != want || errOut != "" {
		t.Errorf("promote = %d, %q, %q; want %q", code, out, errOut, want)
	}
}

// wavedProject has S1 and S1b with warnings of their own (S1b's id starts with
// S1), then more items. It also has the global gitignore warning trackProject
// leaves.
func wavedProject(t *testing.T, more ...model.Item) string {
	t.Helper()
	wave := 2
	var items []model.Item
	for _, id := range []string{"S1", "S1b"} {
		items = append(items, model.Item{ID: id, Title: id, Status: "open", HasSlice: true, Wave: &wave, Importance: 2, Urgency: 2})
	}
	root := trackProject(t, append(items, more...)...)
	for _, it := range items {
		b, err := jsonio.Encode((&model.Slice{ID: it.ID, Title: it.ID, Lead: []string{}, Notes: []string{},
			Sections: []model.Section{{Heading: "Check", Body: "- `go test ./nope/`"}}}).ToDict())
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(root, store.DirName, store.SlicesDirName, it.ID+".json"), string(b))
	}
	return root
}

// splitWarnings separates a check report's warn lines from its other lines.
func splitWarnings(out string) (warnings []string, rest string) {
	for _, line := range strings.SplitAfter(out, "\n") {
		if w, ok := strings.CutPrefix(line, "warn: "); ok {
			warnings = append(warnings, strings.TrimSuffix(w, "\n"))
		} else {
			rest += line
		}
	}
	return warnings, rest
}

// countsLine is the closing counts line of a text check report: its error and
// warning counts, each singular at one, then the exit status.
func countsLine(errors, warnings, exit int) string {
	word := func(n int, one, many string) string {
		if n == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %s", n, many)
	}
	return fmt.Sprintf("check: %s, %s, exit %d\n", word(errors, "error", "errors"), word(warnings, "warning", "warnings"), exit)
}

// withoutCountsLine drops the counts line that ends a text check report.
func withoutCountsLine(out string) string {
	body := strings.TrimSuffix(out, "\n")
	return body[:strings.LastIndex(body, "\n")+1]
}

// TestCheck_Item_FiltersWarnings: --item keeps only that item's warnings, in
// the text and in the JSON; every other line, the JSON's other keys and the exit
// status stay those of plain check. The closing line follows the warnings left.
func TestCheck_Item_FiltersWarnings(t *testing.T) {
	root := wavedProject(t, model.Item{ID: "S2", Title: "Waits", Status: "open", DependsOn: []string{"S99"}, Importance: 2, Urgency: 2})
	writeFile(t, filepath.Join(root, store.DirName, store.ConfigName), `{"sync": {"targets": [`+
		`{"name": "a", "path": "A.md", "match": "^Next: .*$", "template": "Next: {{next}}"}]}}`)
	writeFile(t, filepath.Join(root, "A.md"), "Next: old\n")
	writeFile(t, filepath.Join(root, store.DirName, store.RenderDirName, "S99.md"),
		"<!-- GENERATED by slicer. Source: .slicer/slices/S99.json. -->\n")

	code, plain, _ := run(t, "check", "--root", root)
	plainWarnings, plainRest := splitWarnings(plain)
	for _, want := range []string{"stale render: ", "orphan render: ", "stale sync: ", "problem: S2: ",
		"warn: S1b: ", "warn: S1b / ", "gitignore lacks "} {
		if !strings.Contains(plain, want) {
			t.Fatalf("fixture: check output lacks %q:\n%s", want, plain)
		}
	}

	itemCode, out, errOut := run(t, "check", "--item", "S1", "--root", root)
	warnings, rest := splitWarnings(out)
	if itemCode != 1 || code != 1 || errOut != "" {
		t.Errorf("check --item S1 = %d, %q; plain check = %d; want 1 and 1", itemCode, errOut, code)
	}
	if withoutCountsLine(rest) != withoutCountsLine(plainRest) {
		t.Errorf("check --item S1 other lines = %q; want %q", rest, plainRest)
	}
	forms := map[string]bool{}
	for _, w := range warnings {
		switch {
		case strings.HasPrefix(w, "S1: "):
			forms[":"] = true
		case strings.HasPrefix(w, "S1 / "):
			forms["/"] = true
		case !strings.HasPrefix(w, "S1 "):
			t.Errorf("check --item S1 printed another warning: %q", w)
		}
	}
	if !forms[":"] || !forms["/"] {
		t.Errorf("check --item S1 dropped its own warnings: %q", warnings)
	}

	var all, one map[string]any
	for _, c := range []struct {
		into *map[string]any
		args []string
	}{{&all, []string{"check", "--json", "--root", root}}, {&one, []string{"check", "--item", "S1", "--json", "--root", root}}} {
		_, doc, _ := run(t, c.args...)
		if err := json.Unmarshal([]byte(doc), c.into); err != nil {
			t.Fatalf("%q: %v in %q", c.args, err, doc)
		}
	}
	want := []any{}
	for _, w := range warnings {
		want = append(want, w)
	}
	if !reflect.DeepEqual(one["warnings"], want) {
		t.Errorf("--json warnings = %q; want %q", one["warnings"], want)
	}
	delete(all, "warnings")
	delete(one, "warnings")
	if !reflect.DeepEqual(one, all) {
		t.Errorf("--json without warnings = %v; want %v", one, all)
	}

	// The errors are the whole project's, whatever --item keeps; the warnings are those printed.
	errs := 0
	for _, key := range []string{"stale_render", "orphan_render", "stale_sync", "problems"} {
		errs += len(all[key].([]any))
	}
	if !strings.HasSuffix(plain, countsLine(errs, len(plainWarnings), 1)) {
		t.Errorf("check counts line: plain check = %q; want it to end with %q", plain, countsLine(errs, len(plainWarnings), 1))
	}
	if !strings.HasSuffix(out, countsLine(errs, len(warnings), 1)) {
		t.Errorf("check --item S1 counts line: out = %q; want it to end with %q", out, countsLine(errs, len(warnings), 1))
	}

	root = wavedProject(t, model.Item{ID: "S2", Title: "Two", Status: "open", Importance: 2, Urgency: 2})
	run(t, "render", "--root", root)
	if code, out, _ := run(t, "check", "--item", "S2", "--root", root); code != 0 || out != "check passed: 3 items, render and sync current\n"+countsLine(0, 0, 0) {
		t.Errorf("check --item with no warnings left = %d, %q", code, out)
	}
	code, out, _ = run(t, "check", "--item", "S1", "--root", root)
	warnings, _ = splitWarnings(out)
	if code != 0 || len(warnings) == 0 || !strings.HasSuffix(out, "\ncheck passed with warnings\n"+countsLine(0, len(warnings), 0)) {
		t.Errorf("check --item with warnings left = %d, %q", code, out)
	}
}

// TestCheck_Item_IDBoundary: a warning is an item's when a space, ':' or '/'
// follows the id at its start, so an id is never matched as a prefix of a
// longer one. No check writes "ID/" yet, so only this test sees that form.
func TestCheck_Item_IDBoundary(t *testing.T) {
	for warning, want := range map[string]bool{
		"S1 here and s1": true, "S1: x": true, "S1/x": true,
		"S10: x": false, "S1-a: x": false, "S1.2 / Check: x": false, "see S1: x": false, "S1": false,
	} {
		if got := warningAbout(warning, "S1"); got != want {
			t.Errorf("warningAbout(%q, S1) = %v; want %v", warning, got, want)
		}
	}
}

// TestCheck_Item_UnknownID: an id the index lacks fails as show does, before
// any report.
func TestCheck_Item_UnknownID(t *testing.T) {
	root := ignoredProject(t)
	showCode, _, showErr := run(t, "show", "NOPE", "--root", root)
	code, out, errOut := run(t, "check", "--item", "NOPE", "--root", root)
	if code != showCode || errOut != showErr || out != "" {
		t.Errorf("check --item NOPE = %d, %q, %q; want %d, no report and %q", code, out, errOut, showCode, showErr)
	}
	if _, out, _ := run(t, "check", "--item", "NOPE", "--json", "--root", root); !strings.Contains(out, `"no_such_item"`) ||
		strings.Contains(out, "stale_render") {
		t.Errorf("check --item NOPE --json = %q; want only the no_such_item error", out)
	}
}

// TestCheck_Item_Recursive: an item id names one project's item, so --item with
// -r is a usage error.
func TestCheck_Item_Recursive(t *testing.T) {
	root := ignoredProject(t)
	code, out, _ := run(t, "check", "-r", "--item", "S01", "--root", root)
	if code != 2 || !strings.Contains(out, "--item cannot be combined with --recursive") {
		t.Errorf("check -r --item = %d, %q; want 2 and the refusal", code, out)
	}
}

// summaryProject has two live slices with warnings and renders them, so check
// passes with warnings: S01 has two (a Check path the tree lacks, and a Failing
// tests section with no backticked name), S02 has one (a Check path the tree
// lacks). Each slice has a boundary and an Implement section, so no other
// warning comes from them, and the .gitignore file keeps check's own .gitignore
// advice out.
func summaryProject(t *testing.T) string {
	t.Helper()
	root := trackProject(t, model.Item{ID: "S01", Title: "One", Status: "open", HasSlice: true, Importance: 2, Urgency: 2},
		model.Item{ID: "S02", Title: "Two", Status: "open", HasSlice: true, Importance: 2, Urgency: 2})
	writeFile(t, filepath.Join(root, store.DirName, ".gitignore"), "feedback.md\nfeedback-reported.json\nrelay-runs.jsonl\nlock\n")
	sections := map[string][]model.Section{
		"S01": {{Heading: "Failing tests", Body: "names to come"}, {Heading: "Check", Body: "- `go test ./nope/`"},
			{Heading: "Implement", Body: "- Do the thing."}},
		"S02": {{Heading: "Check", Body: "- `go test ./nope/`"}, {Heading: "Implement", Body: "- Do the thing."}},
	}
	for id, secs := range sections {
		b, err := jsonio.Encode((&model.Slice{ID: id, Title: id, Lead: []string{}, Notes: []string{}, Boundary: "nothing else",
			Sections: secs}).ToDict())
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(root, store.DirName, store.SlicesDirName, id+".json"), string(b))
	}
	run(t, "render", "--root", root)
	return root
}

// TestCheck_SummaryCountsWarningsPerItem: --summary replaces the warn lines with
// one count line per item that has warnings, and keeps the closing line and the
// exit status of plain check.
func TestCheck_SummaryCountsWarningsPerItem(t *testing.T) {
	root := summaryProject(t)
	plainCode, plain, _ := run(t, "check", "--root", root)
	plainWarnings, _ := splitWarnings(plain)
	if plainCode != 0 || len(plainWarnings) != 3 {
		t.Fatalf("fixture: plain check = %d, %q; want exit 0 with three warnings", plainCode, plain)
	}
	code, out, errOut := run(t, "check", "--summary", "--root", root)
	warnings, rest := splitWarnings(out)
	if code != 0 || errOut != "" {
		t.Errorf("check --summary = %d, %q; want 0 and no stderr", code, errOut)
	}
	if want := []string{"S01: 2 warnings", "S02: 1 warning"}; !slices.Equal(warnings, want) {
		t.Errorf("check --summary warn lines = %q; want %q", warnings, want)
	}
	if want := "check passed with warnings\n" + countsLine(0, 3, 0); !strings.HasSuffix(out, want) {
		t.Errorf("check --summary = %q; want it to end with %q", out, want)
	}
	if _, plainRest := splitWarnings(plain); rest != plainRest {
		t.Errorf("check --summary other lines = %q; want %q", rest, plainRest)
	}
}

// TestCheck_SummaryKeepsProblems: with a stale render, --summary still prints the
// stale render line in full and the failed line, exits as plain check does, and
// its count lines come in index order with other last.
func TestCheck_SummaryKeepsProblems(t *testing.T) {
	root := wavedProject(t)
	plainCode, plain, _ := run(t, "check", "--root", root)
	code, out, _ := run(t, "check", "--summary", "--root", root)
	_, plainRest := splitWarnings(plain)
	_, rest := splitWarnings(out)
	if plainCode != 1 || code != plainCode {
		t.Errorf("check --summary = %d; plain check = %d; want both 1", code, plainCode)
	}
	if !strings.HasSuffix(out, countsLine(4, 9, 1)) {
		t.Errorf("check --summary = %q; want it to end with %q", out, countsLine(4, 9, 1))
	}
	for _, want := range []string{
		strings.ReplaceAll(staleLine, "%s", "ROADMAP.html"), strings.ReplaceAll(staleLine, "%s", "ROADMAP.md"),
		"check failed: 4 stale renders; run `slicer render`, then re-run\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("check --summary lacks %q:\n%s", want, out)
		}
	}
	if rest != plainRest {
		t.Errorf("check --summary other lines = %q; want %q", rest, plainRest)
	}
	if warnings, _ := splitWarnings(out); !slices.Equal(warnings, []string{"S1: 4 warnings", "S1b: 4 warnings", "other: 1 warning"}) {
		t.Errorf("check --summary warn lines = %q; want the counts in index order with other last", warnings)
	}
}

// TestCheck_SummaryJSON: with --json, --summary empties warnings and adds
// warning_counts, which maps each id with warnings to its count in index order,
// with the warnings that name no item under other.
func TestCheck_SummaryJSON(t *testing.T) {
	root := wavedProject(t)
	_, doc, _ := run(t, "check", "--summary", "--json", "--root", root)
	var got map[string]any
	if err := json.Unmarshal([]byte(doc), &got); err != nil {
		t.Fatalf("%v in %q", err, doc)
	}
	if !reflect.DeepEqual(got["warnings"], []any{}) {
		t.Errorf("--summary --json warnings = %v; want empty", got["warnings"])
	}
	want := map[string]any{"S1": float64(4), "S1b": float64(4), "other": float64(1)}
	if !reflect.DeepEqual(got["warning_counts"], want) {
		t.Errorf("--summary --json warning_counts = %v; want %v", got["warning_counts"], want)
	}
	at := []int{strings.Index(doc, `"S1":`), strings.Index(doc, `"S1b":`), strings.Index(doc, `"other":`)}
	if !slices.IsSorted(at) || slices.Contains(at, -1) {
		t.Errorf("--summary --json warning_counts keys out of index order: %v in %q", at, doc)
	}
}

// TestCheck_SummaryWithItem: --summary with --item prints only that item's
// count line.
func TestCheck_SummaryWithItem(t *testing.T) {
	root := wavedProject(t)
	code, out, _ := run(t, "check", "--summary", "--item", "S1", "--root", root)
	warnings, _ := splitWarnings(out)
	if want := []string{"S1: 4 warnings"}; code != 1 || !slices.Equal(warnings, want) {
		t.Errorf("check --summary --item S1 = %d, warn lines %q; want 1 and %q", code, warnings, want)
	}
}

// TestCheck_ErrorsOnly_KeepsErrorsAndCounts: --errors-only prints no warn line
// and otherwise the output of plain check, its closing line and counts line
// included, with the same exit status.
func TestCheck_ErrorsOnly_KeepsErrorsAndCounts(t *testing.T) {
	root := wavedProject(t)
	plainCode, plain, _ := run(t, "check", "--root", root)
	code, out, _ := run(t, "check", "--errors-only", "--root", root)
	if code != 1 || plainCode != 1 {
		t.Errorf("check --errors-only = %d; plain check = %d; want both 1", code, plainCode)
	}
	if warnings, _ := splitWarnings(out); len(warnings) != 0 {
		t.Errorf("check --errors-only printed warnings: %q", warnings)
	}
	if _, plainRest := splitWarnings(plain); out != plainRest || !strings.HasSuffix(out, countsLine(4, 9, 1)) {
		t.Errorf("check --errors-only = %q; want plain check's other lines ending with %q", out, countsLine(4, 9, 1))
	}
}

// TestCheck_ErrorsOnly_PassingWithWarnings: a passing check with warnings still
// says so under --errors-only, since the closing line counts the warnings it hides.
func TestCheck_ErrorsOnly_PassingWithWarnings(t *testing.T) {
	root := summaryProject(t)
	code, out, errOut := run(t, "check", "--errors-only", "--root", root)
	if want := "check passed with warnings\n" + countsLine(0, 3, 0); code != 0 || out != want || errOut != "" {
		t.Errorf("check --errors-only = %d, %q, %q; want 0 and %q", code, out, errOut, want)
	}
}

// TestCheck_ErrorsOnly_JSON: --errors-only empties warnings in --json and keeps
// every other member; with --summary, warning_counts stays. In text, --summary
// with --errors-only prints no warn line.
func TestCheck_ErrorsOnly_JSON(t *testing.T) {
	root := wavedProject(t)
	decode := func(args ...string) map[string]any {
		t.Helper()
		var got map[string]any
		_, doc, _ := run(t, args...)
		if err := json.Unmarshal([]byte(doc), &got); err != nil {
			t.Fatalf("%q: %v in %q", args, err, doc)
		}
		return got
	}
	plain := decode("check", "--json", "--root", root)
	errs := decode("check", "--errors-only", "--json", "--root", root)
	if !reflect.DeepEqual(errs["warnings"], []any{}) {
		t.Errorf("check --errors-only --json warnings = %v; want empty", errs["warnings"])
	}
	delete(plain, "warnings")
	delete(errs, "warnings")
	if !reflect.DeepEqual(errs, plain) {
		t.Errorf("check --errors-only --json = %v; want plain --json without warnings %v", errs, plain)
	}
	summed := decode("check", "--errors-only", "--summary", "--json", "--root", root)
	if !reflect.DeepEqual(summed["warnings"], []any{}) {
		t.Errorf("check --errors-only --summary --json warnings = %v; want empty", summed["warnings"])
	}
	if _, ok := summed["warning_counts"]; !ok {
		t.Errorf("check --errors-only --summary --json lacks warning_counts: %v", summed)
	}
	if _, out, _ := run(t, "check", "--summary", "--errors-only", "--root", root); strings.Contains(out, "warn: ") {
		t.Errorf("check --summary --errors-only printed a warn line:\n%s", out)
	}
}

// TestLand_PostCheck: land runs check after rendering, as Python's _post_check:
// silent when it passes (see TestLand_PrintsGitCommands); when it fails the
// report lines and a closing line go to stderr and the exit is 1, with the
// landing's own output on stdout.
func TestLand_PostCheck(t *testing.T) {
	waits := model.Item{ID: "S02", Title: "Waits", Status: "open", DependsOn: []string{"S99"}, Importance: 2, Urgency: 2}
	main, _ := landProject(t, started("S01"), waits)
	code, out, errOut := run(t, "land", "S01", "--branch", "feat", "--note", "landed", "--owner", "kim", "--root", main)
	if code != 1 || !strings.HasPrefix(out, "S01 -> done\nrendered ") || !strings.Contains(out, "git commands left to run:\n") {
		t.Errorf("land on a failing project = %d, %q; want 1 and land's own output", code, out)
	}
	if !strings.HasPrefix(errOut, "problem: S02: ") || !strings.HasSuffix(errOut, strings.Replace(checkFailedTail, "%s", "land", 1)) {
		t.Errorf("stderr = %q; want the problem line and the closing line", errOut)
	}
	if !exists(filepath.Join(main, store.DirName, store.SlicesDirName, "done", "S01.json")) {
		t.Error("the landing did not stay landed")
	}
}
