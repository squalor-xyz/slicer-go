package cli

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// mustParse parses argv with the real command table and fails the test on
// any error.
func mustParse(t *testing.T, argv ...string) *Args {
	t.Helper()
	a, err := Parse(argv)
	if err != nil {
		t.Fatalf("Parse(%q): %v", argv, err)
	}
	return a
}

func TestParser_IntermixedOptions_Parsed(t *testing.T) {
	// Options before, between and after the positional, in both the
	// "--x v" and "--x=v" spellings, with an unambiguous abbreviation.
	a := mustParse(t, "--root", "/r", "show", "--json", "S01", "--sec=Why", "--lean", "--min-trust", "human-reviewed")
	if got := strings.Join(a.Path, "/"); got != "show" {
		t.Fatalf("path = %q; want show", got)
	}
	if got := a.String("id"); got != "S01" {
		t.Errorf("id = %q; want S01", got)
	}
	if !a.Bool("json") || !a.Bool("lean") {
		t.Errorf("json = %v, lean = %v; want both true", a.Bool("json"), a.Bool("lean"))
	}
	if got := a.Strings("section"); !reflect.DeepEqual(got, []string{"Why"}) {
		t.Errorf("section = %q; want [Why]", got)
	}
	if got := a.String("min_trust"); got != "human-reviewed" {
		t.Errorf("min_trust = %q; want human-reviewed", got)
	}
	if got := a.String("root"); got != "/r" {
		t.Errorf("root = %q; want /r", got)
	}
	if a.Bool("context") {
		t.Errorf("context = true; want false when absent")
	}

	// Nested subcommand: positional first, options after it.
	b := mustParse(t, "relay-roles", "recommend", "S11", "--split", "no", "--well-specified=yes", "--json")
	if got := strings.Join(b.Path, "/"); got != "relay-roles/recommend" {
		t.Fatalf("path = %q; want relay-roles/recommend", got)
	}
	if b.String("id") != "S11" || b.String("split") != "no" || b.String("well_specified") != "yes" || !b.Bool("json") {
		t.Errorf("recommend args = id %q split %q well_specified %q json %v",
			b.String("id"), b.String("split"), b.String("well_specified"), b.Bool("json"))
	}
}

func TestParser_UnknownCommand_ExitTwo(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"bogus"}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("exit = %d; want 2", code)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q; want empty without --json", stdout.String())
	}
	wantErr := "slicer: error: argument command: invalid choice: 'bogus' (choose from 'ai', 'init', "
	if !strings.Contains(stderr.String(), wantErr) {
		t.Errorf("stderr = %q; want it to contain %q", stderr.String(), wantErr)
	}
	if !strings.HasPrefix(stderr.String(), "usage: slicer [-h] [--root ROOT] [--version] [--about]\n") {
		t.Errorf("stderr does not start with the top-level usage: %q", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"bogus", "--json"}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("--json exit = %d; want 2", code)
	}
	if !strings.HasPrefix(stdout.String(), "{\n  \"error\": {\n    \"code\": \"usage\",\n    \"message\": \"argument command: invalid choice: 'bogus' (choose from 'ai',") {
		t.Errorf("stdout = %q; want a usage error envelope", stdout.String())
	}
	if !strings.HasSuffix(stdout.String(), "'tui', 'ui')\",\n    \"command\": null\n  }\n}\n") {
		t.Errorf("stdout = %q; want command null", stdout.String())
	}

	// A --json after "--" is data, so it does not ask for the envelope.
	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"bogus", "--", "--json"}, &stdout, &stderr); code != 2 || stdout.Len() != 0 {
		t.Errorf("--json after --: exit %d, stdout %q; want 2 and no envelope", code, stdout.String())
	}
}

