package check

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// TestFenceLines: each line comes back with its kind; a fence closes on a
// later line of at least as many of the same character and nothing else, and
// an unclosed fence runs to the end.
func TestFenceLines(t *testing.T) {
	body := "text\n```sh\ngo test\n  ~~~\n````\nafter\n~~~~\nopen\n```\n~~~\n~~~~ x\n~~~~~\nback\n~~~~\nstill code"
	got := FenceLines(body)
	want := []Line{
		{"text", "text"}, {"```sh", "fence"}, {"go test", "code"}, {"  ~~~", "code"}, {"````", "fence"},
		{"after", "text"}, {"~~~~", "fence"}, {"open", "code"}, {"```", "code"}, {"~~~", "code"},
		{"~~~~ x", "code"}, {"~~~~~", "fence"}, {"back", "text"}, {"~~~~", "fence"}, {"still code", "code"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("FenceLines = %q\nwant %q", got, want)
	}
}

// TestShellCommands: commands are cut at control operators even when glued to
// a word; redirections stay words; unbalanced quotes are an error.
func TestShellCommands(t *testing.T) {
	for _, c := range []struct {
		in   string
		want [][]string
	}{
		{"go test ./... && echo ok", [][]string{{"go", "test", "./..."}, {"echo", "ok"}}},
		{"a --lean&&echo; b | c ;; d", [][]string{{"a", "--lean"}, {"echo"}, {"b"}, {"c"}, {"d"}}},
		{"cmd > out.txt 2>&1", [][]string{{"cmd", ">", "out.txt", "2", ">&", "1"}}},
		{`grep 'a b' "c d" e\ f`, [][]string{{"grep", "a b", "c d", "e f"}}},
		{"x '' y", [][]string{{"x", "", "y"}}},
		{"a # not a comment", [][]string{{"a", "#", "not", "a", "comment"}}},
		{"   ", nil},
	} {
		got, err := ShellCommands(c.in)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("ShellCommands(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	for _, bad := range []string{"echo 'open", `echo "open`, `echo trailing\`} {
		if _, err := ShellCommands(bad); err == nil {
			t.Errorf("ShellCommands(%q) = nil error; want one", bad)
		}
	}
}

// specProject writes a project with the config, one item per id in order with
// a slice file holding the sections, and returns the loaded state.
func specProject(t *testing.T, config string, specs ...spec) (*store.State, string) {
	t.Helper()
	root := t.TempDir()
	var items []model.Item
	for _, s := range specs {
		it := item(s.id, s.id+" title")
		if s.status != "" {
			it.Status = s.status
		}
		it.HasSlice = s.sections != nil
		it.DependsOn = s.deps
		if s.size != "" {
			it.Size = jsonio.String(s.size)
		}
		if s.effort != 0 {
			effort := s.effort
			it.Effort = &effort
		}
		if s.ready {
			it.Readiness = &model.Readiness{By: "tester", At: "2026-01-02T03:04:05Z", Digest: model.SpecDigest(specSlice(s))}
		}
		it = noted(it, s.notes...)
		items = append(items, it)
	}
	writeIndex(t, root, items...)
	if config != "" {
		writeFile(t, filepath.Join(root, store.DirName, store.ConfigName), config)
	}
	for _, s := range specs {
		if s.sections == nil {
			continue
		}
		if err := jsonio.WriteJSON(filepath.Join(root, store.DirName, store.SlicesDirName, s.id+".json"), specSlice(s).ToDict()); err != nil {
			t.Fatal(err)
		}
	}
	return load(t, root), root
}

type spec struct {
	id, status string
	sections   [][2]string
	deps       []string
	notes      []string // note texts, ids n1, n2, ...
	size       string   // "" leaves the size unset
	effort     int      // 0 leaves the effort unset
	ready      bool     // marks the item ready against its slice's digest
	boundary   string   // "" keeps the bare Not in this slice heading
}

// specSlice is the slice file's content for s.
func specSlice(s spec) *model.Slice {
	sl := &model.Slice{ID: s.id, Title: s.id + " title", Boundary: "**Not in this slice:**"}
	if s.boundary != "" {
		sl.Boundary = s.boundary
	}
	for _, kv := range s.sections {
		sl.Sections = append(sl.Sections, model.Section{Heading: kv[0], Body: kv[1]})
	}
	return sl
}

func ids(st *store.State) []string {
	var out []string
	for _, it := range st.Index.Items {
		out = append(out, it.ID)
	}
	return out
}

const filesConfig = `{"files_section": "Files"}` + "\n"

// TestPlainBashLineIsCommand: plain bash -c list lines are commands.
func TestPlainBashLineIsCommand(t *testing.T) {
	for _, c := range []struct {
		body string
		want []string
	}{
		{"- Acceptance: prose\n\n- bash -c 'go test ./...'\n- bash -c 'go vet ./...'", []string{"bash -c 'go test ./...'", "bash -c 'go vet ./...'"}},
		{`1. bash -c "go test ./x"`, []string{`bash -c "go test ./x"`}},
		{"- bash -c 'echo `one` and `two`'", []string{"bash -c 'echo `one` and `two`'"}},
		{"- bash -c 'go test' [AFTER LAND]", nil},
		{"- Acceptance: - bash -c 'go test'\n- bash -c 'go vet'", nil},
		{"- bash -c 'go test' extra prose", nil},
		{"- run bash -c 'go test' now", nil},
	} {
		if got := CommandsNow(c.body); !slices.Equal(got, c.want) {
			t.Errorf("CommandsNow(%q) = %q, want %q", c.body, got, c.want)
		}
	}
}

// TestVagueAcceptance: a Check with no backticked command, HUMAN CHECK or
// fenced code line, and a Failing tests with no backticked name, are
// advisory; an empty or missing section, and done slices, are not judged.
func TestVagueAcceptance(t *testing.T) {
	st, _ := specProject(t, "",
		spec{id: "S01", sections: [][2]string{{"Check", "it works"}, {"Failing tests", "some tests"}}},
		spec{id: "S02", sections: [][2]string{{"Check", "run `go test ./...`"}, {"Failing tests", "- `TestX`"}}},
		spec{id: "S03", sections: [][2]string{{"Check", "[HUMAN CHECK] look at it"}}},
		spec{id: "S04", sections: [][2]string{{"Check", "```\n\n```"}}},
		spec{id: "S05", sections: [][2]string{{"Check", "```sh\ngo vet\n```"}}},
		spec{id: "S06", sections: [][2]string{{"Check", "   "}}},
		spec{id: "S07", status: "done", sections: [][2]string{{"Check", "nothing"}}},
		spec{id: "S08"},
		spec{id: "S09", sections: [][2]string{{"Check", "- Acceptance: prose\n\n- bash -c 'go test ./...'"}}},
		spec{id: "S10", sections: [][2]string{{"Check", "- Acceptance: prose\n- bash -c 'go test ./...'"}}},
		spec{id: "S11", sections: [][2]string{{"Check", "- bash -c 'go test ./...' [AFTER LAND]"}}},
	)
	got, err := VagueAcceptanceWarnings(st)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"S01 / Check: no command or [HUMAN CHECK] line; say how to tell the slice is done",
		"S01 / Failing tests: no backticked test name",
		"S04 / Check: no command or [HUMAN CHECK] line; say how to tell the slice is done",
		"S10 / Check: no command or [HUMAN CHECK] line; say how to tell the slice is done",
	}
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}
}

// TestCheckLineTargets: a project path argument that does not exist, a go test
// -run name no declared test matches and a literal -k name no file holds are
// advisory; a path the Files section names, a name Failing tests holds, flags,
// URLs, globs, redirects, absolute paths, [AFTER LAND] lines and patterns are
// not.
func TestCheckLineTargets(t *testing.T) {
	st, root := specProject(t, filesConfig,
		spec{id: "S01", sections: [][2]string{
			{"Files", "- `internal/new/new.go`\n- `internal/gen/`"},
			{"Failing tests", "- `TestNamed`"},
			{"Check", "- `go test ./internal/missing/ -run TestGhost`\n" +
				"- `cat ./internal/gen/out.go`\n" +
				"- `go test ./internal/new/ ./internal/there/ -run TestNamed`\n" +
				"- `go test ./... -run 'Test A'` and `go test -run TestPresent ./internal/there/`\n" +
				"- `go test ./... -run 'TestMis*Name'` and `python -m unittest -k mis*name`\n" +
				"- `cat ./nope.txt` [AFTER LAND]\n" +
				"- `go build -o bin/slicer ./... && curl http://x/y.go --out /tmp/z $HOME/a.go`\n" +
				"```sh\ngo test ./fenced/gone/\n```"}}},
		spec{id: "S02", status: "done", sections: [][2]string{{"Check", "`ls ./gone/`"}}},
	)
	writeFile(t, filepath.Join(root, "internal", "there", "there_test.go"), "package there\n\nfunc TestPresent() {}\n")
	st, err := store.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	got, err := CheckLineTargets(st, ids(st))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"S01 / Check: ./internal/missing/ does not exist in the tree (in `go test ./internal/missing/ -run TestGhost`); " +
			"fix the path, or name it in Files if the slice creates it",
		"S01 / Check: no test function in a _test.go file matches TestGhost for -run (in `go test ./internal/missing/ -run TestGhost`); " +
			"a runner that matches no test exits 0, so fix the name or name the test in Failing tests",
		"S01 / Check: ./fenced/gone/ does not exist in the tree (in `go test ./fenced/gone/`); " +
			"fix the path, or name it in Files if the slice creates it",
	}
	// The lines come in item order, then command and word order; a name the
	// tree holds is dropped once the tree has been walked.
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}
}

