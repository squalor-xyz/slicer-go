package check

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

const changelogConfig = `{"files_section": "Files", "changelog_path": "CHANGELOG.md", "changelog_categories": ["Added"]}` + "\n"

// TestChangelogSpecWarnings: a slice whose spec sends the changelog entry the
// wrong way is advised, one line per item, section and kind, in section order
// and then kind order: a text line that leads with the changelog file, a Files
// path in a changelog directory that is not the entries directory (and not in
// the tree), and a `changelog add` line for the slice's own id whose --text is
// double-quoted or holds an apostrophe. Done slices, other ids and a project
// with the feature off are not judged.
func TestChangelogSpecWarnings(t *testing.T) {
	st, root := specProject(t, changelogConfig,
		spec{id: "S01", sections: [][2]string{
			// None of these leads with the changelog file: a longer name, a
			// path in the middle of a line, a longer extension or a directory.
			{"Why", "- CHANGELOG.mdx is another file\nsee CHANGELOG.md here\nCHANGELOG.md.bak is old\nCHANGELOG.md/x\n- CHANGELOG.md-old"},
			// Each of these leads with it, by one way of getting there.
			{"Bold", "**`./CHANGELOG.md`** gets a bullet"},
			{"Number", "1) CHANGELOG.md"},
			{"Star", "*   CHANGELOG.md"},
			{"Tight", "-CHANGELOG.md"},
			{"Plain", "CHANGELOG.md"},
			{"Tick", "`CHANGELOG.md` is it"},
			{"Dot", "./CHANGELOG.md is it"},
			{"Files", "- `docs/changelog/new.md`\n- `docs/changelog/old.md`\n- `landed-changed/S01.md`\n- `src/changelog/`\n- `CHANGELOG.md`"},
			{"Implement", "run `slicer changelog add S01 --text \"x\"`\nthen slicer changelog add S01 --text 'it's'\nand slicer changelog add S01 --text 'won't'"},
			{"Notes", "slicer changelog add S01 --text 'fine'. And slicer changelog add S02 --text \"other\"\n" +
				"slicer changelog add S01 --category Added\nslicer changelog add S01. --text \"x\"\n" +
				"xchangelog add S01 --text \"x\"\n```\n- CHANGELOG.md in a fence\n```\n" +
				"```sh slicer changelog add S01 --text \"x\"\ncode\n```"},
			// A single-quoted value is fine when it closes where a value ends.
			{"Closers", "(slicer changelog add S01 --text 'a')\nslicer changelog add S01 --text 'b',\n" +
				"slicer changelog add S01 --text 'c';\nslicer changelog add S01 --text 'd':\n" +
				"`slicer changelog add S01 --text 'e'`\nslicer changelog add S01 --text 'f'\n" +
				"slicer changelog add S01 --text 'g' and more"},
			{"Fenced", "```sh\nslicer changelog add s01 --text=\"x\"\nslicer changelog add s01 --text=\"y\"\n```"},
		}},
		spec{id: "S02", status: "done", sections: [][2]string{{"Why", "- CHANGELOG.md"}}},
		spec{id: "S03"},
	)
	writeFile(t, filepath.Join(root, "docs", "changelog", "old.md"), "x\n")
	got, err := ChangelogSpecWarnings(st, ids(st))
	if err != nil {
		t.Fatal(err)
	}
	entry := "landed-changed/S01.md"
	lead := " a line starts with CHANGELOG.md as a file to edit; this project writes changelog entries one file per " +
		"slice, so name " + entry + " (written by slicer changelog add S01) instead"
	want := []string{
		"S01 / Bold:" + lead,
		"S01 / Number:" + lead,
		"S01 / Star:" + lead,
		"S01 / Tight:" + lead,
		"S01 / Plain:" + lead,
		"S01 / Tick:" + lead,
		"S01 / Dot:" + lead,
		"S01 / Files:" + lead, // the `CHANGELOG.md` line of Files leads with it too
		"S01 / Files: docs/changelog/new.md is not the changelog entries directory; entries live in landed-changed/, so name " + entry,
		"S01 / Files: src/changelog/ is not the changelog entries directory; entries live in landed-changed/, so name " + entry,
		"S01 / Implement: the spec text \"run `slicer changelog add S01 --text \\\"x\\\"`\" holds a slicer changelog add S01 --text that is double-quoted, which the shell expands; single-quote it with no apostrophe inside",
		"S01 / Implement: the spec text \"then slicer changelog add S01 --text 'it's'\" holds a slicer changelog add S01 --text that is single-quoted with an apostrophe, which ends the single-quoted string early; reword it without one",
		"S01 / Fenced: the spec text \"slicer changelog add s01 --text=\\\"x\\\"\" holds a slicer changelog add S01 --text that is double-quoted, which the shell expands; single-quote it with no apostrophe inside",
	}
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}

	custom, _ := specProject(t, `{"files_section": "Files", "changelog_path": "docs\\CHANGES.md", "changelog_entries_dir": "notes/log"}`+"\n",
		spec{id: "S01", sections: [][2]string{
			{"Why", "docs/CHANGES.md is the file"},
			{"Files", "- `docs/changelog/x.md`\n- `notes/log/changelog/y.md`\n- `notes/log/S01.md`"},
		}})
	got, err = ChangelogSpecWarnings(custom, ids(custom))
	if err != nil {
		t.Fatal(err)
	}
	want = []string{
		"S01 / Why: a line starts with docs/CHANGES.md as a file to edit; this project writes changelog entries one file per " +
			"slice, so name notes/log/S01.md (written by slicer changelog add S01) instead",
		"S01 / Files: docs/changelog/x.md is not the changelog entries directory; entries live in notes/log/, so name notes/log/S01.md",
		"S01 / Implement: no `slicer changelog add S01` line, but changelog_path is set; this project needs notes/log/S01.md, " +
			"so add that line with the entry text",
	}
	if !slices.Equal(got, want) {
		t.Errorf("custom directory:\n%q\nwant:\n%q", got, want)
	}

	off, _ := specProject(t, "", spec{id: "S01", sections: [][2]string{{"Why", "- CHANGELOG.md"}}})
	if got, err := ChangelogSpecWarnings(off, ids(off)); err != nil || len(got) != 0 {
		t.Errorf("feature off: %q, %v; want none", got, err)
	}
}

