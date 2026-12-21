package cli

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// proseIndex is an index with roadmap prose, two passes and catalog records
// of several kinds, some retired.
const proseIndex = `{"version": 11, "id_prefix": "S", "id_width": 2, "next_id": 1,
"preamble": "\n  Plan, with a first line that runs well past the preview width.\nSecond.",
"passes": [{"key": "v1", "heading": "First release", "intro": "First release.", "outro": "After v1.\n"},
 {"key": "v2", "heading": "", "intro": "", "outro": ""}],
"items": [], "epilogue": "", "goals": "- Be useful.\n- Be fast.", "non_goals": "",
"catalog": {"next_id": 6, "id_prefix": "C", "id_width": 2, "records": [
 {"id": "C01", "kind": "goal", "title": "Retired first", "body": "Line one.\n\n  Indented.\n", "status": "retired", "reason": "", "successor": "C02"},
 {"id": "C02", "kind": "goal", "title": "Active second", "body": "Multi\nline", "status": "active", "reason": "", "successor": ""},
 {"id": "C03", "kind": "assumption", "title": "Assume", "body": "", "status": "retired", "reason": "", "successor": ""},
 {"id": "C04", "kind": "non_goal", "title": "Retired ng", "body": "", "status": "retired", "reason": "Why.", "successor": ""},
 {"id": "C05", "kind": "decision", "title": "Pick", "body": "", "status": "active", "reason": "", "successor": ""}]}}
`

