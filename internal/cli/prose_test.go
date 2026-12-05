package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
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
	files := map[string]string{store.ConfigName: config, store.IndexName: index}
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
	root := proseProject(t, `{"git_check": true, "sections": ["Why", "Check"], "required_sections": ["Check"]}`+"\n", "")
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
	if code, _, errOut := run(t, "config", "--root", root, "id.width", "3"); code != 2 || !strings.Contains(errOut, "does not implement") {
		t.Errorf("config write = %d, %q; want not_implemented", code, errOut)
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