// TestChangelogSpecWarningsNoEntry: a live slice whose spec says it needs no
// changelog entry is advised once per section while changelog_path is set,
// whatever changelog_require_entry says, after the other kinds for that
// section. Such a slice gets no missing-step line.
func TestChangelogSpecWarningsNoEntry(t *testing.T) {
	const on = `{"files_section": "Files", "changelog_path": "CHANGELOG.md", "changelog_require_entry": true}` + "\n"
	st, _ := specProject(t, on,
		spec{id: "S01", sections: [][2]string{
			{"Why", "This slice needs no changelog entry."},
			{"Without", "Land it without a changelog entry."},
			{"Skip", "Skip the changelog here."},
			{"Needed", "changelog not needed"},
			{"Twice", "no changelog entry\nand again no changelog entry\n- without a changelog entry"},
			{"Near", "no changelog entries listed\na changelog entry is required\npiano changelog entry\nno changelog entryx"},
			{"Fenced", "```\nno changelog entry\n```"},
			{"Both", "- CHANGELOG.md\nno changelog entry"},
		}},
		spec{id: "S02", status: "done", sections: [][2]string{{"Why", "no changelog entry"}}},
	)
	got, err := ChangelogSpecWarnings(st, ids(st))
	if err != nil {
		t.Fatal(err)
	}
	tail := ": the spec says it has no changelog entry, but changelog_path is set; this project needs " +
		"landed-changed/S01.md (written by slicer changelog add S01)"
	want := []string{
		"S01 / Why" + tail,
		"S01 / Without" + tail,
		"S01 / Skip" + tail,
		"S01 / Needed" + tail,
		"S01 / Twice" + tail,
		"S01 / Both: a line starts with CHANGELOG.md as a file to edit; this project writes changelog entries one file per " +
			"slice, so name landed-changed/S01.md (written by slicer changelog add S01) instead",
		"S01 / Both" + tail,
	}
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}

	for name, config := range map[string]string{
		"no path":    `{"files_section": "Files", "changelog_require_entry": true}` + "\n",
		"empty path": `{"files_section": "Files", "changelog_path": "", "changelog_require_entry": true}` + "\n",
	} {
		p, _ := specProject(t, config, spec{id: "S01", sections: [][2]string{{"Why", "no changelog entry"}}})
		if got, err := ChangelogSpecWarnings(p, ids(p)); err != nil || len(got) != 0 {
			t.Errorf("%s: %q, %v; want none", name, got, err)
		}
	}
	for name, config := range map[string]string{
		"unset": `{"files_section": "Files", "changelog_path": "CHANGELOG.md"}` + "\n",
		"false": `{"files_section": "Files", "changelog_path": "CHANGELOG.md", "changelog_require_entry": false}` + "\n",
	} {
		p, _ := specProject(t, config, spec{id: "S01", sections: [][2]string{{"Why", "no changelog entry"}}})
		got, err := ChangelogSpecWarnings(p, ids(p))
		if err != nil || !slices.Equal(got, []string{"S01 / Why" + tail}) {
			t.Errorf("%s: %q, %v; want the opt-out line", name, got, err)
		}
	}

	custom, _ := specProject(t, `{"files_section": "Files", "changelog_path": "CHANGELOG.md", "changelog_require_entry": true, "changelog_entries_dir": "notes/log"}`+"\n",
		spec{id: "S01", sections: [][2]string{{"Why", "no changelog entry"}}})
	got, err = ChangelogSpecWarnings(custom, ids(custom))
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"S01 / Why: the spec says it has no changelog entry, but changelog_path is set; this project needs " +
		"notes/log/S01.md (written by slicer changelog add S01)"}
	if !slices.Equal(got, want) {
		t.Errorf("custom directory:\n%q\nwant:\n%q", got, want)
	}
}