// proseProject writes a project with config and index and returns its root.
func proseProject(t *testing.T, config, index string) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, store.DirName)
	if err := os.MkdirAll(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	// The lock line a writer would add to .slicer/.gitignore, so that taking the
	// project lock changes nothing in a test that compares the tree.
	files := map[string]string{store.ConfigName: config, store.IndexName: index, store.GitignoreName: "lock\n"}
	for name, content := range files {
		if content == "" {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestGoals_JSON_HasRecords(t *testing.T) {
	root := proseProject(t, "{}\n", proseIndex)
	want := `{
  "goals": "- Be useful.\n- Be fast.",
  "non_goals": "",
  "records": {
    "goal": [
      {
        "id": "C02",
        "kind": "goal",
        "title": "Active second",
        "body": "Multi\nline",
        "status": "active",
        "reason": "",
        "successor": ""
      }
    ],
    "non_goal": []
  }
}
`
	if code, out, errOut := run(t, "goals", "--root", root, "--json"); code != 0 || out != want || errOut != "" {
		t.Errorf("goals --json = %d, %q, %q; want %q", code, out, errOut, want)
	}
}

// Goals text: the prose, a blank line, the records; "(none set)" when a
// part has neither; --retired adds the retired records after the active.
func TestGoals_Text(t *testing.T) {
	root := proseProject(t, "{}\n", proseIndex)
	want := "Goals:\n- Be useful.\n- Be fast.\n\n  C02  Active second\n    Multi\n    line\n\nNon-goals:\n  (none set)\n"
	if code, out, _ := run(t, "goals", "--root", root); code != 0 || out != want {
		t.Errorf("goals = %d, %q; want %q", code, out, want)
	}
	want = "Goals:\n- Be useful.\n- Be fast.\n\n  C02  Active second\n    Multi\n    line\n" +
		"  C01  Retired first  retired\n    Line one.\n    \n      Indented.\n    Retired: . Successor: C02.\n\n" +
		"Non-goals:\n  C04  Retired ng  retired\n    Retired: Why..\n"
	if code, out, _ := run(t, "goals", "--root", root, "--retired"); code != 0 || out != want {
		t.Errorf("goals --retired = %d, %q; want %q", code, out, want)
	}
	// Only trailing newlines of the prose are dropped; other trailing and
	// leading whitespace is kept, and prose that is only whitespace counts as
	// none.
	index := strings.Replace(strings.Replace(proseIndex, `"goals": "- Be useful.\n- Be fast."`, `"goals": " \n lead  \n\n"`, 1),
		`"non_goals": ""`, `"non_goals": "\t"`, 1)
	root = proseProject(t, "{}\n", index)
	want = "Goals:\n \n lead  \n\n  C02  Active second\n    Multi\n    line\n\nNon-goals:\n  (none set)\n"
	if code, out, _ := run(t, "goals", "--root", root); code != 0 || out != want {
		t.Errorf("goals with padded prose = %d, %q; want %q", code, out, want)
	}
	index = strings.Replace(proseIndex, `"non_goals": ""`, `"non_goals": "x\t\r\n"`, 1)
	root = proseProject(t, "{}\n", index)
	if code, out, _ := run(t, "goals", "--root", root); code != 0 || !strings.HasSuffix(out, "\n\nNon-goals:\nx\t\r\n") {
		t.Errorf("goals with a tab and CR before the newline = %d, %q; want it to end %q", code, out, "Non-goals:\nx\t\r\n")
	}
}

func TestProseList_TextAndJSON(t *testing.T) {
	root := proseProject(t, "{}\n", proseIndex)
	want := "  preamble                 3 lines  Plan, with a first line that runs well past the…\n" +
		"  goals                    2 lines  - Be useful.\n" +
		"  non_goals                0 lines  \n" +
		"  pass.v1.heading          1 line   First release\n" +
		"  pass.v1.intro            1 line   First release.\n" +
		"  pass.v1.outro            2 lines  After v1.\n" +
		"  pass.v2.heading          0 lines  \n" +
		"  pass.v2.intro            0 lines  \n" +
		"  pass.v2.outro            0 lines  \n" +
		"  epilogue                 0 lines  \n"
	if code, out, _ := run(t, "prose", "list", "--root", root); code != 0 || out != want {
		t.Errorf("prose list = %d, %q; want %q", code, out, want)
	}
	code, out, _ := run(t, "prose", "list", "--root", root, "--json", "--lean")
	wantPrefix := `[{"ref":"preamble","lines":3,"preview":"Plan, with a first line that runs well past the…"},{"ref":"goals","lines":2,"preview":"- Be useful."},{"ref":"non_goals","lines":0},`
	if code != 0 || !strings.HasPrefix(out, wantPrefix) {
		t.Errorf("prose list --json --lean = %d, %q; want prefix %q", code, out, wantPrefix)
	}
}

func TestProseShow_TextJSONAndErrors(t *testing.T) {
	root := proseProject(t, "{}\n", proseIndex)
	if code, out, _ := run(t, "prose", "show", "pass.v1.outro", "--root", root); code != 0 || out != "After v1.\n\n" {
		t.Errorf("prose show pass.v1.outro = %d, %q", code, out)
	}
	if code, out, _ := run(t, "prose", "show", "non_goals", "--root", root); code != 0 || out != "" {
		t.Errorf("prose show of empty text = %d, %q; want no output", code, out)
	}
	want := "{\n  \"ref\": \"pass.v1.intro\",\n  \"text\": \"First release.\"\n}\n"
	if code, out, _ := run(t, "prose", "show", "pass.v1.intro", "--root", root, "--json"); code != 0 || out != want {
		t.Errorf("prose show --json = %d, %q; want %q", code, out, want)
	}
	code, out, errOut := run(t, "prose", "show", "pass.v9.intro", "--root", root, "--json")
	if code != 2 || !strings.Contains(out, `"code": "state"`) || !strings.Contains(out, `"command": "prose"`) ||
		errOut != "slicer: no pass 'v9'; declared passes: v1, v2\n" {
		t.Errorf("prose show of an undeclared pass = %d, %q, %q", code, out, errOut)
	}
}

func TestCatalogList_KindsAndRetired(t *testing.T) {
	root := proseProject(t, "{}\n", proseIndex)
	want := "Goals\n  C02  Active second\n    Multi\n    line\n\nDecisions\n  C05  Pick\n"
	if code, out, _ := run(t, "catalog", "list", "--root", root); code != 0 || out != want {
		t.Errorf("catalog list = %d, %q; want %q", code, out, want)
	}
	code, out, _ := run(t, "catalog", "list", "--root", root, "--retired", "--json", "--lean")
	ids := []string{`"C02"`, `"C01"`, `"C04"`, `"C05"`, `"C03"`}
	last := -1
	for _, id := range ids {
		at := strings.Index(out, `"id":`+id)
		if code != 0 || at <= last {
			t.Fatalf("catalog list --retired --json = %d, %q; want ids in order %v", code, out, ids)
		}
		last = at
	}
	want = "Non-goals\n  C04  Retired ng  retired\n    Retired: Why..\n"
	if code, out, _ := run(t, "catalog", "list", "--root", root, "--kind", " Non-Goal ", "--retired"); code != 0 || out != want {
		t.Errorf("catalog list --kind ' Non-Goal ' = %d, %q; want %q", code, out, want)
	}
	if code, out, _ := run(t, "catalog", "list", "--root", root, "--kind", "requirement"); code != 0 || out != "no catalog records\n" {
		t.Errorf("catalog list of an empty kind = %d, %q", code, out)
	}
	code, _, errOut := run(t, "catalog", "list", "--root", root, "--kind", "Bogus-X")
	if wantErr := "slicer: unknown catalog kind 'Bogus-X'; known: goal, non_goal, requirement, constraint, decision, assumption\n"; code != 2 || errOut != wantErr {
		t.Errorf("catalog list --kind Bogus-X = %d, %q; want %q", code, errOut, wantErr)
	}
}

func TestCatalogShow_CitedBy(t *testing.T) {
	item := `{"id": "%s", "title": "T", "status": "open", "fields": {"cites": [%s]}}`
	index := strings.Replace(proseIndex, `"items": []`, `"items": [`+
		fmt.Sprintf(item, "S01", `"C05"`)+", "+fmt.Sprintf(item, "S02", `"C02"`)+", "+fmt.Sprintf(item, "S03", `"C01", "C05"`)+`]`, 1)
	root := proseProject(t, "{}\n", index)
	want := "Decisions\n  C05  Pick\n  cited by: S01, S03\n"
	if code, out, _ := run(t, "catalog", "show", "C05", "--root", root); code != 0 || out != want {
		t.Errorf("catalog show C05 = %d, %q; want %q", code, out, want)
	}
	want = `{"id":"C05","kind":"decision","title":"Pick","status":"active","cited_by":["S01","S03"]}` + "\n"
	if code, out, _ := run(t, "catalog", "show", "C05", "--root", root, "--json", "--lean"); code != 0 || out != want {
		t.Errorf("catalog show --json --lean = %d, %q; want %q", code, out, want)
	}
	code, out, _ := run(t, "catalog", "show", "c05", "--root", root, "--json")
	if code != 2 || !strings.Contains(out, `"code": "no_such_record"`) || !strings.Contains(out, `"message": "no such record: c05"`) {
		t.Errorf("catalog show c05 = %d, %q; want no_such_record", code, out)
	}
}

func TestConfig_Reads(t *testing.T) {
	root := proseProject(t, `{"git_check": true, "id": {"prefix": "S", "width": 2}, "note_kinds": [], "sections": ["Why", "Check"], "required_sections": ["Check"]}`+"\n", "")
	code, out, _ := run(t, "config", "--root", root)
	for _, line := range []string{
		"version                       5\n",
		"note_kinds                    \n",
		"id                            {\"prefix\":\"S\",\"width\":2}\n",
		"sections                      Why, Check\n",
		"required_sections             Check\n",
		"git_check                     true\n",
		"changelog_unreleased_heading  ## [Unreleased]\n",
	} {
		if code != 0 || !strings.Contains(out, line) {
			t.Errorf("config = %d, %q; want the line %q", code, out, line)
		}
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"sections"}, "Why\nCheck\n"},
		{[]string{"note_kinds"}, ""},
		{[]string{"git_check"}, "true\n"},
		{[]string{"id"}, "{\"prefix\":\"S\",\"width\":2}\n"},
		{[]string{"relay_contract"}, "(unset)\n"},
		{[]string{"id.width"}, "2\n"},
		{[]string{"id.width", "--json"}, "{\n  \"key\": \"id.width\",\n  \"value\": 2\n}\n"},
		{[]string{"relay_contract", "--json"}, "{\n  \"key\": \"relay_contract\",\n  \"value\": null\n}\n"},
		{[]string{"relay_contract", "--json", "--lean"}, "{\"key\":\"relay_contract\",\"value\":null}\n"},
	} {
		args := append([]string{"config", "--root", root}, c.args...)
		if code, out, errOut := run(t, args...); code != 0 || out != c.want || errOut != "" {
			t.Errorf("%v = %d, %q, %q; want %q", c.args, code, out, errOut, c.want)
		}
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--unset"}, "--unset needs a KEY"},
		{[]string{"id", "S", "--unset"}, "--unset takes no VALUE; pass one or the other"},
		{[]string{"id", "--render"}, "--render has no effect on a read; pass a VALUE or --unset to write"},
		{[]string{"--check", "--strict"}, "--strict has no effect on a read; pass a VALUE or --unset to write"},
		{[]string{"--check"}, "--check has no effect on a read; pass a VALUE or --unset to write"},
	} {
		args := append([]string{"config", "--root", root}, c.args...)
		if code, out, errOut := run(t, args...); code != 2 || out != "" || errOut != "slicer: "+c.want+"\n" {
			t.Errorf("%v = %d, %q, %q; want usage %q", c.args, code, out, errOut, c.want)
		}
	}
}

// A key config.json stores as null reads as null, unlike an absent key,
// which reads as (unset); lean output drops the stored null but keeps the
// absent key's null value.
func TestConfig_NullKeptApartFromAbsent(t *testing.T) {
	root := proseProject(t, `{"boundary": null}`+"\n", "")
	code, out, _ := run(t, "config", "--root", root)
	if line := "\nboundary                      null\n"; code != 0 || !strings.Contains(out, line) {
		t.Errorf("config = %d, %q; want the line %q", code, out, line)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"boundary"}, "null\n"},
		{[]string{"boundary", "--json"}, "{\n  \"key\": \"boundary\",\n  \"value\": null\n}\n"},
		{[]string{"boundary", "--json", "--lean"}, "{\"key\":\"boundary\"}\n"},
		{[]string{"relay_contract"}, "(unset)\n"},
		{[]string{"relay_contract", "--json", "--lean"}, "{\"key\":\"relay_contract\",\"value\":null}\n"},
	} {
		args := append([]string{"config", "--root", root}, c.args...)
		if code, out, errOut := run(t, args...); code != 0 || out != c.want || errOut != "" {
			t.Errorf("%v = %d, %q, %q; want %q", c.args, code, out, errOut, c.want)
		}
	}
}