func TestParser_ReadOnlyRenderFlag_Hint(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"show", "S01", "--render"}, &stdout, &stderr); code != 2 {
		t.Fatalf("exit = %d; want 2", code)
	}
	want := "slicer: error: unrecognized arguments: --render; this command only reads and does not render: " +
		"drop --render and run `slicer show S01`\n"
	if !strings.HasSuffix(stderr.String(), want) {
		t.Errorf("stderr = %q; want suffix %q", stderr.String(), want)
	}
	// Both flags are dropped, the quoted argument and --json are kept; the
	// JSON envelope on stdout carries the same hint.
	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"find", "a b", "--render", "--strict", "--json"}, &stdout, &stderr); code != 2 {
		t.Fatalf("find exit = %d; want 2", code)
	}
	hint := "drop --render and --strict and run `slicer find 'a b' --json`"
	if !strings.Contains(stderr.String(), hint) {
		t.Errorf("stderr = %q; want it to contain %q", stderr.String(), hint)
	}
	if !strings.Contains(stdout.String(), hint) {
		t.Errorf("stdout = %q; want the JSON envelope to contain %q", stdout.String(), hint)
	}
	// A command not marked read-only (render writes without the lock) gets
	// the bare message.
	stderr.Reset()
	Run([]string{"render", "--render"}, &stdout, &stderr)
	if !strings.HasSuffix(stderr.String(), "slicer: error: unrecognized arguments: --render\n") {
		t.Errorf("render --render stderr = %q", stderr.String())
	}
}

func TestReadOnlyFlagHint_Tokens(t *testing.T) {
	// Dropped flags are named once, in order, without their =value; tokens
	// after "--" are kept and never dropped; nothing dropped means no hint.
	cases := []struct {
		argv []string
		want string
	}{
		{[]string{"show", "S01", "--json"}, ""},
		{[]string{"show", "S01", "--render=yes", "--render"}, "; this command only reads and does not render: drop --render and run `slicer show S01`"},
		{[]string{"list", "--strict", "--render", "--strict"}, "; this command only reads and does not render: drop --strict and --render and run `slicer list`"},
		{[]string{"show", "S01", "--render", "--", "--strict", "x y"}, "; this command only reads and does not render: drop --render and run `slicer show S01 -- --strict 'x y'`"},
	}
	for _, tc := range cases {
		if got := readOnlyFlagHint(tc.argv); got != tc.want {
			t.Errorf("readOnlyFlagHint(%q) = %q; want %q", tc.argv, got, tc.want)
		}
	}
}

func TestParser_RepeatedFlag_Appends(t *testing.T) {
	a := mustParse(t, "show", "S01", "--section", "Why", "--section=Files", "--notes-kind", "decision")
	if got := a.Strings("section"); !reflect.DeepEqual(got, []string{"Why", "Files"}) {
		t.Errorf("section = %q; want [Why Files]", got)
	}
	if got := a.Strings("notes_kind"); !reflect.DeepEqual(got, []string{"decision"}) {
		t.Errorf("notes_kind = %q; want [decision]", got)
	}
	// A plain store flag keeps the last value, as argparse does.
	b := mustParse(t, "list", "--sort", "effort", "--sort", "score")
	if got := b.String("sort"); got != "score" {
		t.Errorf("sort = %q; want score (last wins)", got)
	}
}

// parseError parses argv and returns the usage error it must fail with.
func parseError(t *testing.T, argv ...string) *UsageError {
	t.Helper()
	_, err := Parse(argv)
	var ue *UsageError
	if !errors.As(err, &ue) {
		t.Fatalf("Parse(%q) error = %v; want *UsageError", argv, err)
	}
	return ue
}