// TestChangelogSpecWarningsMissingStep: with changelog_path set, a live slice
// whose Implement lacks its own `changelog add` line gets one missing-step line
// after its section lines, naming its entry. A step in prose or a code block,
// in any case, counts. Done slices and a project without changelog_path get
// none.
func TestChangelogSpecWarningsMissingStep(t *testing.T) {
	const config = `{"files_section": "Files", "changelog_path": "CHANGELOG.md"}` + "\n"
	missing := "S01 / Implement: no `slicer changelog add S01` line, but changelog_path is set; this project needs " +
		"landed-changed/S01.md, so add that line with the entry text"
	cases := []struct {
		name     string
		config   string
		status   string
		sections [][2]string
		want     []string
	}{
		{"no Implement", config, "", [][2]string{{"Why", "x"}}, []string{missing}},
		{"empty Implement", config, "", [][2]string{{"Implement", " \n"}}, []string{missing}},
		{"another id only", config, "", [][2]string{{"Implement", "slicer changelog add S02 --text 'x'"}}, []string{missing}},
		{"own id outside Implement", config, "", [][2]string{{"Check", "slicer changelog add S01 --text 'x'"}, {"Implement", "do"}}, []string{missing}},
		{"entry path only", config, "", [][2]string{{"Implement", "write `landed-changed/S01.md`"}}, []string{missing}},
		{"prose, any case", config, "", [][2]string{{"Implement", "Run `slicer changelog add s01 --text 'x'`."}}, nil},
		{"code block", config, "", [][2]string{{"Implement", "```sh\nslicer changelog add S01 --stdin\n```"}}, nil},
		{"done", config, "done", [][2]string{{"Why", "x"}}, nil},
		{"no changelog_path", `{"files_section": "Files"}` + "\n", "", [][2]string{{"Why", "x"}}, nil},
	}
	for _, c := range cases {
		st, _ := specProject(t, c.config, spec{id: "S01", status: c.status, sections: c.sections})
		got, err := ChangelogSpecWarnings(st, ids(st))
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, %v; want %q", c.name, got, err, c.want)
		}
	}
}