// TestCheckLineTargetsGitignored: a missing Check path the root .gitignore
// ignores, its -flag=PATH value included, is a setup gap and names the gap; a
// missing path it does not ignore keeps the fix-the-path line; once the ignored
// directory exists, its paths get no line.
func TestCheckLineTargetsGitignored(t *testing.T) {
	st, root := specProject(t, "",
		spec{id: "S01", sections: [][2]string{
			{"Check", "- `go test -coverprofile=.cache/before.out ./...`\n" +
				"- `cat .cache/after.out`\n" +
				"- `ls .cache/`\n" +
				"- `cat ./nope/x`\n" +
				"- `ls web/dist/`\n" +
				"- `cat web/typo.out`\n" +
				"- `ls .cache/sub/`"}}},
	)
	writeFile(t, filepath.Join(root, ".gitignore"), ".cache/\ndist/\n*.out\n")
	if err := os.MkdirAll(filepath.Join(root, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	got, err := CheckLineTargets(st, ids(st))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"S01 / Check: .cache/before.out is ignored by the root .gitignore and does not exist yet " +
			"(in `go test -coverprofile=.cache/before.out ./...`); this is a setup gap, so create the directory before the command runs",
		"S01 / Check: .cache/after.out is ignored by the root .gitignore and does not exist yet " +
			"(in `cat .cache/after.out`); this is a setup gap, so create the directory before the command runs",
		"S01 / Check: .cache/ is ignored by the root .gitignore and does not exist yet " +
			"(in `ls .cache/`); this is a setup gap, so create the directory before the command runs",
		"S01 / Check: ./nope/x does not exist in the tree (in `cat ./nope/x`); fix the path",
		"S01 / Check: web/dist/ is ignored by the root .gitignore and does not exist yet " +
			"(in `ls web/dist/`); this is a setup gap, so create the directory before the command runs",
		"S01 / Check: web/typo.out is ignored by the root .gitignore and does not exist yet " +
			"(in `cat web/typo.out`); this is a setup gap, so create the directory before the command runs",
		"S01 / Check: .cache/sub/ is ignored by the root .gitignore and does not exist yet " +
			"(in `ls .cache/sub/`); this is a setup gap, so create the directory before the command runs",
	}
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}
	if err := os.MkdirAll(filepath.Join(root, ".cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err = CheckLineTargets(st, ids(st))
	if err != nil {
		t.Fatal(err)
	}
	want = want[3:] // once .cache/ exists, only the web/ lines and ./nope/x are left
	if !slices.Equal(got, want) {
		t.Errorf("warnings with .cache/ present:\n%q\nwant:\n%q", got, want)
	}
}

// TestCheckLineTargetsGitignoredAllowlist: a root .gitignore that ignores
// everything but a !/web line (negations are not read) matches the existing web
// directory only through /*, which is not a directory pattern, so a missing
// path under it still gets the setup-gap line.
func TestCheckLineTargetsGitignoredAllowlist(t *testing.T) {
	st, root := specProject(t, "",
		spec{id: "S01", sections: [][2]string{
			{"Check", "- `cat web/typo.go`"}}},
	)
	writeFile(t, filepath.Join(root, ".gitignore"), "/*\n!/web\n")
	if err := os.MkdirAll(filepath.Join(root, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	got, err := CheckLineTargets(st, ids(st))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"S01 / Check: web/typo.go is ignored by the root .gitignore and does not exist yet " +
			"(in `cat web/typo.go`); this is a setup gap, so create the directory before the command runs",
	}
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}
}

// TestCheckLineTargetsGitignoredTopLevel: a missing top-level directory that
// the root .gitignore ignores gets the setup-gap line, even though the root
// above it exists.
func TestCheckLineTargetsGitignoredTopLevel(t *testing.T) {
	st, root := specProject(t, "",
		spec{id: "S01", sections: [][2]string{
			{"Check", "- `ls nothere/`\n" +
				"- `cat ./nothere.txt`"}}},
	)
	writeFile(t, filepath.Join(root, ".gitignore"), "*\n*/\n")
	st, err := store.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	got, err := CheckLineTargets(st, ids(st))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"S01 / Check: nothere/ is ignored by the root .gitignore and does not exist yet " +
			"(in `ls nothere/`); this is a setup gap, so create the directory before the command runs",
		"S01 / Check: ./nothere.txt is ignored by the root .gitignore and does not exist yet " +
			"(in `cat ./nothere.txt`); this is a setup gap, so create the directory before the command runs",
	}
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}
}

// TestCheckLineTargetsGoRun: a go test -run name is judged against the test,
// fuzz and example functions the _test.go files declare, so a name only a
// text file mentions is advisory; a substring of a declared name, a name
// Failing tests holds, a -bench run and a -k filter are not.
func TestCheckLineTargetsGoRun(t *testing.T) {
	st, root := specProject(t, "",
		spec{id: "S01", sections: [][2]string{
			{"Failing tests", "- `TestNamedOnly`"},
			{"Check", "- `go -C . test -run PySrc`\n" +
				"- `go test ./internal/harness/ -run TestPySrc`\n" +
				"- `go test ./internal/harness/ -run 'TestGone|TestHarness_PySrc'`\n" +
				"- `go test ./internal/harness/ -run ExampleThing`\n" +
				"- `go test ./internal/harness/ -run FuzzParse`\n" +
				"- `go test ./internal/harness/ -run TestNamedOnly`\n" +
				"- `go test ./internal/harness/ -bench . -run XXX`\n" +
				"- `go test ./internal/harness/ -k test_held`\n" +
				"- `python -m unittest -k test_held`"}}},
	)
	writeFile(t, filepath.Join(root, "internal", "harness", "harness_test.go"),
		"package harness\n\nfunc TestHarness_PySrc() {}\n\nfunc ExampleThing() {}\n\nfunc FuzzParse() {}\n")
	writeFile(t, filepath.Join(root, "notes.md"), "TestPySrc TestGone XXX test_held\n")
	st, err := store.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	got, err := CheckLineTargets(st, ids(st))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"S01 / Check: no test function in a _test.go file matches TestPySrc for -run (in `go test ./internal/harness/ -run TestPySrc`); " +
			"a runner that matches no test exits 0, so fix the name or name the test in Failing tests",
		"S01 / Check: no test function in a _test.go file matches TestGone for -run (in `go test ./internal/harness/ -run 'TestGone|TestHarness_PySrc'`); " +
			"a runner that matches no test exits 0, so fix the name or name the test in Failing tests",
	}
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}
}

// TestGoTestRun: a go test run is read past NAME=value words and -C DIR pairs;
// a -bench or -bench=... word makes it not one, and so does any other command.
func TestGoTestRun(t *testing.T) {
	for _, c := range []struct {
		words []string
		want  bool
	}{
		{[]string{"go", "test", "-run", "X"}, true},
		{[]string{"A=1", "go", "-C", "dir", "test", "-run", "X"}, true},
		{[]string{"go", "test", "-bench", ".", "-run", "X"}, false},
		{[]string{"go", "test", "-bench=.", "-run", "X"}, false},
		{[]string{"git", "-C", "dir", "test", "-run", "X"}, false},
	} {
		if got := goTestRun(c.words); got != c.want {
			t.Errorf("goTestRun(%q) = %v; want %v", c.words, got, c.want)
		}
	}
}

// TestDeclaredTests: only the Test, Fuzz and Example functions of _test.go
// files count, methods included; a file that does not parse declares none.
func TestDeclaredTests(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a_test.go"), "package a\n\nfunc TestA() {}\n\nfunc Helper() {}\n\nfunc FuzzF(f *testing.F) {}\n\nfunc (T) ExampleM() {}\n")
	writeFile(t, filepath.Join(root, "b.go"), "package a\n\nfunc TestB() {}\n")
	writeFile(t, filepath.Join(root, "c_test.go"), "package c\n\nfunc TestBroken( {\n")
	want := []string{"TestA", "FuzzF", "ExampleM"}
	if got := declaredTests(root); !slices.Equal(got, want) {
		t.Errorf("declaredTests = %q; want %q", got, want)
	}
}

// TestTestNamePieces: a leading ^, a trailing $, a leading or trailing * and a
// /subtest suffix are dropped; an inner * or a non-identifier piece makes the
// whole value a pattern, which is not judged.
func TestTestNamePieces(t *testing.T) {
	for _, c := range []struct {
		in   string
		want []string
	}{
		{"TestA", []string{"TestA"}},
		{"^TestA$", []string{"TestA"}},
		{"TestA*", []string{"TestA"}},
		{"*TestA", []string{"TestA"}},
		{"TestA|TestB", []string{"TestA", "TestB"}},
		{"TestA/sub", []string{"TestA"}},
		{"TestA*B", nil},
		{"A*B|C", nil},
		{"TestA*B|TestC", nil},
		{"Test A", nil},
	} {
		if got := testNamePieces(c.in); !slices.Equal(got, c.want) {
			t.Errorf("testNamePieces(%q) = %q; want %q", c.in, got, c.want)
		}
	}
}

// TestCheckLineCommands: a backticked span or code line whose first word is
// shaped like a key, flag or file name and is not on PATH is advisory; real
// commands, builtins, words with a slash and comment lines are not.
func TestCheckLineCommands(t *testing.T) {
	st, _ := specProject(t, "",
		spec{id: "S01", sections: [][2]string{{"Check", "- `RELEASE_KEY` and `--flag` and `notes.md` and `go vet`\n" +
			"- `FOO=1 BAR_BAZ ok` [AFTER LAND] `./run.sh` `cd x && TARGET_X`\n" +
			"```sh\n# a comment\nSOME_KEY arg\n```"}}},
		spec{id: "S02", status: "done", sections: [][2]string{{"Check", "`BAD_KEY`"}}},
	)
	got, err := CheckLineCommands(st, ids(st))
	if err != nil {
		t.Fatal(err)
	}
	line := func(word, command string) string {
		return "S01 / Check: " + word + " is not a command (in `" + command + "`); each backticked span and code line " +
			"in Check is run as a command, so write keys, flags and file names in plain words"
	}
	want := []string{
		line("notes.md", "notes.md"),
		line("BAR_BAZ", "FOO=1 BAR_BAZ ok"),
		line("TARGET_X", "cd x && TARGET_X"),
		line("SOME_KEY", "SOME_KEY arg"),
	}
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}
}

// TestCheckLineCommandsSkipsQuotedSpans (adj 16): a backticked span that is the
// [HUMAN CHECK] tag, a lone all-caps name with an underscore, or starts with a
// dash raises no line, even on a line that starts with [HUMAN CHECK]; a
// [HUMAN CHECK] line still judges its other spans. A fenced code line is judged
// as before, even when it repeats the text of a span that is not judged.
func TestCheckLineCommandsSkipsQuotedSpans(t *testing.T) {
	st, _ := specProject(t, "",
		spec{id: "S01", sections: [][2]string{{"Check", "- [HUMAN CHECK] `[HUMAN CHECK]` `AINAL_LOCAL_MODEL_URL` `-I -B` `--oops`\n" +
			"- [HUMAN CHECK] `profile.py`\n" +
			"```sh\n--oops\nLONE_KEY\n```"}}},
	)
	got, err := CheckLineCommands(st, ids(st))
	if err != nil {
		t.Fatal(err)
	}
	line := func(word, command string) string {
		return "S01 / Check: " + word + " is not a command (in `" + command + "`); each backticked span and code line " +
			"in Check is run as a command, so write keys, flags and file names in plain words"
	}
	want := []string{
		line("profile.py", "profile.py"),
		line("--oops", "--oops"),
		line("LONE_KEY", "LONE_KEY"),
	}
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}
}

