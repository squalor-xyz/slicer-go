package cli

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

func intp(n int) *int { return &n }

// gitT runs a test-setup git command in dir with no global or system
// configuration.
func gitT(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+filepath.Join(dir, ".no-gitconfig"),
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.invalid")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
}

// writeProject writes a default config and an index holding items under
// root's .slicer directory.
func writeProject(t *testing.T, root string, items ...model.Item) {
	t.Helper()
	dir := filepath.Join(root, store.DirName)
	if err := os.MkdirAll(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, store.ConfigName), []byte("{}\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	// The lock line a writer would add to .slicer/.gitignore, so that taking the
	// project lock changes nothing in a test that compares the tree.
	if err := os.WriteFile(filepath.Join(dir, store.GitignoreName), []byte("lock\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	ix := &model.Index{Version: model.SchemaVersion, IDPrefix: "S", IDWidth: 2, NextID: 10,
		Items: items, Catalog: model.Catalog{NextID: 1, IDPrefix: "C", IDWidth: 2}}
	if err := jsonio.WriteJSON(filepath.Join(dir, store.IndexName), ix.ToDict()); err != nil {
		t.Fatal(err)
	}
}

// siblingProject is a main checkout with two linked worktrees beside it,
// wt-a and wt-b, each with its own copy of the roadmap, and returns the
// main checkout's root.
func siblingProject(t *testing.T) string {
	t.Helper()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(parent, "main")
	if err := os.MkdirAll(main, 0o777); err != nil {
		t.Fatal(err)
	}
	gitT(t, main, "init", "-q", "-b", "main")
	gitT(t, main, "commit", "-q", "--allow-empty", "-m", "init")
	gitT(t, main, "worktree", "add", "-q", "-b", "a", filepath.Join(parent, "wt-a"))
	gitT(t, main, "worktree", "add", "-q", "-b", "b", filepath.Join(parent, "wt-b"))
	writeProject(t, main,
		model.Item{ID: "S01", Title: "One", Status: "open", Importance: 2, Urgency: 2},
		model.Item{ID: "S02", Title: "Two", Status: "open", Importance: 2, Urgency: 2},
		model.Item{ID: "S03", Title: "Three", Status: "done", Importance: 2, Urgency: 2})
	writeProject(t, filepath.Join(parent, "wt-a"),
		model.Item{ID: "S01", Title: "One", Status: "started", ClaimOwner: "lee", ClaimAt: "2026-01-01T00:00:00Z",
			Importance: 2, Urgency: 2},
		model.Item{ID: "S10", Title: "Ten only in a", Status: "open", Importance: 2, Urgency: 2})
	writeProject(t, filepath.Join(parent, "wt-b"),
		model.Item{ID: "S01", Title: "One", Status: "started", ClaimOwner: "kim", ClaimAt: "2026-01-01T00:00:00Z",
			Importance: 2, Urgency: 2},
		model.Item{ID: "S02", Title: "Two", Status: "review", Importance: 2, Urgency: 2},
		model.Item{ID: "S03", Title: "Three", Status: "started", Importance: 2, Urgency: 2},
		model.Item{ID: "S09", Title: "Nine only in b", Status: "open", Importance: 2, Urgency: 2},
		model.Item{ID: "S08", Title: "Eight claimed in b", Status: "open", ClaimOwner: "kim",
			ClaimAt: "2026-01-01T00:00:00Z", Importance: 2, Urgency: 2})
	return main
}

// readsProject writes the project the read-command tests share: a blocked
// item, a claimed one, a done one and a sliver, S01's slice with the default
// slice template, and a history log. The expected text in these tests is what
// the Python slicer prints for the same files.
func readsProject(t *testing.T) string {
	t.Helper()
	root := nextProject(t,
		model.Item{ID: "S01", Title: "One", ShortTitle: jsonio.String(""), Status: "open", HasSlice: true,
			Size: jsonio.String("M"), Trees: []string{"core"}, Findings: jsonio.String("found it"),
			Importance: 3, Urgency: 3, Effort: intp(2)},
		model.Item{ID: "S02", Title: "Two waits", ShortTitle: jsonio.String("Two"), Status: "open",
			DependsOn: []string{"S01"}, Importance: 2, Urgency: 2},
		model.Item{ID: "S03", Title: "Three", Status: "started", ClaimOwner: "kim", ClaimAt: "2026-01-02T03:04:05Z",
			Size: jsonio.String("S"), Importance: 1, Urgency: 3, Effort: intp(1), Attempts: 1},
		model.Item{ID: "S04", Title: "Four", Status: "done", Importance: 2, Urgency: 2},
		model.Item{ID: "S05", Title: "Five", Status: "open", Parent: "S01", Importance: 1, Urgency: 1},
	)
	dir := filepath.Join(root, store.DirName)
	sl := model.Slice{ID: "S01", Title: "One", Lead: []string{"Lead text."}, Size: "M",
		Boundary: "**Not in this slice:** later", Sections: []model.Section{
			{Heading: "Why", Body: "Because the alpha needle matters."},
			{Heading: "Implement", Body: "impl body"},
			{Heading: "Check", Body: "check body"},
		}}
	if err := jsonio.WriteJSON(filepath.Join(dir, "slices", "S01.json"), sl.ToDict()); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "templates"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "templates", "slice.md"), []byte(render.Default("slice.md")), 0o666); err != nil {
		t.Fatal(err)
	}
	log := `{"when": "2026-01-01T10:00:00Z", "item": "S01", "action": "add", "from": "", "to": "open", "note": "One"}
{"when": "2026-01-02T10:00:00Z", "item": "S03", "action": "start", "from": "open", "to": "started", "note": "", "by": "kim"}
{"when": "2026-01-01T10:00:00Z", "item": "S02", "action": "add", "from": "", "to": "open", "note": "Two waits"}
{"when": "2026-01-03T10:00:00+02:00", "item": "S04", "action": "done", "from": "started", "to": "done", "note": "shipped  ", "by": "lee"}
`
	if err := os.WriteFile(filepath.Join(dir, store.LogName), []byte(log), 0o666); err != nil {
		t.Fatal(err)
	}
	return root
}