func TestParser_Errors_MatchArgparse(t *testing.T) {
	cases := []struct {
		argv []string
		prog string
		msg  string
	}{
		{[]string{}, "slicer", "the following arguments are required: command"},
		{[]string{"show", "S01", "--bogus"}, "slicer", "unrecognized arguments: --bogus"},
		{[]string{"show"}, "slicer show", "the following arguments are required: id"},
		{[]string{"show", "S01", "--section"}, "slicer show", "argument --section: expected one argument"},
		{[]string{"show", "S01", "--json=1"}, "slicer show", "argument --json: ignored explicit argument '1'"},
		{[]string{"list", "--sort", "bogus"}, "slicer list", "argument --sort: invalid choice: 'bogus' (choose from 'score', 'effort')"},
		{[]string{"log", "--limit", "x"}, "slicer log", "argument --limit: invalid int value: 'x'"},
		{[]string{"next", "-n", "-1"}, "slicer next", "argument -n: must be a nonnegative integer"},
		{[]string{"next", "--batch", "0"}, "slicer next", "argument --batch: must be an integer >= 1"},
		{[]string{"remove", "S01"}, "slicer remove", "one of the arguments --reason --purge is required"},
		{[]string{"remove", "S01", "--reason", "x", "--purge"}, "slicer remove", "argument --purge: not allowed with argument --reason"},
		{[]string{"relay-roles"}, "slicer relay-roles", "the following arguments are required: relay_roles_command"},
		{[]string{"relay-roles", "recommend", "S11"}, "slicer relay-roles recommend", "the following arguments are required: --well-specified, --split"},
		{[]string{"config", "id_prefix", "--json", "S"}, "slicer", "unrecognized arguments: S"},
		{[]string{"show", "S01", "--n", "x"}, "slicer show", "ambiguous option: --n could match --notes-kind, --notes-budget"},
	}
	for _, c := range cases {
		ue := parseError(t, c.argv...)
		if ue.Prog != c.prog || ue.Message != c.msg {
			t.Errorf("Parse(%q) = %q: %q; want %q: %q", c.argv, ue.Prog, ue.Message, c.prog, c.msg)
		}
	}
}

// TestParser_Usage_WrapsLikeArgparse compares usage text with Python's at
// COLUMNS=80, the parity harness's width.
func TestParser_Usage_WrapsLikeArgparse(t *testing.T) {
	t.Setenv("COLUMNS", "80")
	ue := parseError(t, "remove", "S01")
	want := "usage: slicer remove [-h] [--root ROOT] [--json] [--lean] [--render]\n" +
		"                     [--strict] (--reason REASON | --purge) [--force]\n" +
		"                     [--dry-run]\n" +
		"                     id\n"
	if ue.Usage != want {
		t.Errorf("usage =\n%s\nwant\n%s", ue.Usage, want)
	}
	ue = parseError(t, "prose")
	want = "usage: slicer prose [-h] [--root ROOT] {list,show,edit,add-pass,drop-pass} ...\n"
	if ue.Usage != want {
		t.Errorf("usage =\n%s\nwant\n%s", ue.Usage, want)
	}
	ue = parseError(t, "deps", "--overlap")
	want = "usage: slicer deps [-h] [--root ROOT] [--json] [--lean] [--format {mermaid}]\n" +
		"                   [--overlap ID [ID ...]]\n" +
		"                   [id]\n"
	if ue.Usage != want {
		t.Errorf("usage =\n%s\nwant\n%s", ue.Usage, want)
	}
	// A hidden option (--pass) stays out; a "+" positional ends the usage.
	ue = parseError(t, "set")
	want = "usage: slicer set [-h] [--root ROOT] [--json] [--lean] [--render] [--strict]\n" +
		"                  [--title TITLE] [--short-title SHORT_TITLE]\n" +
		"                  [--status STATUS] [--size SIZE] [--tree TREE]\n" +
		"                  [--findings FINDINGS] [--depends-on DEPENDS_ON]\n" +
		"                  [--release-target PASS_KEY] [--wave N] [--flag FLAG]\n" +
		"                  [--add-flag ADD_FLAG] [--remove-flag REMOVE_FLAG]\n" +
		"                  [--no-flags] [--group GROUP] [--parent PARENT]\n" +
		"                  [--discovered-from DISCOVERED_FROM]\n" +
		"                  [--importance IMPORTANCE] [--urgency URGENCY]\n" +
		"                  [--effort EFFORT] [--no-effort] [--attempts ATTEMPTS]\n" +
		"                  id [id ...]\n"
	if ue.Usage != want {
		t.Errorf("usage =\n%s\nwant\n%s", ue.Usage, want)
	}
	// A required option's name and metavar are separate parts.
	ue = parseError(t, "relay-run", "step")
	want = "usage: slicer relay-run step [-h] [--root ROOT] [--json] [--lean]\n" +
		"                             [--step STEP] [--role ROLE] [--agent AGENT]\n" +
		"                             [--vendor VENDOR] [--model MODEL]\n" +
		"                             [--reasoning REASONING] --phase\n" +
		"                             start|done|fail|wait\n" +
		"                             [--waiting-on owner|approval] [--reason TEXT]\n" +
		"                             [--verdict pass|fail] [--task TASK]\n" +
		"                             [--parent STEP]\n" +
		"                             run\n"
	if ue.Usage != want {
		t.Errorf("usage =\n%s\nwant\n%s", ue.Usage, want)
	}
	if ue.Message != "the following arguments are required: run, --phase" {
		t.Errorf("message = %q", ue.Message)
	}
	// The root: subcommand choices with the alias, then "..." alone.
	ue = parseError(t)
	if !strings.HasPrefix(ue.Usage, "usage: slicer [-h] [--root ROOT] [--version] [--about]\n"+
		"              {ai,init,setup-git,merge-index,") ||
		!strings.HasSuffix(ue.Usage, ",log,tui,ui}\n              ...\n") {
		t.Errorf("root usage = %q", ue.Usage)
	}
}

