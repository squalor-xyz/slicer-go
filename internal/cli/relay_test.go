package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// The expected text in these tests is what the Python slicer prints for the
// same commands (src/slicer/cli_relay.py and roles.py).

// rolesProject is a project whose index holds items, without a matrix.
func rolesProject(t *testing.T, items ...model.Item) string {
	t.Helper()
	root := filepath.Join(realTemp(t), "p")
	writeProject(t, root, items...)
	return root
}

// rolesPath is the project's relay-roles.json.
func rolesPath(root string) string {
	return filepath.Join(root, store.DirName, "relay-roles.json")
}

// small is an open, whole item of size S at effort 1.
func small(id string) model.Item {
	return model.Item{ID: id, Title: "T" + id, Status: "open", Size: jsonio.String("S"), Effort: intp(1),
		Importance: 2, Urgency: 2}
}

// schema2Matrix is a relay-roles.json written at schema 2: it has
// when.sliver but no orchestrator row.
const schema2Matrix = `{
  "version": 2,
  "rows": [
    {
      "id": "r1",
      "role": "implementer",
      "when": {
        "size": [
          "S"
        ],
        "effort": [],
        "importance": [],
        "urgency": [],
        "well_specified": null,
        "split": false,
        "sliver": null
      },
      "agent": "Codex",
      "vendor": "OpenAI",
      "model": "m",
      "reasoning": "high",
      "note": ""
    }
  ],
  "rules": [
    {
      "id": "u1",
      "text": "Rule."
    }
  ],
  "next_row": 2,
  "next_rule": 2
}
`

// TestRoles_Schema2_LoadsWithoutWrite: a schema 2 matrix loads as it is for
// show and recommend, which write nothing (the file keeps "version": 2 and
// no history is added); the next relay-roles mutation writes schema 3.
func TestRoles_Schema2_LoadsWithoutWrite(t *testing.T) {
	root := rolesProject(t, small("S01"))
	writeFile(t, rolesPath(root), schema2Matrix)
	before := slicerTree(t, root)
	show := "# Relay roles\n\n## Matrix\n\n" +
		"| ID | Role | When | Agent | Vendor | Model | Reasoning | Note |\n" +
		"| --- | --- | --- | --- | --- | --- | --- | --- |\n" +
		"| r1 | Implementer | whole slice, size S | Codex | OpenAI | m | high | - |\n" +
		"\n## Rules\n\n- u1: Rule.\n"
	if code, out, errOut := run(t, "relay-roles", "show", "--root", root); code != 0 || out != show || errOut != "" {
		t.Fatalf("show = %d, %q, %q; want %q", code, out, errOut, show)
	}
	recommend := "implementer  r1  Codex  OpenAI  m  high  [matrix_order]\n" +
		"reviewer  (no matching row)\ngate  (no matching row)\narchitect  (no matching row)\n" +
		"orchestrator  (no matching row)\n"
	code, out, errOut := run(t, "relay-roles", "recommend", "S01", "--well-specified", "yes", "--split", "no", "--root", root)
	if code != 0 || out != recommend || errOut != "" {
		t.Fatalf("recommend = %d, %q, %q; want %q", code, out, errOut, recommend)
	}
	unchangedTree(t, root, before, "show and recommend of a schema 2 matrix")
	if code, out, errOut := run(t, "relay-roles", "add", "--role", "orchestrator", "--model", "opus", "--root", root); code != 0 ||
		out != "added r2  orchestrator  every slice    opus  \n" {
		t.Fatalf("add = %d, %q, %q", code, out, errOut)
	}
	after := readFile(t, rolesPath(root))
	if !strings.HasPrefix(after, "{\n  \"version\": 3,\n  \"rows\": [\n    {\n      \"id\": \"r1\",") ||
		!strings.Contains(after, "\"id\": \"r2\",\n      \"role\": \"orchestrator\",") ||
		!strings.HasSuffix(after, "\"next_row\": 3,\n  \"next_rule\": 2\n}\n") {
		t.Errorf("relay-roles.json after add:\n%s", after)
	}
}