// expectRun runs slicer and fails unless the exit status, stdout and stderr
// are exactly these.
func expectRun(t *testing.T, code int, stdout, stderr string, argv ...string) {
	t.Helper()
	gotCode, gotOut, gotErr := runSlicer(argv...)
	if gotCode != code || gotOut != stdout || gotErr != stderr {
		t.Fatalf("slicer %q: exit %d\nstdout:\n%s\nstderr:\n%s\nwant exit %d\nstdout:\n%s\nstderr:\n%s",
			argv, gotCode, gotOut, gotErr, code, stdout, stderr)
	}
}

// Work in sibling worktrees shows in list's CLAIM cell (the first worktree,
// then +N more), in in_work_elsewhere, and as open items only a sibling has.
func TestList_SiblingWork(t *testing.T) {
	root := siblingProject(t)
	table := "  #  ID    STATUS  CLAIM     SIZE EFFORT SCORE QUADRANT  TITLE\n" +
		"  1  S01   —       wt:wt-a+1      -      22    -         One\n" +
		"  2  S02   review  wt:wt-b        -      22    -         Two\n"
	only := "Only in a sibling\n  S10  wt-a  Ten only in a\n  S09  wt-b  Nine only in b\n"
	expectRun(t, 0, table+"1 item hidden (done or retired); use --all to show them\n"+only, "", "list", "--root", root)
	expectRun(t, 0, table+"  3  S03   done    wt:wt-b        -      22    -         Three\n"+only, "",
		"list", "--root", root, "--all")
	expectRun(t, 0, "no matching items\n"+only, "", "list", "--root", root, "--in-work")
	rows := `[{"id":"S01","title":"One","status":"open","has_slice":false,"fields":{"importance":2,"urgency":2},` +
		`"ready":false,"ready_reason":"no_slice","in_work_elsewhere":[{"worktree":"wt-a","owner":"lee","status":"started"},` +
		`{"worktree":"wt-b","owner":"kim","status":"started"}]},{"id":"S02","title":"Two","status":"open",` +
		`"has_slice":false,"fields":{"importance":2,"urgency":2},"ready":false,"ready_reason":"no_slice",` +
		`"in_work_elsewhere":[{"worktree":"wt-b","status":"review"}]}]`
	expectRun(t, 0, `{"items":`+rows+`,"only_in_sibling":[{"id":"S10","title":"Ten only in a","worktree":"wt-a",`+
		`"status":"open"},{"id":"S09","title":"Nine only in b","worktree":"wt-b","status":"open"}]}`+"\n", "",
		"list", "--root", root, "--json", "--envelope", "--lean")
	expectRun(t, 0, rows+"\n", "", "list", "--root", root, "--json", "--lean")

	// With a duplicate local id the last copy decides, as in Python's
	// sibling_work: S02's later copy is done, so wt-b's review row of S02 no
	// longer counts.
	writeProject(t, root,
		model.Item{ID: "S01", Title: "One", Status: "open", Importance: 2, Urgency: 2},
		model.Item{ID: "S02", Title: "Two", Status: "open", Importance: 2, Urgency: 2},
		model.Item{ID: "S02", Title: "Two again", Status: "done", Importance: 2, Urgency: 2},
		model.Item{ID: "S03", Title: "Three", Status: "done", Importance: 2, Urgency: 2})
	expectRun(t, 0, "  #  ID    STATUS  CLAIM     SIZE EFFORT SCORE QUADRANT  TITLE\n"+
		"  1  S01   —       wt:wt-a+1      -      22    -         One\n"+
		"  2  S02   —       -              -      22    -         Two\n"+
		"2 items hidden (done or retired); use --all to show them\n"+only, "", "list", "--root", root)
}