func TestParser_Positionals_ArgparseMatching(t *testing.T) {
	// nargs '+' after a required positional, intermixed with an option.
	a := mustParse(t, "catalog", "cite", "S01", "--json", "G1", "G2")
	if a.String("item") != "S01" || !reflect.DeepEqual(a.Strings("ids"), []string{"G1", "G2"}) {
		t.Errorf("cite item = %q, ids = %q", a.String("item"), a.Strings("ids"))
	}
	// A lone "-" is a value, and "--" ends the options.
	b := mustParse(t, "done", "-", "--note", "n")
	if !reflect.DeepEqual(b.Strings("id"), []string{"-"}) {
		t.Errorf("done id = %q; want [-]", b.Strings("id"))
	}
	c := mustParse(t, "add", "--json", "--", "--title-like")
	if c.String("title") != "--title-like" {
		t.Errorf("add title = %q; want --title-like", c.String("title"))
	}
	// The tui alias parses as its own name.
	d := mustParse(t, "ui")
	if d.Command() != "ui" || strings.Join(d.Path, "/") != "ui" {
		t.Errorf("ui: command %q path %q", d.Command(), d.Path)
	}
	// ai takes an optional subcommand.
	e := mustParse(t, "ai", "--rest")
	if strings.Join(e.Path, "/") != "ai" || !e.Bool("rest") {
		t.Errorf("ai: path %q rest %v", e.Path, e.Bool("rest"))
	}
	// Python suppresses the defaults of --rest, --json and --lean on ai
	// instructions, so flags given before the subcommand survive it.
	e = mustParse(t, "ai", "--rest", "--json", "--lean", "instructions")
	if strings.Join(e.Path, "/") != "ai/instructions" || !e.Bool("rest") || !e.Bool("json") || !e.Bool("lean") {
		t.Errorf("ai --rest --json --lean instructions: path %q rest %v json %v lean %v",
			e.Path, e.Bool("rest"), e.Bool("json"), e.Bool("lean"))
	}
	// A subcommand's --root wins over the top-level one.
	f := mustParse(t, "--root", "/top", "next", "--root", "/sub")
	if f.String("root") != "/sub" {
		t.Errorf("root = %q; want /sub", f.String("root"))
	}
	// Integer types convert.
	g := mustParse(t, "next", "-n2", "--batch=3")
	if n, _ := g.Int("n"); n != 2 {
		t.Errorf("n = %d; want 2", n)
	}
	if n, _ := g.Int("batch"); n != 3 {
		t.Errorf("batch = %d; want 3", n)
	}
}

