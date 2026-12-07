package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// parallelProject writes a project with config cfg, items, and for each id in
// files a slice whose Files section backticks those paths.
func parallelProject(t *testing.T, cfg string, files map[string][]string, items ...model.Item) string {
	t.Helper()
	root := nextProject(t, items...)
	writeFile(t, filepath.Join(root, store.DirName, store.ConfigName), cfg)
	for id, names := range files {
		body := ""
		for _, n := range names {
			body += "- `" + n + "`\n"
		}
		sl := model.Slice{ID: id, Sections: []model.Section{{Heading: "Files", Body: body}}}
		if err := jsonio.WriteJSON(filepath.Join(root, store.DirName, "slices", id+".json"), sl.ToDict()); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

const filesConfig = `{"files_section": "Files", "required_sections": []}` + "\n"

func open(id, title string, deps ...string) model.Item {
	return model.Item{ID: id, Title: title, Status: "open", DependsOn: deps, Importance: 2, Urgency: 2}
}

// plan-parallel prints Python's bytes: the JSON keys in order with empty lists
// kept, and one aligned block per set.
func TestPlanParallel_Output(t *testing.T) {
	root := parallelProject(t, filesConfig, map[string][]string{
		"S01": {"src/a.py", "docs/x.md"}, "S02": {"src/b.py:12", "docs/x.md"}, "S03": {"src/c.py"},
	}, open("S01", "first"), open("S02", "overlaps first"), open("S03", "dependent", "S01"))

	code, stdout, stderr := runSlicer("plan-parallel", "--root", root, "--json")
	want := "{\n  \"width\": 4,\n  \"waves\": [\n    {\n      \"wave\": 1,\n      \"items\": [\n        {\n          \"id\": \"S01\",\n          \"title\": \"first\",\n          \"reason\": \"\"\n        }\n      ]\n    },\n    {\n      \"wave\": 2,\n      \"items\": [\n        {\n          \"id\": \"S02\",\n          \"title\": \"overlaps first\",\n          \"reason\": \"shares: S01 docs/x.md\"\n        },\n        {\n          \"id\": \"S03\",\n          \"title\": \"dependent\",\n          \"reason\": \"after: S01\"\n        }\n      ]\n    }\n  ],\n  \"in_flight\": [],\n  \"unplaced\": [],\n  \"blocked\": []\n}\n"
	if code != 0 || stdout != want || stderr != "" {
		t.Errorf("--json: exit %d, stdout %q, stderr %q; want 0, %q", code, stdout, stderr, want)
	}
	code, stdout, stderr = runSlicer("plan-parallel", "--root", root)
	want = "wave 1\n  S01  first\nwave 2\n  S02  overlaps first  shares: S01 docs/x.md\n  S03  dependent       after: S01\n"
	if code != 0 || stdout != want || stderr != "" {
		t.Errorf("text: exit %d, stdout %q, stderr %q; want 0, %q", code, stdout, stderr, want)
	}
	code, stdout, _ = runSlicer("plan-parallel", "--root", root, "--json", "--lean")
	if code != 0 || strings.Contains(stdout, `"reason":""`) ||
		!strings.HasSuffix(stdout, `"in_flight":[],"unplaced":[],"blocked":[]}`+"\n") {
		t.Errorf("--lean: exit %d, stdout %q; want empty lists kept and the empty reason dropped", code, stdout)
	}
}

// --width defaults to 4.
func TestPlanParallel_WidthDefaultsToFour(t *testing.T) {
	files := map[string][]string{}
	var items []model.Item
	for _, id := range []string{"S01", "S02", "S03", "S04", "S05"} {
		files[id] = []string{"src/" + id + ".go"}
		items = append(items, open(id, "t"))
	}
	root := parallelProject(t, filesConfig, files, items...)
	code, stdout, stderr := runSlicer("plan-parallel", "--root", root)
	want := "wave 1\n  S01  t\n  S02  t\n  S03  t\n  S04  t\nwave 2\n  S05  t  width\n"
	if code != 0 || stdout != want || stderr != "" {
		t.Errorf("default: exit %d, stdout %q, stderr %q; want 0, %q", code, stdout, stderr, want)
	}
	code, stdout, _ = runSlicer("plan-parallel", "--root", root, "--width", "5")
	if code != 0 || strings.Contains(stdout, "wave 2") {
		t.Errorf("--width 5: exit %d, stdout %q; want one set", code, stdout)
	}
}

// Every block in order, titled with the short title in text and the title in
// JSON; the skips follow the wave conflicts.
func TestPlanParallel_AllBlocks(t *testing.T) {
	one, two := 1, 2
	flying := open("S01", "In flight")
	flying.Status = "started"
	placed := open("S02", "Placed item with a long title")
	placed.ShortTitle = jsonio.String("Placed")
	placed.Wave = &one
	later := open("S04", "Later")
	later.Wave = &two
	placed.DependsOn = []string{"S04"}
	held := open("S05", "Held one")
	held.Flags = []string{"needs-owner"}
	root := parallelProject(t,
		`{"files_section": "Files", "required_sections": [], "hold_flags": ["needs-owner"]}`+"\n",
		map[string][]string{"S01": {"src/a.go"}, "S02": {"src/b.go"}, "S04": {"src/d.go"}, "S06": {"src/f.go"}},
		flying, placed, open("S03", "No files", "S05"), later, held, open("S06", "Waits", "S05"))

	code, stdout, stderr := runSlicer("plan-parallel", "--root", root)
	want := "in flight\n  S01  In flight\n" +
		"wave 1\n  S04  Later\n" +
		"wave 2\n  S02  Placed  after: S04\n" +
		"unplaced\n  S03  No files  no_files\n" +
		"Blocked\n  S06 waits on S05\n" +
		"wave conflict: S02 (wave 1) depends on S04 (wave 2)\n" +
		"Held\n  S05 Held one [needs-owner]\n"
	if code != 0 || stdout != want || stderr != "" {
		t.Errorf("text: exit %d, stdout %q, stderr %q; want 0, %q", code, stdout, stderr, want)
	}
	code, stdout, _ = runSlicer("plan-parallel", "--root", root, "--json", "--lean")
	want = `{"width":4,"waves":[{"wave":1,"items":[{"id":"S04","title":"Later"}]},` +
		`{"wave":2,"items":[{"id":"S02","title":"Placed item with a long title","reason":"after: S04"}]}],` +
		`"in_flight":[{"id":"S01","title":"In flight"}],` +
		`"unplaced":[{"id":"S03","title":"No files","reason":"no_files"}],` +
		`"blocked":[{"id":"S06","waiting_on":["S05"]}],` +
		`"wave_conflicts":[{"id":"S02","wave":1,"depends_on":"S04","depends_wave":2}],` +
		`"held":[{"id":"S05","title":"Held one","flags":["needs-owner"]}]}` + "\n"
	if code != 0 || stdout != want {
		t.Errorf("--json: exit %d, stdout %q; want 0, %q", code, stdout, want)
	}
	// --lean drops empty values, so only plain --json shows that a row in
	// flight has no reason key.
	code, stdout, _ = runSlicer("plan-parallel", "--root", root, "--json")
	want = "\"in_flight\": [\n    {\n      \"id\": \"S01\",\n      \"title\": \"In flight\"\n    }\n  ],"
	if code != 0 || !strings.Contains(stdout, want) {
		t.Errorf("in_flight: exit %d, stdout %q; want %q", code, stdout, want)
	}
}

// --tree, --size, --flag, --no-flag and --max-attempts narrow the pool.
func TestPlanParallel_Filters(t *testing.T) {
	a, b := open("S01", "a"), open("S02", "b")
	a.Trees, a.Size, a.Flags = []string{"core"}, jsonio.String("S"), []string{"x"}
	b.Attempts = 3
	root := parallelProject(t, filesConfig,
		map[string][]string{"S01": {"src/a.go"}, "S02": {"src/b.go"}}, a, b)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--tree", "core"}, "wave 1\n  S01  a\n"},
		{[]string{"--size", "S"}, "wave 1\n  S01  a\n"},
		{[]string{"--flag", "x"}, "wave 1\n  S01  a\n"},
		{[]string{"--no-flag", "x"}, "wave 1\n  S02  b\n"},
		{[]string{"--max-attempts", "3"}, "wave 1\n  S01  a\nskipped S02 (attempts 3 >= max_attempts 3)\n"},
	} {
		code, stdout, stderr := runSlicer(append([]string{"plan-parallel", "--root", root}, tc.args...)...)
		if code != 0 || stdout != tc.want || stderr != "" {
			t.Errorf("%v: exit %d, stdout %q, stderr %q; want 0, %q", tc.args, code, stdout, stderr, tc.want)
		}
	}
}

// With no set to offer, the plan keeps its shape and exits 2.
func TestPlanParallel_NoSets_ExitTwo(t *testing.T) {
	root := parallelProject(t, filesConfig, nil)
	code, stdout, stderr := runSlicer("plan-parallel", "--root", root)
	if code != 2 || stdout != "nothing to plan\n" || stderr != "slicer: warning: no item has the configured files_section 'Files'; run `slicer config files_section NAME` to name the files heading\n" {
		t.Errorf("text: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	code, stdout, _ = runSlicer("plan-parallel", "--root", root, "--json")
	want := "{\n  \"width\": 4,\n  \"waves\": [],\n  \"in_flight\": [],\n  \"unplaced\": [],\n  \"blocked\": []\n}\n"
	if code != 2 || stdout != want {
		t.Errorf("--json: exit %d, stdout %q; want 2, %q", code, stdout, want)
	}
	code, stdout, _ = runSlicer("plan-parallel", "--root", root, "--json", "--lean")
	want = `{"width":4,"waves":[],"in_flight":[],"unplaced":[],"blocked":[]}` + "\n"
	if code != 2 || stdout != want {
		t.Errorf("--lean: exit %d, stdout %q; want 2, %q", code, stdout, want)
	}
}

// Without files_section the command is a usage error.
func TestPlanParallel_NoFilesSection(t *testing.T) {
	root := nextProject(t, open("S01", "a"))
	code, stdout, stderr := runSlicer("plan-parallel", "--root", root)
	if code != 2 || stdout != "" || !strings.HasPrefix(stderr, "slicer: plan-parallel needs files_section") {
		t.Errorf("exit %d, stdout %q, stderr %q; want 2 naming files_section", code, stdout, stderr)
	}
}

// An item a sibling worktree has in work is skipped and reported.
func TestPlanParallel_SiblingClaim_Skipped(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main, sibling := filepath.Join(parent, "main"), filepath.Join(parent, "wt-a")
	writeProject(t, main)
	gitT(t, main, "init", "-q", "-b", "main")
	gitT(t, main, "commit", "-q", "--allow-empty", "-m", "init")
	gitT(t, main, "worktree", "add", "-q", "-b", "a", sibling)
	writeProject(t, main, open("S01", "one"), open("S02", "two"))
	writeFile(t, filepath.Join(main, store.DirName, store.ConfigName), filesConfig)
	for _, id := range []string{"S01", "S02"} {
		sl := model.Slice{ID: id, Sections: []model.Section{{Heading: "Files", Body: "`src/" + id + ".go`\n"}}}
		if err := jsonio.WriteJSON(filepath.Join(main, store.DirName, "slices", id+".json"), sl.ToDict()); err != nil {
			t.Fatal(err)
		}
	}
	claimed := open("S01", "one")
	claimed.Status, claimed.ClaimOwner, claimed.ClaimAt = "started", "kim", "2026-01-01T00:00:00Z"
	writeProject(t, sibling, claimed)

	code, stdout, stderr := runSlicer("plan-parallel", "--root", main)
	want := "wave 1\n  S02  two\nskipped S01 (in work in wt:wt-a)\n"
	if code != 0 || stdout != want || stderr != "" {
		t.Errorf("exit %d, stdout %q, stderr %q; want 0, %q", code, stdout, stderr, want)
	}
}