// A row that waits on an unmet dependency (or an open sliver) carries `!`
// after its row number, and the legend names what each marked row waits on.
func TestList_BlockedMarker_Shown(t *testing.T) {
	root := readsProject(t)
	want := "  #  ID    STATUS  CLAIM SIZE EFFORT SCORE QUADRANT  TITLE\n" +
		"  1  S03   started kim   S    1      13    delegate  Three\n" +
		"  2  S05   —       -          -      11    drop      Five\n" +
		"  3! S01   —       -     M    2      33    do-now    One\n" +
		"  4! S02   —       -          -      22    -         Two\n" +
		"! waits on a dependency not yet met: S01 (S05), S02 (S01)\n" +
		"1 item hidden (done or retired); use --all to show them\n"
	expectRun(t, 0, want, "", "list", "--root", root)
}

// list filters: --all shows done rows and drops the hidden line, --status
// replaces the default, --parent keeps slivers, and nothing left prints
// "no matching items".
func TestList_Filters(t *testing.T) {
	root := readsProject(t)
	want := "  #  ID    STATUS  CLAIM SIZE EFFORT SCORE QUADRANT  TITLE\n" +
		"  1  S03   started kim   S    1      13    delegate  Three\n" +
		"  2  S05   —       -          -      11    drop      Five\n" +
		"  3! S01   —       -     M    2      33    do-now    One\n" +
		"  4! S02   —       -          -      22    -         Two\n" +
		"  5  S04   done    -          -      22    -         Four\n" +
		"! waits on a dependency not yet met: S01 (S05), S02 (S01)\n"
	expectRun(t, 0, want, "", "list", "--root", root, "--all")
	want = "  #  ID    STATUS  CLAIM SIZE EFFORT SCORE QUADRANT  TITLE\n" +
		"  1  S04   done    -          -      22    -         Four\n"
	expectRun(t, 0, want, "", "list", "--root", root, "--status", "done")
	want = "  #  ID    STATUS  CLAIM SIZE EFFORT SCORE QUADRANT  TITLE\n" +
		"  1  S05   —       -          -      11    drop      Five\n"
	expectRun(t, 0, want, "", "list", "--root", root, "--parent", "S01")
	expectRun(t, 0, "no matching items\n", "", "list", "--root", root, "--tree", "nope")
	expectRun(t, 2, "", "slicer: --envelope requires --json; use list --json --envelope\n",
		"list", "--root", root, "--envelope")
	expectRun(t, 2, "", "slicer: --in-work and --all cannot be combined\n", "list", "--root", root, "--in-work", "--all")
}