// TestCheckLineCommandsSkipsAcceptance: the spans of an Acceptance block (the
// label line and the non-blank lines after it, with or without a list marker,
// with or without "criteria") are prose and raise no line; command entries
// after the blank line still do.
func TestCheckLineCommandsSkipsAcceptance(t *testing.T) {
	st, _ := specProject(t, "",
		spec{id: "S01", sections: [][2]string{{"Check", "- Acceptance: the `Commands:` word and `--flag` read as prose\n" +
			"  and `CONT_KEY` on a continuation line\n\n" +
			"- `go vet` and `bad_key`"}}},
		spec{id: "S02", sections: [][2]string{{"Check", "Acceptance: the `Commands:` word\n\n`go vet`"}}},
		spec{id: "S03", sections: [][2]string{{"Check", "1. ACCEPTANCE criteria: the `Commands:` word\n\n`go vet`"}}},
		spec{id: "S04", sections: [][2]string{{"Check", "  * Acceptance criteria: the `Commands:` word\n\n`go vet`"}}},
	)
	got, err := CheckLineCommands(st, ids(st))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"S01 / Check: bad_key is not a command (in `bad_key`); each backticked span and code line " +
		"in Check is run as a command, so write keys, flags and file names in plain words"}
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}
}

// TestCheckLineCommandsAcceptanceEndsAtBlank: a key on the line after the
// blank line that closes the block is still judged, and a line that only
// mentions acceptance mid-sentence does not start a block.
func TestCheckLineCommandsAcceptanceEndsAtBlank(t *testing.T) {
	st, _ := specProject(t, "",
		spec{id: "S01", sections: [][2]string{{"Check", "- Acceptance: it is `Fine_Word`\n\n- `after_blank`"}}},
		spec{id: "S02", sections: [][2]string{{"Check", "- the acceptance line says `mid_key`"}}},
	)
	got, err := CheckLineCommands(st, ids(st))
	if err != nil {
		t.Fatal(err)
	}
	line := func(id, word string) string {
		return id + " / Check: " + word + " is not a command (in `" + word + "`); each backticked span and code line " +
			"in Check is run as a command, so write keys, flags and file names in plain words"
	}
	want := []string{line("S01", "after_blank"), line("S02", "mid_key")}
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}
}

// TestCheckLineMultiCommand: a text line of a live slice's Check that holds two
// or more backticked spans is advisory once, naming the spans in order. A line
// with one span, a fenced line, a line of an Acceptance block, a done slice and
// a repeat of a line already reported raise nothing.
func TestCheckLineMultiCommand(t *testing.T) {
	st, _ := specProject(t, "",
		spec{id: "S01", sections: [][2]string{{"Check", "- `go test ./a` and `go vet ./a`"}}},
		spec{id: "S02", sections: [][2]string{{"Check", "- `go test ./b`"}}},
		spec{id: "S03", sections: [][2]string{{"Check", "```sh\n`go test ./c` and `go vet ./c`\n```"}}},
		spec{id: "S04", sections: [][2]string{{"Check", "- Acceptance: `go test ./d` and `go vet ./d`"}}},
		spec{id: "S05", status: "done", sections: [][2]string{{"Check", "- `go test ./e` and `go vet ./e`"}}},
		spec{id: "S06", sections: [][2]string{{"Check", "- `go test ./f` and `go vet ./f`\n- `go test ./f` and `go vet ./f`"}}},
		spec{id: "S07", sections: [][2]string{{"Check", "- bash -c 'echo `one` and `two`'"}}},
	)
	got, err := CheckLineMultiCommand(st, ids(st))
	if err != nil {
		t.Fatal(err)
	}
	line := func(id, spans string) string {
		return id + " / Check: a line holds 2 backticked commands (" + spans + "); a runner such as ork runs only the first, " +
			"so give each command its own line"
	}
	want := []string{
		line("S01", "`go test ./a`, `go vet ./a`"),
		line("S06", "`go test ./f`, `go vet ./f`"),
	}
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}
}

// TestCheckReportsMultiCommandWarning (S128 step 2): Run lists the line among
// the warnings.
func TestCheckReportsMultiCommandWarning(t *testing.T) {
	st, _ := specProject(t, "",
		spec{id: "S01", sections: [][2]string{{"Check", "- `go build` and `go vet`"}}},
	)
	report, _, _, err := Run(st)
	if err != nil {
		t.Fatal(err)
	}
	line := "S01 / Check: a line holds 2 backticked commands (`go build`, `go vet`); a runner such as ork runs only the first, " +
		"so give each command its own line"
	if !slices.Contains(report.Warnings, line) {
		t.Errorf("warnings %q lack %q", report.Warnings, line)
	}
}

// TestCheckLineMainBase (S102): a git diff of a Check command against a main
// branch name (alone or as the left side of a two-dot range) is advisory, in
// command order; a three-dot range, git log and a done item are not.
func TestCheckLineMainBase(t *testing.T) {
	st, _ := specProject(t, "",
		spec{id: "S01", sections: [][2]string{{"Check", "- `git diff main -- docs`\n" +
			"- `git -C DIR diff --stat origin/main..HEAD`\n" +
			"- `git diff main...HEAD`\n" +
			"- `git log main..HEAD`"}}},
		spec{id: "S02", status: "done", sections: [][2]string{{"Check", "`git diff main`"}}},
	)
	got, err := CheckLineMainBase(st, ids(st))
	if err != nil {
		t.Fatal(err)
	}
	line := func(command, name string) string {
		return "S01 / Check: `" + command + "` diffs against " + name + " by name, so commits " + name +
			" gains after the branch point show up; diff against the merge base instead (" + name + "...HEAD)"
	}
	want := []string{
		line("git diff main -- docs", "main"),
		line("git -C DIR diff --stat origin/main..HEAD", "origin/main"),
	}
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}
}

// TestCheckLineMainBasePathspec (S102): a main name after -- is a path, not a
// base; a leading assignment is skipped; a command that is not git diff, or a
// name that only contains a main name, is not flagged.
func TestCheckLineMainBasePathspec(t *testing.T) {
	st, _ := specProject(t, "",
		spec{id: "S01", sections: [][2]string{{"Check", "- `git diff HEAD -- main`\n" +
			"- `GIT_PAGER=cat git diff master..HEAD`\n" +
			"- `echo git diff main`\n" +
			"- `git diff mainline..HEAD`"}}},
	)
	got, err := CheckLineMainBase(st, ids(st))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"S01 / Check: `GIT_PAGER=cat git diff master..HEAD` diffs against master by name, so commits master" +
		" gains after the branch point show up; diff against the merge base instead (master...HEAD)"}
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}
}

// TestCheckLineTargetsSkipsAcceptance: a missing path in an Acceptance block
// is prose and raises no line; the same path in a later entry still does.
func TestCheckLineTargetsSkipsAcceptance(t *testing.T) {
	st, _ := specProject(t, filesConfig,
		spec{id: "S01", sections: [][2]string{{"Check", "- Acceptance: nothing under `./missing/` changes\n\n- `ls ./missing/`"}}},
	)
	got, err := CheckLineTargets(st, ids(st))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"S01 / Check: ./missing/ does not exist in the tree (in `ls ./missing/`); " +
		"fix the path, or name it in Files if the slice creates it"}
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}
}

// TestUnspecifiedWarnings: one line per open or started slice with empty
// required sections, naming them; a placeholder Failing tests is the vague
// line's business; done slices and rows with no slice are not judged.
func TestUnspecifiedWarnings(t *testing.T) {
	st, _ := specProject(t, "",
		spec{id: "S01", sections: [][2]string{{"Implement", ""}, {"Check", "`go vet`"}}},
		spec{id: "S02", status: "started", sections: [][2]string{{"Implement", " "}, {"Check", ""}}},
		spec{id: "S03", status: "done", sections: [][2]string{{"Implement", ""}}},
		spec{id: "S04"},
		spec{id: "S05", sections: [][2]string{{"Implement", "do"}, {"Check", "`go vet`"}}},
	)
	got, err := UnspecifiedWarnings(st)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"S01 / Implement: empty; next skips it as unspecified until filled with slicer edit S01 --section NAME",
		"S02 / Implement, Check: empty; next skips it as unspecified until filled with slicer edit S02 --section NAME",
	}
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}
}

// TestReadyUnsizedWarnings: a live ready item with no size or no effort gets
// one line naming the missing fields and the set command; a ready item with
// both, an unready item with neither, and a done ready item get none.
func TestReadyUnsizedWarnings(t *testing.T) {
	st, _ := specProject(t, "",
		spec{id: "S01", ready: true, sections: [][2]string{{"Implement", "do"}}},
		spec{id: "S02", ready: true, size: "M", sections: [][2]string{{"Implement", "do"}}},
		spec{id: "S03", ready: true, size: "S", effort: 2, sections: [][2]string{{"Implement", "do"}}},
		spec{id: "S04", sections: [][2]string{{"Implement", "do"}}},
		spec{id: "S05", status: "done", ready: true, sections: [][2]string{{"Implement", "do"}}},
	)
	got, err := ReadyUnsizedWarnings(st)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"S01 / ready but has no size, effort; set them with slicer set S01 --size SIZE --effort 1-3",
		"S02 / ready but has no effort; set them with slicer set S02 --effort 1-3",
	}
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}
}

// TestCheckReportsReadyUnsizedWarning: Run lists the line among the warnings.
func TestCheckReportsReadyUnsizedWarning(t *testing.T) {
	st, _ := specProject(t, "",
		spec{id: "S01", ready: true, sections: [][2]string{{"Implement", "do"}}})
	report, _, _, err := Run(st)
	if err != nil {
		t.Fatal(err)
	}
	line := "S01 / ready but has no size, effort; set them with slicer set S01 --size SIZE --effort 1-3"
	if !slices.Contains(report.Warnings, line) {
		t.Errorf("warnings %q lack %q", report.Warnings, line)
	}
}

// TestFilesAnchorWarnings: a Files span whose anchor is not :N or :N-M drops
// its path from the item's paths, which the line says; good anchors, done
// slices and a project with no files_section are not judged.
func TestFilesAnchorWarnings(t *testing.T) {
	st, _ := specProject(t, filesConfig,
		spec{id: "S01", sections: [][2]string{{"Files", "- `a/b.go:1-2,5-9`\n- `a/c.go:12` and `a/d.go:3-4`\n- `a/e.go:12:30`"}}},
		spec{id: "S02", status: "done", sections: [][2]string{{"Files", "`a/b.go:1,2`"}}},
		spec{id: "S03", sections: [][2]string{{"Files", "  "}}},
	)
	got, err := FilesAnchorWarnings(st)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"S01 / Files: a/b.go:1-2,5-9 has an anchor that is not :N or :N-M, so a/b.go is not in the item's paths; cite one range per span, such as a/b.go:N-M",
		"S01 / Files: a/e.go:12:30 has an anchor that is not :N or :N-M, so a/e.go is not in the item's paths; cite one range per span, such as a/e.go:N-M",
	}
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}
	plain, _ := specProject(t, "", spec{id: "S01", sections: [][2]string{{"Files", "`a/b.go:1,2`"}}})
	if got, _ := FilesAnchorWarnings(plain); len(got) != 0 {
		t.Errorf("without files_section: %q; want none", got)
	}
}

