package cli

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// The fixture under testdata/python/init/ is .slicer/ exactly as Python
// slicer 1.24.0 (`slicer init --root DIR`) wrote it in an empty directory.
// .gitattributes and .gitignore are stored without their leading dot, so Git
// does not read them as this repository's own attribute and ignore files;
// slices/done/ is an empty directory, which Git cannot store, so the test
// checks it separately.
var initFixtureNames = map[string]string{"gitattributes": ".gitattributes", "gitignore": ".gitignore"}

// tree maps every file under dir, by slash path, to its content.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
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

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func pythonInitTree(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for rel, data := range tree(t, filepath.Join("testdata", "python", "init")) {
		if name, ok := initFixtureNames[rel]; ok {
			rel = name
		}
		out[rel] = data
	}
	return out
}

// itemAttributes is the block S126 adds to init's .gitattributes after the
// slice lines, the rows' merge driver. Python 1.24.0 wrote no such lines.
const itemAttributes = "\n" +
	"# A row of items/ is merged by the slicer-items driver, which applies the index's rules to\n" +
	"# one row: fields by name, notes by id, readiness whole. The index driver reads the same\n" +
	"# rows to check them against each other. Also defined once per clone:\n" +
	"#   git config merge.slicer-items.name \"merge item rows by field and note id\"\n" +
	"#   git config merge.slicer-items.driver \"slicer merge-item %O %A %B\"\n" +
	"items/*.json merge=slicer-items\n"

// goAttributes is the .gitattributes this build writes: Python's text with
// itemAttributes after its slice lines, and the index driver's command line
// naming the index's path as %P.
func goAttributes(t *testing.T) string {
	t.Helper()
	golden := pythonInitTree(t)[".gitattributes"]
	const end = "slices/*/*.json merge=slicer-slice\n"
	if !strings.Contains(golden, end) {
		t.Fatalf("the Python .gitattributes has no %q line:\n%s", end, golden)
	}
	const indexDriver = `"slicer merge-index %O %A %B"`
	if !strings.Contains(golden, indexDriver) {
		t.Fatalf("the Python .gitattributes has no %s driver line:\n%s", indexDriver, golden)
	}
	golden = strings.Replace(golden, indexDriver, `"slicer merge-index %O %A %B %P"`, 1)
	return strings.Replace(golden, end, end+itemAttributes, 1)
}

// realTemp is t.TempDir with symlinks resolved, as init prints its root.
// Git discovery stops above it, so a temp dir inside a work tree does not
// add the merge-driver setup to init's output.
func realTemp(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	return dir
}