// listedIDs returns the item ids list prints, in order: from the table rows in
// text mode, or from the "items" array with --json --lean.
func listedIDs(t *testing.T, args ...string) []string {
	t.Helper()
	code, stdout, stderr := runSlicer(args...)
	if code != 0 || stderr != "" {
		t.Fatalf("%v: exit %d, stderr %q", args, code, stderr)
	}
	ids := []string{}
	if slices.Contains(args, "--json") {
		var out []struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(stdout), &out); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, stdout)
		}
		for _, it := range out {
			ids = append(ids, it.ID)
		}
		return ids
	}
	for _, m := range regexp.MustCompile(`(?m)^\s*\d+!?\s+(S\d+)\b`).FindAllStringSubmatch(stdout, -1) {
		ids = append(ids, m[1])
	}
	return ids
}

// list --touching keeps the items whose Files name the path or a path under
// it; --all adds done items; the match is on whole path parts.
func TestList_Touching(t *testing.T) {
	done := open("S04", "D")
	done.Status = "done"
	root := parallelProject(t, filesConfig, map[string][]string{
		"S01": {"internal/x/a.go"}, "S02": {"internal/x/b.go"}, "S04": {"internal/x/a.go"},
	}, open("S01", "A"), open("S02", "B"), open("S03", "C"), done)
	for _, c := range []struct {
		flags []string
		want  []string
	}{
		{[]string{"--touching", "internal/x/a.go"}, []string{"S01"}},
		{[]string{"--touching", "./internal/x/a.go"}, []string{"S01"}},
		{[]string{"--touching", "internal/x"}, []string{"S01", "S02"}},
		{[]string{"--touching", "internal/x/"}, []string{"S01", "S02"}},
		{[]string{"--touching", "internal/xy"}, []string{}},
		{[]string{"--touching", "internal/x/a"}, []string{}},
		{[]string{"--touching", "internal/x/a.go", "--touching", "internal/x/b.go"}, []string{"S01", "S02"}},
		{[]string{"--all", "--touching", "internal/x/a.go"}, []string{"S01", "S04"}},
	} {
		args := append([]string{"list", "--root", root}, c.flags...)
		if got := listedIDs(t, args...); !slices.Equal(got, c.want) {
			t.Errorf("%v: ids %v; want %v", c.flags, got, c.want)
		}
		if got := listedIDs(t, append(args, "--json", "--lean")...); !slices.Equal(got, c.want) {
			t.Errorf("%v --json --lean: ids %v; want %v", c.flags, got, c.want)
		}
	}
}

// Without files_section, --touching is a usage error.
func TestList_Touching_NoFilesSection(t *testing.T) {
	root := nextProject(t, open("S01", "a"))
	code, stdout, stderr := runSlicer("list", "--root", root, "--touching", "internal/x")
	if code != 2 || stdout != "" || !strings.HasPrefix(stderr, "slicer: list --touching needs files_section") {
		t.Errorf("exit %d, stdout %q, stderr %q; want 2 naming files_section", code, stdout, stderr)
	}
}