// A top-level key config.json does not store reads (unset) and exits 0, even
// when the effective config holds a default for it; a stored empty string
// prints no value. A dotted key and commit_render read their effective value.
func TestConfig_ReadsUnsetDefaultedKey(t *testing.T) {
	root := proseProject(t, "{}\n", "")
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"changelog_path"}, "(unset)\n"},
		{[]string{"changelog_path", "--json"}, "{\n  \"key\": \"changelog_path\",\n  \"value\": null\n}\n"},
		{[]string{"changelog_path", "--json", "--lean"}, "{\"key\":\"changelog_path\",\"value\":null}\n"},
		{[]string{"id.width"}, "2\n"},
		{[]string{"commit_render"}, "true\n"},
	} {
		args := append([]string{"config", "--root", root}, c.args...)
		if code, out, errOut := run(t, args...); code != 0 || out != c.want || errOut != "" {
			t.Errorf("%v = %d, %q, %q; want %q", c.args, code, out, errOut, c.want)
		}
	}
	stored := proseProject(t, `{"changelog_path": ""}`+"\n", "")
	if code, out, errOut := run(t, "config", "changelog_path", "--root", stored); code != 0 || out != "" || errOut != "" {
		t.Errorf("stored changelog_path = %d, %q, %q; want no output", code, out, errOut)
	}
}