// TestRecommend_IgnoresEnvironment: recommend picks rows from the matrix and
// the slice alone. Variables a launching harness or a user might set do not
// change the lineup: it is the example matrix's first matching rows.
func TestRecommend_IgnoresEnvironment(t *testing.T) {
	root := rolesProject(t, small("S01"))
	if code, out, errOut := run(t, "relay-roles", "init", "--root", root); code != 0 {
		t.Fatalf("init = %d, %q, %q", code, out, errOut)
	}
	for _, name := range []string{"CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CODEX_SANDBOX", "CODEX_HOME",
		"GROK_API_KEY", "SLICER_AGENT", "SLICER_PREFER_AGENT", "SLICER_RELAY_AGENT", "SLICER_SELECT"} {
		t.Setenv(name, "Codex")
	}
	t.Setenv("SLICER_SELECT", "implementer=r3")
	want := "implementer  r9  Codex  OpenAI  gpt-6.1-sol  medium  [matrix_order]\n" +
		"  alternative  r13  Codex  OpenAI  gpt-6.1-terra  high\n" +
		"  alternative  r1  Claude Code  Claude  haiku  xhigh\n" +
		"  alternative  r3  Claude Code  Claude  sonnet  high\n" +
		"reviewer  r18  Grok  xAI  grok-4.7  medium  [matrix_order]\n" +
		"  alternative  r5  Claude Code  Claude  opus  medium\n" +
		"gate  r19  Grok  xAI  grok-4.7  medium  [matrix_order]\n" +
		"  alternative  r6  Claude Code  Claude  opus  medium\n" +
		"architect  (no matching row)\n" +
		"orchestrator  r10  Claude Code  Claude  opus  high  [matrix_order]\n" +
		"  alternative  r11  Codex  OpenAI  gpt-6.1-sol  high\n"
	code, out, errOut := run(t, "relay-roles", "recommend", "S01", "--well-specified", "yes", "--split", "no", "--root", root)
	if code != 0 || out != want || errOut != "" {
		t.Errorf("recommend with harness variables set = %d, %q, %q; want %q", code, out, errOut, want)
	}
}

// relay-roles apply is all or nothing: one refused step refuses the whole
// change set with its code, every problem named by step, and nothing is
// written; the same set without the bad step writes every step.
func TestApply_AllOrNothing(t *testing.T) {
	root := rolesProject(t, small("S01"))
	if code, out, errOut := run(t, "relay-roles", "init", "--root", root); code != 0 {
		t.Fatalf("init = %d, %q, %q", code, out, errOut)
	}
	before := slicerTree(t, root)
	cs := filepath.Join(root, "cs.json")
	writeFile(t, cs, `{"ops": [{"op": "rule-add", "text": "New."}, {"op": "remove", "id": "r99"},`+
		` {"op": "set", "id": "r1", "effort": [5]}]}`)
	code, out, _ := run(t, "relay-roles", "apply", "--file", "cs.json", "--json", "--root", root)
	want := "{\n  \"error\": {\n    \"code\": \"unknown_role_row\",\n    \"message\": \"the change set has 2 problems; " +
		"nothing was written:\\n  ops[1]: no such relay role row: r99; `slicer relay-roles show` lists them\\n" +
		"  ops[2]: effort must be 1, 2 or 3, not 5\",\n    \"command\": \"relay-roles\"\n  }\n}\n"
	if code != 2 || out != want {
		t.Fatalf("apply = %d, %q; want %q", code, out, want)
	}
	unchangedTree(t, root, before, "a refused change set")
	writeFile(t, cs, `{"ops": [{"op": "rule-add", "text": "New."}, {"op": "remove", "id": "r20"}]}`)
	code, out, errOut := run(t, "relay-roles", "apply", "--file", "cs.json", "--root", root)
	if code != 0 || !strings.HasPrefix(out, "added u10\nremoved r20\nrevision ") || errOut != "" {
		t.Fatalf("apply = %d, %q, %q", code, out, errOut)
	}
	matrix := readFile(t, rolesPath(root))
	if strings.Contains(matrix, `"id": "r20"`) || !strings.Contains(matrix, `"text": "New."`) {
		t.Errorf("relay-roles.json after apply:\n%s", matrix)
	}
	h := history(t, root)
	for _, line := range []string{
		`"item": "relay-roles.u10", "action": "relay-roles", "from": "", "to": "", "note": "rule-add"}`,
		`"item": "relay-roles.r20", "action": "relay-roles", "from": "", "to": "architect", "note": "remove"}`,
	} {
		if !strings.Contains(h, line) {
			t.Errorf("history = %q; want %s", h, line)
		}
	}
}

