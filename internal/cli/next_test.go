package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// nextProject writes a project with the default config and items, and
// returns its root.
func nextProject(t *testing.T, items ...model.Item) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, store.DirName)
	if err := os.MkdirAll(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, store.ConfigName), []byte("{}\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	ix := &model.Index{Version: model.SchemaVersion, IDPrefix: "S", IDWidth: 2, NextID: len(items) + 1,
		Items: items, Catalog: model.Catalog{NextID: 1, IDPrefix: "C", IDWidth: 2}}
	if err := jsonio.WriteJSON(filepath.Join(dir, store.IndexName), ix.ToDict()); err != nil {
		t.Fatal(err)
	}
	return root
}

func runSlicer(argv ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := Run(argv, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// With nothing eligible, next prints the null item and what is blocked, as
// a result and not an error, and exits 2.
func TestNext_NoItem_ExitTwoBlocked(t *testing.T) {
	waiting := model.Item{ID: "S01", Title: "Waits", Status: "open", DependsOn: []string{"S02"}, Importance: 2, Urgency: 2}
	parked := model.Item{ID: "S02", Title: "Parked", Status: "parked", Importance: 2, Urgency: 2}
	root := nextProject(t, waiting, parked)

	code, stdout, stderr := runSlicer("next", "--root", root, "--json")
	want := "{\n  \"item\": null,\n  \"blocked\": [\n    {\n      \"id\": \"S01\",\n      \"waiting_on\": [\n        \"S02\"\n      ]\n    }\n  ]\n}\n"
	if code != 2 || stdout != want || stderr != "" {
		t.Fatalf("next --json: exit %d, stdout %q, stderr %q; want 2, %q, empty", code, stdout, stderr, want)
	}
	code, stdout, stderr = runSlicer("next", "--root", root)
	if code != 2 || stdout != "blocked S01 waits on S02\n" || stderr != "" {
		t.Fatalf("next: exit %d, stdout %q, stderr %q; want 2 and the blocked line", code, stdout, stderr)
	}
}

// The flags whose support is not ported, --start-to among them, are each code
// not_implemented after the usage checks, and nothing is written.
func TestNext_Unported_NotImplemented(t *testing.T) {
	root := nextProject(t, model.Item{ID: "S01", Title: "One", Status: "open", Importance: 2, Urgency: 2})
	before, err := os.ReadFile(filepath.Join(root, store.DirName, store.IndexName))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		what string
	}{
		{[]string{"--status", "later", "--start", "--start-to", "started"}, "`slicer next --start-to`"},
		{[]string{"--status", "later", "--start", "--start-to", "started", "--render"}, "`slicer next --start-to`"},
		{[]string{"--ready", "--min-trust", "unverified"}, "note packs (--min-trust, --notes-budget)"},
		{[]string{"--show"}, "`slicer next --show`"},
	} {
		code, stdout, stderr := runSlicer(append([]string{"next", "--root", root}, tc.args...)...)
		want := "slicer: slicer-go does not implement " + tc.what + " yet\n"
		if code != 2 || stdout != "" || stderr != want {
			t.Errorf("next %v: exit %d, stdout %q, stderr %q; want 2 and %q", tc.args, code, stdout, stderr, want)
		}
	}
	after, err := os.ReadFile(filepath.Join(root, store.DirName, store.IndexName))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("index changed")
	}
	// The usage checks come first, as in Python.
	code, _, stderr := runSlicer("next", "--root", root, "--min-trust", "unverified")
	if code != 2 || stderr != "slicer: --min-trust and --notes-budget on next require --ready\n" {
		t.Fatalf("--min-trust without --ready: exit %d, stderr %q", code, stderr)
	}
}