// recommended-workflow prints the embedded file unchanged, with no project.
func TestRecommendedWorkflow_PrintsEmbeddedFile(t *testing.T) {
	file, err := os.ReadFile(filepath.Join("..", "prose", "generic-recommended-project-workflow.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(file), "# Recommended project workflow\n") {
		t.Fatalf("workflow file starts %q", string(file[:40]))
	}
	none := filepath.Join(t.TempDir(), "none")
	if code, out, errOut := run(t, "recommended-workflow", "--root", none); code != 0 || out != string(file) || errOut != "" {
		t.Errorf("recommended-workflow = %d, %q, %q; want the file unchanged", code, out, errOut)
	}
	encoded, err := jsonio.EncodeCompact(jsonio.Object{{Key: "workflow", Value: jsonio.String(string(file))}})
	if err != nil {
		t.Fatal(err)
	}
	if code, out, _ := run(t, "recommended-workflow", "--root", none, "--json", "--lean"); code != 0 || out != string(encoded) {
		t.Errorf("recommended-workflow --json --lean = %d, %q; want %q", code, out, encoded)
	}
}

// slicerTree returns every file under root's .slicer/ except the lock, by
// slash path, so a test can tell that a command wrote nothing.
func slicerTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	dir := filepath.Join(root, store.DirName)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() == store.LockName {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		out[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// unchangedTree fails the test when root's .slicer/ differs from before.
func unchangedTree(t *testing.T, root string, before map[string]string, what string) {
	t.Helper()
	if after := slicerTree(t, root); !maps.Equal(after, before) {
		t.Errorf("%s changed .slicer/:\nbefore %q\nafter  %q", what, before, after)
	}
}

// indexJSON reads root's index.json.
func indexJSON(t *testing.T, root string) string {
	t.Helper()
	return readFile(t, filepath.Join(root, store.DirName, store.IndexName))
}

// altRow is the default row template with the id added to the status cell:
// the same cells and placeholders, other bytes.
const altRow = "| {{position}} | {{idcell}} | {{title}} | {{size}} | {{effort}} | {{trees}} | {{findings}} | {{status}} {{id}} |\n"

// TestTemplateReset_RestoresDefault: `template set NAME --file F` replaces
// the project's template, then `template reset NAME` exits 0 and `template
// show NAME` prints the same bytes as `template show NAME --default`. Each
// change logs one template line.
func TestTemplateReset_RestoresDefault(t *testing.T) {
	root := trackProject(t)
	file := filepath.Join(t.TempDir(), "row.md")
	writeFile(t, file, altRow)
	code, out, errOut := run(t, "template", "set", "row.md", "--file", file, "--root", root)
	if code != 0 || out != "replaced row.md; run `slicer render`\n" || errOut != "" {
		t.Fatalf("template set = %d, %q, %q", code, out, errOut)
	}
	if _, shown, _ := run(t, "template", "show", "row.md", "--root", root); shown != altRow {
		t.Fatalf("template show after set = %q; want %q", shown, altRow)
	}
	code, out, errOut = run(t, "template", "reset", "row.md", "--root", root)
	if code != 0 || out != "reset row.md; run `slicer render`\n" || errOut != "" {
		t.Fatalf("template reset = %d, %q, %q", code, out, errOut)
	}
	code, def, _ := run(t, "template", "show", "row.md", "--default", "--root", root)
	if code != 0 || def != render.Default("row.md") {
		t.Fatalf("template show --default = %d, %q; want the built-in row.md", code, def)
	}
	if code, shown, errOut := run(t, "template", "show", "row.md", "--root", root); code != 0 || shown != def || errOut != "" {
		t.Errorf("template show after reset = %d, %q, %q; want %q", code, shown, errOut, def)
	}
	h := history(t, root)
	for _, pair := range []string{`"from": "default", "to": "custom"`, `"from": "custom", "to": "default"`} {
		if !strings.Contains(h, `"item": "template.row.md", "action": "template", `+pair) {
			t.Errorf("history %q; want a template.row.md line %s", h, pair)
		}
	}
}

// Text equal to what the file holds writes, logs and renders nothing, under
// --render --strict too; JSON is {name, changed, customized}.
func TestTemplateSet_SameText_ChangesNothing(t *testing.T) {
	root := trackProject(t)
	before := slicerTree(t, root)
	code, out, errOut := runStdin(t, render.Default("row.md"), "template", "set", "row.md", "--stdin", "--json",
		"--render", "--strict", "--root", root)
	want := "{\n  \"name\": \"row.md\",\n  \"changed\": false,\n  \"customized\": false\n}\n"
	if code != 0 || out != want || errOut != "" {
		t.Errorf("template set of the same text = %d, %q, %q; want %q", code, out, errOut, want)
	}
	unchangedTree(t, root, before, "template set of the same text")
	code, out, _ = run(t, "template", "reset", "row.md", "--render", "--root", root)
	if code != 0 || out != "row.md is already the default\n" {
		t.Errorf("template reset of the default = %d, %q", code, out)
	}
	unchangedTree(t, root, before, "template reset of the default")
}

// An unknown placeholder is bad_template and writes nothing; an unknown name
// is unknown_template.
func TestTemplateSet_Refusals(t *testing.T) {
	root := trackProject(t)
	before := slicerTree(t, root)
	code, out, errOut := runStdin(t, "{{nope}}\n", "template", "set", "row.md", "--stdin", "--root", root, "--json")
	if code != 2 || errorCode(t, out) != "bad_template" || !strings.HasPrefix(errOut, "slicer: row.md: ") ||
		!strings.Contains(errOut, "nope") || !strings.HasSuffix(errOut, "; nothing was written\n") {
		t.Errorf("template set {{nope}} = %d, %q, %q", code, out, errOut)
	}
	code, out, _ = run(t, "template", "reset", "nope.md", "--root", root, "--json")
	if code != 2 || errorCode(t, out) != "unknown_template" {
		t.Errorf("template reset nope.md = %d, %q", code, out)
	}
	unchangedTree(t, root, before, "a refused template write")
}

// --render --strict renders with the new template; a render that fails
// leaves the template, the history and render/ as they were.
func TestTemplateSet_StrictRender(t *testing.T) {
	root := trackProject(t)
	mustRun(t, "render", "--root", root)
	code, out, errOut := runStdin(t, altRow, "template", "set", "row.md", "--stdin", "--render", "--strict", "--root", root)
	if code != 0 || out != "replaced row.md\nrendered 2 file(s)\n" || errOut != "" {
		t.Errorf("template set --render --strict = %d, %q, %q", code, out, errOut)
	}
	roadmap := readFile(t, filepath.Join(root, store.DirName, store.RenderDirName, render.RoadmapName))
	if !strings.Contains(roadmap, "| One |") || !strings.Contains(roadmap, " S01 |\n") {
		t.Errorf("ROADMAP.md does not use the new row template:\n%s", roadmap)
	}
	// A relay-roles.json that is not a usable matrix (code corrupt) makes
	// every render fail.
	writeFile(t, filepath.Join(root, store.DirName, render.RelayRolesName), "{}\n")
	before := slicerTree(t, root)
	code, out, _ = run(t, "template", "reset", "row.md", "--render", "--strict", "--root", root)
	if code == 0 || out != "" {
		t.Errorf("template reset with a failing render = %d, %q; want a failure and no output", code, out)
	}
	unchangedTree(t, root, before, "template reset with a failing render")
}

// The prompt name in the ai prompt tests and an override for it.
const (
	promptName = "getting-started"
	promptText = "# Project facts\r\nUse python3.12; keep {{literal}}"
)

// `ai set` writes the override byte for byte and `ai show` prints it;
// `ai show --default` prints the built-in, with no project too.
func TestAiSet_WritesOverride(t *testing.T) {
	root := trackProject(t)
	none := filepath.Join(t.TempDir(), "none")
	code, builtIn, errOut := run(t, "ai", "show", promptName, "--default", "--root", none)
	if code != 0 || !strings.HasPrefix(builtIn, "Get started with slicer in this project.\n") || errOut != "" {
		t.Fatalf("ai show --default = %d, %q, %q", code, builtIn, errOut)
	}
	if code, out, _ := run(t, "ai", "show", promptName, "--root", root); code != 0 || out != builtIn {
		t.Errorf("ai show with no override = %d, %q; want the built-in", code, out)
	}
	code, out, errOut := runStdin(t, promptText, "ai", "set", promptName, "--stdin", "--json", "--root", root)
	want := "{\n  \"name\": \"getting-started\",\n  \"changed\": true,\n  \"customized\": true\n}\n"
	if code != 0 || out != want || errOut != "" {
		t.Fatalf("ai set = %d, %q, %q; want %q", code, out, errOut, want)
	}
	path := filepath.Join(root, store.DirName, store.PromptsDirName, promptName+".md")
	if got := readFile(t, path); got != promptText {
		t.Errorf("override file = %q; want %q", got, promptText)
	}
	if code, out, _ := run(t, "ai", "show", promptName, "--root", root); code != 0 || out != promptText {
		t.Errorf("ai show = %d, %q; want the override", code, out)
	}
	want = "{\n  \"name\": \"getting-started\",\n  \"text\": \"# Project facts\\r\\nUse python3.12; keep {{literal}}\",\n  \"customized\": true\n}\n"
	if code, out, _ := run(t, "ai", "show", promptName, "--json", "--root", root); code != 0 || out != want {
		t.Errorf("ai show --json = %d, %q; want %q", code, out, want)
	}
	if h := history(t, root); !strings.Contains(h, `"item": "prompt.getting-started", "action": "prompt", "from": "default", "to": "custom"`) {
		t.Errorf("history %q; want one prompt line", h)
	}
	if _, out, _ := runStdin(t, promptText, "ai", "set", promptName, "--stdin", "--root", root); out != "getting-started is already that text\n" {
		t.Errorf("ai set of the same text = %q", out)
	}
}

// Setting the built-in text or resetting removes the override; a reset with
// none changes nothing; blank text is bad_prompt and an unknown name is
// unknown_prompt.
func TestAiReset_RemovesOverride(t *testing.T) {
	root := trackProject(t)
	path := filepath.Join(root, store.DirName, store.PromptsDirName, promptName+".md")
	_, builtIn, _ := run(t, "ai", "show", promptName, "--default")
	mustRun(t, "ai", "set", promptName, "--file", writeTemp(t, promptText), "--root", root)
	code, out, errOut := runStdin(t, builtIn, "ai", "set", promptName, "--stdin", "--root", root)
	if _, err := os.Stat(path); code != 0 || out != "reset getting-started\n" || errOut != "" || !os.IsNotExist(err) {
		t.Errorf("ai set of the built-in = %d, %q, %q; stat %v; want the override removed", code, out, errOut, err)
	}
	mustRun(t, "ai", "set", promptName, "--file", writeTemp(t, promptText), "--root", root)
	if code, out, _ := run(t, "ai", "reset", promptName, "--root", root); code != 0 || out != "reset getting-started\n" {
		t.Errorf("ai reset = %d, %q", code, out)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("ai reset left the override: %v", err)
	}
	h := history(t, root)
	if n := strings.Count(h, `"from": "custom", "to": "default"`); n != 2 {
		t.Errorf("history %q; want two custom-to-default prompt lines", h)
	}
	before := slicerTree(t, root)
	if code, out, _ := run(t, "ai", "reset", promptName, "--root", root); code != 0 || out != "getting-started is already the default\n" {
		t.Errorf("ai reset with no override = %d, %q", code, out)
	}
	code, out, errOut = runStdin(t, " \r\n\t", "ai", "set", promptName, "--stdin", "--json", "--root", root)
	if code != 2 || errorCode(t, out) != "bad_prompt" || !strings.Contains(errOut, "slicer ai reset getting-started") {
		t.Errorf("ai set of blank text = %d, %q, %q", code, out, errOut)
	}
	code, out, errOut = run(t, "ai", "reset", "../escape", "--json", "--root", root)
	if code != 2 || errorCode(t, out) != "unknown_prompt" || !strings.Contains(errOut, "build-roadmap, getting-started") {
		t.Errorf("ai reset ../escape = %d, %q, %q", code, out, errOut)
	}
	unchangedTree(t, root, before, "a prompt write that changes nothing")
}

// writeTemp writes text to a new file and returns its path.
func writeTemp(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "text.md")
	writeFile(t, path, text)
	return path
}

// TestCatalogAdd_AllocatesCId: with the catalog's next_id at 6, `catalog add
// --kind goal T` exits 0 and creates C06; the catalog's next_id becomes 7
// and the items' next_id stays as it was.
func TestCatalogAdd_AllocatesCId(t *testing.T) {
	root := proseProject(t, "{}\n", proseIndex)
	code, out, errOut := run(t, "catalog", "add", "--kind", "goal", "T", "--root", root)
	if code != 0 || out != "added C06  goal  T\n" || errOut != "" {
		t.Fatalf("catalog add = %d, %q, %q", code, out, errOut)
	}
	st, err := store.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	record := st.Index.Catalog.Get("C06")
	if record == nil || record.Kind != "goal" || record.Title != "T" || record.Status != "active" {
		t.Errorf("C06 = %+v; want an active goal titled T", record)
	}
	if st.Index.Catalog.NextID != 7 || st.Index.NextID != 1 {
		t.Errorf("next_id: catalog %d, items %d; want 7 and 1", st.Index.Catalog.NextID, st.Index.NextID)
	}
	if h := history(t, root); !strings.Contains(h, `"item": "C06", "action": "catalog", "from": "", "to": "T", "note": "add"`) {
		t.Errorf("history %q; want the catalog add line", h)
	}
}

// A bad kind, a blank title and a newline are refused before an id is taken.
func TestCatalogAdd_Refusals(t *testing.T) {
	root := proseProject(t, "{}\n", proseIndex)
	before := slicerTree(t, root)
	for _, c := range []struct{ kind, title, code string }{
		{"wish", "Nope", "usage"},
		{"goal", "  ", "blank_title"},
		{"goal", "Has\nline", "newline_in_field"},
	} {
		if code, out, _ := run(t, "catalog", "add", "--kind", c.kind, c.title, "--json", "--root", root); code != 2 || errorCode(t, out) != c.code {
			t.Errorf("catalog add --kind %s %q = %d, %q; want %s", c.kind, c.title, code, out, c.code)
		}
	}
	unchangedTree(t, root, before, "a refused catalog add")
}

// The long s casefolds to s, as Python's str.casefold does, so --kind
// 'deciſion' is decision.
func TestCatalogList_KindCasefolds(t *testing.T) {
	root := proseProject(t, "{}\n", proseIndex)
	if code, out, errOut := run(t, "catalog", "list", "--kind", "deciſion", "--root", root); code != 0 || out != "Decisions\n  C05  Pick\n" {
		t.Errorf("catalog list --kind deciſion = %d, %q, %q; want the decisions", code, out, errOut)
	}
}

// Edit, retire and move change one record each and log a catalog line; a
// retired record stays as it was and move stays inside one kind.
func TestCatalogEditRetireMove(t *testing.T) {
	index := strings.Replace(proseIndex, `{"id": "C05"`, `{"id": "C06", "kind": "goal", "title": "Third", "body": "", "status": "active", "reason": "", "successor": ""},
 {"id": "C05"`, 1)
	index = strings.Replace(index, `"next_id": 6`, `"next_id": 7`, 1)
	root := proseProject(t, "{}\n", index)
	code, out, errOut := run(t, "catalog", "edit", "C02", "--title", "Renamed", "--body", "New body.", "--root", root)
	if code != 0 || out != "updated C02\n" || errOut != "" {
		t.Errorf("catalog edit = %d, %q, %q", code, out, errOut)
	}
	code, out, errOut = run(t, "catalog", "move", "C06", "--before", "C02", "--root", root)
	if code != 0 || out != "moved C06\n" || errOut != "" {
		t.Errorf("catalog move = %d, %q, %q", code, out, errOut)
	}
	code, out, errOut = run(t, "catalog", "retire", "C02", "--reason", " Folded ", "--successor", "C06", "--root", root)
	if code != 0 || out != "retired C02\n" || errOut != "" {
		t.Errorf("catalog retire = %d, %q, %q", code, out, errOut)
	}
	st, err := store.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, r := range st.Index.Catalog.Records {
		order = append(order, r.ID)
	}
	if got := strings.Join(order, " "); got != "C01 C06 C02 C03 C04 C05" {
		t.Errorf("catalog order %s; want C01 C06 C02 C03 C04 C05", got)
	}
	r := st.Index.Catalog.Get("C02")
	if r.Title != "Renamed" || r.Body != "New body." || r.Status != "retired" || r.Reason != "Folded" || r.Successor != "C06" {
		t.Errorf("C02 = %+v", r)
	}
	h := history(t, root)
	for _, line := range []string{
		`"item": "C02", "action": "catalog", "from": "", "to": "title,body", "note": "edit"`,
		`"item": "C06", "action": "catalog", "from": "3", "to": "2", "note": "move"`,
		`"item": "C02", "action": "catalog", "from": "active", "to": "retired", "note": "retire"`,
	} {
		if !strings.Contains(h, line) {
			t.Errorf("history %q; want %s", h, line)
		}
	}
	before := slicerTree(t, root)
	for _, c := range []struct {
		args []string
		code string
		text string
	}{
		{[]string{"edit", "C02", "--title", "Again"}, "state", "retired"},
		{[]string{"move", "C06", "--before", "C05"}, "state", "move stays inside one kind"},
		{[]string{"retire", "C06", "--reason", "x", "--successor", "C05"}, "state", "a successor has to be a goal"},
		{[]string{"retire", "C06", "--reason", "x", "--successor", "C06"}, "state", "cycle"},
		{[]string{"retire", "C06", "--reason", "x", "--successor", "C99"}, "no_such_record", "C99"},
		{[]string{"retire", "C06", "--reason", "   "}, "usage", "blank"},
	} {
		args := append(append([]string{"catalog"}, c.args...), "--json", "--root", root)
		code, out, errOut := run(t, args...)
		if code != 2 || errorCode(t, out) != c.code || !strings.Contains(errOut, c.text) {
			t.Errorf("%v = %d, %q, %q; want %s naming %q", c.args, code, out, errOut, c.code, c.text)
		}
	}
	unchangedTree(t, root, before, "a refused catalog write")
}

// cite appends the ids an item does not cite yet, and with nothing new
// writes nothing; uncite refuses an id the item does not cite.
func TestCatalogCiteUncite(t *testing.T) {
	index := strings.Replace(proseIndex, `"items": []`, `"items": [{"id": "S01", "title": "T", "status": "open"}]`, 1)
	root := proseProject(t, "{}\n", index)
	code, out, errOut := run(t, "catalog", "cite", "S01", "C05", "C02", "C05", "--root", root)
	if code != 0 || out != "S01 cites C05, C02\n" || errOut != "" {
		t.Errorf("catalog cite = %d, %q, %q", code, out, errOut)
	}
	before := slicerTree(t, root)
	code, out, _ = run(t, "catalog", "cite", "S01", "C02", "--json", "--lean", "--render", "--root", root)
	if code != 0 || !strings.Contains(out, `"cites":["C05","C02"]`) || !strings.HasSuffix(out, `"changed":false}`+"\n") {
		t.Errorf("catalog cite of a cited id = %d, %q", code, out)
	}
	for _, c := range []struct {
		args []string
		code string
	}{
		{[]string{"cite", "S01", "C99"}, "no_such_record"},
		{[]string{"uncite", "S01", "C02", "C01"}, "state"},
		{[]string{"cite", "S09", "C01"}, "no_such_item"},
	} {
		args := append(append([]string{"catalog"}, c.args...), "--json", "--root", root)
		if code, out, _ := run(t, args...); code != 2 || errorCode(t, out) != c.code {
			t.Errorf("%v = %d, %q; want %s", c.args, code, out, c.code)
		}
	}
	unchangedTree(t, root, before, "a cite that changes nothing")
	if code, out, _ := run(t, "catalog", "uncite", "S01", "C05", "--root", root); code != 0 || out != "S01 cites C02\n" {
		t.Errorf("catalog uncite = %d, %q", code, out)
	}
	h := history(t, root)
	for _, line := range []string{`"item": "S01", "action": "cite", "from": "", "to": "C05,C02"`, `"item": "S01", "action": "uncite", "from": "C05", "to": ""`} {
		if !strings.Contains(h, line) {
			t.Errorf("history %q; want %s", h, line)
		}
	}
}

// prose edit replaces one block and logs a prose line; the same text is
// reported unchanged and an unknown block is refused.
func TestProseEdit(t *testing.T) {
	root := proseProject(t, "{}\n", proseIndex)
	code, out, errOut := run(t, "prose", "edit", "pass.v1.intro", "--text", "New intro.", "--root", root)
	if code != 0 || out != "updated pass.v1.intro; run `slicer render`\n" || errOut != "" {
		t.Errorf("prose edit = %d, %q, %q", code, out, errOut)
	}
	if _, out, _ := run(t, "prose", "show", "pass.v1.intro", "--root", root); out != "New intro.\n" {
		t.Errorf("prose show after edit = %q", out)
	}
	if h := history(t, root); !strings.Contains(h, `"item": "pass.v1.intro", "action": "prose", "from": "", "to": "", "note": "edit"`) {
		t.Errorf("history %q; want the prose line", h)
	}
	code, out, _ = runStdin(t, "- Be useful.\n- Be fast.\n\n", "prose", "edit", "goals", "--stdin", "--json", "--lean", "--root", root)
	if code != 0 || out != `{"ref":"goals","changed":false}`+"\n" {
		t.Errorf("prose edit of the same text = %d, %q", code, out)
	}
	before := slicerTree(t, root)
	if code, out, _ := run(t, "prose", "edit", "pass.v9.intro", "--text", "x", "--json", "--root", root); code != 2 || errorCode(t, out) != "state" {
		t.Errorf("prose edit of an undeclared pass = %d, %q", code, out)
	}
	unchangedTree(t, root, before, "a refused prose edit")
}

// config KEY VALUE patches one key, logs the old and new effective values
// and prints them; a value the file already holds writes nothing.
func TestConfigSet_WritesOneKey(t *testing.T) {
	root := trackProject(t)
	code, out, errOut := run(t, "config", "implement_finish", "handoff", "--root", root)
	if code != 0 || out != "implement_finish: done -> handoff\n" || errOut != "" {
		t.Errorf("config set = %d, %q, %q", code, out, errOut)
	}
	if raw := readFile(t, filepath.Join(root, store.DirName, store.ConfigName)); raw != "{\n  \"implement_finish\": \"handoff\"\n}\n" {
		t.Errorf("config.json = %q", raw)
	}
	if h := history(t, root); !strings.Contains(h, `"item": "config.implement_finish", "action": "config", "from": "done", "to": "handoff"`) {
		t.Errorf("history %q; want the config line", h)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"claim_owner", "X"}, "claim_owner: \"\" -> X\n"},
		{[]string{"claim_owner", "X"}, "claim_owner is already X\n"},
		{[]string{"claim_owner", "--unset"}, "claim_owner: X -> \"\" (default)\n"},
		{[]string{"exclude_flags", `["a"]`}, "exclude_flags: [] -> a\n"},
		{[]string{"satisfies_dependencies", `["done"]`}, "satisfies_dependencies: (unset) -> done\n"},
		{[]string{"satisfies_dependencies", "--unset"}, "satisfies_dependencies: done -> (unset)\n"},
		{[]string{"implement_finish", "--unset", "--json", "--lean"}, `{"key":"implement_finish","value":"done","previous":"handoff"}` + "\n"},
	} {
		args := append(append([]string{"config"}, c.args...), "--root", root)
		if code, out, errOut := run(t, args...); code != 0 || out != c.want || errOut != "" {
			t.Errorf("config %v = %d, %q, %q; want %q", c.args, code, out, errOut, c.want)
		}
	}
	before := slicerTree(t, root)
	if code, out, _ := run(t, "config", "claim_owner", "--unset", "--render", "--strict", "--root", root); code != 0 || out != "claim_owner is already \"\"\n" {
		t.Errorf("config --unset of an absent key = %d, %q", code, out)
	}
	unchangedTree(t, root, before, "a config write that changes nothing")
}