// TestFilesDirWarnings: a Files directory path that is not in the tree gets
// one line; an existing directory gets none.
func TestFilesDirWarnings(t *testing.T) {
	st, root := specProject(t, filesConfig,
		spec{id: "S01", sections: [][2]string{{"Files", "- `internal/gone/`\n- `internal/here/`"}}},
	)
	if err := os.MkdirAll(filepath.Join(root, "internal", "here"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := FilesDirWarnings(st)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"S01 / Files: internal/gone/ does not exist in the tree; fix the path, or mark the line (new) if the slice creates it"}
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}
}

// TestFilesDirWarningsExempt: a (new) line, a directory with another Files
// path below it, a file path, a done slice, an empty section and a project
// with no files_section draw no line; a ./ span is judged in its PathToken form.
func TestFilesDirWarningsExempt(t *testing.T) {
	st, root := specProject(t, filesConfig,
		spec{id: "S01", sections: [][2]string{{"Files", "- `a/made/` (new)"}}},
		spec{id: "S02", sections: [][2]string{{"Files", "- `a/new/`\n- `a/new/x.go`"}}},
		spec{id: "S03", sections: [][2]string{{"Files", "- `a/b.go`"}}},
		spec{id: "S04", status: "done", sections: [][2]string{{"Files", "- `a/old/`"}}},
		spec{id: "S05", sections: [][2]string{{"Files", "  "}}},
		spec{id: "S06", sections: [][2]string{{"Files", "- `./a/there/`"}}},
		spec{id: "S07", sections: [][2]string{{"Files", "- `./a/missing/`"}}},
		spec{id: "S08"},
	)
	if err := os.MkdirAll(filepath.Join(root, "a", "there"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := FilesDirWarnings(st)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"S07 / Files: a/missing/ does not exist in the tree; fix the path, or mark the line (new) if the slice creates it"}
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}
	plain, _ := specProject(t, "", spec{id: "S01", sections: [][2]string{{"Files", "- `a/gone/`"}}})
	if got, err := FilesDirWarnings(plain); err != nil || len(got) != 0 {
		t.Errorf("without files_section: %q, %v; want none", got, err)
	}
}

// TestCheckReportsFilesDirWarning: Run lists the line among the warnings.
func TestCheckReportsFilesDirWarning(t *testing.T) {
	st, _ := specProject(t, filesConfig,
		spec{id: "S01", sections: [][2]string{{"Files", "- `internal/gone/`"}}},
	)
	report, _, _, err := Run(st)
	if err != nil {
		t.Fatal(err)
	}
	line := "S01 / Files: internal/gone/ does not exist in the tree; fix the path, or mark the line (new) if the slice creates it"
	if !slices.Contains(report.Warnings, line) {
		t.Errorf("warnings %q lack %q", report.Warnings, line)
	}
}

// TestCheckReportsMainBaseWarning (S102 step 2): Run lists the line among the
// warnings.
func TestCheckReportsMainBaseWarning(t *testing.T) {
	st, _ := specProject(t, "",
		spec{id: "S01", sections: [][2]string{{"Check", "- `git diff main`"}}},
	)
	report, _, _, err := Run(st)
	if err != nil {
		t.Fatal(err)
	}
	line := "S01 / Check: `git diff main` diffs against main by name, so commits main gains after the branch point show up; " +
		"diff against the merge base instead (main...HEAD)"
	if !slices.Contains(report.Warnings, line) {
		t.Errorf("warnings %q lack %q", report.Warnings, line)
	}
}

const vcsTestFile = "func TestVcs_NotARepo_NotCached(t *testing.T) {}\nfunc TestVcs_Other(t *testing.T) {}\n" +
	"func TestVcs_Longer(t *testing.T) {}\n// TestVcs_Mentioned\n"

// TestFailingTestFileWarnings: a review-status slice whose Failing tests names
// a Go test that no listed _test.go file defines gets one line per missing
// name, in name order, with the listed test files in Files order.
func TestFailingTestFileWarnings(t *testing.T) {
	st, root := specProject(t, filesConfig,
		spec{id: "S01", status: "review", sections: [][2]string{
			{"Files", "- `internal/vcs/vcs.go`\n- `internal/vcs/vcs_test.go:140-150`\n- `internal/vcs/more_test.go`"},
			{"Failing tests", "- `TestVcs_NotARepo_Cached`: not cached\n- `TestVcs_Other`: defined\n- `TestVcs_Gone`: missing too\n" +
				"- `TestVcs_Long` is a prefix of a defined name; `TestVcs_Mentioned` is only in a comment"}}},
	)
	writeFile(t, filepath.Join(root, "internal", "vcs", "vcs_test.go"), vcsTestFile)
	writeFile(t, filepath.Join(root, "internal", "vcs", "more_test.go"), "func TestMore(t *testing.T) {}\n")
	got, err := FailingTestFileWarnings(st)
	if err != nil {
		t.Fatal(err)
	}
	const tail = " is not defined in the Files test file(s) internal/vcs/vcs_test.go, internal/vcs/more_test.go; fix the name or the Files entry"
	want := []string{
		"S01 / Failing tests: TestVcs_NotARepo_Cached" + tail,
		"S01 / Failing tests: TestVcs_Gone" + tail,
		"S01 / Failing tests: TestVcs_Long" + tail,
		"S01 / Failing tests: TestVcs_Mentioned" + tail,
	}
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}
}

// TestFailingTestFileWarningsNotJudged: a defined name, a status that is not a
// review status, a Files section with no existing _test.go file, an unset
// files_section, a non-Test span and a repeated name draw no extra line.
func TestFailingTestFileWarningsNotJudged(t *testing.T) {
	failing := "- `TestVcs_Other` and `Suite.TestVcs_Other` and `Suite.TestMissing` and `Other.TestMissing` and `Missing` and `test_x` and `Test A` and `Test-B`"
	files := "- `internal/vcs/vcs_test.go`"
	st, root := specProject(t, `{"files_section": "Files", "reviewing_status": "reviewing"}`+"\n",
		spec{id: "S01", status: "reviewing", sections: [][2]string{{"Files", files}, {"Failing tests", failing}}},
		spec{id: "S02", sections: [][2]string{{"Files", files}, {"Failing tests", failing}}},
		spec{id: "S03", status: "started", sections: [][2]string{{"Files", files}, {"Failing tests", failing}}},
		spec{id: "S04", status: "done", sections: [][2]string{{"Files", files}, {"Failing tests", failing}}},
		spec{id: "S05", status: "review", sections: [][2]string{{"Files", "- `internal/vcs/absent_test.go`\n- `internal/vcs/vcs.go`"}, {"Failing tests", failing}}},
		spec{id: "S06", status: "review", sections: [][2]string{{"Failing tests", failing}}},
		spec{id: "S07", status: "review", sections: [][2]string{{"Files", files}}},
		spec{id: "S08", status: "review"},
		spec{id: "S09", status: "review", sections: [][2]string{{"Files", "- `internal/vcs/vcs_dir_test.go`"}, {"Failing tests", failing}}},
	)
	writeFile(t, filepath.Join(root, "internal", "vcs", "vcs_test.go"), vcsTestFile)
	writeFile(t, filepath.Join(root, "internal", "vcs", "vcs.go"), "package vcs\n")
	if err := os.MkdirAll(filepath.Join(root, "internal", "vcs", "vcs_dir_test.go"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := FailingTestFileWarnings(st)
	if err != nil {
		t.Fatal(err)
	}
	// S01 is reviewing: TestMissing is the one name it lacks, reported once
	// although two spans spell it; nothing else is judged.
	want := []string{"S01 / Failing tests: TestMissing is not defined in the Files test file(s) internal/vcs/vcs_test.go; fix the name or the Files entry"}
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}
	plain, _ := specProject(t, `{"statuses": {"open": "—", "done": "done", "review": "review"}}`+"\n",
		spec{id: "S01", status: "review", sections: [][2]string{{"Files", files}, {"Failing tests", failing}}})
	writeFile(t, filepath.Join(plain.Root, "internal", "vcs", "vcs_test.go"), vcsTestFile)
	if got, err := FailingTestFileWarnings(plain); err != nil || len(got) != 0 {
		t.Errorf("without files_section: %q, %v; want none", got, err)
	}
}

// TestFailingTestFileWarningsLiveSlice: a live slice before review whose
// Failing tests names a _test.go path that Files does not name gets one line
// per path, and one that names a Go test while Files names no _test.go path
// gets one line. Done, retired and review slices get neither.
func TestFailingTestFileWarningsLiveSlice(t *testing.T) {
	sections := func(files, failing string) [][2]string {
		return [][2]string{{"Files", files}, {"Failing tests", failing}}
	}
	source := "- `pkg/x.go`"
	withPath := "- `TestX` (new, `pkg/x_test.go`)"
	st, _ := specProject(t, `{"files_section": "Files", "retired_status": "retired"}`+"\n",
		spec{id: "S01", sections: sections(source, withPath)},
		spec{id: "S02", status: "started", sections: sections(source, "- `TestY` and `TestZ`")},
		spec{id: "S03", status: "done", sections: sections(source, withPath)},
		spec{id: "S04", status: "retired", sections: sections(source, withPath)},
		spec{id: "S05", status: "review", sections: sections(source, withPath)},
		spec{id: "S06", sections: sections(source, "- `TestB` (`pkg/b_test.go:10-20`), `./pkg/a_test.go`, again `pkg/b_test.go`")},
		spec{id: "S07", sections: sections("- `pkg/x_test.go:5`", withPath)},
		spec{id: "S08", sections: sections("- `pkg/old_test.go`", "- `TestY`")},
		spec{id: "S09", sections: sections(source, "- `test_x` in `pkg/x.py`")},
		spec{id: "S10", sections: [][2]string{{"Failing tests", withPath}}},
	)
	got, err := FailingTestFileWarnings(st)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"S01 / Failing tests: pkg/x_test.go is not listed in Files; add it to Files",
		"S02 / Failing tests: TestY has no _test.go file in Files; add the test file to Files",
		"S06 / Failing tests: pkg/b_test.go is not listed in Files; add it to Files",
		"S06 / Failing tests: pkg/a_test.go is not listed in Files; add it to Files",
	}
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}
}

// TestCheckReportsFailingTestFileWarning: Run lists the line among the
// warnings, not the problems.
func TestCheckReportsFailingTestFileWarning(t *testing.T) {
	st, root := specProject(t, filesConfig,
		spec{id: "S01", status: "review", sections: [][2]string{
			{"Files", "- `internal/vcs/vcs_test.go`"},
			{"Failing tests", "- `TestVcs_NotARepo_Cached`"}}},
	)
	writeFile(t, filepath.Join(root, "internal", "vcs", "vcs_test.go"), vcsTestFile)
	report, _, _, err := Run(st)
	if err != nil {
		t.Fatal(err)
	}
	line := "S01 / Failing tests: TestVcs_NotARepo_Cached is not defined in the Files test file(s) internal/vcs/vcs_test.go; fix the name or the Files entry"
	if !slices.Contains(report.Warnings, line) {
		t.Errorf("warnings %q lack %q", report.Warnings, line)
	}
	if slices.Contains(report.Problems, line) {
		t.Errorf("problems %q hold the warning", report.Problems)
	}
}