// TestParser_PythonTableDetails covers declarations read from Python's
// cli_parser.py that --help does not show.
func TestParser_PythonTableDetails(t *testing.T) {
	// add and set take --tree as a repeatable flag.
	a := mustParse(t, "add", "T", "--tree", "cli", "--tree", "core")
	if got := a.Strings("tree"); !reflect.DeepEqual(got, []string{"cli", "core"}) {
		t.Errorf("add tree = %q; want [cli core]", got)
	}
	b := mustParse(t, "set", "S01", "--tree", "cli", "--tree", "core")
	if got := b.Strings("tree"); !reflect.DeepEqual(got, []string{"cli", "core"}) {
		t.Errorf("set tree = %q; want [cli core]", got)
	}
	// --pass stores into --release-target's destination and marks the alias.
	c := mustParse(t, "list", "--pass", "v1")
	if c.String("pass_key") != "v1" || !c.Bool("pass_alias_used") {
		t.Errorf("list --pass: pass_key %q, pass_alias_used %v", c.String("pass_key"), c.Bool("pass_alias_used"))
	}
	d := mustParse(t, "list", "--release-target", "v2")
	if d.String("pass_key") != "v2" || d.Bool("pass_alias_used") {
		t.Errorf("list --release-target: pass_key %q, pass_alias_used %v", d.String("pass_key"), d.Bool("pass_alias_used"))
	}
	// import keeps a hidden --from for scripts written against the old flag.
	e := mustParse(t, "import", "--from", "docs")
	if e.String("legacy_from") != "docs" {
		t.Errorf("import --from: legacy_from = %q", e.String("legacy_from"))
	}
	if h := mustParse(t, "import", "-h").help; strings.Contains(h, "--from") {
		t.Errorf("import -h shows the hidden --from:\n%s", h)
	}
	// find --in stores into fields.
	if f := mustParse(t, "find", "--in", "title"); f.String("fields") != "title" {
		t.Errorf("find --in: fields = %q", f.String("fields"))
	}
	// move --to is an int.
	if ue := parseError(t, "move", "S01", "--to", "x"); ue.Message != "argument --to: invalid int value: 'x'" {
		t.Errorf("move --to x: %q", ue.Message)
	}
	// catalog add declares --kind before title, so it is named first.
	if ue := parseError(t, "catalog", "add"); ue.Message != "the following arguments are required: --kind, title" {
		t.Errorf("catalog add: %q", ue.Message)
	}
	// Positional destinations follow Python.
	if g := mustParse(t, "relay-run", "begin", "S01", "S02"); !reflect.DeepEqual(g.Strings("items"), []string{"S01", "S02"}) {
		t.Errorf("relay-run begin items = %q", g.Strings("items"))
	}
	if h := mustParse(t, "relay-run", "answer", "R1", "Q1"); h.String("question") != "Q1" {
		t.Errorf("relay-run answer question = %q", h.String("question"))
	}
	s := Surface()
	if got := s["import"]; !reflect.DeepEqual(got, []string{"--dry-run", "--force", "--from", "--json", "--lean", "--render", "--root", "--skeleton", "--strict"}) {
		t.Errorf("Surface()[import] = %q", got)
	}
}

func TestSurface_CommandsAndFlags(t *testing.T) {
	s := Surface()
	want := map[string][]string{
		"__top__":               {"--about", "--root", "--version"},
		"relay-roles/recommend": {"--json", "--lean", "--prefer-agent", "--root", "--select", "--split", "--well-specified"},
		"tui":                   {"--root"},
		"ui":                    {"--root"},
		"next-id":               {"--json", "--lean", "--root"},
		"list": {"--all", "--discovered-from", "--envelope", "--flag", "--held", "--in-work", "--json", "--lean",
			"--parent", "--pass", "--recursive", "--release-target", "--review", "--root", "--sort", "--status",
			"--touching", "--tree", "--wave", "-r"},
	}
	for path, flags := range want {
		if got := s[path]; !reflect.DeepEqual(got, flags) {
			t.Errorf("Surface()[%q] = %q; want %q", path, got, flags)
		}
	}
	for _, path := range []string{"ai", "ai/relay-brief", "prose/add-pass", "template/reset", "changelog/import",
		"catalog/uncite", "relay-roles/apply", "relay-run/stats", "merge-slice", "snapshot"} {
		if _, ok := s[path]; !ok {
			t.Errorf("Surface() lacks %q", path)
		}
	}
	// __top__, 64 top-level names (tui's alias ui included) and 51 nested.
	if got := len(s); got != 116 {
		t.Errorf("len(Surface()) = %d; want 116 command paths", got)
	}
}