// --unset of a key in an object the file already holds empty changes
// nothing: only an object this write emptied is removed.
func TestConfigUnset_EmptyObjectAlreadyInFile_ChangesNothing(t *testing.T) {
	root := proseProject(t, `{"sync": {}}`+"\n", proseIndex)
	before := slicerTree(t, root)
	if code, out, errOut := run(t, "config", "sync.targets", "--unset", "--root", root); code != 0 || out != "sync.targets is already []\n" || errOut != "" {
		t.Errorf("config sync.targets --unset = %d, %q, %q", code, out, errOut)
	}
	unchangedTree(t, root, before, "config --unset in an empty object")
}

// Once the index has items, a write that changes the id width is state; a
// bad value is bad_config_value; a render that fails under --strict writes
// nothing.
func TestConfigSet_Refusals(t *testing.T) {
	root := trackProject(t)
	before := slicerTree(t, root)
	for _, c := range []struct {
		args []string
		code string
	}{
		{[]string{"id.width", "3"}, "state"},
		{[]string{"git_check", "maybe"}, "bad_config_value"},
		{[]string{"nope", "1"}, "usage"},
		{[]string{"implement_finish", "x", "--strict"}, "usage"},
		{[]string{"boundary", "x", "--check"}, "usage"},
	} {
		args := append(append([]string{"config"}, c.args...), "--json", "--root", root)
		if code, out, _ := run(t, args...); code != 2 || errorCode(t, out) != c.code {
			t.Errorf("config %v = %d, %q; want %s", c.args, code, out, c.code)
		}
	}
	unchangedTree(t, root, before, "a refused config write")
	writeFile(t, filepath.Join(root, store.DirName, render.RelayRolesName), "{}\n")
	before = slicerTree(t, root)
	if code, out, _ := run(t, "config", "boundary", "x", "--render", "--strict", "--root", root); code == 0 || out != "" {
		t.Errorf("config set with a failing render = %d, %q; want a failure and no output", code, out)
	}
	unchangedTree(t, root, before, "config set with a failing render")
}
