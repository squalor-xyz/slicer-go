package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// The expected text in these tests is what the Python slicer prints and writes
// for the same commands (its tests/test_changelog.py has the cases).

const (
	cliChangelog  = "# Changelog\n\nNotes.\n\n## [Unreleased]\n\n## [1.0.0] - 2026-01-01\n\n### Added\n\n- first (s01)\n"
	cliCategories = `{"changelog_path": "CHANGELOG.md", "changelog_categories": ["Added", "Changed", "Deprecated", "Removed", "Fixed", "Security"]}` + "\n"
)

// changelogProject is a project with items S01, S02 and S03, the changelog
// feature on with the usual categories, and a changelog with an empty
// Unreleased section.
func changelogProject(t *testing.T, config string) string {
	t.Helper()
	root := trackProject(t)
	writeFile(t, filepath.Join(root, store.DirName, store.ConfigName), config)
	writeFile(t, filepath.Join(root, "CHANGELOG.md"), cliChangelog)
	return root
}

// runIn is run with stdin; the plain run reads the process's.
func runIn(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	d := &Dispatcher{Root: Root(), Handlers: handlers, Stdin: strings.NewReader(stdin)}
	code := d.Run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// TestChangelog_Assemble_MatchesPython: entries written by `changelog add` are
// assembled into the Unreleased section in category order, highest id first,
// byte for byte as Python writes them, and the entry files go.
func TestChangelog_Assemble_MatchesPython(t *testing.T) {
	root := changelogProject(t, cliCategories)
	for _, add := range [][]string{
		{"S01", "Fixed", "fix one (S01)"}, {"S03", "Changed", "change three (S03)"}, {"S02", "Changed", "change two\nover two lines (S02)"},
	} {
		if code, out, errOut := run(t, "changelog", "add", add[0], "--category", add[1], "--text", add[2], "--root", root); code != 0 ||
			out != "wrote landed-changed/"+add[0]+".md\n" || errOut != "" {
			t.Fatalf("changelog add %s = %d, %q, %q", add[0], code, out, errOut)
		}
	}
	want := "# Changelog\n\nNotes.\n\n## [Unreleased]\n\n### Changed\n\n- change three (S03)\n- change two\n  over two lines (S02)\n\n" +
		"### Fixed\n\n- fix one (S01)\n\n## [1.0.0] - 2026-01-01\n\n### Added\n\n- first (s01)\n"

	// A dry run prints the changelog bytes it would write, with no line added.
	code, out, errOut := run(t, "changelog", "assemble", "--dry-run", "--root", root)
	if code != 0 || out != want || errOut != "" {
		t.Fatalf("assemble --dry-run = %d, %q, %q; want the changelog text", code, out, errOut)
	}
	if got := readFile(t, filepath.Join(root, "CHANGELOG.md")); got != cliChangelog {
		t.Errorf("a dry run changed CHANGELOG.md: %q", got)
	}
	if !exists(filepath.Join(root, "landed-changed", "S01.md")) {
		t.Error("a dry run removed an entry file")
	}

	code, out, errOut = run(t, "changelog", "assemble", "--root", root)
	if code != 0 || out != "assembled 3 entries into CHANGELOG.md and removed their files\n" || errOut != "" {
		t.Errorf("assemble = %d, %q, %q", code, out, errOut)
	}
	if got := readFile(t, filepath.Join(root, "CHANGELOG.md")); got != want {
		t.Errorf("CHANGELOG.md = %q; want %q", got, want)
	}
	for _, id := range []string{"S01", "S02", "S03"} {
		if exists(filepath.Join(root, "landed-changed", id+".md")) {
			t.Errorf("landed-changed/%s.md is still there", id)
		}
	}
	if code, out, errOut := run(t, "changelog", "assemble", "--root", root); code != 0 || out != "no entry files; nothing to assemble\n" || errOut != "" {
		t.Errorf("second assemble = %d, %q, %q", code, out, errOut)
	}
}

// TestChangelogAssemble_Output: the JSON names the changelog, whether it was a
// dry run and the entries in the order they are written (an empty list stays);
// a dry run adds the text. One entry is "1 entry".
func TestChangelogAssemble_Output(t *testing.T) {
	root := changelogProject(t, cliCategories)
	if code, out, _ := run(t, "changelog", "assemble", "--json", "--root", root); code != 0 ||
		out != "{\n  \"changelog\": \"CHANGELOG.md\",\n  \"dry_run\": false,\n  \"entries\": []\n}\n" {
		t.Errorf("assemble --json with no entries = %d, %q", code, out)
	}
	if code, out, _ := run(t, "changelog", "assemble", "--json", "--lean", "--root", root); code != 0 ||
		out != "{\"changelog\":\"CHANGELOG.md\",\"dry_run\":false,\"entries\":[]}\n" { // lean keeps false and the listed entries
		t.Errorf("assemble --json --lean with no entries = %d, %q", code, out)
	}
	run(t, "changelog", "add", "S01", "--category", "Fixed", "--text", "fix", "--root", root)
	run(t, "changelog", "add", "S02", "--category", "Added", "--text", "add", "--root", root)
	code, out, _ := run(t, "changelog", "assemble", "--dry-run", "--json", "--root", root)
	text := "# Changelog\\n\\nNotes.\\n\\n## [Unreleased]\\n\\n### Added\\n\\n- add\\n\\n### Fixed\\n\\n- fix\\n\\n## [1.0.0] - 2026-01-01\\n\\n### Added\\n\\n- first (s01)\\n"
	want := "{\n  \"changelog\": \"CHANGELOG.md\",\n  \"dry_run\": true,\n  \"entries\": [\n" +
		"    {\n      \"file\": \"landed-changed/S02.md\",\n      \"category\": \"Added\"\n    },\n" +
		"    {\n      \"file\": \"landed-changed/S01.md\",\n      \"category\": \"Fixed\"\n    }\n  ],\n" +
		"  \"text\": \"" + text + "\"\n}\n"
	if code != 0 || out != want {
		t.Errorf("assemble --dry-run --json = %d\n%s\nwant\n%s", code, out, want)
	}
	code, out, _ = run(t, "changelog", "assemble", "--json", "--root", root)
	want = strings.Replace(strings.Replace(want, "\"dry_run\": true", "\"dry_run\": false", 1), ",\n  \"text\": \""+text+"\"", "", 1)
	if code != 0 || out != want {
		t.Errorf("assemble --json = %d\n%s\nwant\n%s", code, out, want)
	}
	one := changelogProject(t, cliCategories)
	run(t, "changelog", "add", "S03", "--category", "Added", "--text", "one more", "--root", one)
	if code, out, _ := run(t, "changelog", "assemble", "--root", one); code != 0 ||
		out != "assembled 1 entry into CHANGELOG.md and removed their files\n" {
		t.Errorf("assemble of one entry = %d, %q", code, out)
	}
}

// TestChangelogAdd_Output: text, JSON, --stdin, --replace and the refusals,
// each with Python's code (exit 2, the envelope on stdout under --json).
func TestChangelogAdd_Output(t *testing.T) {
	root := changelogProject(t, cliCategories)
	code, out, errOut := run(t, "changelog", "add", "S01", "--category", "Fixed", "--text", "x", "--json", "--root", root)
	if want := "{\n  \"id\": \"S01\",\n  \"path\": \"landed-changed/S01.md\",\n  \"category\": \"Fixed\",\n  \"replaced\": false\n}\n"; code != 0 || out != want || errOut != "" {
		t.Errorf("add --json = %d, %q, %q; want %q", code, out, errOut, want)
	}
	if got := readFile(t, filepath.Join(root, "landed-changed", "S01.md")); got != "category: Fixed\n\nx\n" {
		t.Errorf("entry file = %q", got)
	}
	code, out, errOut = runIn(t, "from stdin\nsecond line\n\n", "changelog", "add", "S02", "--category", "Added", "--stdin", "--root", root)
	if code != 0 || out != "wrote landed-changed/S02.md\n" || errOut != "" {
		t.Errorf("add --stdin = %d, %q, %q", code, out, errOut)
	}
	if got := readFile(t, filepath.Join(root, "landed-changed", "S02.md")); got != "category: Added\n\nfrom stdin\nsecond line\n" {
		t.Errorf("entry file from stdin = %q", got)
	}
	code, out, _ = run(t, "changelog", "add", "S01", "--category", "Added", "--text", "again", "--replace", "--json", "--root", root)
	if code != 0 || !strings.Contains(out, "\"replaced\": true") {
		t.Errorf("add --replace --json = %d, %q", code, out)
	}
	if code, out, errOut = run(t, "changelog", "add", "S01", "--category", "Added", "--text", "again", "--replace", "--root", root); code != 0 ||
		out != "replaced landed-changed/S01.md\n" || errOut != "" {
		t.Errorf("add --replace = %d, %q, %q", code, out, errOut)
	}

	for _, c := range []struct {
		name    string
		stdin   string
		args    []string
		code    string
		message string
	}{
		{"neither text nor stdin", "", []string{"S03", "--category", "Added"}, "usage",
			"changelog add needs the entry text: pass --text TEXT or --stdin"},
		{"both", "x", []string{"S03", "--category", "Added", "--text", "x", "--stdin"}, "usage", "choose only one of --text and --stdin"},
		{"exists", "", []string{"S01", "--category", "Fixed", "--text", "second"}, "changelog_entry_exists",
			"landed-changed/S01.md already exists; pass --replace to overwrite it"},
		{"unknown category", "", []string{"S03", "--category", "Bogus", "--text", "x"}, "changelog_category",
			"changelog category must be one of Added, Changed, Deprecated, Removed, Fixed, Security, not 'Bogus'; pass --category"},
		{"bullet", "", []string{"S03", "--category", "Added", "--text", "- a"}, "changelog_entry",
			"landed-changed/S03.md:3: the entry text starts with a bullet marker; write the text without a leading `- `"},
		{"unknown item", "", []string{"S99", "--category", "Added", "--text", "x"}, "no_such_item", "no such item: S99"},
	} {
		t.Run(c.name, func(t *testing.T) {
			args := append(append([]string{"changelog", "add"}, c.args...), "--json", "--root", root)
			code, out, errOut := runIn(t, c.stdin, args...)
			wantOut := "{\n  \"error\": {\n    \"code\": \"" + c.code + "\",\n    \"message\": " + jsonString(c.message) +
				",\n    \"command\": \"changelog\"\n  }\n}\n" // the envelope names the top-level command
			if code != 2 || out != wantOut || errOut != "slicer: "+c.message+"\n" {
				t.Errorf("= %d, %q, %q; want 2, %q, %q", code, out, errOut, wantOut, "slicer: "+c.message+"\n")
			}
		})
	}
	if exists(filepath.Join(root, "landed-changed", "S03.md")) {
		t.Error("a refused add wrote an entry file")
	}

	// The commands change no tracking state, take no --render and run no heal.
	if code, _, errOut := run(t, "changelog", "add", "S03", "--category", "Added", "--text", "x", "--render", "--root", root); code != 2 ||
		!strings.Contains(errOut, "unrecognized arguments: --render") {
		t.Errorf("add --render = %d, %q; want an usage error", code, errOut)
	}
}

// TestChangelogAdd_NotUTF8: bytes that are not UTF-8 are refused (exit 3, code
// io, as the changelog read does) from --text and from --stdin alike, and no entry file is written, so a
// later assemble is not blocked.
func TestChangelogAdd_NotUTF8(t *testing.T) {
	root := changelogProject(t, cliCategories)
	for _, c := range []struct {
		name, stdin string
		args        []string
	}{
		{"stdin", "bad \xff byte\n", []string{"S01", "--stdin"}},
		{"text", "", []string{"S02", "--text", "bad \xff byte"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			args := append(append([]string{"changelog", "add"}, c.args...), "--category", "Added", "--json", "--root", root)
			code, out, errOut := runIn(t, c.stdin, args...)
			if code != 3 || !strings.Contains(out, "\"code\": \"io\"") || !strings.Contains(errOut, "not valid UTF-8") {
				t.Errorf("= %d, %q, %q; want exit 3, code io, not valid UTF-8", code, out, errOut)
			}
		})
	}
	for _, id := range []string{"S01", "S02"} {
		if exists(filepath.Join(root, "landed-changed", id+".md")) {
			t.Errorf("a refused add wrote the entry file for %s", id)
		}
	}
}

// jsonString is s as the encoder writes a JSON string (ASCII text here).
func jsonString(s string) string {
	return "\"" + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + "\""
}

// TestChangelog_OffIsRefused: with changelog_path unset every subcommand is
// code changelog_off.
func TestChangelog_OffIsRefused(t *testing.T) {
	root := changelogProject(t, "{}\n")
	want := "the changelog entries are off for this project; set changelog_path to turn them on, " +
		"for example `slicer config changelog_path CHANGELOG.md`"
	for _, args := range [][]string{{"add", "S01", "--text", "x"}, {"assemble"}, {"import"}, {"assemble", "--dry-run"}, {"import", "--dry-run"}} {
		code, _, errOut := run(t, append(append([]string{"changelog"}, args...), "--root", root)...)
		if code != 2 || errOut != "slicer: "+want+"\n" {
			t.Errorf("changelog %v = %d, %q; want 2, %q", args, code, errOut, want)
		}
	}
	if exists(filepath.Join(root, "landed-changed")) {
		t.Error("a refused add wrote the entries folder")
	}
}

// TestChangelogImport_Output: the Unreleased section becomes one entry file
// per bullet; the text says what was (or with --dry-run would be) written.
func TestChangelogImport_Output(t *testing.T) {
	mixed := "# Changelog\n\n## [Unreleased]\n\n### Added\n\n- First added (S01)\n\n- Second added,\n  over two lines (S02)\n" +
		"- Joined added, no id\n\n### Fixed\n\n- Fixed it (S03)\n- Fixed unnamed too\n\n## [1.0.0] - 2026-01-01\n"
	root := changelogProject(t, cliCategories)
	writeFile(t, filepath.Join(root, "CHANGELOG.md"), mixed)

	code, out, errOut := run(t, "changelog", "import", "--dry-run", "--root", root)
	want := "would write landed-changed/S01.md (Added)\nwould write landed-changed/S02.md (Added)\n" +
		"would write landed-changed/entry-001.md (Added)\nwould write landed-changed/S03.md (Fixed)\n" +
		"would write landed-changed/entry-002.md (Fixed)\nwould leave the Unreleased section of CHANGELOG.md empty\n"
	if code != 0 || out != want || errOut != "" {
		t.Errorf("import --dry-run = %d, %q, %q; want %q", code, out, errOut, want)
	}
	if readFile(t, filepath.Join(root, "CHANGELOG.md")) != mixed || exists(filepath.Join(root, "landed-changed")) {
		t.Error("a dry run changed the changelog or wrote entry files")
	}
	code, out, _ = run(t, "changelog", "import", "--dry-run", "--json", "--root", root)
	if !strings.HasPrefix(out, "{\n  \"changelog\": \"CHANGELOG.md\",\n  \"dry_run\": true,\n  \"entries\": [\n    {\n      \"file\": \"landed-changed/S01.md\",\n      \"category\": \"Added\"\n    },") || code != 0 {
		t.Errorf("import --dry-run --json = %d, %q", code, out)
	}

	code, out, errOut = run(t, "changelog", "import", "--root", root)
	want = strings.NewReplacer("would write", "wrote", "would leave", "left").Replace(want)
	if code != 0 || out != want || errOut != "" {
		t.Errorf("import = %d, %q, %q; want %q", code, out, errOut, want)
	}
	if got := readFile(t, filepath.Join(root, "landed-changed", "S02.md")); got != "category: Added\n\nSecond added,\nover two lines (S02)\n" {
		t.Errorf("S02 entry = %q", got)
	}
	if got := readFile(t, filepath.Join(root, "CHANGELOG.md")); got != "# Changelog\n\n## [Unreleased]\n\n## [1.0.0] - 2026-01-01\n" {
		t.Errorf("CHANGELOG.md after import = %q", got)
	}
	if code, out, _ := run(t, "changelog", "import", "--root", root); code != 0 || out != "nothing to import in CHANGELOG.md\n" {
		t.Errorf("second import = %d, %q", code, out)
	}
	if code, out, _ := run(t, "changelog", "import", "--dry-run", "--json", "--root", root); code != 0 ||
		out != "{\n  \"changelog\": \"CHANGELOG.md\",\n  \"dry_run\": true,\n  \"entries\": []\n}\n" {
		t.Errorf("empty import --dry-run --json = %d, %q", code, out)
	}
}

// TestChangelog_TakesTheProjectLock: every subcommand holds the project lock,
// a dry run included, as Python's `mutates` handlers do.
func TestChangelog_TakesTheProjectLock(t *testing.T) {
	root := changelogProject(t, cliCategories)
	t.Setenv(store.LockTimeoutEnv, "0")
	if !lockingWorks(t, root) {
		t.Skip("no flock on this platform; locking is a no-op, as in Python")
	}
	release, err := store.FileLock(filepath.Join(root, store.DirName, store.LockName), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	for _, args := range [][]string{{"add", "S01", "--category", "Added", "--text", "x"}, {"assemble", "--dry-run"}, {"import", "--dry-run"}} {
		code, out, errOut := run(t, append(append([]string{"changelog"}, args...), "--json", "--root", root)...)
		if code != 3 || !strings.Contains(out, `"code": "locked"`) {
			t.Errorf("changelog %v with the lock held = %d, %q, %q; want exit 3 and code locked", args, code, out, errOut)
		}
	}
}

// TestChangelog_NotTrackingState: the entry files and the changelog are not
// tracking state, so a write to them is not refused during a merge and does not
// heal a stale render.
func TestChangelog_NotTrackingState(t *testing.T) {
	root := changelogProject(t, cliCategories)
	gitT(t, root, "init", "-q")
	writeFile(t, filepath.Join(root, ".git", "MERGE_HEAD"), "0123456789abcdef0123456789abcdef01234567\n")
	roadmap := filepath.Join(root, store.DirName, store.RenderDirName, "ROADMAP.md")
	writeFile(t, roadmap, "stale\n")
	code, out, errOut := run(t, "changelog", "add", "S01", "--category", "Added", "--text", "x", "--root", root)
	if code != 0 || out != "wrote landed-changed/S01.md\n" || errOut != "" {
		t.Errorf("changelog add during a merge = %d, %q, %q; want success and no heal line", code, out, errOut)
	}
	if got := readFile(t, roadmap); got != "stale\n" {
		t.Errorf("changelog add healed the render: %q", got)
	}
}

// requireEntry is the config that makes handoff and land warn.
const requireEntry = `{"changelog_path": "CHANGELOG.md", "changelog_require_entry": true}` + "\n"

// TestHandoff_NoChangelogEntry_Warns: with changelog_path and
// changelog_require_entry set, handoff writes one stderr line per item with no
// entry file after its usual output, and the output itself gains nothing.
func TestHandoff_NoChangelogEntry_Warns(t *testing.T) {
	root := lifecycleProject(t, started("S01"), started("S02"))
	writeFile(t, filepath.Join(root, store.DirName, store.ConfigName), requireEntry)
	writeFile(t, filepath.Join(root, "landed-changed", "S02.md"), "entry\n")
	code, out, errOut := run(t, "handoff", "S01", "S02", "--owner", "kim", "--root", root)
	if code != 0 || out != "S01 -> review, unclaimed\nS02 -> review, unclaimed\n" ||
		errOut != "slicer: S01 has no changelog entry landed-changed/S01.md; write it with `slicer changelog add S01 --text TEXT`\n" {
		t.Errorf("handoff = %d, %q, %q", code, out, errOut)
	}

	withJSON := lifecycleProject(t, started("S01"))
	writeFile(t, filepath.Join(withJSON, store.DirName, store.ConfigName), `{"changelog_path": "CHANGELOG.md", "changelog_require_entry": true, "changelog_categories": ["Added"]}`+"\n")
	code, out, errOut = run(t, "handoff", "S01", "--owner", "kim", "--json", "--root", withJSON)
	if code != 0 || strings.Contains(out, "changelog") ||
		errOut != "slicer: S01 has no changelog entry landed-changed/S01.md; write it with `slicer changelog add S01 --category NAME --text TEXT`\n" {
		t.Errorf("handoff --json = %d, %q, %q; want the usual JSON and the warning on stderr", code, out, errOut)
	}
}

// TestHandoff_ChangelogEntry_IsQuiet: no warning when the entry file exists,
// when the entry is not required, or when the feature is off; and a refused
// handoff does not warn.
// ork:passes-on-base
func TestHandoff_ChangelogEntry_IsQuiet(t *testing.T) {
	for name, c := range map[string]struct{ config, entry string }{
		"entry present": {requireEntry, "landed-changed/S01.md"},
		"not required":  {`{"changelog_path": "CHANGELOG.md"}` + "\n", ""},
		"feature off":   {`{"changelog_require_entry": true}` + "\n", ""},
	} {
		root := lifecycleProject(t, started("S01"))
		writeFile(t, filepath.Join(root, store.DirName, store.ConfigName), c.config)
		if c.entry != "" {
			writeFile(t, filepath.Join(root, filepath.FromSlash(c.entry)), "entry\n")
		}
		if code, out, errOut := run(t, "handoff", "S01", "--owner", "kim", "--root", root); code != 0 ||
			out != "S01 -> review, unclaimed\n" || errOut != "" {
			t.Errorf("%s: handoff = %d, %q, %q; want no warning", name, code, out, errOut)
		}
	}
	root := lifecycleProject(t, model.Item{ID: "S01", Title: "TS01", Status: "open", HasSlice: true, Importance: 2, Urgency: 2})
	writeFile(t, filepath.Join(root, store.DirName, store.ConfigName), requireEntry)
	if code, _, errOut := run(t, "handoff", "S01", "--owner", "kim", "--root", root); code != 2 ||
		strings.Contains(errOut, "changelog") {
		t.Errorf("refused handoff = %d, %q; want no changelog warning", code, errOut)
	}
}

// TestLand_NoChangelogEntry_Warns: land writes the line to stderr after the
// git commands, and only when the entry is required and missing.
func TestLand_NoChangelogEntry_Warns(t *testing.T) {
	main, _ := landProject(t, started("S01"))
	writeFile(t, filepath.Join(main, store.DirName, store.ConfigName), requireEntry)
	code, out, errOut := run(t, "land", "S01", "--branch", "feat", "--note", "landed", "--owner", "kim", "--root", main)
	if code != 0 || !strings.HasPrefix(out, "S01 -> done\n") ||
		errOut != "slicer: S01 has no changelog entry landed-changed/S01.md; write it with `slicer changelog add S01 --text TEXT`\n" {
		t.Errorf("land = %d, %q, %q", code, out, errOut)
	}

	quiet, _ := landProject(t, started("S01"))
	writeFile(t, filepath.Join(quiet, store.DirName, store.ConfigName), `{"changelog_path": "CHANGELOG.md"}`+"\n")
	if code, _, errOut := run(t, "land", "S01", "--branch", "feat", "--note", "landed", "--owner", "kim", "--root", quiet); code != 0 || errOut != "" {
		t.Errorf("land with the entry not required = %d, %q; want no warning", code, errOut)
	}
}