const existsTail = " already exists as a test in the tree; name a new test or drop it from Failing tests"

// existsTestFile is vcsTestFile with the package clause a parser needs.
const existsTestFile = "package vcs\n\n" + vcsTestFile

// TestFailingTestExistsWarnings: an open slice whose Failing tests names a Go
// test that a _test.go file under the root declares gets one line per name, in
// item order and then order of appearance. A name no file declares, one that
// only a comment or a non-_test.go file holds, and a repeated name draw none.
// The project sets no files_section.
func TestFailingTestExistsWarnings(t *testing.T) {
	st, root := specProject(t, "",
		spec{id: "S01", status: "open", sections: [][2]string{{"Failing tests",
			"- `TestVcs_Other`: exists\n- `TestVcs_Longer`: exists too\n- `TestVcs_New`: new\n" +
				"- `TestVcs_Other`: repeated\n- `TestVcs_Mentioned`: only in a comment\n- `TestVcs_Source`: only in a source file"}}},
		spec{id: "S02", status: "open", sections: [][2]string{{"Failing tests", "- `TestVcs_NotARepo_NotCached`"}}},
	)
	writeFile(t, filepath.Join(root, "internal", "vcs", "vcs_test.go"), existsTestFile)
	writeFile(t, filepath.Join(root, "internal", "vcs", "vcs.go"), "package vcs\n\nfunc TestVcs_Source(t *testing.T) {}\n")
	got, err := FailingTestExistsWarnings(st)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"S01 / Failing tests: TestVcs_Other" + existsTail,
		"S01 / Failing tests: TestVcs_Longer" + existsTail,
		"S02 / Failing tests: TestVcs_NotARepo_NotCached" + existsTail,
	}
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%q\nwant:\n%q", got, want)
	}
}

// TestFailingTestExistsWarningsNotJudged: an existing name in a slice whose
// status is not open draws no line.
// ork:passes-on-base
func TestFailingTestExistsWarningsNotJudged(t *testing.T) {
	failing := [][2]string{{"Failing tests", "- `TestVcs_Other`"}}
	st, root := specProject(t, "",
		spec{id: "S01", status: "started", sections: failing},
		spec{id: "S02", status: "review", sections: failing},
		spec{id: "S03", status: "reviewing", sections: failing},
		spec{id: "S04", status: "done", sections: failing},
		spec{id: "S05", status: "retired", sections: failing},
	)
	writeFile(t, filepath.Join(root, "internal", "vcs", "vcs_test.go"), existsTestFile)
	got, err := FailingTestExistsWarnings(st)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("warnings %q; want none", got)
	}
}

// TestCheckReportsFailingTestExistsWarning: Run lists the line among the
// warnings, not the problems.
func TestCheckReportsFailingTestExistsWarning(t *testing.T) {
	st, root := specProject(t, "",
		spec{id: "S01", sections: [][2]string{{"Failing tests", "- `TestVcs_Other`"}}},
	)
	writeFile(t, filepath.Join(root, "internal", "vcs", "vcs_test.go"), existsTestFile)
	report, _, _, err := Run(st)
	if err != nil {
		t.Fatal(err)
	}
	line := "S01 / Failing tests: TestVcs_Other" + existsTail
	if !slices.Contains(report.Warnings, line) {
		t.Errorf("warnings %q lack %q", report.Warnings, line)
	}
	if slices.Contains(report.Problems, line) {
		t.Errorf("problems %q hold the warning", report.Problems)
	}
}

func impl(body string) [][2]string { return [][2]string{{"Implement", body}} }