// A replace gives the whole matrix: rows left out are removed, rows kept
// take exactly the fields given, a row without an id is added with the next
// id, and the order given is the order written. An expect that is not the
// current revision is refused before any step runs.
func TestApply_Replace(t *testing.T) {
	root := rolesProject(t, small("S01"))
	writeFile(t, rolesPath(root), schema2Matrix)
	before := slicerTree(t, root)
	cs := filepath.Join(root, "cs.json")
	writeFile(t, cs, `{"expect": "000000000000", "replace": {"rows": [], "rules": []}}`)
	if code, out, _ := run(t, "relay-roles", "apply", "--file", "cs.json", "--json", "--root", root); code != 2 ||
		!strings.Contains(out, `"code": "stale_revision"`) {
		t.Fatalf("stale apply = %d, %q", code, out)
	}
	unchangedTree(t, root, before, "a stale change set")
	writeFile(t, cs, `{"replace": {"rows": [{"role": "gate", "agent": "Grok", "sliver": "yes"},`+
		` {"id": "r1", "role": "implementer", "agent": "Codex", "model": "m"}], "rules": [{"text": "Only."}]}}`)
	code, out, errOut := run(t, "relay-roles", "apply", "--file", "cs.json", "--root", root)
	if code != 0 || !strings.HasPrefix(out, "replace: 5 steps\nset r1\nadded r2\nmoved r2\nremoved u1\nadded u2\nrevision ") ||
		errOut != "" {
		t.Fatalf("replace = %d, %q, %q", code, out, errOut)
	}
	show := "| r2 | Gate | sliver | Grok | - | - | - | - |\n" +
		"| r1 | Implementer | every slice | Codex | - | m | - | - |\n\n## Rules\n\n- u2: Only.\n"
	if code, out, _ := run(t, "relay-roles", "show", "--root", root); code != 0 || !strings.HasSuffix(out, show) {
		t.Errorf("show after replace = %q; want suffix %q", out, show)
	}
	if m := readFile(t, rolesPath(root)); !strings.HasSuffix(m, "\"next_row\": 3,\n  \"next_rule\": 3\n}\n") {
		t.Errorf("counters after replace:\n%s", m)
	}
}

// Without a matrix, a read (show) and an edit (add) both refuse with code
// no_relay_roles naming the file, and nothing is written.
func TestRoles_NoMatrix_Refused(t *testing.T) {
	root := rolesProject(t, small("S01"))
	before := slicerTree(t, root)
	want := "{\n  \"error\": {\n    \"code\": \"no_relay_roles\",\n    \"message\": \"" + jsonEsc(rolesPath(root)) +
		" does not exist; run `slicer relay-roles init` to write the example matrix\",\n" +
		"    \"command\": \"relay-roles\"\n  }\n}\n"
	for _, args := range [][]string{{"show"}, {"add", "--role", "gate"}} {
		args = append(append([]string{"relay-roles"}, args...), "--json", "--root", root)
		if code, out, _ := run(t, args...); code != 2 || out != want {
			t.Errorf("%v = %d, %q; want %q", args, code, out, want)
		}
	}
	unchangedTree(t, root, before, "a refusal without a matrix")
}