const unittestSource = `import unittest


class A(unittest.TestCase):
    def test_alpha_one(self): pass
    def test_alpha_two(self): pass
    def test_beta(self): pass
`

// TestCheckLineCounts: a Check text line with one backticked `python -m
// unittest` command that selects tests with -k, and one count such as "runs 4
// tests" outside it, is judged against the tests the tree holds that -k
// selects plus the Failing tests names -k matches. A right count, a
// [AFTER LAND] or fenced line, a line with two spans or two counts, a command
// with a positional test, a missing path, a scan the source cannot settle, and
// done slices are not judged; a wrong line is warned about once.
func TestCheckLineCounts(t *testing.T) {
	check := "- `python -m unittest discover -s tests -t . -k alpha` runs 3 tests\n" +
		"- `python -m unittest discover -s tests -t . -k beta` ran 4 tests\n" +
		"- `python -m unittest discover -s tests -t . -k beta` ran 4 tests\n" +
		"- `python -m unittest discover -s tests -t . -k alpha -k beta` runs 1 test\n" +
		// A count is the int of its digits: 01 is right for one test; 007 and 000 are stated as 7 and 0.
		"- `python -m unittest discover -s tests -t . -k beta -v` ran 01 tests\n" +
		"- `python -m unittest discover -s tests -t . -k beta -q` ran 007 tests\n" +
		"- `python -m unittest discover -s tests -t . -k beta -f` ran 000 tests\n" +
		"- `python -m unittest discover -s tests -t . -k beta` ran 9 tests [AFTER LAND]\n" +
		"- `python -m unittest tests.test_a -k beta` runs 2 tests\n" +
		"- `python -m unittest discover -s nowhere -k beta` runs 2 tests\n" +
		"- `python -m unittest discover -s tests -t . -k beta` and `go test` run 2 tests\n" +
		"- `python -m unittest discover -s tests -t . -k beta` runs 1 test and ran 2 tests\n" +
		"- `python -m unittest discover -s tests -t . -k beta && echo` ran 3 tests\n" +
		"- run it: runs 2 tests\n" +
		"```sh\npython -m unittest discover -s tests -t . -k beta  # runs 5 tests\n```"
	st, root := specProject(t, "",
		spec{id: "S01", sections: [][2]string{
			{"Check", check},
			{"Failing tests", "- `test_alpha_new`\n- `Mod.Class.test_alpha_two`\n- `TestGo`"},
		}},
		spec{id: "S02", status: "done", sections: [][2]string{{"Check", check}}},
	)
	writeFile(t, filepath.Join(root, "tests", "__init__.py"), "")
	writeFile(t, filepath.Join(root, "tests", "test_a.py"), unittestSource)
	got, err := CheckLineCounts(st, ids(st))
	if err != nil {
		t.Fatal(err)
	}
	tail := "); fix the count or the pattern"
	want := []string{
		"S01 / Check: -k beta selects 1 tests (1 in the tree, 0 more named in Failing tests), not the 4 this line states " +
			"(in `python -m unittest discover -s tests -t . -k beta`" + tail,
		"S01 / Check: -k alpha -k beta selects 4 tests (3 in the tree, 1 more named in Failing tests), not the 1 this line states " +
			"(in `python -m unittest discover -s tests -t . -k alpha -k beta`" + tail,
		"S01 / Check: -k beta selects 1 tests (1 in the tree, 0 more named in Failing tests), not the 7 this line states " +
			"(in `python -m unittest discover -s tests -t . -k beta -q`" + tail,
		"S01 / Check: -k beta selects 1 tests (1 in the tree, 0 more named in Failing tests), not the 0 this line states " +
			"(in `python -m unittest discover -s tests -t . -k beta -f`" + tail,
	}
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}

	// A scan the source cannot settle is silent, as is a start that is not a package.
	wrong := spec{id: "S01", sections: [][2]string{{"Check", "- `python -m unittest discover -s tests -t . -k beta` ran 4 tests"}}}
	st, root = specProject(t, "", wrong)
	writeFile(t, filepath.Join(root, "tests", "test_a.py"), unittestSource)
	if got, err := CheckLineCounts(st, ids(st)); err != nil || len(got) != 0 {
		t.Errorf("start without __init__.py: %q, %v; want none", got, err)
	}
	writeFile(t, filepath.Join(root, "tests", "__init__.py"), "")
	if got, _ := CheckLineCounts(st, ids(st)); len(got) != 1 {
		t.Errorf("with __init__.py: %q; want one line", got)
	}
	writeFile(t, filepath.Join(root, "tests", "test_u.py"), "def load_tests(*a): pass\n")
	if got, err := CheckLineCounts(st, ids(st)); err != nil || len(got) != 0 {
		t.Errorf("with load_tests: %q, %v; want none", got, err)
	}
}