// TestImplementDependencyWarnings: an Implement that names another live slice
// the slice does not reach through depends_on gives one line with the fix.
func TestImplementDependencyWarnings(t *testing.T) {
	st, _ := specProject(t, "",
		spec{id: "S01", sections: impl("1. do it")},
		spec{id: "S02", sections: impl("1. rely on S01 and S01 again")},
	)
	got, err := ImplementDependencyWarnings(st)
	want := []string{"S02 / Implement: names S01 but does not depend on it; record it with slicer set S02 --depends-on S01"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
}

// TestImplementDependencyWarningsOrder: lines follow the order the ids appear
// in the body, and an id beside non-ASCII punctuation still counts.
func TestImplementDependencyWarningsOrder(t *testing.T) {
	st, _ := specProject(t, "",
		spec{id: "S01", sections: impl("x")},
		spec{id: "S02", sections: impl("x")},
		spec{id: "S03", sections: impl("rely on “S02” and the rule—S01—first")},
	)
	got, err := ImplementDependencyWarnings(st)
	want := []string{
		"S03 / Implement: names S02 but does not depend on it; record it with slicer set S03 --depends-on S02",
		"S03 / Implement: names S01 but does not depend on it; record it with slicer set S03 --depends-on S01",
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
}

// TestCheckReportsImplementDependencyWarning: Run lists the line among the
// warnings, not the problems, and the report still passes.
func TestCheckReportsImplementDependencyWarning(t *testing.T) {
	st, _ := specProject(t, "",
		spec{id: "S01", sections: impl("x")},
		spec{id: "S02", sections: impl("rely on S01")},
	)
	report, _, _, err := Run(st)
	if err != nil {
		t.Fatal(err)
	}
	line := "S02 / Implement: names S01 but does not depend on it; record it with slicer set S02 --depends-on S01"
	if !slices.Contains(report.Warnings, line) {
		t.Errorf("warnings %q lack %q", report.Warnings, line)
	}
	if slices.Contains(report.Problems, line) {
		t.Errorf("problems %q hold the warning", report.Problems)
	}
	for _, p := range report.Problems {
		if strings.Contains(p, "Implement: names") {
			t.Errorf("problem %q", p)
		}
	}
}

// TestImplementEditWarningsFiles: with files_section set, an Implement line that
// holds an edit verb, in any case and as a whole word, and backticks a path
// Files does not cover gives one line per path, in the order the paths appear.
// A path Files covers, by a line anchor, a leading ./, a directory above it or a
// file below a named directory, gives none, and so does a line with no verb.
func TestImplementEditWarningsFiles(t *testing.T) {
	verbs := []string{"add", "change", "edit", "update", "delete", "remove", "rename", "move", "merge", "write", "replace"}
	var verbLines, want []string
	for n, verb := range verbs {
		cased := strings.ToUpper(verb)
		if n%2 == 0 {
			cased = strings.ToUpper(verb[:1]) + verb[1:]
		}
		path := "pkg/f" + strconv.Itoa(n) + ".go"
		verbLines = append(verbLines, strconv.Itoa(n+1)+". "+cased+" `"+path+"`")
		want = append(want, "S01 / Implement: edits "+path+", which Files does not list; add it to Files or change the step")
	}
	want = append(want,
		"S04 / Implement: edits pkg/twice.go, which Files does not list; add it to Files or change the step",
		"S04 / Implement: edits pkg/alpha.go, which Files does not list; add it to Files or change the step")
	st, _ := specProject(t, filesConfig,
		spec{id: "S01", sections: [][2]string{{"Files", "- `pkg/other.go`"}, {"Implement", strings.Join(verbLines, "\n")}}},
		spec{id: "S02", sections: [][2]string{{"Files", "- `pkg/other.go`"}, {"Implement", "1. Read `pkg/read.go`\n2. Adds `pkg/adds.go`\n3. Address `pkg/address.go`\n4. Editor `pkg/editor.go`"}}},
		spec{id: "S03", sections: [][2]string{
			{"Files", "- `pkg/cov.go:10-20`\n- `./pkg/dot.go`\n- `pkg/tree/leaf.go`\n- `pkg/dir/`"},
			{"Implement", "1. Edit `pkg/cov.go`\n2. Edit `./pkg/dot.go`\n3. Delete `pkg/tree/`\n4. Write `pkg/dir/new.go`"}}},
		spec{id: "S04", sections: [][2]string{{"Files", "- `pkg/other.go`"},
			{"Implement", "1. Edit `pkg/twice.go`, then `pkg/alpha.go`\n2. Add `pkg/twice.go`"}}},
	)
	got, err := ImplementEditWarnings(st)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
}

// TestImplementEditWarningsBoundary: an edited path that the Not in this slice
// boundary names, or lies under a directory it names (with or without a trailing
// slash), gives the boundary line even when Files lists it. A path both bounded
// and missing from Files gives only the boundary line. With files_section unset
// the boundary line still comes and no Files line does.
func TestImplementEditWarningsBoundary(t *testing.T) {
	const boundary = "**Not in this slice:** `pkg/gone.go`, `internal/shared/`, `internal/bare`"
	bounded := func(id, files, implement string) spec {
		return spec{id: id, boundary: boundary, sections: [][2]string{{"Files", files}, {"Implement", implement}}}
	}
	line := func(id, path string) string {
		return id + " / Implement: edits " + path + ", which the Not in this slice boundary names; change the step or the boundary"
	}
	st, root := specProject(t, filesConfig,
		bounded("S01", "- `pkg/gone.go`", "1. Edit `pkg/gone.go`"),
		bounded("S02", "- `internal/shared/x.go`", "1. Add `internal/shared/new/deep.go`\n2. Delete `internal/shared/`"),
		bounded("S03", "- `internal/bare/y.go`", "1. Write `internal/bare/y.go`"),
		bounded("S04", "- `pkg/other.go`", "1. Edit `pkg/gone.go`"),
		bounded("S05", "- `pkg/other.go`", "1. Read `pkg/gone.go`"),
	)
	writeFile(t, filepath.Join(root, "internal", "keep.go"), "package internal\n")
	got, err := ImplementEditWarnings(st)
	want := []string{
		line("S01", "pkg/gone.go"),
		line("S02", "internal/shared/new/deep.go"),
		line("S02", "internal/shared/"),
		line("S03", "internal/bare/y.go"),
		line("S04", "pkg/gone.go"),
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
	plain, _ := specProject(t, "",
		spec{id: "S01", boundary: boundary, sections: [][2]string{{"Files", "- `pkg/other.go`"},
			{"Implement", "1. Edit `pkg/gone.go`\n2. Edit `pkg/new.go`"}}},
	)
	got, err = ImplementEditWarnings(plain)
	if want := []string{line("S01", "pkg/gone.go")}; err != nil || !slices.Equal(got, want) {
		t.Errorf("without files_section: got %q, %v; want %q", got, err, want)
	}
}

// TestImplementEditWarningsNotJudged: a done slice, a retired slice and a slice
// with no Implement section give no line, nor does an edit in an Implement
// section whose slice has no Files section or a blank one.
// ork:passes-on-base
func TestImplementEditWarningsNotJudged(t *testing.T) {
	const boundary = "**Not in this slice:** `pkg/gone.go`"
	const edit = "1. Edit `pkg/gone.go` and `pkg/missing.go`"
	st, _ := specProject(t, `{"files_section": "Files", "retired_status": "retired"}`+"\n",
		spec{id: "S01", status: "done", boundary: boundary, sections: [][2]string{{"Files", "- `pkg/other.go`"}, {"Implement", edit}}},
		spec{id: "S02", status: "retired", boundary: boundary, sections: [][2]string{{"Files", "- `pkg/other.go`"}, {"Implement", edit}}},
		spec{id: "S03", boundary: boundary, sections: [][2]string{{"Files", "- `pkg/other.go`"}}},
		spec{id: "S04", boundary: boundary, sections: [][2]string{{"Implement", "1. Edit `pkg/missing.go`"}}},
		spec{id: "S05", boundary: boundary, sections: [][2]string{{"Files", "  \n"}, {"Implement", "1. Edit `pkg/missing.go`"}}},
		spec{id: "S06", boundary: boundary},
	)
	got, err := ImplementEditWarnings(st)
	if err != nil || len(got) != 0 {
		t.Errorf("got %q, %v; want none", got, err)
	}
}

// TestCheckReportsImplementEditWarning: Run lists the line among the warnings,
// not the problems.
func TestCheckReportsImplementEditWarning(t *testing.T) {
	st, _ := specProject(t, filesConfig,
		spec{id: "S01", sections: [][2]string{{"Files", "- `pkg/other.go`"}, {"Implement", "1. Edit `pkg/new.go`"}}},
	)
	report, _, _, err := Run(st)
	if err != nil {
		t.Fatal(err)
	}
	line := "S01 / Implement: edits pkg/new.go, which Files does not list; add it to Files or change the step"
	if !slices.Contains(report.Warnings, line) {
		t.Errorf("warnings %q lack %q", report.Warnings, line)
	}
	if slices.Contains(report.Problems, line) {
		t.Errorf("problems %q hold the warning", report.Problems)
	}
}

// scopeProject writes a project holding items, with a slice file for each id
// in boundaries, and returns the loaded state.
func scopeProject(t *testing.T, items []model.Item, boundaries map[string]string) *store.State {
	t.Helper()
	root := t.TempDir()
	for n := range items {
		_, items[n].HasSlice = boundaries[items[n].ID]
	}
	writeIndex(t, root, items...)
	for id, boundary := range boundaries {
		sl := &model.Slice{ID: id, Title: id + " title", Boundary: boundary}
		if err := jsonio.WriteJSON(filepath.Join(root, store.DirName, store.SlicesDirName, id+".json"), sl.ToDict()); err != nil {
			t.Fatal(err)
		}
	}
	return load(t, root)
}

func noted(it model.Item, texts ...string) model.Item {
	for n, text := range texts {
		it.NoteRecords = append(it.NoteRecords, model.NoteRecord{ID: "n" + strconv.Itoa(n+1), Text: text})
	}
	return it
}

const scopeBoundary = "**Not in this slice:** Questions detail, Waves, Settings"

// TestMergedScopeBoundaryWarnings: a note that names another item whose title
// or short title is still in the boundary gives one line. Each case changes one
// thing of the first one.
func TestMergedScopeBoundaryWarnings(t *testing.T) {
	line := func(text string) []string {
		return []string{`S1 / Not in this slice: names "` + text + `", the scope of S3, which note n1 merged into this slice; update the boundary`}
	}
	type scope struct {
		status, boundary, ownTitle, note, title, short string
		retracted                                      bool
	}
	base := scope{status: "open", boundary: scopeBoundary, ownTitle: "Board", note: "merges S2-S4 into this slice", title: "Waves"}
	for _, c := range []struct {
		name   string
		change func(*scope)
		want   []string
	}{
		{"range", func(*scope) {}, line("Waves")},
		{"single id", func(s *scope) { s.note = "merges (S3)." }, line("Waves")},
		{"title case", func(s *scope) { s.title = "WAVES" }, line("WAVES")},
		{"short title", func(s *scope) { s.title, s.short = "Wave planning", "waves" }, line("waves")},
		{"title before short title", func(s *scope) { s.short = "Settings" }, line("Waves")},
		{"retracted note", func(s *scope) { s.retracted = true }, nil},
		{"not in boundary", func(s *scope) { s.title, s.short = "Wave planning", "planning" }, nil},
		{"unknown id", func(s *scope) { s.note = "merges S9 into this slice" }, nil},
		{"mixed prefixes", func(s *scope) { s.note = "merges S2-T4 into this slice" }, nil},
		{"backwards range", func(s *scope) { s.note = "merges S4-S2 into this slice" }, nil},
		{"below the range", func(s *scope) { s.note = "merges S4-S9 into this slice" }, nil},
		{"above the range", func(s *scope) { s.note = "merges S1-S2 into this slice" }, nil},
		{"range of another prefix", func(s *scope) { s.note = "merges T2-T4 into this slice" }, nil},
		{"own id", func(s *scope) { s.note, s.ownTitle = "S1 takes this on", "Settings" }, nil},
		{"done", func(s *scope) { s.status = "done" }, nil},
		{"retired", func(s *scope) { s.status = "retired" }, nil},
		{"empty boundary", func(s *scope) { s.boundary = "" }, nil},
	} {
		v := base
		c.change(&v)
		own := noted(item("S1", v.ownTitle), v.note)
		own.Status = v.status
		if v.retracted {
			own.NoteRecords[0].RetractedAt = "2026-12-01T00:00:00Z"
		}
		named := item("S3", v.title)
		if v.short != "" {
			named.ShortTitle = jsonio.String(v.short)
		}
		st := scopeProject(t, []model.Item{own, item("S2", "Question list"), named, item("S4", "Settings page")},
			map[string]string{"S1": v.boundary})
		got, err := MergedScopeBoundaryWarnings(st)
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q, %v; want %q", c.name, got, err, c.want)
		}
	}
}

// TestMergedScopeBoundaryWarningsOrder: lines come in item, note, then
// first-appearance order, each id once per note; a range counts by number, not
// by text or index order.
func TestMergedScopeBoundaryWarningsOrder(t *testing.T) {
	st := scopeProject(t, []model.Item{
		noted(item("S1", "Board"), "S3, then S2-S10", "S3 and S3 again"),
		item("S10", "Questions"),
		item("S3", "Settings"),
		item("S2", "Waves"),
		noted(item("S4", "Other"), "S2"),
	}, map[string]string{"S1": scopeBoundary, "S4": scopeBoundary})
	line := func(id, text, other, note string) string {
		return id + ` / Not in this slice: names "` + text + `", the scope of ` + other + ", which note " + note +
			" merged into this slice; update the boundary"
	}
	want := []string{
		line("S1", "Settings", "S3", "n1"),
		line("S1", "Waves", "S2", "n1"),
		line("S1", "Questions", "S10", "n1"),
		line("S1", "Settings", "S3", "n2"),
		line("S4", "Waves", "S2", "n1"),
	}
	got, err := MergedScopeBoundaryWarnings(st)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("got %q, %v;\nwant %q", got, err, want)
	}
}

// TestCheckReportsMergedScopeBoundaryWarning: Run lists the line among the
// warnings, not the problems.
func TestCheckReportsMergedScopeBoundaryWarning(t *testing.T) {
	st := scopeProject(t, []model.Item{noted(item("S1", "Board"), "merges S2"), item("S2", "Waves")},
		map[string]string{"S1": scopeBoundary})
	report, _, _, err := Run(st)
	if err != nil {
		t.Fatal(err)
	}
	line := `S1 / Not in this slice: names "Waves", the scope of S2, which note n1 merged into this slice; update the boundary`
	if !slices.Contains(report.Warnings, line) {
		t.Errorf("warnings %q lack %q", report.Warnings, line)
	}
	if slices.Contains(report.Problems, line) {
		t.Errorf("problems %q hold the warning", report.Problems)
	}
}

// TestStaleListQuoteWarnings: a quoted list on the same line as an anchored
// path is flagged when the cited lines end the same head with another element.
func TestStaleListQuoteWarnings(t *testing.T) {
	// The cited file; line 3 is the S816 shape.
	const source = "package b\n" +
		"// plain\n" +
		"var s = \"x-building and api\"\n" +
		"var c = \"red, green, blue\"\n" +
		"var o = `one or two`\n" +
		"// keep, drop\n" +
		"// red or green, blue\n" +
		"// cats, dogs and mice\n" +
		"var e = \"gamma, \"\n" +
		"// up, down\n" +
		"// up, left\n" +
		"// two,  spaces\n" +
		"// last, one\n"
	line := func(section, quote, tail, at, fileTail string) string {
		return "S01 / " + section + ": \"" + quote + "\" ends a list with \"" + tail + "\", but " + at +
			" reads \"" + fileTail + "\" there; update the quote or the anchor"
	}
	stale := func(section string) string {
		return line(section, "x-building and feedback", "feedback", "a/b.go:3", "api")
	}
	for _, c := range []struct {
		name, body string
		want       []string
	}{
		{"single line anchor", "`a/b.go:3` says \"x-building and feedback\"", []string{stale("Why")}},
		{"range anchor, quote first", "\"x-building and feedback\" in `a/b.go:2-4`",
			[]string{line("Why", "x-building and feedback", "feedback", "a/b.go:2-4", "api")}},
		{"comma separator", "`a/b.go:4` \"red, green, teal\"",
			[]string{line("Why", "red, green, teal", "teal", "a/b.go:4", "blue")}},
		{"or separator, file tail ends at a backtick", "`a/b.go:5` \"one or six\"",
			[]string{line("Why", "one or six", "six", "a/b.go:5", "two")}},
		{"file tail ends at the line end", "`a/b.go:6` \"keep, add\"",
			[]string{line("Why", "keep, add", "add", "a/b.go:6", "drop")}},
		{"comma is the last separator", "`a/b.go:7` \"red or green, teal\"",
			[]string{line("Why", "red or green, teal", "teal", "a/b.go:7", "blue")}},
		{"and is the last separator", "`a/b.go:8` \"cats, dogs and rats\"",
			[]string{line("Why", "cats, dogs and rats", "rats", "a/b.go:8", "mice")}},
		{"range starting before the file", "`a/b.go:0-3` \"x-building and feedback\"",
			[]string{line("Why", "x-building and feedback", "feedback", "a/b.go:0-3", "api")}},
		{"range ending past the file", "`a/b.go:13-99` \"last, two\"",
			[]string{line("Why", "last, two", "two", "a/b.go:13-99", "one")}},
		{"root file", "`NOTES.md:1` \"alpha and gamma\"",
			[]string{line("Why", "alpha and gamma", "gamma", "NOTES.md:1", "beta")}},
		{"one line per quote, first span named", "`a/b.go:10` `a/b.go:11` \"up, right\"",
			[]string{line("Why", "up, right", "right", "a/b.go:10", "down")}},
		{"first line holding the head", "`a/b.go:10-11` \"up, right\"",
			[]string{line("Why", "up, right", "right", "a/b.go:10-11", "down")}},
		{"quotes and spans in order", "`a/b.go:3` `a/b.go:4` \"x-building and feedback\", \"red, green, teal\"", []string{
			stale("Why"),
			line("Why", "red, green, teal", "teal", "a/b.go:4", "blue"),
		}},
		{"lines in order", "`a/b.go:4` \"red, green, teal\"\n`a/b.go:3` \"x-building and feedback\"", []string{
			line("Why", "red, green, teal", "teal", "a/b.go:4", "blue"),
			stale("Why"),
		}},

		{"full quote in the range", "`a/b.go:3` \"x-building and api\"", nil},
		{"full quote on a later line of the range", "`a/b.go:10-11` \"up, left\"", nil},
		{"full quote in another cited range", "`a/b.go:10` `a/b.go:11` \"up, left\"", nil},
		{"head not in the range", "`a/b.go:3` \"y-building and feedback\"", nil},
		{"head outside the cited lines", "`a/b.go:1-2` \"x-building and feedback\"", nil},
		{"no list separator", "`a/b.go:3` \"x-building-feedback\"", nil},
		{"tail blank once spans are blanked", "`a/b.go:3` \"x-building and `api`\"", nil},
		{"nothing after the head in the file", "`a/b.go:9` \"gamma, delta\"", nil},
		{"tails differ only in spacing", "`a/b.go:12` \"two, spaces\"", nil},
		{"quote inside a backticked span", "`a/b.go:3` `\"x-building and feedback\"`", nil},
		{"anchor on another line", "`a/b.go:3`\n\"x-building and feedback\"", nil},
		{"anchor past the end", "`a/b.go:40` \"last, two\"", nil},
		{"missing file", "`a/gone.go:3` \"x-building and feedback\"", nil},
		{"file outside the root", "`../out/b.go:3` \"x-building and feedback\"", nil},
		{"code fence", "```\n`a/b.go:3` \"x-building and feedback\"\n```", nil},
	} {
		st, root := specProject(t, "", spec{id: "S01", sections: [][2]string{{"Why", c.body}}})
		writeFile(t, filepath.Join(root, "a", "b.go"), source)
		writeFile(t, filepath.Join(root, "..", "out", "b.go"), source)
		writeFile(t, filepath.Join(root, "NOTES.md"), "- alpha and beta\n")
		got, err := StaleListQuoteWarnings(st)
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q, %v;\nwant %q", c.name, got, err, c.want)
		}
	}

	// Items then sections in order, any section; done and retired are skipped.
	body := "`a/b.go:3` \"x-building and feedback\""
	st, root := specProject(t, "",
		spec{id: "S01", sections: [][2]string{{"Why", body}, {"Implement", body}}},
		spec{id: "S02", status: "done", sections: [][2]string{{"Why", body}}},
		spec{id: "S03", status: "retired", sections: [][2]string{{"Why", body}}},
		spec{id: "S04"},
		spec{id: "S05", sections: [][2]string{{"Check", body}}},
	)
	writeFile(t, filepath.Join(root, "a", "b.go"), source)
	want := []string{stale("Why"), stale("Implement"), strings.Replace(stale("Check"), "S01", "S05", 1)}
	got, err := StaleListQuoteWarnings(st)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("got %q, %v;\nwant %q", got, err, want)
	}
}