// TestNext_OwnFlagChecks_BeforeStrict: next runs its own flag checks in
// Python's order, so --strict without --render does not win over an earlier
// check; Python's next is not a wrapped command.
func TestNext_OwnFlagChecks_BeforeStrict(t *testing.T) {
	root := nextProject(t, model.Item{ID: "S01", Title: "One", Status: "open", Importance: 2, Urgency: 2})
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--strict", "--notes-kind", "x"}, "slicer: --notes-kind on next requires --ready\n"},
		{[]string{"--strict", "--owner", "x"}, "slicer: --owner on next requires --start\n"},
		{[]string{"--start", "--strict"}, "slicer: --strict has no effect without --render\n"},
	} {
		code, stdout, stderr := runSlicer(append([]string{"next", "--root", root}, tc.args...)...)
		if code != 2 || stdout != "" || stderr != tc.want {
			t.Errorf("next %v: exit %d, stdout %q, stderr %q; want 2 and %q", tc.args, code, stdout, stderr, tc.want)
		}
	}
	// Under -r the same check answers for each project.
	expectRun(t, 2, "== . ==\nerror: --strict has no effect without --render\n", "",
		"next", "--root", root, "-r", "--strict")
}

// next, find and deps see the work a sibling git worktree holds: next skips
// it and says where, and the queue rows name the worktree.
//
// ork:passes-on-base
func TestSiblingWork_NextFindDeps(t *testing.T) {
	root := siblingProject(t)
	expectRun(t, 2, "skipped S01 (in work in wt:wt-a, wt:wt-b)\nskipped S02 (in work in wt:wt-b)\n", "",
		"next", "--root", root)
	expectRun(t, 0, "  1  S02   review  wt:wt-b      -      22    -         Two\n      matched in title: Two\n", "",
		"find", "two", "--root", root)
	expectRun(t, 0, "  1  S01   —       wt:wt-a+1      -      22    -         One\n"+
		"  2  S02   review  wt:wt-b        -      22    -         Two\n", "", "deps", "--root", root)
}

// next titles a pickup with the short title when the item has one.
//
// ork:passes-on-base
func TestNext_Text_ShortTitle(t *testing.T) {
	root := nextProject(t, model.Item{ID: "S01", Title: "The long title", ShortTitle: jsonio.String("Short"),
		Status: "open", Importance: 2, Urgency: 2})
	expectRun(t, 0, "S01  Short\n     score 22 · —\n", "", "next", "--root", root)
}

// --ready prints the pickup, its slice outline (the boundary's whitespace
// collapsed as Python's str.split() does) and the Blocked block; a
// --section the slice lacks is code no_such_section.
func TestNext_Ready_TextAndSections(t *testing.T) {
	root := nextProject(t,
		model.Item{ID: "S01", Title: "One", Status: "open", HasSlice: true, Importance: 2, Urgency: 2},
		model.Item{ID: "S02", Title: "Two", Status: "open", DependsOn: []string{"S03"}, Importance: 1, Urgency: 1},
		model.Item{ID: "S03", Title: "Three", Status: "parked", Importance: 1, Urgency: 1})
	// \x1c and \x1f are whitespace to Python's str.split(), not to Go's
	// strings.Fields.
	sl := model.Slice{ID: "S01", Title: "One", Boundary: "**Not in this slice:**\n  later\x1cnow\x1f", Sections: []model.Section{
		{Heading: "Implement", Body: "x"}, {Heading: "Check", Body: "y"}}}
	path := filepath.Join(root, store.DirName, "slices", "S01.json")
	if err := jsonio.WriteJSON(path, sl.ToDict()); err != nil {
		t.Fatal(err)
	}
	code, stdout, _ := runSlicer("next", "--root", root, "--ready", "--path")
	want := "S01  One\n     score 22 · —\n     (run `slicer show S01`)\n     " + path + "\n" +
		"     boundary  **Not in this slice:** later now\n     sections  Implement, Check\n" +
		"Blocked\n  S02 waits on S03\n"
	if code != 0 || stdout != want {
		t.Fatalf("next --ready: exit %d\n%s\nwant\n%s", code, stdout, want)
	}
	code, stdout, stderr := runSlicer("next", "--root", root, "--ready", "--section", "Why")
	if code != 2 || stdout != "" || stderr != "slicer: S01 has no section 'Why'\n" {
		t.Fatalf("missing section: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}
