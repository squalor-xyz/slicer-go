package cli

import (
	"path/filepath"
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
		"check failed: 2 stale renders; run `slicer render`, then re-run\n"
	if code, out, errOut := run(t, "check", "--root", root); code != 1 || out != want || errOut != "" {
		t.Fatalf("check = %d, %q, %q; want 1 and %q", code, out, errOut, want)
	}
	if code, _, _ := run(t, "render", "--root", root); code != 0 {
		t.Fatal("render failed")
	}
	if code, out, errOut := run(t, "check", "--root", root); code != 0 || out != "check passed: 3 items, render and sync current\n" || errOut != "" {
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

// TestCheck_Recursive_NotImplemented: -r is not ported.
func TestCheck_Recursive_NotImplemented(t *testing.T) {
	root := trackProject(t)
	if code, out, _ := run(t, "check", "-r", "--json", "--root", root); code != 2 || errorCode(t, out) != "not_implemented" {
		t.Errorf("check -r = %d, %q; want not_implemented", code, out)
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
	source := "## T\n\n### Check\n- `python -m unittest discover -s tests -t . -k beta` ran 4 tests\n- `--oops`\n\n" +
		"### Implement\n- CHANGELOG.md: add a line\n"
	code, out, errOut := runStdin(t, source, "promote", "S01", "--stdin", "--root", root)
	path := filepath.Join(root, store.DirName, store.SlicesDirName, "S01.json")
	want := "promoted S01 -> " + path + "\n" +
		"warn: S01 / Implement: a line starts with CHANGELOG.md as a file to edit; this project writes changelog entries " +
		"one file per slice, so name landed-changed/S01.md (written by slicer changelog add S01) instead\n" +
		"warn: S01 / Check: --oops is not a command (in `--oops`); each backticked span and code line in Check is run as a " +
		"command, so write keys, flags and file names in plain words\n" +
		"warn: S01 / Check: -k beta selects 1 tests (1 in the tree, 0 more named in Failing tests), not the 4 this line states " +
		"(in `python -m unittest discover -s tests -t . -k beta`); fix the count or the pattern\n"
	if code != 0 || out != want || errOut != "" {
		t.Errorf("promote = %d, %q, %q; want %q", code, out, errOut, want)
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