// set with "any" clears a list (--effort any) and a yes/no condition
// (--sliver any), and the rendered row is Python's. The expected row is
// Python's RELAY-ROLES.md line from the orchestrator's parity run for the
// same add and set (relay-roles scenario commands 26 and 31), with the id
// the example matrix issues here.
func TestRoleSet_AnyClears_RendersPythonRow(t *testing.T) {
	root := filepath.Join(realTemp(t), "p")
	if code, out, errOut := run(t, "init", "--root", root, "--relay-roles"); code != 0 {
		t.Fatalf("init = %d, %q, %q", code, out, errOut)
	}
	code, out, errOut := run(t, "relay-roles", "add", "--role", "reviewer", "--size", "M,S,XL,S", "--effort", "2,1",
		"--importance", "2,3", "--urgency", "1", "--well-specified", "yes", "--split", "no", "--sliver", "no",
		"--agent", "Codex CLI", "--vendor", "OpenAI", "--model", "m1", "--reasoning", "high",
		"--note", "second | opinion", "--render", "--root", root)
	if code != 0 || !strings.HasPrefix(out, "added r21  ") {
		t.Fatalf("add = %d, %q, %q", code, out, errOut)
	}
	code, out, errOut = run(t, "relay-roles", "set", "r21", "--model", "opus", "--effort", "any", "--sliver", "any",
		"--render", "--root", root)
	if want := "set r21  reviewer  well specified, whole slice, size S, M or XL, importance 2 or 3, urgency 1  " +
		"Codex CLI  opus  high\nrendered 1 file(s)\n"; code != 0 || out != want || errOut != "" {
		t.Fatalf("set = %d, %q, %q; want %q", code, out, errOut, want)
	}
	row := "| r21 | Reviewer | well specified, whole slice, size S, M or XL, importance 2 or 3, urgency 1 | " +
		"Codex CLI | OpenAI | opus | high | second \\| opinion |\n"
	if got := readFile(t, filepath.Join(root, store.DirName, "render", "RELAY-ROLES.md")); !strings.Contains(got, row) {
		t.Errorf("RELAY-ROLES.md has no row %q:\n%s", row, got)
	}
}

// A set that changes nothing prints "ID unchanged" and writes nothing: no
// save, no history line and no render.
func TestRoleSet_Unchanged_WritesNothing(t *testing.T) {
	root := rolesProject(t, small("S01"))
	writeFile(t, rolesPath(root), schema2Matrix)
	before := slicerTree(t, root)
	code, out, errOut := run(t, "relay-roles", "set", "r1", "--model", "m", "--split", "no", "--render", "--root", root)
	if code != 0 || out != "r1 unchanged\n" || errOut != "" {
		t.Fatalf("set = %d, %q, %q", code, out, errOut)
	}
	unchangedTree(t, root, before, "a set that changes nothing")
}

// ruleEditProject is a project with the schema 2 matrix, whose rule u1 reads
// "Rule.".
func ruleEditProject(t *testing.T) string {
	t.Helper()
	root := rolesProject(t, small("S01"))
	writeFile(t, rolesPath(root), schema2Matrix)
	return root
}

// rule-edit --file takes the rule text from the file, so a text with an
// apostrophe needs no shell quoting; trailing newlines are stripped.
func TestRuleEdit_File_SetsText(t *testing.T) {
	root := ruleEditProject(t)
	text := filepath.Join(root, "rule.txt")
	writeFile(t, text, "ork's rule.\n\n")
	code, out, errOut := run(t, "relay-roles", "rule-edit", "u1", "--file", text, "--root", root)
	if code != 0 || out != "edited u1\n" || errOut != "" {
		t.Fatalf("rule-edit --file = %d, %q, %q", code, out, errOut)
	}
	if m := readFile(t, rolesPath(root)); !strings.Contains(m, "\"id\": \"u1\",\n      \"text\": \"ork's rule.\"\n") {
		t.Errorf("relay-roles.json after rule-edit --file:\n%s", m)
	}
}

// Both the text and --file, or neither, is a usage error before anything is
// read or written.
func TestRuleEdit_TextAndFile_Refused(t *testing.T) {
	root := ruleEditProject(t)
	text := filepath.Join(root, "rule.txt")
	writeFile(t, text, "From file.\n")
	before := slicerTree(t, root)
	code, out, _ := run(t, "relay-roles", "rule-edit", "u1", "Positional.", "--file", text, "--json", "--root", root)
	if code != 2 || errorCode(t, out) != "usage" || !strings.Contains(out, "exactly one of TEXT or --file FILE") {
		t.Errorf("rule-edit with text and --file = %d, %q", code, out)
	}
	unchangedTree(t, root, before, "a rule-edit with both text and --file")
}

func TestRuleEdit_NoText_Refused(t *testing.T) {
	root := ruleEditProject(t)
	before := slicerTree(t, root)
	code, out, _ := run(t, "relay-roles", "rule-edit", "u1", "--json", "--root", root)
	if code != 2 || errorCode(t, out) != "usage" || !strings.Contains(out, "exactly one of TEXT or --file FILE") {
		t.Errorf("rule-edit without text = %d, %q", code, out)
	}
	unchangedTree(t, root, before, "a rule-edit without text")
}