// TestCheckReportsStaleListQuoteWarning (S88 step 4): Run lists the line among
// the warnings, not the problems.
func TestCheckReportsStaleListQuoteWarning(t *testing.T) {
	st, root := specProject(t, "", spec{id: "S01", sections: impl("`a/b.go:1` \"x and y\"")})
	writeFile(t, filepath.Join(root, "a", "b.go"), "// x and z\"\n")
	report, _, _, err := Run(st)
	if err != nil {
		t.Fatal(err)
	}
	line := `S01 / Implement: "x and y" ends a list with "y", but a/b.go:1 reads "z" there; update the quote or the anchor`
	if !slices.Contains(report.Warnings, line) {
		t.Errorf("warnings %q lack %q", report.Warnings, line)
	}
	if slices.Contains(report.Problems, line) {
		t.Errorf("problems %q hold the warning", report.Problems)
	}
}

const (
	listSource = "package p\n\nvar fixtureNames = []string{\"a\", \"b\", \"c\"}\n"
	listCopy   = "package p\n\nvar want = []string{\"a\", \"b\", \"c\"}\n"
	listLine   = "S01 / Implement: changes fixtureNames (p/list.go), and p/list_test.go holds a literal copy of it; add p/list_test.go to Files"
)

// listProject is specProject with the tree's files written under its root.
func listProject(t *testing.T, config string, tree map[string]string, specs ...spec) *store.State {
	t.Helper()
	st, root := specProject(t, config, specs...)
	for name, content := range tree {
		writeFile(t, filepath.Join(root, filepath.FromSlash(name)), content)
	}
	return st
}

// TestListCopyWarnings: a live slice whose Implement backticks a Go list from
// one of its Files, where a test file of the same directory that Files does not
// name holds two of its elements on one line, gets one line.
func TestListCopyWarnings(t *testing.T) {
	type input struct {
		config, status, heading, files, implement string
		tree                                      map[string]string
	}
	source := func(body string) func(*input) {
		return func(in *input) { in.tree["p/list.go"] = "package p\n\n" + body + "\n" }
	}
	testFile := func(body string) func(*input) {
		return func(in *input) { in.tree["p/list_test.go"] = "package p\n\n" + body + "\n" }
	}
	for _, c := range []struct {
		name   string
		change func(*input) // the one difference from the flagged project
		want   []string
	}{
		{"flagged", func(*input) {}, []string{listLine}},
		{"Files names the test file", func(in *input) { in.files += "\n- `p/list_test.go`" }, nil},
		{"test file in another package dir", func(in *input) {
			delete(in.tree, "p/list_test.go")
			in.tree["q/list_test.go"] = listCopy
		}, nil},
		{"one element on each line", testFile("var a = \"a\"\nvar b = \"b\""), nil},
		{"two of the three elements", testFile("var want = []string{\"c\", \"a\"}"), []string{listLine}},
		{"string const", source(`const fixtureNames = "a" + "b" + "c"`), nil},
		{"func", source(`func fixtureNames() []string { return []string{"a", "b", "c"} }`), nil},
		{"local var", source("func f() {\n\tvar fixtureNames = []string{\"a\", \"b\", \"c\"}\n\t_ = fixtureNames\n}"), nil},
		{"not declared", source(`var otherNames = []string{"a", "b", "c"}`), nil},
		{"one string element", source(`var fixtureNames = []string{"a"}`), nil},
		{"one distinct element", func(in *input) {
			source(`var fixtureNames = []string{"a", "a"}`)(in)
			testFile(`var want = "a"`)(in)
		}, nil},
		{"not only string elements", source(`var fixtureNames = []any{"a", "b", 1}`), nil},
		{"var without a value", source(`var fixtureNames []string`), nil},
		{"two names from one call", source(`var fixtureNames, other = lists()`), nil},
		{"other declarations beside the list", source("import \"os\"\n\ntype T int\n\nvar fixtureNames = []string{\"a\", \"b\"}"), []string{listLine}},
		{"raw string elements", source("var fixtureNames = []string{`a`, `b`}"), []string{listLine}},
		{"second name of one var", source(`var x, fixtureNames = 1, []string{"a", "b"}`), []string{listLine}},
		{"source does not parse", source("var fixtureNames = []string{\"a\", \"b\", \"c\"}\nfunc {"), nil},
		{"list declared in a test file", func(in *input) {
			delete(in.tree, "p/list.go")
			in.tree["p/names_test.go"] = listSource
			in.files = "- `p/names_test.go`"
		}, nil},
		{"copy in a file that is not a test", func(in *input) {
			delete(in.tree, "p/list_test.go")
			in.tree["p/copy.go"] = listCopy
		}, nil},
		{"list declared in a file that is not Go", func(in *input) {
			delete(in.tree, "p/list.go")
			in.tree["p/list.tmpl"] = listSource
			in.files = "- `p/list.tmpl`"
		}, nil},
		{"two sources declare the list", func(in *input) {
			in.tree["p/list_windows.go"] = listSource
			in.files += "\n- `p/list_windows.go`"
		}, []string{listLine}},
		{"named twice in Implement", func(in *input) { in.implement += " and `fixtureNames`" }, []string{listLine}},
		{"name without backticks", func(in *input) { in.implement = "extend fixtureNames" }, nil},
		{"done slice", func(in *input) { in.status = "done" }, nil},
		{"retired slice", func(in *input) { in.status = "retired" }, nil},
		{"files_section names another heading", func(in *input) {
			in.config, in.heading = `{"files_section": "Paths"}`+"\n", "Paths"
		}, []string{strings.TrimSuffix(listLine, "Files") + "Paths"}},
		{"files_section unset", func(in *input) { in.config, in.heading = "", "" }, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := input{
				config: filesConfig, heading: "Files", files: "- `p/list.go`", implement: "extend `fixtureNames`",
				tree: map[string]string{"p/list.go": listSource, "p/list_test.go": listCopy},
			}
			c.change(&in)
			st := listProject(t, in.config, in.tree, spec{id: "S01", status: in.status,
				sections: [][2]string{{in.heading, in.files}, {"Implement", in.implement}}})
			got, err := ListCopyWarnings(st)
			if err != nil || !slices.Equal(got, c.want) {
				t.Errorf("got %q, %v;\nwant %q", got, err, c.want)
			}
		})
	}
}