// list --json adds readiness and sibling work to each item record; the
// envelope wraps them with the rows only a sibling has.
func TestList_JSON(t *testing.T) {
	root := nextProject(t, model.Item{ID: "S01", Title: "One", ShortTitle: jsonio.String("One"), Status: "open", Importance: 2, Urgency: 2})
	want := `{"items":[{"id":"S01","title":"One","status":"open","has_slice":false,"fields":{"importance":2,"urgency":2},"ready":false,"ready_reason":"no_slice"}],"only_in_sibling":[]}` + "\n"
	expectRun(t, 0, want, "", "list", "--root", root, "--json", "--lean", "--envelope")
	code, stdout, _ := runSlicer("list", "--root", root, "--json")
	if code != 0 || !strings.Contains(stdout, "\"ready_reason\": \"no_slice\",\n    \"in_work_elsewhere\": []\n  }\n]\n") {
		t.Fatalf("list --json: exit %d\n%s", code, stdout)
	}
}

// show --section prints only the named sections: one name prints its body,
// several print each under its heading, and a missing one is no_such_section.
func TestShow_SectionFilter_OnlyNamed(t *testing.T) {
	root := readsProject(t)
	expectRun(t, 0, "impl body\n", "", "show", "S01", "--root", root, "--section", "Implement")
	expectRun(t, 0, "## Implement\nimpl body\n\n## Check\ncheck body\n", "",
		"show", "S01", "--root", root, "--section", "Implement", "--section", "Check")
	expectRun(t, 0, "{\n  \"id\": \"S01\",\n  \"section\": \"Implement\",\n  \"body\": \"impl body\"\n}\n", "",
		"show", "S01", "--root", root, "--section", "Implement", "--json")
	expectRun(t, 0, `{"id":"S01","sections":[{"heading":"Check","body":"check body"}]}`+"\n", "",
		"show", "S01", "--root", root, "--section", "Check", "--section", "Check", "--json", "--lean")
	expectRun(t, 2, "", "slicer: S01 has no section 'Nope'\n", "show", "S01", "--root", root, "--section", "Nope")
	expectRun(t, 2, "", "slicer: S02 has no slice; run `slicer promote S02` first\n",
		"show", "S02", "--root", root, "--section", "Why")
}

// show --context adds the title, dependencies and boundary to the sections,
// and needs a --section.
func TestShow_Context(t *testing.T) {
	root := readsProject(t)
	want := "S01  One\ndepends    (none)\nboundary   **Not in this slice:** later\n\n## Why\nBecause the alpha needle matters.\n"
	expectRun(t, 0, want, "", "show", "S01", "--root", root, "--section", "Why", "--context")
	want = `{"id":"S01","title":"One","boundary":"**Not in this slice:** later","sections":[{"heading":"Why","body":"Because the alpha needle matters."}]}` + "\n"
	expectRun(t, 0, want, "", "show", "S01", "--root", root, "--section", "Why", "--context", "--json", "--lean")
	expectRun(t, 2, "", "slicer: --context requires at least one --section; pass --section NAME, for example "+
		"--section Implement. `slicer sections` lists the names\n", "show", "S01", "--root", root, "--context")

	// With one --section, --context keeps every repeat of that heading;
	// without --context the first one alone is shown.
	sl := model.Slice{ID: "S01", Title: "One", Sections: []model.Section{
		{Heading: "Why", Body: "first"}, {Heading: "Implement", Body: "impl"}, {Heading: "Why", Body: "second"}}}
	if err := jsonio.WriteJSON(filepath.Join(root, store.DirName, "slices", "S01.json"), sl.ToDict()); err != nil {
		t.Fatal(err)
	}
	expectRun(t, 0, "S01  One\ndepends    (none)\nboundary   (none)\n\n## Why\nfirst\n\n## Why\nsecond\n", "",
		"show", "S01", "--root", root, "--section", "Why", "--context")
	expectRun(t, 0, "first\n", "", "show", "S01", "--root", root, "--section", "Why")
}