// jsonEsc escapes a path as a JSON string body (Windows backslashes).
func jsonEsc(s string) string { return strings.ReplaceAll(s, `\`, `\\`) }

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o666); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

const relayHint = "relay roles: no matrix written; run `slicer relay-roles init` to write the example one\n"

// TestInit_MatchesPythonInit: `slicer init` in an empty directory writes
// every file of Python's init byte for byte, and nothing else, plus the
// empty slices/done/ folder.
func TestInit_MatchesPythonInit(t *testing.T) {
	root := filepath.Join(realTemp(t), "project")
	code, out, errOut := run(t, "init", "--root", root)
	dir := filepath.Join(root, store.DirName)
	if code != 0 || out != "initialised "+dir+"\n"+relayHint || errOut != "" {
		t.Fatalf("init = %d, %q, %q", code, out, errOut)
	}
	want := pythonInitTree(t)
	// S101: the owner accepted the row template divergence on 2026-12-12.
	want["templates/row.md"] = render.Default("row.md")
	// S126: the index is schema 12, which names items by id (adj 9, decided
	// 2026-12-19); Python's init text is otherwise the same.
	want["index.json"] = strings.Replace(want["index.json"], `"version": 11`, `"version": 12`, 1)
	want[".gitattributes"] = goAttributes(t)
	got := tree(t, dir)
	if !slices.Equal(keys(got), keys(want)) {
		t.Fatalf("init wrote %q; Python writes %q", keys(got), keys(want))
	}
	for _, rel := range keys(want) {
		if got[rel] != want[rel] {
			t.Errorf("%s differs from Python's:\ngot:\n%s\nwant:\n%s", rel, got[rel], want[rel])
		}
	}
	if info, err := os.Stat(filepath.Join(dir, "slices", "done")); err != nil || !info.IsDir() {
		t.Errorf("slices/done/ is not a directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "slices", "retired")); err == nil {
		t.Error("init made slices/retired/, which Python does not")
	}
}

// --json prints the root and the .slicer directory; a second init refuses
// with already_exists until --force, which rewrites config and templates but
// keeps the index and history.
func TestInit_JSON_AlreadyExists_Force(t *testing.T) {
	root := realTemp(t)
	dir := filepath.Join(root, store.DirName)
	want := "{\n  \"root\": \"" + jsonEsc(root) + "\",\n  \"dir\": \"" + jsonEsc(dir) + "\"\n}\n"
	if code, out, _ := run(t, "init", "--root", root, "--json"); code != 0 || out != want {
		t.Fatalf("init --json = %d, %q; want %q", code, out, want)
	}
	if code, out, _ := run(t, "init", "--root", root, "--json"); code != 2 || !strings.Contains(out, `"code": "already_exists"`) {
		t.Fatalf("second init --json = %d, %q", code, out)
	}
	message := dir + " already exists; pass --force to overwrite its config and templates"
	if code, out, errOut := run(t, "init", "--root", root); code != 2 || out != "" || errOut != "slicer: "+message+"\n" {
		t.Fatalf("second init = %d, %q, %q", code, out, errOut)
	}
	writeFile(t, filepath.Join(dir, "config.json"), "garbage")
	writeFile(t, filepath.Join(dir, "templates", "row.md"), "custom\n")
	writeFile(t, filepath.Join(dir, "templates", "extra.md"), "mine\n")
	writeFile(t, filepath.Join(dir, "index.json"), "{\"x\": 1}\n")
	writeFile(t, filepath.Join(dir, "log.jsonl"), "{}\n")
	if code, out, errOut := run(t, "init", "--root", root, "--force", "--json", "--lean"); code != 0 || out != `{"root":"`+jsonEsc(root)+`","dir":"`+jsonEsc(dir)+`"}`+"\n" {
		t.Fatalf("init --force = %d, %q, %q", code, out, errOut)
	}
	python := pythonInitTree(t)
	python["templates/row.md"] = render.Default("row.md")
	got := tree(t, dir)
	for _, rel := range []string{"config.json", "templates/row.md"} {
		if got[rel] != python[rel] {
			t.Errorf("--force did not rewrite %s", rel)
		}
	}
	if got["index.json"] != "{\"x\": 1}\n" || got["log.jsonl"] != "{}\n" || got["templates/extra.md"] != "mine\n" {
		t.Errorf("--force changed the index, history or a foreign template: %q", got)
	}
}

// Without config.json, init proceeds: templates and .gitattributes are
// rewritten, .gitignore gains only its missing lines, and the index is kept.
func TestInit_ExistingFiles(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, store.DirName)
	writeFile(t, filepath.Join(dir, ".gitignore"), "  lock  \nfeedback.md\r\nmine")
	writeFile(t, filepath.Join(dir, ".gitattributes"), "x\n")
	writeFile(t, filepath.Join(dir, "templates", "slice.md"), "custom\n")
	writeFile(t, filepath.Join(dir, "index.json"), "{}\n")
	if code, _, errOut := run(t, "init", "--root", root); code != 0 {
		t.Fatalf("init = %d, %q", code, errOut)
	}
	python := pythonInitTree(t)
	python[".gitattributes"] = goAttributes(t)
	got := tree(t, dir)
	if want := "  lock  \nfeedback.md\nmine\nfeedback-reported.json\nrelay-runs.jsonl\nlock\n"; got[".gitignore"] != want {
		t.Errorf(".gitignore = %q; want %q", got[".gitignore"], want)
	}
	for _, rel := range []string{".gitattributes", "templates/slice.md"} {
		if got[rel] != python[rel] {
			t.Errorf("%s was not rewritten: %q", rel, got[rel])
		}
	}
	if got["index.json"] != "{}\n" {
		t.Errorf("index.json = %q; want it kept", got["index.json"])
	}
}

func TestConfig_CommitRenderDefaultCLI(t *testing.T) {
	root := t.TempDir()
	if code, _, stderr := run(t, "init", "--root", root); code != 0 {
		t.Fatal(stderr)
	}
	code, out, stderr := run(t, "config", "commit_render", "--root", root)
	if code != 0 || strings.TrimSpace(out) != "true" {
		t.Errorf("config output = %q, code %d, stderr %q; want true", out, code, stderr)
	}
}

// ork:passes-on-base
func TestRender_CommitRenderOff(t *testing.T) {
	root := t.TempDir()
	if code, _, stderr := run(t, "init", "--root", root); code != 0 {
		t.Fatal(stderr)
	}
	path := filepath.Join(root, store.DirName, store.ConfigName)
	writeFile(t, path, strings.TrimSuffix(strings.TrimSpace(readFile(t, path)), "}")+`, "commit_render": false}`)
	if code, _, stderr := run(t, "render", "--root", root); code != 0 {
		t.Fatal(stderr)
	}
	if _, err := os.Stat(filepath.Join(root, store.DirName, "render", "ROADMAP.md")); err != nil {
		t.Errorf("render missing: %v", err)
	}
}

func TestConfig_CommitRenderWriteReportsDefaults(t *testing.T) {
	root := t.TempDir()
	if code, _, stderr := run(t, "init", "--root", root); code != 0 {
		t.Fatal(stderr)
	}
	code, out, stderr := run(t, "config", "commit_render", "false", "--root", root)
	if code != 0 || !strings.Contains(out, "true -> false") {
		t.Fatalf("config = %q, %d, %q; want true -> false", out, code, stderr)
	}
}

func TestSetupGit_CommitRenderOff(t *testing.T) {
	root := t.TempDir()
	if code, _, stderr := run(t, "init", "--root", root); code != 0 {
		t.Fatal(stderr)
	}
	path := filepath.Join(root, store.DirName, store.ConfigName)
	data := readFile(t, path)
	writeFile(t, path, strings.TrimSuffix(strings.TrimSpace(data), "}")+`, "commit_render": false}`)
	if code, _, stderr := run(t, "setup-git", "--attributes", "--root", root); code != 0 {
		t.Fatal(stderr)
	}
	if got := readFile(t, filepath.Join(root, store.DirName, ".gitignore")); !strings.Contains(got, "\nrender/\n") {
		t.Errorf("gitignore lacks render/: %q", got)
	}
}

// A .gitignore that already has every line is left byte for byte, and an
// empty or blank one gains the lines after what it holds.
func TestInit_GitignoreMerge(t *testing.T) {
	for _, c := range []struct{ before, after string }{
		{"lock\nrelay-runs.jsonl\nfeedback-reported.json\nfeedback.md", "lock\nrelay-runs.jsonl\nfeedback-reported.json\nfeedback.md"},
		{"", "feedback.md\nfeedback-reported.json\nrelay-runs.jsonl\nlock\n"},
		{"\n", "\nfeedback.md\nfeedback-reported.json\nrelay-runs.jsonl\nlock\n"},
		{"a\n\n\n", "a\n\n\nfeedback.md\nfeedback-reported.json\nrelay-runs.jsonl\nlock\n"},
	} {
		root := t.TempDir()
		path := filepath.Join(root, store.DirName, ".gitignore")
		writeFile(t, path, c.before)
		if code, _, errOut := run(t, "init", "--root", root); code != 0 {
			t.Fatalf("init = %d, %q", code, errOut)
		}
		if got := readFile(t, path); got != c.after {
			t.Errorf(".gitignore %q became %q; want %q", c.before, got, c.after)
		}
	}
}

// --id-prefix, --id-width and --id set the scheme and the first id.
func TestInit_IDFlags(t *testing.T) {
	root := realTemp(t)
	dir := filepath.Join(root, store.DirName)
	code, out, errOut := run(t, "init", "--root", root, "--id-prefix", "T", "--id-width", "3", "--id", "T042")
	if code != 0 || out != "initialised "+dir+"\nnext id T042\n"+relayHint {
		t.Fatalf("init = %d, %q, %q", code, out, errOut)
	}
	python := pythonInitTree(t)
	index := strings.Replace(python["index.json"], "\"id_prefix\": \"S\",\n  \"id_width\": 2,\n  \"next_id\": 1,", "\"id_prefix\": \"T\",\n  \"id_width\": 3,\n  \"next_id\": 42,", 1)
	index = strings.Replace(index, `"version": 11`, `"version": 12`, 1) // S126: schema 12, as TestInit_MatchesPythonInit
	if got := readFile(t, filepath.Join(dir, "index.json")); got != index {
		t.Errorf("index.json =\n%s\nwant\n%s", got, index)
	}
	config := strings.Replace(python["config.json"], "\"prefix\": \"S\",\n    \"width\": 2", "\"prefix\": \"T\",\n    \"width\": 3", 1)
	if got := readFile(t, filepath.Join(dir, "config.json")); got != config {
		t.Errorf("config.json =\n%s\nwant\n%s", got, config)
	}
}

// Bad id flags are refused, with Python's codes and messages, before anything
// is written.
func TestInit_BadIDFlags(t *testing.T) {
	for _, c := range []struct {
		args          []string
		code, message string
	}{
		{[]string{"--id-prefix", ""}, "usage", "id.prefix may not be empty"},
		{[]string{"--id-width", "0", "--id", "S1"}, "usage", "id.width must be at least 1, not 0"},
		{[]string{"--id-prefix", "a b"}, "usage", "id.prefix 'a b' would produce ids that are not usable as filenames; use letters, digits, '.', '-' and '_'"},
		{[]string{"--id", "S7"}, "bad_id", "'S7' is not an id of this scheme; expected the form S07 (prefix 'S', width 2)"},
		{[]string{"--id-prefix", "T.", "--id-width", "3", "--id", "T.0042"}, "bad_id", "'T.0042' is not an id of this scheme; expected the form T.042 (prefix 'T.', width 3)"},
		{[]string{"--id", "s01"}, "bad_id", "'s01' is not an id of this scheme; expected the form S01 (prefix 'S', width 2)"},
		{[]string{"--id", "S05\n"}, "bad_id", "'S05\\n' is not an id of this scheme; expected the form S01 (prefix 'S', width 2)"},
		{[]string{"--id", "S٠٥"}, "bad_id", "'S٠٥' is not a usable id: an id must start with a letter or digit and contain only letters, digits, '.', '-' and '_', and never '..'"},
		{[]string{"--relay-roles", "--id", "bad"}, "bad_id", "'bad' is not an id of this scheme; expected the form S01 (prefix 'S', width 2)"},
	} {
		root := filepath.Join(t.TempDir(), "p")
		code, out, errOut := run(t, append([]string{"init", "--root", root, "--json"}, c.args...)...)
		if code != 2 || !strings.Contains(out, `"code": "`+c.code+`"`) || errOut != "slicer: "+c.message+"\n" {
			t.Errorf("%q = %d, %q, %q; want code %s, %q", c.args, code, out, errOut, c.code, c.message)
		}
		if _, err := os.Stat(root); err == nil {
			t.Errorf("%q wrote %s", c.args, root)
		}
	}
}

// An existing index sets the scheme the config gets; it is rewritten only
// when the flags change it, and never once it has items.
func TestInit_ExistingIndex(t *testing.T) {
	empty := "{\"id_prefix\": \"Q\", \"id_width\": 4, \"next_id\": 9, \"items\": []}\n"
	withItems := "{\"version\": 11, \"id_prefix\": \"Q\", \"id_width\": 4, \"next_id\": 9, \"items\": [{\"id\": \"Q0003\", \"title\": \"t\", \"status\": \"open\"}]}\n"
	for _, c := range []struct {
		index   string
		args    []string
		code    int
		message string
		rewrite bool
	}{
		{empty, nil, 0, "", false},
		{empty, []string{"--id-prefix", "Q", "--id-width", "4"}, 0, "", false},
		{empty, []string{"--id-width", "3"}, 0, "", true},
		{empty, []string{"--id", "Q0009"}, 0, "", true},
		{empty, []string{"--id", "S05"}, 2, "'S05' is not an id of this scheme; expected the form Q0001 (prefix 'Q', width 4)", false},
		{withItems, nil, 0, "", false},
		{withItems, []string{"--id-width", "4"}, 0, "", false},
		{withItems, []string{"--id-prefix", "q", "--id", "bad"}, 2, "DIR already has items; its id prefix and width cannot change. Use `id-prefix` for a case-only change, or initialize a new queue", false},
		{withItems, []string{"--id", "S02"}, 2, "'S02' is not an id of this scheme; expected the form Q0001 (prefix 'Q', width 4)", false},
		{withItems, []string{"--id", "Q0002"}, 2, "DIR already has items; a starting id would move the counter over live ids. Use `add --id` instead", false},
		{withItems, []string{"--id-prefix", ""}, 2, "id.prefix may not be empty", false},
		{"garbage", nil, 3, "DIR/index.json: not valid JSON: Expecting value: line 1 column 1 (char 0)", false},
		// Python's init reads the index with jsonio.read, without the store's
		// conflict-marker hint.
		{"<<<<<<< ours\n{}\n=======\n{}\n>>>>>>> theirs\n", nil, 3, "DIR/index.json: not valid JSON: Expecting value: line 1 column 1 (char 0); it holds merge conflict markers", false},
		// A scheme the index holds, not a flag, fails validation as code
		// config (exit 3), not usage.
		{"{\"id_prefix\": \"\", \"items\": []}\n", nil, 3, "id.prefix may not be empty", false},
		{"{\"id_prefix\": \"\", \"items\": []}\n", []string{"--id-width", "3"}, 2, "id.prefix may not be empty", false},
	} {
		root := realTemp(t)
		dir := filepath.Join(root, store.DirName)
		path := filepath.Join(dir, "index.json")
		writeFile(t, path, c.index)
		code, _, errOut := run(t, append([]string{"init", "--root", root}, c.args...)...)
		message := strings.ReplaceAll(strings.ReplaceAll(c.message, "DIR/", dir+string(filepath.Separator)), "DIR", dir)
		if code != c.code || (c.code != 0 && errOut != "slicer: "+message+"\n") {
			t.Errorf("%q on %q = %d, %q; want %d, %q", c.args, c.index, code, errOut, c.code, message)
			continue
		}
		got := readFile(t, path)
		if rewritten := got != c.index; rewritten != c.rewrite {
			t.Errorf("%q on %q: index rewritten %v, want %v: %q", c.args, c.index, rewritten, c.rewrite, got)
		}
		if c.code != 0 {
			if _, err := os.Stat(filepath.Join(dir, "config.json")); err == nil {
				t.Errorf("%q on %q: a refused init wrote config.json", c.args, c.index)
			}
			continue
		}
		config := readFile(t, filepath.Join(dir, "config.json"))
		width := "4"
		if slices.Contains(c.args, "3") {
			width = "3"
		}
		if !strings.Contains(config, "\"prefix\": \"Q\",\n    \"width\": "+width+"\n") {
			t.Errorf("%q on %q: config does not take the index's scheme:\n%s", c.args, c.index, config)
		}
		if c.rewrite && !strings.Contains(got, "\"version\": 11,\n  \"id_prefix\": \"Q\",\n  \"id_width\": "+width+",\n  \"next_id\": 9,\n") {
			t.Errorf("%q on %q: rewritten index does not hold the scheme and counter:\n%s", c.args, c.index, got)
		}
	}
}

// A rewritten index keeps the schema version it was read with, as Python's
// Index.to_dict writes the loaded version.
func TestInit_ExistingIndex_KeepsVersion(t *testing.T) {
	root := realTemp(t)
	path := filepath.Join(root, store.DirName, "index.json")
	writeFile(t, path, "{\"version\": 10, \"id_prefix\": \"Q\", \"id_width\": 4, \"next_id\": 9, \"items\": []}\n")
	if code, _, errOut := run(t, "init", "--root", root, "--id", "Q0012"); code != 0 {
		t.Fatalf("init --id = %d, %q", code, errOut)
	}
	if got := readFile(t, path); !strings.HasPrefix(got, "{\n  \"version\": 10,\n  \"id_prefix\": \"Q\",\n  \"id_width\": 4,\n  \"next_id\": 12,\n") {
		t.Errorf("rewritten index:\n%s", got)
	}
}

// With a relay-roles.json present init prints no relay-roles hint.
func TestInit_ExistingRelayRoles_NoHint(t *testing.T) {
	root := realTemp(t)
	dir := filepath.Join(root, store.DirName)
	writeFile(t, filepath.Join(dir, "relay-roles.json"), "{}")
	if code, out, _ := run(t, "init", "--root", root); code != 0 || out != "initialised "+dir+"\n" {
		t.Errorf("init = %d, %q", code, out)
	}
}

// In a Git work tree init also prints the merge-driver setup, as Python's
// cmd_init does; --json does not carry it.
func TestInit_GitRepo_PrintsDriverSetup(t *testing.T) {
	root := realTemp(t)
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Skipf("git init: %v: %s", err, out)
	}
	dir := filepath.Join(root, store.DirName)
	want := "initialised " + dir + "\n" + relayHint + "\n" +
		"render/, index.json, relay-roles.json, the slice files and the item files are pointed at merge drivers so parallel " +
		"branches don't leave conflict markers in render/, on the next_id counter, on relay-roles ids that both " +
		"branches issued, or between edits to different sections of one slice or to one item.\n" +
		"Enable them once in this clone:\n" +
		"  git config merge.slicer-generated.name \"keep the current branch's generated files\"\n" +
		"  git config merge.slicer-generated.driver true\n" +
		"  git config merge.slicer-index.name \"keep the larger next_id when merging the index\"\n" +
		"  git config merge.slicer-index.driver \"slicer merge-index %O %A %B %P\"\n" +
		"  git config merge.slicer-relay-roles.name \"keep both sides' relay roles rows and rules with fresh ids\"\n" +
		"  git config merge.slicer-relay-roles.driver \"slicer merge-relay-roles %O %A %B\"\n" +
		"  git config merge.slicer-slice.name \"merge slice sections by heading and notes by text\"\n" +
		"  git config merge.slicer-slice.driver \"slicer merge-slice %O %A %B\"\n" +
		"  git config merge.slicer-items.name \"merge item rows by field and note id\"\n" +
		"  git config merge.slicer-items.driver \"slicer merge-item %O %A %B\"\n"
	if code, out, errOut := run(t, "init", "--root", root); code != 0 || out != want {
		t.Errorf("init in a repository = %d, %q, %q; want %q", code, out, errOut, want)
	}
	wantJSON := `{"root":"` + jsonEsc(root) + `","dir":"` + jsonEsc(dir) + `"}` + "\n"
	if code, out, _ := run(t, "init", "--root", root, "--force", "--json", "--lean"); code != 0 || out != wantJSON {
		t.Errorf("init --json in a repository = %d, %q", code, out)
	}
}

// init --relay-roles writes the example matrix once the project exists, and
// its --json adds the matrix path; TestInit_RelayRoles_WritesMatrix in
// relay_test.go checks the files.
func TestInit_RelayRoles_JSON(t *testing.T) {
	root := filepath.Join(realTemp(t), "p")
	dir := filepath.Join(root, store.DirName)
	path := filepath.Join(dir, "relay-roles.json")
	code, out, errOut := run(t, "init", "--root", root, "--relay-roles", "--json")
	want := "{\n  \"root\": \"" + jsonEsc(root) + "\",\n  \"dir\": \"" + jsonEsc(dir) + "\",\n  \"relay_roles\": \"" +
		jsonEsc(path) + "\"\n}\n"
	if code != 0 || out != want || errOut != "" {
		t.Errorf("init --relay-roles --json = %d, %q, %q; want %q", code, out, errOut, want)
	}
	if !exists(path) {
		t.Errorf("init --relay-roles did not write %s", path)
	}
}

// init without --root initialises the working directory, not a project
// found above it.
func TestInit_WorkingDirectory(t *testing.T) {
	parent := t.TempDir()
	writeFile(t, filepath.Join(parent, store.DirName, "config.json"), "{}\n")
	sub := filepath.Join(parent, "sub")
	if err := os.Mkdir(sub, 0o777); err != nil {
		t.Fatal(err)
	}
	t.Chdir(sub)
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"init", "--json"}, &stdout, &stderr); code != 0 {
		t.Fatalf("init = %d, %q", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(sub, store.DirName, "config.json")); err != nil {
		t.Errorf("init did not write into the working directory: %v", err)
	}
}