// TestListCopyWarningsOrder (S89 step 3): lines come in item order, then in the
// order Implement names the lists, then by test file path.
func TestListCopyWarningsOrder(t *testing.T) {
	const files = "- `q/names.go`\n- `p/names.go`"
	const copies = "package p\n\nvar z = []string{\"z1\", \"z2\"}\nvar a = []string{\"a1\", \"a2\"}\n"
	st := listProject(t, filesConfig, map[string]string{
		"p/names.go":  "package p\n\nvar zNames = []string{\"z1\", \"z2\"}\nvar aNames = []string{\"a1\", \"a2\"}\n",
		"q/names.go":  "package q\n\nvar zNames = []string{\"z1\", \"z2\"}\n",
		"p/b_test.go": copies,
		"p/a_test.go": copies,
		"q/0_test.go": copies,
	},
		spec{id: "S02", sections: [][2]string{{"Files", files}, {"Implement", "`zNames` then `aNames`"}}},
		spec{id: "S01", sections: [][2]string{{"Files", files}, {"Implement", "`aNames`"}}},
	)
	line := func(id, list, source, test string) string {
		return id + " / Implement: changes " + list + " (" + source + "), and " + test +
			" holds a literal copy of it; add " + test + " to Files"
	}
	want := []string{
		line("S02", "zNames", "p/names.go", "p/a_test.go"),
		line("S02", "zNames", "p/names.go", "p/b_test.go"),
		line("S02", "zNames", "q/names.go", "q/0_test.go"),
		line("S02", "aNames", "p/names.go", "p/a_test.go"),
		line("S02", "aNames", "p/names.go", "p/b_test.go"),
		line("S01", "aNames", "p/names.go", "p/a_test.go"),
		line("S01", "aNames", "p/names.go", "p/b_test.go"),
	}
	got, err := ListCopyWarnings(st)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("got %q, %v;\nwant %q", got, err, want)
	}
}

// TestListCopyWarningsOutsideRoot (S89 step 2): a Files path that leaves the
// project through a symlink is not read.
// ork:passes-on-base
func TestListCopyWarningsOutsideRoot(t *testing.T) {
	st, root := specProject(t, filesConfig,
		spec{id: "S01", sections: [][2]string{{"Files", "- `p/list.go`"}, {"Implement", "`fixtureNames`"}}})
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "list.go"), listSource)
	writeFile(t, filepath.Join(outside, "list_test.go"), listCopy)
	if err := os.Symlink(outside, filepath.Join(root, "p")); err != nil {
		t.Skip("no symlinks:", err)
	}
	got, err := ListCopyWarnings(st)
	if err != nil || len(got) != 0 {
		t.Errorf("got %q, %v; want none", got, err)
	}
}

// TestCheckReportsListCopyWarning (S89 step 4): Run lists the line among the
// warnings, not the problems.
func TestCheckReportsListCopyWarning(t *testing.T) {
	st := listProject(t, filesConfig, map[string]string{"p/list.go": listSource, "p/list_test.go": listCopy},
		spec{id: "S01", sections: [][2]string{{"Files", "- `p/list.go`"}, {"Implement", "extend `fixtureNames`"}}})
	report, _, _, err := Run(st)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(report.Warnings, listLine) {
		t.Errorf("warnings %q lack %q", report.Warnings, listLine)
	}
	if slices.Contains(report.Problems, listLine) {
		t.Errorf("problems %q hold the warning", report.Problems)
	}
}

// TestImplementDependencyWarningsNoWarning: no line for a direct or transitive
// dependency, the slice's own id, a done or retired item, an id inside a longer
// word, an id outside Implement, or a slice without Implement.
func TestImplementDependencyWarningsNoWarning(t *testing.T) {
	st, _ := specProject(t, "",
		spec{id: "S01", sections: impl("see S01 itself")},
		spec{id: "S02", deps: []string{"S01"}, sections: impl("uses S01")},
		spec{id: "S03", deps: []string{"S01"}, sections: impl("nothing")},
		spec{id: "S04", deps: []string{"S03"}, sections: impl("uses S01")},
		spec{id: "S05", status: "done", sections: impl("x")},
		spec{id: "S06", status: "retired", sections: impl("x")},
		spec{id: "S07", sections: impl("uses S05 and S06")},
		spec{id: "S08", sections: impl("uses S011, XS01, S01x, S01_a, s01")},
		spec{id: "S09", sections: [][2]string{{"Why", "needs S01"}, {"Implement", "none"}}},
		spec{id: "S10", sections: [][2]string{{"Why", "needs S01"}}},
	)
	got, err := ImplementDependencyWarnings(st)
	if err != nil || len(got) != 0 {
		t.Errorf("got %q, %v; want none", got, err)
	}
}

// noteTestLine and noteScopeLine are the two NoteSpecDriftWarnings lines.
func noteTestLine(id, note, name string) string {
	return id + " / Failing tests: note " + note + " names " + name + ", which the section does not list; update it"
}

func noteScopeLine(id, note, word string) string {
	return id + " / Implement: note " + note + ` says "` + word + `", which the section does not mention; widen it`
}

const scopeWordsConfig = `{"scope_words": ["whole module"]}` + "\n"

// driftSpec is a live slice S10 with the two judged sections and one note.
func driftSpec(failing, implement, note string) spec {
	return spec{id: "S10", notes: []string{note},
		sections: [][2]string{{"Failing tests", failing}, {"Implement", implement}}}
}

func noteDrift(t *testing.T, config string, specs ...spec) []string {
	t.Helper()
	st, _ := specProject(t, config, specs...)
	got, err := NoteSpecDriftWarnings(st)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// TestNoteSpecDriftWarnings_RenamedTest: a note naming a test identifier that
// Failing tests does not list gives one line per name. A listed name, and a
// word that only starts like a test name, give none.
func TestNoteSpecDriftWarnings_RenamedTest(t *testing.T) {
	const listed = "- `TestVcs_NotARepo_Cached`: an error is cached"
	renamed := noteTestLine("S10", "n1", "TestVcs_NotARepo_NotCached")
	for _, c := range []struct {
		name, failing, note string
		want                []string
	}{
		{"renamed", listed, "#1=1 (tighten tests; NotARepo_NotCached): `TestVcs_NotARepo_NotCached`", []string{renamed}},
		{"renamed in plain text", listed, "now TestVcs_NotARepo_NotCached.", []string{renamed}},
		{"listed in backticks", listed, "keep `TestVcs_NotARepo_Cached`", nil},
		{"dotted in the note", listed, "keep vcs.TestVcs_NotARepo_Cached.", nil},
		{"dotted in the section", "- `vcs.TestVcs_NotARepo_Cached`", "keep TestVcs_NotARepo_Cached", nil},
		{"plain in the section", "- TestVcs_NotARepo_Cached: an error is cached", "keep `TestVcs_NotARepo_Cached`", nil},
		{"not identifiers", listed, "tighten tests; Testing the testdata, a test, Test cases, NotARepo_NotCached, lines_test.go", nil},
		{"python names", listed, "Suite.test_run and testStop", []string{noteTestLine("S10", "n1", "test_run"), noteTestLine("S10", "n1", "testStop")}},
		{"digit after the prefix", listed, "add Test2FA", []string{noteTestLine("S10", "n1", "Test2FA")}},
		{"a name twice", listed, "TestA, then pkg.TestA again", []string{noteTestLine("S10", "n1", "TestA")}},
	} {
		if got := noteDrift(t, "", driftSpec(c.failing, "change run", c.note)); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q; want %q", c.name, got, c.want)
		}
	}
}

// TestNoteSpecDriftWarnings_WiderScope: a configured scope word in a note that
// Implement lacks gives one line naming the word, in any case.
func TestNoteSpecDriftWarnings_WiderScope(t *testing.T) {
	const note = "vcs.port-scope=1 (Whole Module)"
	for _, c := range []struct {
		name, config, implement string
		want                    []string
	}{
		{"missing from Implement", scopeWordsConfig, "change run", []string{noteScopeLine("S10", "n1", "whole module")}},
		{"configured case", `{"scope_words": ["WHOLE Module"]}`, "change run", []string{noteScopeLine("S10", "n1", "WHOLE Module")}},
		{"in Implement", scopeWordsConfig, "port the whole MODULE", nil},
		{"default", "", "change run", nil},
		{"empty list", `{"scope_words": []}`, "change run", nil},
		{"not in the note", `{"scope_words": ["all packages"]}`, "change run", nil},
	} {
		if got := noteDrift(t, c.config, driftSpec("- `TestA`", c.implement, note)); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q; want %q", c.name, got, c.want)
		}
	}
}

// TestNoteSpecDriftWarnings_Skips: retracted notes, done and retired slices,
// and an empty or missing section are not judged. Each case changes one thing
// of the first one.
func TestNoteSpecDriftWarnings_Skips(t *testing.T) {
	test := noteTestLine("S10", "n1", "TestB")
	scope := noteScopeLine("S10", "n1", "whole module")
	failing := [2]string{"Failing tests", "- `TestA`"}
	implement := [2]string{"Implement", "change run"}
	for _, c := range []struct {
		name, status string
		sections     [][2]string
		retracted    bool
		want         []string
	}{
		{"judged", "open", [][2]string{failing, implement}, false, []string{test, scope}},
		{"retracted note", "open", [][2]string{failing, implement}, true, nil},
		{"done", "done", [][2]string{failing, implement}, false, nil},
		{"retired", "retired", [][2]string{failing, implement}, false, nil},
		{"empty Failing tests", "open", [][2]string{{"Failing tests", " \n"}, implement}, false, []string{scope}},
		{"missing Failing tests", "open", [][2]string{implement}, false, []string{scope}},
		{"empty Implement", "open", [][2]string{failing, {"Implement", " \n"}}, false, []string{test}},
		{"missing Implement", "open", [][2]string{failing}, false, []string{test}},
		{"no slice", "open", nil, false, nil},
	} {
		st, _ := specProject(t, scopeWordsConfig,
			spec{id: "S10", status: c.status, sections: c.sections, notes: []string{"TestB: whole module"}})
		if c.retracted {
			st.Index.Items[0].NoteRecords[0].RetractedAt = "2026-12-13T00:00:00Z"
		}
		got, err := NoteSpecDriftWarnings(st)
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q, %v; want %q", c.name, got, err, c.want)
		}
	}
}

// TestNoteSpecDriftWarnings_Order: lines come in item order, then note order,
// test names before scope words, and check reports them as warnings only.
func TestNoteSpecDriftWarnings_Order(t *testing.T) {
	sections := [][2]string{{"Failing tests", "- `TestA`"}, {"Implement", "change run"}}
	st, _ := specProject(t, `{"scope_words": ["whole module", "all packages"]}`,
		spec{id: "S02", sections: sections, notes: []string{"all packages, whole module: TestC and TestB", "TestC"}},
		spec{id: "S01", sections: sections, notes: []string{"TestD"}})
	want := []string{
		noteTestLine("S02", "n1", "TestC"), noteTestLine("S02", "n1", "TestB"),
		noteScopeLine("S02", "n1", "whole module"), noteScopeLine("S02", "n1", "all packages"),
		noteTestLine("S02", "n2", "TestC"), noteTestLine("S01", "n1", "TestD"),
	}
	got, err := NoteSpecDriftWarnings(st)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
	report, _, _, err := Run(st)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range want {
		if !slices.Contains(report.Warnings, line) {
			t.Errorf("warnings %q lack %q", report.Warnings, line)
		}
		if slices.Contains(report.Problems, line) {
			t.Errorf("problems %q hold the warning", report.Problems)
		}
	}
}