// show without --section prints the rendered slice, its slivers and the
// readiness line; a row with no slice prints its header lines and the
// promote hint.
func TestShow_Slice(t *testing.T) {
	root := readsProject(t)
	want := render.Banner(".slicer/slices/S01.json") + "\n\n# S01 — One\n\nLead text.\n\n" +
		"**Findings:**  · **Size:** M · **Tree:**\n\n**Not in this slice:** later\n\n" +
		"## Why\n\nBecause the alpha needle matters.\n\n## Implement\n\nimpl body\n\n## Check\n\ncheck body\n\n" +
		"Slivers:\n  S05  open  Five\n" +
		"Ready: false (no spec check recorded; `slicer ready S01 --by NAME` records one)\n"
	expectRun(t, 0, want, "", "show", "S01", "--root", root)
	expectRun(t, 0, "S05  Five\nParent: S01 One\n(no slice yet; run `slicer promote S05`)\n", "", "show", "S05", "--root", root)
	want = `{"id":"S05","title":"Five","status":"open","has_slice":false,"fields":{"parent":"S01","importance":1,"urgency":1},"ready":false,"ready_reason":"no_slice"}` + "\n"
	expectRun(t, 0, want, "", "show", "S05", "--root", root, "--json", "--lean")
	expectRun(t, 2, "", "slicer: no such item: S09\n", "show", "S09", "--root", root)
}

// deps ID names what an item waits on, what depends on it and the slivers
// holding it; deps alone lists the unblocked open items by score.
func TestDeps_ItemAndUnblocked(t *testing.T) {
	root := readsProject(t)
	expectRun(t, 0, "S01  One\nwaits on         -\ndepended on by   S02\nheld by slivers  S05\n", "", "deps", "S01", "--root", root)
	expectRun(t, 0, "S02  Two\nwaits on         S01 (blocked)\ndepended on by   -\n", "", "deps", "S02", "--root", root)
	expectRun(t, 0, `{"id":"S02","waits_on":["S01"],"blocked_by":["S01"]}`+"\n", "",
		"deps", "S02", "--root", root, "--json", "--lean")
	expectRun(t, 0, "  1  S05   —       -          -      11    drop      Five\n", "", "deps", "--root", root)
	expectRun(t, 0, "graph TD\n  S01[\"S01 One\"]\n  S02[\"S02 Two\"]\n  S02 --> S01\n", "",
		"deps", "--root", root, "--format", "mermaid")
}

// find matches a casefolded pattern in each field in scope order and
// prints the row with the matched field and a snippet.
// ork:passes-on-base
func TestFind_MatchesBody(t *testing.T) {
	root := readsProject(t)
	want := "  1! S01   —       -     M    2      33    do-now    One\n" +
		"      matched in body: …t. Why Because the alpha needle matters. Implement impl…\n" +
		"! waits on a dependency not yet met: S01 (S05)\n"
	expectRun(t, 0, want, "", "find", "NEEDLE", "--root", root)
	expectRun(t, 0, "no matching items\n", "", "find", "needle", "--root", root, "--in", "title")
	expectRun(t, 0, `[{"id":"S02","title":"Two waits","status":"open","has_slice":false,"match":{"field":"title","snippet":"Two waits"}}]`+"\n", "",
		"find", "--title-exact", "Two waits", "--root", root, "--json", "--lean")
	expectRun(t, 2, "", "slicer: unknown --in field(s): nope; choose from id, title, short_title, findings, body, notes\n",
		"find", "x", "--in", "nope", "--root", root)
	expectRun(t, 2, "", "slicer: unknown --in field(s): (none given); choose from id, title, short_title, findings, body, notes\n",
		"find", "x", "--in", " , ", "--root", root)

	// A needle only in an item's note (S02 has no slice) matches in notes.
	mustRun(t, "note", "S02", "--text", "see the ZEBRA crossing", "--owner", "ann", "--root", root)
	out := mustRun(t, "find", "zebra", "--root", root)
	// The note text starts with the day it was written, so match around it.
	if !strings.HasPrefix(out, "  1! S02   —       -          -      22    -         Two\n      matched in notes: ") ||
		!strings.HasSuffix(out, " — see the ZEBRA crossing\n! waits on a dependency not yet met: S02 (S01)\n") {
		t.Fatalf("find output = %q; want the S02 row and a matched in notes line", out)
	}
	if only := mustRun(t, "find", "zebra", "--root", root, "--in", "notes"); only != out {
		t.Fatalf("--in notes output = %q; want %q", only, out)
	}
	expectRun(t, 0, "no matching items\n", "", "find", "zebra", "--root", root, "--in", "body")
	js := mustRun(t, "find", "zebra", "--root", root, "--json", "--lean")
	if !strings.HasPrefix(js, `[{"id":"S02","title":"Two waits","status":"open","has_slice":false,"match":{"field":"notes","snippet":"`) ||
		!strings.HasSuffix(js, " — see the ZEBRA crossing\"}}]\n") {
		t.Fatalf("find --json output = %q; want a notes match", js)
	}
}