func TestRuleEdit_File_Missing(t *testing.T) {
	root := ruleEditProject(t)
	before := slicerTree(t, root)
	code, out, errOut := run(t, "relay-roles", "rule-edit", "u1", "--file", filepath.Join(root, "absent.txt"), "--root", root)
	if code == 0 || out != "" || !strings.Contains(errOut, "absent.txt") {
		t.Errorf("rule-edit --file of a missing file = %d, %q, %q", code, out, errOut)
	}
	unchangedTree(t, root, before, "a rule-edit with a missing file")
}

// A guard that the positional form keeps working; it passes before --file
// exists.
//
// ork:passes-on-base
func TestRuleEdit_PositionalText_StillWorks(t *testing.T) {
	root := ruleEditProject(t)
	code, out, errOut := run(t, "relay-roles", "rule-edit", "u1", "Changed rule.", "--root", root)
	if code != 0 || out != "edited u1\n" || errOut != "" {
		t.Fatalf("rule-edit = %d, %q, %q", code, out, errOut)
	}
	if m := readFile(t, rolesPath(root)); !strings.Contains(m, "\"id\": \"u1\",\n      \"text\": \"Changed rule.\"\n") {
		t.Errorf("relay-roles.json after rule-edit:\n%s", m)
	}
}

// init --relay-roles writes the example matrix after the project, renders
// it, and prints "wrote PATH"; a second init keeps the existing matrix.
func TestInit_RelayRoles_WritesMatrix(t *testing.T) {
	root := filepath.Join(realTemp(t), "p")
	dir := filepath.Join(root, store.DirName)
	path := rolesPath(root)
	code, out, errOut := run(t, "init", "--root", root, "--relay-roles")
	if code != 0 || out != "initialised "+dir+"\nwrote "+path+"\n" || errOut != "" {
		t.Fatalf("init --relay-roles = %d, %q, %q", code, out, errOut)
	}
	matrix := readFile(t, path)
	if !strings.HasPrefix(matrix, "{\n  \"version\": 3,\n  \"rows\": [\n    {\n      \"id\": \"r9\",") ||
		!strings.HasSuffix(matrix, "\"next_row\": 21,\n  \"next_rule\": 10\n}\n") {
		t.Errorf("relay-roles.json:\n%s", matrix)
	}
	want, err := os.ReadFile(filepath.Join("..", "render", "testdata", "python-relay-roles", "RELAY-ROLES.md"))
	if err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(dir, "render", "RELAY-ROLES.md")); got != string(want) {
		t.Errorf("RELAY-ROLES.md =\n%s", got)
	}
	for _, name := range []string{"ROADMAP.md", "ROADMAP.html"} {
		if !exists(filepath.Join(dir, "render", name)) {
			t.Errorf("init --relay-roles did not render %s", name)
		}
	}
	if h := history(t, root); !strings.Contains(h, `"item": "relay-roles", "action": "relay-roles", "from": "", "to": "", "note": "init"}`) {
		t.Errorf("history = %q; want the relay-roles init entry", h)
	}
	writeFile(t, path, "{}")
	code, out, errOut = run(t, "init", "--root", root, "--force", "--relay-roles", "--json")
	if want := "{\n  \"root\": \"" + jsonEsc(root) + "\",\n  \"dir\": \"" + jsonEsc(dir) + "\",\n  \"relay_roles\": \"" +
		jsonEsc(path) + "\"\n}\n"; code != 0 || out != want {
		t.Errorf("init --force --relay-roles --json = %d, %q, %q; want %q", code, out, errOut, want)
	}
	code, out, _ = run(t, "init", "--root", root, "--force", "--relay-roles")
	if want := "initialised " + dir + "\nkept " + path + ": it already exists, and init never replaces it; " +
		"`slicer relay-roles init --force` replaces it\n"; code != 0 || out != want {
		t.Errorf("init --force --relay-roles = %d, %q; want %q", code, out, want)
	}
	if got := readFile(t, path); got != "{}" {
		t.Errorf("init replaced an existing matrix: %q", got)
	}
}
