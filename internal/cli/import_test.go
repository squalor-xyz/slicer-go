package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/store"
)

// resolved is root with symlinks resolved, as the import report names it.
func resolved(t *testing.T, root string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

const pythonSkeleton = `<!--
  A slicer outline. Each ` + "`## `" + ` heading is one roadmap item.

  Optional key lines go directly under the heading:
    key:      case-sensitive filing identity; a retry returns the existing item
    short_title: the roadmap row's short title (default: the heading)
    size:     S, M or L by convention; anything you like
    tree:     which part of the codebase; comma-separated for several
              (` + "`trees:`" + ` is the same key)
    findings: a reference back to whatever raised this
    status:   done, later, open, parked, retired, review, reviewing, started
    release_target: the release this item is aimed at, if the project uses them
              (` + "`pass:`" + ` is the deprecated name for the same key)
    wave:     the owner's planned wave inside the release target, an integer >= 1
    group:    a phase label rendered above the item
    discovered_from: the ID of the existing item whose work raised this one
    parent:   the ID of an existing item, or the title of another entry here, that
              this one is a child of
    depends:  the title of another item, here or already in the roadmap, or the ID of
              one already there; a title containing commas is matched whole, otherwise
              commas separate several, and repeated lines add more
    importance: 1, 2 or 3; how important (default 2)
    urgency:    1, 2 or 3; how urgent (default 2)
    effort:     1, 2 or 3; optional, omit to leave unset

  A paragraph after the keys and before the first ` + "`###`" + ` becomes the slice's
  lead. A lead paragraph that starts with the project's boundary marker is
  the scope boundary, not lead prose; put that paragraph in the lead or in
  one section, not both. Each ` + "`### `" + ` heading is a section of the slice; an
  item with no sections is a roadmap row only.

  Write each Check line as a backticked command with its expected result (or put the
  commands in a fenced code block), or as a ` + "`[HUMAN CHECK]`" + ` that says what to look at
  and what to see, and name each Failing test in backticks. ` + "`slicer check` and `slicer promote`" + ` warn when a section has none.

  This project's configured sections are:
    Why, Files, Failing tests, Implement, Check, Git

  Import with:  slicer import THIS-FILE.md --dry-run
-->

# Roadmap

## Parse the config file
size: M
tree: core
findings: G1
importance: 3
urgency: 1
effort: 1

The loader accepts a missing key and carries on with a zero, so a typo in
the config reads as a deliberate setting.

### Why

### Files

### Failing tests

### Implement

### Check

### Git

`

// TestImport_Skeleton: --skeleton prints Python's template, built from the
// project's statuses and sections, and changes nothing.
func TestImport_Skeleton(t *testing.T) {
	root := trackProject(t)
	before := readFile(t, filepath.Join(root, store.DirName, store.IndexName))
	code, out, errOut := run(t, "import", "--skeleton", "--root", root)
	if code != 0 || out != pythonSkeleton || errOut != "" {
		t.Errorf("import --skeleton = %d, %q, %q", code, out, errOut)
	}
	if readFile(t, filepath.Join(root, store.DirName, store.IndexName)) != before {
		t.Error("--skeleton changed the index")
	}
}

const importOutline = "Context.\n\n" +
	"## Parse the config\n" +
	"\n" +
	"### Why\n" +
	"Because.\n" +
	"\n" +
	"## Document it\n" +
	"status: parked\n" +
	"pass: v1\n" +
	"depends: Parse the config\n"

// TestImport_DryRunThenApplyThenRefuse: the dry run reports the census and
// writes nothing; the import files the items and says to render; the same
// file again is refused with every problem at exit 1.
func TestImport_DryRunThenApplyThenRefuse(t *testing.T) {
	root := trackProject(t)
	writeFile(t, filepath.Join(root, "roadmap.md"), importOutline)
	dir := filepath.Join(root, store.DirName)
	index := readFile(t, filepath.Join(dir, store.IndexName))
	source := "source     " + filepath.Join(resolved(t, root), "roadmap.md") + "\n"
	census := source +
		"outline    2 items, 1 with slices\n" +
		"status     — 1 · parked 1\n" +
		"depends    1 edges\n" +
		"preamble   Context.\n" +
		"warn       1 item(s) unscored (importance 2, urgency 2, no effort), so they rank on nothing; " +
		"add importance:, urgency: and effort: keys: 'Parse the config'\n"
	aliasNote := "slicer: the `pass:` outline key is deprecated; use `release_target:` (same value).\n"

	code, out, errOut := run(t, "import", "roadmap.md", "--dry-run", "--root", root)
	want := census + "added      S10, S11\nnothing written; drop --dry-run to apply\n"
	if code != 0 || out != want || errOut != aliasNote {
		t.Errorf("dry run = %d\n%s\nstderr %q; want\n%s", code, out, errOut, want)
	}
	if readFile(t, filepath.Join(dir, store.IndexName)) != index || history(t, root) != "" {
		t.Error("the dry run wrote")
	}

	code, out, errOut = run(t, "import", "roadmap.md", "--root", root)
	want = census + "added      S10, S11\nnow run `slicer render`\n"
	wantErr := aliasNote + undeclaredPassLine("v1") + "\n"
	if code != 0 || out != want || errOut != wantErr {
		t.Errorf("import = %d\n%s\nstderr %q; want\n%s\nstderr %q", code, out, errOut, want, wantErr)
	}
	if n := strings.Count(history(t, root), `"action": "add"`); n != 2 {
		t.Errorf("history has %d add lines; want 2", n)
	}

	index = readFile(t, filepath.Join(dir, store.IndexName))
	code, out, errOut = run(t, "import", "roadmap.md", "--root", root)
	want = source +
		"outline    2 items, 1 with slices\n" +
		"status     — 1 · parked 1\n" +
		"depends    1 edges\n" +
		"preamble   Context.\n" +
		"warn       1 item(s) unscored (importance 2, urgency 2, no effort), so they rank on nothing; " +
		"add importance:, urgency: and effort: keys: 'Parse the config'\n" +
		"PROBLEM    'Parse the config' already exists as S10; pass --force to add it anyway\n" +
		"PROBLEM    'Document it' already exists as S11; pass --force to add it anyway\n" +
		"refusing to write: fix the problems above, or re-run with --dry-run to inspect\n"
	if code != 1 || out != want || errOut != "" {
		t.Errorf("second import = %d\n%s\nstderr %q; want\n%s", code, out, errOut, want)
	}
	if readFile(t, filepath.Join(dir, store.IndexName)) != index {
		t.Error("the refused import wrote the index")
	}
}

// TestImport_JSONRefusal: --json prints the report with its problems on a
// refusal, exit 1, in Python's key order.
func TestImport_JSONRefusal(t *testing.T) {
	root := trackProject(t)
	writeFile(t, filepath.Join(root, "o.md"), "## Uno\nimportance: 3\n\n## Uno\nstatus: nope\nimportance: 3\n")
	code, out, _ := run(t, "import", "o.md", "--json", "--root", root)
	want := `{
  "items": 2,
  "created": 2,
  "reused": 0,
  "entries": [],
  "promoted": 0,
  "by_status": {
    "open": 1,
    "nope": 1
  },
  "ids": [],
  "depends_edges": 0,
  "off_schema_sections": {},
  "warnings": [],
  "problems": [
    "'Uno' appears twice in the outline",
    "'Uno': unknown status 'nope'; known: ['done', 'later', 'open', 'parked', 'retired', 'review', 'reviewing', 'started']"
  ],
  "preamble": null
}
`
	if code != 1 || out != want {
		t.Errorf("import --json = %d\n%s\nwant\n%s", code, out, want)
	}
}

// TestImport_KeyRetry_NoChangeNoRender: re-importing keyed entries under
// --render reuses them, writes nothing and does not render.
func TestImport_KeyRetry_NoChangeNoRender(t *testing.T) {
	root := trackProject(t)
	writeFile(t, filepath.Join(root, "o.md"), "## Keyed\nkey: K\nimportance: 3\n")
	if code, out, errOut := run(t, "import", "o.md", "--render", "--root", root); code != 0 ||
		!strings.HasSuffix(out, "added      S10\nrendered 2 file(s)\n") {
		t.Fatalf("first import = %d, %q, %q", code, out, errOut)
	}
	dir := filepath.Join(root, store.DirName)
	before := readFile(t, filepath.Join(dir, store.IndexName)) + history(t, root)
	writeFile(t, filepath.Join(root, "o.md"), "## Renamed\nkey: K\n")
	code, out, errOut := run(t, "import", "o.md", "--render", "--json", "--root", root)
	if code != 0 || !strings.Contains(out, `"entries": [
    {
      "title": "Renamed",
      "id": "S10",
      "existing": true
    }
  ],`) || errOut != "" {
		t.Errorf("retry = %d\n%s\nstderr %q", code, out, errOut)
	}
	code, out, _ = run(t, "import", "o.md", "--render", "--root", root)
	if code != 0 || strings.Contains(out, "rendered") || !strings.HasSuffix(out, "added      S10\n") {
		t.Errorf("text retry = %d\n%s", code, out)
	}
	if readFile(t, filepath.Join(dir, store.IndexName))+history(t, root) != before {
		t.Error("the retry wrote")
	}
}

// TestImport_Refusals: a missing file argument and --from are usage-level
// errors, and an outline the parser cannot read is code outline naming the
// line; each exits 2 and writes nothing.
func TestImport_Refusals(t *testing.T) {
	root := trackProject(t)
	writeFile(t, filepath.Join(root, "bad.md"), "## A\nsizes: S\n")
	path := filepath.Join(resolved(t, root), "bad.md")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"import"}, "slicer: give an outline file, or --skeleton to print a template\n"},
		{[]string{"import", "--from", "x"}, "slicer: --from belongs to `slicer migrate`, which converts an existing " +
			"markdown slice tree; `slicer import` takes an outline file\n"},
		{[]string{"import", "bad.md"}, "slicer: " + path + ":2: unknown key 'sizes'; known: key, short_title, size, " +
			"tree, trees, findings, status, release_target, pass, wave, group, depends, discovered_from, parent, " +
			"importance, urgency, effort\n"},
	} {
		code, out, errOut := run(t, append(tc.args, "--root", root)...)
		if code != 2 || out != "" || errOut != tc.want {
			t.Errorf("%v = %d, %q, %q; want 2, %q", tc.args, code, out, errOut, tc.want)
		}
	}
	if history(t, root) != "" {
		t.Error("a refused import wrote history")
	}
}