// sections lists the configured section names, marking the required ones.
func TestSections_Text(t *testing.T) {
	root := readsProject(t)
	expectRun(t, 0, "Why\nFiles\nFailing tests\nImplement  required\nCheck  required\nGit\n", "", "sections", "--root", root)
}

// log prints history newest first by timestamp text, filtered and limited.
func TestLog_FiltersAndLimit(t *testing.T) {
	root := readsProject(t)
	want := "2026-01-03T10:00:00+02:00  S04   done     started -> done  shipped  by lee\n" +
		"2026-01-02T10:00:00Z  S03   start    open -> started  by kim\n" +
		"2026-01-01T10:00:00Z  S02   add      - -> open  Two waits\n" +
		"2026-01-01T10:00:00Z  S01   add      - -> open  One\n"
	expectRun(t, 0, want, "", "log", "--root", root)
	// --oldest-first reverses the kept entries; --limit keeps the newest N first.
	expectRun(t, 0, "2026-01-01T10:00:00Z  S01   add      - -> open  One\n"+
		"2026-01-01T10:00:00Z  S02   add      - -> open  Two waits\n"+
		"2026-01-02T10:00:00Z  S03   start    open -> started  by kim\n"+
		"2026-01-03T10:00:00+02:00  S04   done     started -> done  shipped  by lee\n", "",
		"log", "--root", root, "--oldest-first")
	expectRun(t, 0, "2026-01-02T10:00:00Z  S03   start    open -> started  by kim\n"+
		"2026-01-03T10:00:00+02:00  S04   done     started -> done  shipped  by lee\n", "",
		"log", "--root", root, "--oldest-first", "--limit", "2")
	js := mustRun(t, "log", "--root", root, "--oldest-first", "--limit", "2", "--json")
	if i3, i4 := strings.Index(js, "S03"), strings.Index(js, "S04"); i3 < 0 || i4 < i3 || strings.Contains(js, "S02") {
		t.Fatalf("log --oldest-first --limit 2 --json = %q; want S03 then S04 only", js)
	}
	expectRun(t, 0, "2026-01-01T10:00:00Z  S02   add      - -> open  Two waits\n", "",
		"log", "--root", root, "--action", "add", "--limit", "1")
	// A negative limit drops that many from the end, as a Python slice does.
	expectRun(t, 0, "2026-01-03T10:00:00+02:00  S04   done     started -> done  shipped  by lee\n", "",
		"log", "--root", root, "--limit", "-3")
	expectRun(t, 0, "no history yet\n", "", "log", "--root", root, "--limit", "-9")
	expectRun(t, 0, "2026-01-03T10:00:00+02:00  S04   done     started -> done  shipped  by lee\n"+
		"2026-01-02T10:00:00Z  S03   start    open -> started  by kim\n", "",
		"log", "--root", root, "--since", "2026-01-02T09:00:00+01:00")
	expectRun(t, 0, "no history for S09 since 2026-01-02T09:00:00+01:00\n", "",
		"log", "--root", root, "--since", "2026-01-02T09:00:00+01:00", "--item", "S09")
	expectRun(t, 2, "", "slicer: --since: invalid timestamp '2026-01-02'; use an ISO8601 timestamp with a timezone, "+
		"for example 2026-10-05T12:00:00Z.\n", "log", "--root", root, "--since", "2026-01-02")
}