// TestGitignoreWarnings: the lines init writes that .slicer/.gitignore lacks
// are one warning, naming them in order and where to add them; a file that
// holds them all, or one that cannot be read, draws none.
func TestGitignoreWarnings(t *testing.T) {
	st, root := specProject(t, "", spec{id: "S01"})
	path := filepath.Join(root, store.DirName, ".gitignore")
	writeFile(t, path, "lock\nfeedback.md\n")
	want := []string{".slicer/.gitignore lacks feedback-reported.json, relay-runs.jsonl; " +
		"run `slicer setup-git --attributes` on main to add them"}
	if got := gitignoreWarnings(st); !slices.Equal(got, want) {
		t.Errorf("warnings = %q; want %q", got, want)
	}
	writeFile(t, path, "feedback.md\nfeedback-reported.json\nrelay-runs.jsonl\nlock\n")
	if got := gitignoreWarnings(st); len(got) != 0 {
		t.Errorf("complete file: %q; want none", got)
	}
	writeFile(t, path, "\xff\n")
	if got := gitignoreWarnings(st); len(got) != 0 {
		t.Errorf("unreadable file: %q; want none", got)
	}
}

// TestUntrackedSliceWarnings: an item marked as having a slice whose slice file
// git does not track is one line naming the item and the path to stage, in item
// order, and Run reports it as a warning after the .gitignore advice. A tracked
// file, a file of an item not marked as having a slice, and a project outside
// git give none.
func TestUntrackedSliceWarnings(t *testing.T) {
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "no-gitconfig"))
	body := [][2]string{{"Why", "x"}}
	// S04 comes first in the index but last by path. S03 has no slice.
	specs := []spec{{id: "S04", status: "done", sections: body}, {id: "S01", sections: body},
		{id: "S02", sections: body}, {id: "S03"}}
	// project writes the items and their slice files, S04's in the done folder
	// and a stray one for S03.
	project := func() string {
		_, root := specProject(t, "", specs...)
		slicesDir := filepath.Join(root, store.DirName, store.SlicesDirName)
		if err := os.Rename(filepath.Join(slicesDir, "S04.json"), filepath.Join(slicesDir, "done", "S04.json")); err != nil {
			t.Fatal(err)
		}
		stray := &model.Slice{ID: "S03", Title: "S03 title", Boundary: "**Not in this slice:**"}
		if err := jsonio.WriteJSON(filepath.Join(slicesDir, "S03.json"), stray.ToDict()); err != nil {
			t.Fatal(err)
		}
		return root
	}

	root := project()
	writeFile(t, filepath.Join(root, store.DirName, ".gitignore"), "lock\n")
	gitT(t, root, "init", "-q", "-b", "main")
	gitT(t, root, "add", ".slicer/index.json", ".slicer/slices/S02.json")
	gitT(t, root, "commit", "-q", "-m", "tracking")

	line := func(id, path string) string {
		return id + ": slice file " + path + " is untracked by git while the item is marked as having a slice; " +
			"git add it in the same commit as .slicer/items/" + id + ".json, or a branch that merges this commit gets the item " +
			"without its slice"
	}
	want := []string{line("S04", ".slicer/slices/done/S04.json"), line("S01", ".slicer/slices/S01.json")}
	if got := untrackedSliceWarnings(load(t, root)); !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}

	report := run(t, root)
	at := slices.IndexFunc(report.Warnings, func(w string) bool { return strings.HasPrefix(w, ".slicer/.gitignore lacks") })
	if at < 0 || at+1+len(want) > len(report.Warnings) || !slices.Equal(report.Warnings[at+1:at+1+len(want)], want) {
		t.Errorf("Run warnings:\n%q\nwant the lines right after the .gitignore advice", report.Warnings)
	}
	if slices.ContainsFunc(report.Problems, func(p string) bool { return strings.Contains(p, "untracked by git") }) {
		t.Errorf("Run problems = %q; an untracked slice file is only a warning", report.Problems)
	}

	if got := untrackedSliceWarnings(load(t, project())); len(got) != 0 {
		t.Errorf("outside git: %q; want none", got)
	}
}

// TestCheck_Run_AdviceOrder: Run reports the changelog entry problems after
// the offline ones, and orders the warnings as Python does: the .gitignore
// advice before the prompt warnings, the relay pin last.
func TestCheck_Run_AdviceOrder(t *testing.T) {
	root := resolve(t.TempDir()) // warnings name the resolved path
	dangling := item("S01", "One")
	dangling.DependsOn = []string{"S99"}
	dangling.HasSlice = true
	writeIndex(t, root, dangling)
	// An empty Implement section and a vague Check line give the later advice
	// families something to say, so the pin has to come after them.
	writeFile(t, filepath.Join(root, store.DirName, store.SlicesDirName, "S01.json"),
		`{"id": "S01", "title": "One", "lead": [], "depends_note": null, "findings_note": "", "size": "", "flags": [], `+
			`"trees_note": "", "trees_plural": false, "boundary": "**Not in this slice:**", `+
			`"sections": [{"heading": "Implement", "body": ""}, {"heading": "Check", "body": "it works"}], "notes": []}`+"\n")
	writeFile(t, filepath.Join(root, store.DirName, store.ConfigName), `{"changelog_path": "CHANGELOG.md", "relay_contract": 12}`+"\n")
	writeFile(t, filepath.Join(root, store.DirName, ".gitignore"), "lock\n")
	writeFile(t, filepath.Join(root, store.DirName, store.PromptsDirName, "typo.md"), "x")
	writeFile(t, filepath.Join(root, "landed-changed", "S99.md"), "text\n")
	report := run(t, root)
	if len(report.Problems) != 2 || report.Problems[0] != "S01: depends on unknown id S99" ||
		report.Problems[1] != "landed-changed/S99.md: names no item; an entry file is named for its item id, or `entry-NNN` when `slicer changelog import` made it" {
		t.Errorf("problems = %q; want the dependency, then the entry", report.Problems)
	}
	at := func(prefix string) int {
		for n, w := range report.Warnings {
			if len(w) >= len(prefix) && w[:len(prefix)] == prefix {
				return n
			}
		}
		t.Errorf("warnings %q lack one starting %q", report.Warnings, prefix)
		return -1
	}
	git, prompt, pin := at(".slicer/.gitignore lacks"), at(filepath.Join(root, store.DirName, store.PromptsDirName, "typo.md")), at("this project pins relay v12")
	if len(report.Warnings) < 5 {
		t.Errorf("warnings = %q; want the gitignore, prompt and pin lines and the slice's two", report.Warnings)
	}
	if !(git < prompt && prompt < pin && pin == len(report.Warnings)-1) {
		t.Errorf("order: gitignore %d, prompt %d, pin %d of %d; want them in that order with the pin last", git, prompt, pin, len(report.Warnings))
	}
}
