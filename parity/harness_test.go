package parity

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// TestMain lets the test binary stand in for a slicer implementation: with
// PARITY_FAKE=1 it runs fakeSlicer instead of the tests.
func TestMain(m *testing.M) {
	if os.Getenv("PARITY_FAKE") == "1" {
		os.Exit(fakeSlicer(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func TestHarness_PositionColumnDivergence(t *testing.T) {
	oldRow := "| {{position}} | {{idcell}} | {{title}} | {{size}} | {{effort}} | {{trees}} | {{findings}} | {{status}} |\n"
	newRow := strings.Replace(oldRow, "| {{position}} ", "", 1)
	a := Outcome{Args: []string{"template", "show", "row.md", "--default"}, Stdout: oldRow, Files: map[string]string{".slicer/templates/row.md": oldRow}}
	b := Outcome{Args: a.Args, Stdout: newRow, Files: map[string]string{".slicer/templates/row.md": newRow}}
	if got := Report("python", []Outcome{a}, "go", []Outcome{b}); got != "" {
		t.Errorf("accepted default difference: %s", got)
	}
	a.Args = []string{"template", "show", "row.md"}
	b.Args = a.Args
	if got := Report("python", []Outcome{a}, "go", []Outcome{b}); got != "" {
		t.Errorf("accepted effective default difference: %s", got)
	}
	a = Outcome{Args: []string{"template", "show", "row.md", "--default", "--json"}, Stdout: fmt.Sprintf("{\n  \"name\": \"row.md\",\n  \"text\": %q\n}\n", oldRow)}
	b = Outcome{Args: a.Args, Stdout: fmt.Sprintf("{\n  \"name\": \"row.md\",\n  \"text\": %q\n}\n", newRow)}
	if got := Report("python", []Outcome{a}, "go", []Outcome{b}); got != "" {
		t.Errorf("accepted JSON default difference: %s", got)
	}
	a = Outcome{Files: map[string]string{".slicer/render/ROADMAP.md": "| # | Slice | Title |\n|---|---|---|\n| 1 | S1 | A |\n", ".slicer/render/ROADMAP.html": "<table><thead><tr><th>#</th><th>ID</th></tr></thead><tbody>\n<tr class=\"open\"><td>1</td><td>S1</td></tr>\n"}}
	b = Outcome{Files: map[string]string{".slicer/render/ROADMAP.md": "| Slice | Title |\n|---|---|\n| S1 | A |\n", ".slicer/render/ROADMAP.html": "<table><thead><tr><th>ID</th></tr></thead><tbody>\n<tr class=\"open\"><td>S1</td></tr>\n"}}
	if got := Report("python", []Outcome{a}, "go", []Outcome{b}); got != "" {
		t.Errorf("accepted roadmap difference: %s", got)
	}
	a = Outcome{Files: map[string]string{".slicer/render/ROADMAP.md": "| # | Slice | Title | Size | Effort | Trees | Findings | Status |\n|---|---|---|---|---|---|---|---|\n| Group | | | | | | | |\n"}}
	b = Outcome{Files: map[string]string{".slicer/render/ROADMAP.md": "| Slice | Title | Size | Effort | Trees | Findings | Status |\n|---|---|---|---|---|---|---|\n| Group | | | | | | |\n"}}
	if got := Report("python", []Outcome{a}, "go", []Outcome{b}); got != "" {
		t.Errorf("accepted group difference: %s", got)
	}
	oldHTML := "<table><thead><tr><th>#</th><th>ID</th></tr></thead><tbody>\n<tr class=\"open\"><td>1</td><td>S1</td></tr>\n"
	newHTML := "<table><thead><tr><th>ID</th></tr></thead><tbody>\n<tr class=\"open\"><td>S1</td></tr>\n"
	for _, action := range []string{"set", "reset"} {
		t.Run("render-"+action, func(t *testing.T) {
			prevA := Outcome{Files: map[string]string{".slicer/render/ROADMAP.html": oldHTML}}
			prevB := Outcome{Files: map[string]string{".slicer/render/ROADMAP.html": newHTML}}
			args := []string{"template", action, "row.md", "--render"}
			curA := Outcome{Args: args, Stdout: "replaced row.md\nrendered 1 file(s)\n", Files: map[string]string{".slicer/render/ROADMAP.html": oldHTML}}
			curB := Outcome{Args: args, Stdout: "replaced row.md\nrendered 2 file(s)\n", Files: map[string]string{".slicer/render/ROADMAP.html": oldHTML}}
			if got := Report("python", []Outcome{prevA, curA}, "go", []Outcome{prevB, curB}); got != "" {
				t.Errorf("accepted render count: %s", got)
			}
		})
	}
}

// ork:passes-on-base
func TestHarness_RenderCountRejectsOtherDifferences(t *testing.T) {
	old := "<th>#</th><th>ID</th>"
	newHTML := "<th>ID</th>"
	prevA := Outcome{Files: map[string]string{".slicer/render/ROADMAP.html": old}}
	prevB := Outcome{Files: map[string]string{".slicer/render/ROADMAP.html": newHTML}}
	args := []string{"template", "set", "row.md", "--render"}
	curA := Outcome{Args: args, Stdout: "replaced row.md\nrendered 1 file(s)\n", Files: map[string]string{".slicer/render/ROADMAP.html": old}}
	curB := Outcome{Args: args, Stdout: "replaced row.md\nrendered 3 file(s)\n", Files: map[string]string{".slicer/render/ROADMAP.html": old}}
	if got := Report("python", []Outcome{prevA, curA}, "go", []Outcome{prevB, curB}); !strings.Contains(got, "stdout:") {
		t.Errorf("different count not reported: %s", got)
	}
	curB.Stdout = "replaced row.md\nrendered 2 file(s)\n"
	prevB.Files = map[string]string{".slicer/render/ROADMAP.html": old}
	if got := Report("python", []Outcome{prevA, curA}, "go", []Outcome{prevB, curB}); !strings.Contains(got, "stdout:") {
		t.Errorf("unchanged HTML count not reported: %s", got)
	}
	prevB.Files = map[string]string{".slicer/render/ROADMAP.html": newHTML}
	curA.Args = []string{"template", "set", "row.md"}
	curB.Args = curA.Args
	if got := Report("python", []Outcome{prevA, curA}, "go", []Outcome{prevB, curB}); !strings.Contains(got, "stdout:") {
		t.Errorf("non-render count not reported: %s", got)
	}
	curA.Args = args
	curB.Args = args
	curB.Files = map[string]string{".slicer/render/ROADMAP.html": old, ".slicer/render/other.md": "new"}
	if got := Report("python", []Outcome{prevA, curA}, "go", []Outcome{prevB, curB}); !strings.Contains(got, "stdout:") {
		t.Errorf("additional changed file count not reported: %s", got)
	}
}

// ork:passes-on-base
func TestHarness_PositionColumnDoesNotHideOtherChanges(t *testing.T) {
	a := Outcome{Files: map[string]string{".slicer/render/ROADMAP.md": "| # | Slice | Title |\n|---|---|---|\n| 1 | S1 | A |\n"}}
	b := Outcome{Files: map[string]string{".slicer/render/ROADMAP.md": "| Slice | Title |\n|---|---|\n| S1 | B |\n"}}
	if got := Report("python", []Outcome{a}, "go", []Outcome{b}); got == "" {
		t.Error("different title was ignored")
	}
}

// fakeSlicer runs each argument as one operation, after replacing {v} with
// $PARITY_FAKE_VARIANT, and returns the exit code.
func fakeSlicer(args []string) int {
	variant := os.Getenv("PARITY_FAKE_VARIANT")
	code := 0
	for _, arg := range args {
		arg = strings.ReplaceAll(arg, "{v}", variant)
		op, value, _ := strings.Cut(arg, ":")
		switch op {
		case "out":
			fmt.Fprintln(os.Stdout, value)
		case "err":
			fmt.Fprintln(os.Stderr, value)
		case "exit":
			n, err := strconv.Atoi(value)
			if err != nil {
				return 99
			}
			code = n
		case "write":
			rel, content, _ := strings.Cut(value, "=")
			path := filepath.FromSlash(rel)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return 98
			}
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				return 98
			}
		case "cat":
			data, err := os.ReadFile(filepath.FromSlash(value))
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 97
			}
			os.Stdout.Write(data)
		case "pwd", "pwderr":
			wd, err := os.Getwd()
			if err != nil {
				return 95
			}
			if op == "pwd" {
				fmt.Fprintln(os.Stdout, wd)
			} else {
				fmt.Fprintln(os.Stderr, wd)
			}
		case "env":
			fmt.Printf("%s=%s\n", value, os.Getenv(value))
		case "run":
			// run:NAME runs NAME found on PATH and passes its output through.
			cmd := exec.Command(value)
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			if err := cmd.Run(); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 94
			}
		case "--version", "snapshot":
			// no-op; allows a command to carry these among its args
		default:
			fmt.Fprintf(os.Stderr, "fake: unknown op %q\n", arg)
			return 96
		}
	}
	return code
}

func fake(t *testing.T, name, variant string) Impl {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return Impl{Name: name, Argv: []string{exe}, Env: []string{"PARITY_FAKE=1", "PARITY_FAKE_VARIANT=" + variant}}
}

func compare(t *testing.T, s Scenario, variantA, variantB string) string {
	t.Helper()
	report, err := Compare(s, fake(t, "python", variantA), fake(t, "go", variantB), t.TempDir())
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	return report
}

func runFake(t *testing.T, s Scenario) []Outcome {
	t.Helper()
	outs, err := Run(s, fake(t, "go", "v"), filepath.Join(t.TempDir(), "root"))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(outs) != len(s.Commands) {
		t.Fatalf("Run returned %d outcomes; want %d", len(outs), len(s.Commands))
	}
	return outs
}

func TestHarness_IdenticalOutputs_Pass(t *testing.T) {
	s := Scenario{
		Fixture: map[string]string{".slicer/config.json": "{\"a\": 1}\n", "README.md": "x\n"},
		Commands: [][]string{
			{"out:hello", "err:warn"},
			{"cat:.slicer/config.json", "write:.slicer/new.json={}"},
			{"exit:2"},
		},
	}
	if report := compare(t, s, "same", "same"); report != "" {
		t.Fatalf("report = %q; want empty", report)
	}
}

func TestHarness_DifferentStdout_ReportsDiff(t *testing.T) {
	s := Scenario{Commands: [][]string{
		{"out:same"},
		{"out:one", "out:{v}", "out:three"},
		{"out:{v}"},
	}}
	want := `command 2 of 3: ["out:one" "out:{v}" "out:three"]
stdout:
--- python
+++ go
@@ -1,3 +1,3 @@
 one
-alpha
+beta
 three
`
	if report := compare(t, s, "alpha", "beta"); report != want {
		t.Fatalf("report =\n%s\nwant\n%s", report, want)
	}
}

func TestHarness_Differences_Reported(t *testing.T) {
	cases := []struct {
		name    string
		command []string
		a, b    string
		want    string
	}{
		{"exit code", []string{"exit:{v}"}, "0", "3", `command 1 of 1: ["exit:{v}"]
exit code: python 0, go 3
`},
		{"stderr", []string{"err:{v}"}, "a", "b", `command 1 of 1: ["err:{v}"]
stderr:
--- python
+++ go
@@ -1 +1 @@
-a
+b
`},
		{"file content", []string{"write:.slicer/x.json={v}"}, "a", "b", `command 1 of 1: ["write:.slicer/x.json={v}"]
file .slicer/x.json:
--- python
+++ go
@@ -1 +1 @@
-a
\ No newline at end of file
+b
\ No newline at end of file
`},
		{"file presence", []string{"write:.slicer/{v}.json=x"}, "a", "b", `command 1 of 1: ["write:.slicer/{v}.json=x"]
only in python: .slicer/a.json
only in go: .slicer/b.json
`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := Scenario{Commands: [][]string{c.command}}
			if report := compare(t, s, c.a, c.b); report != c.want {
				t.Fatalf("report =\n%s\nwant\n%s", report, c.want)
			}
		})
	}
}

func TestHarness_Report_MissingOutcome(t *testing.T) {
	one := []Outcome{{Args: []string{"x"}}}
	two := []Outcome{{Args: []string{"x"}}, {Args: []string{"y"}}}
	want := "command 2 of 2: ran in only one implementation\n"
	if got := Report("python", one, "go", two); got != want {
		t.Fatalf("report = %q; want %q", got, want)
	}
}

func TestHarness_NoPython_Skips(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "go")
	missing := filepath.Join(base, "nope")
	present := filepath.Join(base, "slicer", "src")
	if err := os.MkdirAll(filepath.Join(present, "slicer"), 0o755); err != nil {
		t.Fatal(err)
	}
	foundPython := func(string) (string, error) { return "/fake/python3", nil }
	noPython := func(string) (string, error) { return "", errors.New("not on PATH") }
	env := func(value string) func(string) string {
		return func(name string) string {
			if name == "SLICER_PY_SRC" {
				return value
			}
			return ""
		}
	}

	t.Run("missing source", func(t *testing.T) {
		_, reason := FindPython(root, env(missing), foundPython)
		if !strings.Contains(reason, "SLICER_PY_SRC") || !strings.Contains(reason, missing) {
			t.Fatalf("reason = %q; want it to name SLICER_PY_SRC and %s", reason, missing)
		}
	})
	t.Run("missing python3", func(t *testing.T) {
		_, reason := FindPython(root, env(present), noPython)
		if !strings.Contains(reason, "python3") {
			t.Fatalf("reason = %q; want it to name python3", reason)
		}
	})
	t.Run("require skips", func(t *testing.T) {
		skipped := false
		t.Run("inner", func(t *testing.T) {
			defer func() { skipped = t.Skipped() }()
			t.Setenv("SLICER_PY_SRC", missing)
			RequirePython(t, root)
		})
		if !skipped {
			t.Fatal("RequirePython did not skip when the Python source is missing")
		}
	})
}

func TestHarness_FindPython_Locates(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "go")
	src := filepath.Join(base, "slicer", "src")
	if err := os.MkdirAll(filepath.Join(src, "slicer"), 0o755); err != nil {
		t.Fatal(err)
	}
	var looked string
	lookPath := func(name string) (string, error) {
		looked = name
		return "/fake/python3", nil
	}
	want := Impl{Name: "python", Argv: []string{"/fake/python3", "-m", "slicer"}, Env: []string{"PYTHONPATH=" + src}}
	for _, value := range []string{"", "../slicer/src", src} {
		t.Run(fmt.Sprintf("SLICER_PY_SRC=%q", value), func(t *testing.T) {
			impl, reason := FindPython(root, func(string) string { return value }, lookPath)
			if reason != "" {
				t.Fatalf("reason = %q; want none", reason)
			}
			if looked != "python3" {
				t.Fatalf("looked up %q; want python3", looked)
			}
			if !reflect.DeepEqual(impl, want) {
				t.Fatalf("impl = %#v; want %#v", impl, want)
			}
		})
	}
}

func TestHarness_Run_FixtureAndSlicerTree(t *testing.T) {
	s := Scenario{
		Fixture: map[string]string{".slicer/a.json": "A", "notes.txt": "N"},
		Commands: [][]string{
			{"cat:notes.txt"},
			{"write:.slicer/sub/b.json=B", "write:other.txt=O"},
		},
	}
	outs := runFake(t, s)
	if outs[0].Stdout != "N" {
		t.Fatalf("stdout = %q; want the fixture file content %q", outs[0].Stdout, "N")
	}
	if want := map[string]string{".slicer/a.json": "A"}; !reflect.DeepEqual(outs[0].Files, want) {
		t.Fatalf("files after command 1 = %v; want %v", outs[0].Files, want)
	}
	want := map[string]string{".slicer/a.json": "A", ".slicer/sub/b.json": "B"}
	if !reflect.DeepEqual(outs[1].Files, want) {
		t.Fatalf("files after command 2 = %v; want %v", outs[1].Files, want)
	}
	if !reflect.DeepEqual(outs[1].Args, s.Commands[1]) {
		t.Fatalf("args = %q; want %q", outs[1].Args, s.Commands[1])
	}
}

func TestHarness_Run_FixedEnvironment(t *testing.T) {
	t.Setenv("PARITY_LEAK", "leaked")
	s := Scenario{Commands: [][]string{{
		"env:SLICER_NO_CODE_WARNING", "env:PARITY_LEAK", "env:PYTHONDONTWRITEBYTECODE", "env:TZ", "env:HOME",
	}}}
	want := "SLICER_NO_CODE_WARNING=1\nPARITY_LEAK=\nPYTHONDONTWRITEBYTECODE=1\nTZ=UTC\nHOME=<ROOT>\n"
	if got := runFake(t, s)[0].Stdout; got != want {
		t.Fatalf("stdout = %q; want %q", got, want)
	}
}

// TestHarness_Stubs_OnPathAndOutsideSlicer: each stub is written as an
// executable file into a directory inside the working directory but outside
// .slicer/, and that directory comes first on PATH.
func TestHarness_Stubs_OnPathAndOutsideSlicer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("stubs are shell scripts")
	}
	s := Scenario{
		Stubs:    map[string]string{"gh-stub": "#!/bin/sh\necho stub says hi\n"},
		Commands: [][]string{{"run:gh-stub"}, {"env:PATH"}},
	}
	outs := runFake(t, s)
	if want := "stub says hi\n"; outs[0].Stdout != want {
		t.Fatalf("stdout = %q; want %q", outs[0].Stdout, want)
	}
	path := strings.TrimPrefix(strings.TrimSpace(outs[1].Stdout), "PATH=")
	dir, _, ok := strings.Cut(path, string(os.PathListSeparator))
	if !ok || !strings.HasPrefix(dir, "<ROOT>/") {
		t.Fatalf("PATH = %q; want a directory inside the working directory first", path)
	}
	if strings.HasPrefix(dir, "<ROOT>/.slicer") {
		t.Fatalf("stub directory %q is inside .slicer/", dir)
	}
	for _, out := range outs {
		if len(out.Files) != 0 {
			t.Fatalf("files = %v; want none: the stubs stay out of .slicer/", out.Files)
		}
	}
}

func TestHarness_Stubs_ModeExecutable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes")
	}
	root := filepath.Join(t.TempDir(), "root")
	s := Scenario{Stubs: map[string]string{"tool": "#!/bin/sh\n"}, Commands: [][]string{{"out:x"}}}
	if _, err := Run(s, fake(t, "go", "v"), root); err != nil {
		t.Fatalf("Run: %v", err)
	}
	var found string
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() == "tool" {
			found = p
		}
		return nil
	})
	if found == "" {
		t.Fatal("the stub file was not written inside the working directory")
	}
	info, err := os.Stat(found)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("stub mode = %v; want 0755", info.Mode().Perm())
	}
}

func TestHarness_Stubs_LoadScenarioValidatesNames(t *testing.T) {
	dir := t.TempDir()
	write := func(content string) string {
		path := filepath.Join(dir, "s.json")
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	got, err := LoadScenario(write(`{"stubs": {"gh": "#!/bin/sh\n"}, "commands": [["x"]]}`))
	if err != nil {
		t.Fatalf("LoadScenario: %v", err)
	}
	if want := map[string]string{"gh": "#!/bin/sh\n"}; !reflect.DeepEqual(got.Stubs, want) {
		t.Fatalf("stubs = %v; want %v", got.Stubs, want)
	}
	for _, name := range []string{"", ".", "..", "a/b", `a\\b`} {
		content := `{"stubs": {"` + name + `": "x"}, "commands": [["x"]]}`
		if _, err := LoadScenario(write(content)); err == nil {
			t.Errorf("stub name %q was accepted; want an error", name)
		}
	}
}

// TestHarness_Symlinks_CreatedBeforeCommands: each symlink is created in the
// working directory, after the fixture and before the first command, pointing
// at its target.
func TestHarness_Symlinks_CreatedBeforeCommands(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges")
	}
	s := Scenario{
		Fixture:  map[string]string{"real/f.txt": "through the link\n"},
		Symlinks: map[string]string{"link": "real", "sub/up": "../real"},
		Commands: [][]string{{"cat:link/f.txt"}, {"cat:sub/up/f.txt"}},
	}
	outs := runFake(t, s)
	for i, out := range outs {
		if want := "through the link\n"; out.Stdout != want {
			t.Errorf("command %d stdout = %q; want %q", i, out.Stdout, want)
		}
	}
}

func TestHarness_Symlinks_LoadScenarioValidates(t *testing.T) {
	dir := t.TempDir()
	write := func(content string) string {
		path := filepath.Join(dir, "s.json")
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	got, err := LoadScenario(write(`{"symlinks": {"a/link": "../real"}, "commands": [["x"]]}`))
	if err != nil {
		t.Fatalf("LoadScenario: %v", err)
	}
	if want := map[string]string{"a/link": "../real"}; !reflect.DeepEqual(got.Symlinks, want) {
		t.Fatalf("symlinks = %v; want %v", got.Symlinks, want)
	}
	for _, links := range []string{
		`{"": "t"}`, `{"/abs": "t"}`, `{"../out": "t"}`, `{"a\\b": "t"}`, // bad link path
		`{"l": ""}`, `{"l": "/abs"}`, `{"l": "../out"}`, `{"a/l": "../../out"}`, `{"l": "a\\b"}`, // bad target
	} {
		content := `{"symlinks": ` + links + `, "commands": [["x"]]}`
		if _, err := LoadScenario(write(content)); err == nil {
			t.Errorf("symlinks %s was accepted; want an error", links)
		}
	}
}

func TestHarness_TempPaths_Normalised(t *testing.T) {
	outs := runFake(t, Scenario{Commands: [][]string{{"pwd", "pwderr"}}})
	if outs[0].Stdout != "<ROOT>\n" || outs[0].Stderr != "<ROOT>\n" {
		t.Fatalf("stdout = %q, stderr = %q; want %q for both", outs[0].Stdout, outs[0].Stderr, "<ROOT>\n")
	}
}

// TestHarness_LogTimestamps_Normalised: history lines carry the wall-clock
// time each implementation ran at, so the "when" of .slicer/log.jsonl is
// compared as <WHEN>; the rest of the line still counts.
func TestHarness_LogTimestamps_Normalised(t *testing.T) {
	s := Scenario{Commands: [][]string{{`write:.slicer/log.jsonl={"when": "2026-12-0{v}T01:02:03Z", "item": "S01"}`}}}
	if report := compare(t, s, "1", "2"); report != "" {
		t.Fatalf("report = %q; want empty", report)
	}
	literal := Scenario{Commands: [][]string{{`write:.slicer/log.jsonl={"when": "2026-12-05T01:02:03Z", "item": "S01"}`}}}
	got := runFake(t, literal)[0].Files[".slicer/log.jsonl"]
	if want := `{"when": "<WHEN>", "item": "S01"}`; got != want {
		t.Fatalf("log.jsonl = %q; want %q", got, want)
	}
	other := Scenario{Commands: [][]string{{`write:.slicer/log.jsonl={"when": "2026-12-01T01:02:03Z", "item": "S0{v}"}`}}}
	if report := compare(t, other, "1", "2"); report == "" {
		t.Fatal("a difference outside the timestamp was not reported")
	}
}

// TestHarness_ClaimTimestamps_Normalised: a claim records the wall-clock time
// each implementation started it, so the claim "at" of .slicer/index.json is
// compared as <WHEN>; the rest of the file, a note's created_at included,
// still counts.
func TestHarness_ClaimTimestamps_Normalised(t *testing.T) {
	s := Scenario{Commands: [][]string{{`write:.slicer/index.json={"claim": {"owner": "ann", "at": "2026-12-0{v}T01:02:03Z"}}`}}}
	if report := compare(t, s, "1", "2"); report != "" {
		t.Fatalf("report = %q; want empty", report)
	}
	literal := Scenario{Commands: [][]string{{`write:.slicer/index.json={"at": "2026-12-05T01:02:03Z"}`}}}
	if got, want := runFake(t, literal)[0].Files[".slicer/index.json"], `{"at": "<WHEN>"}`; got != want {
		t.Fatalf("index.json = %q; want %q", got, want)
	}
	for _, other := range []string{
		`write:.slicer/index.json={"claim": {"owner": "{v}", "at": "2026-12-01T01:02:03Z"}}`,
		`write:.slicer/index.json={"created_at": "2026-12-0{v}T01:02:03Z"}`,
	} {
		if report := compare(t, Scenario{Commands: [][]string{{other}}}, "1", "2"); report == "" {
			t.Errorf("%s: a difference outside the claim timestamp was not reported", other)
		}
	}
}

// TestHarness_ClaimTimestamps_NormalisedInStdout: a claim's "at" in stdout
// JSON is normalised, so two runs with different seconds produce matching
// stdout output.
func TestHarness_ClaimTimestamps_NormalisedInStdout(t *testing.T) {
	s := Scenario{Commands: [][]string{{`out:{"claim":{"owner":"ann","at":"2026-12-0{v}T01:02:03Z"}}`}}}
	if report := compare(t, s, "1", "2"); report != "" {
		t.Fatalf("report = %q; want empty (claim at normalised in stdout)", report)
	}
	// A different owner is still a difference.
	owner := Scenario{Commands: [][]string{{`out:{"claim":{"owner":"{v}","at":"2026-12-05T01:02:03Z"}}`}}}
	if report := compare(t, owner, "1", "2"); report == "" {
		t.Fatal("a different claim owner was not reported")
	}
}

// TestHarness_ReadyTimestamp_NormalisedInStdout: `show` prints when a slice was
// marked ready as "Ready: true (BY, TIME)"; the time is the wall clock of each
// run, so it is compared as <WHEN>. The owner and the rest of the line count.
func TestHarness_ReadyTimestamp_NormalisedInStdout(t *testing.T) {
	s := Scenario{Commands: [][]string{{`out:Ready: true (ann, 2026-12-0{v}T01:02:03Z)`}}}
	if report := compare(t, s, "1", "2"); report != "" {
		t.Fatalf("report = %q; want empty (ready time normalised in stdout)", report)
	}
	for _, other := range []string{
		`out:Ready: true ({v}, 2026-12-05T01:02:03Z)`,
		`out:Ready: true (ann, 2026-12-0{v}T01:02:03Z) extra`,
		`out:Date: 2026-12-0{v}T01:02:03Z`,
		`out:Ready: false (ann, 2026-12-0{v}T01:02:03Z)`,
	} {
		if report := compare(t, Scenario{Commands: [][]string{{other}}}, "1", "2"); report == "" {
			t.Errorf("%s: a difference outside the ready time was not reported", other)
		}
	}
}

// TestHarness_ClaimTimestamps_NormalisedInSliceFiles: the "at" of a claim in
// every .slicer JSON file is normalised, so differing seconds do not diff.
func TestHarness_ClaimTimestamps_NormalisedInSliceFiles(t *testing.T) {
	s := Scenario{Commands: [][]string{{`write:.slicer/other.json={"claim":{"owner":"ann","at":"2026-12-0{v}T01:02:03Z"}}`}}}
	if report := compare(t, s, "1", "2"); report != "" {
		t.Fatalf("report = %q; want empty (claim at normalised in all .slicer files)", report)
	}
	// A different claim owner is still a difference.
	owner := Scenario{Commands: [][]string{{`write:.slicer/other.json={"claim":{"owner":"{v}","at":"2026-12-05T01:02:03Z"}}`}}}
	if report := compare(t, owner, "1", "2"); report == "" {
		t.Fatal("a different claim owner was not reported")
	}
}

func TestHarness_CommitRenderKeyDropped(t *testing.T) {
	s := Scenario{Commands: [][]string{{"err:'x' is not a config key; the top-level keys are version, relay_contract{v}"}}}
	if report := compare(t, s, "", ", scope_words, commit_render"); report != "" {
		t.Errorf("report = %q; want empty", report)
	}
}

// TestHarness_GoOnlyConfigKey_Dropped: the unknown-key error of slicer-go lists
// scope_words, which Python does not have; it is dropped from Go's stdout and
// stderr only, and only from that list.
func TestHarness_GoOnlyConfigKey_Dropped(t *testing.T) {
	const list = `'x' is not a config key; the top-level keys are version, relay_contract{v}`
	for _, command := range []string{
		"err:error: " + list,
		`out:{"message": "` + list + `"}`,
		"err:'x' is not a config key that can be set; the top-level keys are version, relay_contract{v}",
	} {
		s := Scenario{Commands: [][]string{{command}}}
		if report := compare(t, s, "", ", scope_words"); report != "" {
			t.Errorf("%s: report = %q; want empty", command, report)
		}
		if report := compare(t, s, ", scope_words", ""); report == "" {
			t.Errorf("%s: the key in Python's list was not reported", command)
		}
		if report := compare(t, s, "", ", other_words"); report == "" {
			t.Errorf("%s: another extra key was not reported", command)
		}
	}
	s := Scenario{Commands: [][]string{{"out:keys: relay_contract{v}"}}}
	if report := compare(t, s, "", ", scope_words"); report == "" {
		t.Error("the key outside the unknown-key list was not reported")
	}
}

// checkLint is the S128 Check lint as slicer-go prints it. Python 1.24.0 does
// not have it.
const checkLint = "S01 / Check: a line holds 2 backticked commands (`go test ./missing/ ./new/ -run TestGhost`, `go vet`); a runner such as ork runs only the first, so give each command its own line"

// TestHarness_CheckLintWarning_Dropped: slicer-go's S128 lint is dropped from
// Go's output as a text warn line and as an element of the --json warnings
// array, first, middle or last; Python's copy and other Check warnings stay.
func TestHarness_CheckLintWarning_Dropped(t *testing.T) {
	cases := []struct{ name, python, goOut string }{
		{"text", "keep", "keep\nwarn: " + checkLint},
		{"indented json first", "{\n  \"warnings\": [\n    \"b\"\n  ]\n}",
			"{\n  \"warnings\": [\n    \"" + checkLint + "\",\n    \"b\"\n  ]\n}"},
		{"indented json middle", "{\n  \"warnings\": [\n    \"a\",\n    \"b\"\n  ]\n}",
			"{\n  \"warnings\": [\n    \"a\",\n    \"" + checkLint + "\",\n    \"b\"\n  ]\n}"},
		{"indented json last", "{\n  \"warnings\": [\n    \"a\"\n  ]\n}",
			"{\n  \"warnings\": [\n    \"a\",\n    \"" + checkLint + "\"\n  ]\n}"},
		{"indented json only", "{\n  \"warnings\": []\n}",
			"{\n  \"warnings\": [\n    \"" + checkLint + "\"\n  ]\n}"},
		{"compact json only", `{"warnings":[]}`, `{"warnings":["` + checkLint + `"]}`},
		{"compact json first", `{"warnings":["b"]}`, `{"warnings":["` + checkLint + `","b"]}`},
		{"compact json middle", `{"warnings":["a","b"]}`, `{"warnings":["a","` + checkLint + `","b"]}`},
		{"compact json last", `{"warnings":["a"]}`, `{"warnings":["a","` + checkLint + `"]}`},
	}
	for _, stream := range []string{"out", "err"} {
		s := Scenario{Commands: [][]string{{stream + ":{v}"}}}
		for _, c := range cases {
			if report := compare(t, s, c.python, c.goOut); report != "" {
				t.Errorf("%s %s: report = %q; want empty", stream, c.name, report)
			}
		}
		if report := compare(t, s, "keep\nwarn: "+checkLint, "keep"); report == "" {
			t.Errorf("%s: the lint line in Python's output was not reported", stream)
		}
		other := "warn: S01 / Check: a line holds 2 backticked commands (`go vet`)"
		if report := compare(t, s, "keep", "keep\n"+other); report == "" {
			t.Errorf("%s: a Check warning that is not the S128 lint was dropped", stream)
		}
	}
}

func TestHarness_VersionToken_Normalised(t *testing.T) {
	s := Scenario{Commands: [][]string{{"--version", "out:slicer {v}"}}}
	if report := compare(t, s, "1.4.2", "0.0.0-dev"); report != "" {
		t.Fatalf("report = %q; want empty", report)
	}
	if got := runFake(t, Scenario{Commands: [][]string{{"--version", "out:slicer 1.4.2"}}})[0].Stdout; got != "slicer <VERSION>\n" {
		t.Fatalf("stdout = %q; want %q", got, "slicer <VERSION>\n")
	}
}

func TestHarness_VersionToken_OnlyForVersionCommand(t *testing.T) {
	// Without --version, "slicer 3 slices ready" stays unchanged.
	if got := runFake(t, Scenario{Commands: [][]string{{"out:slicer 3 slices ready"}}})[0].Stdout; got != "slicer 3 slices ready\n" {
		t.Fatalf("stdout = %q; want %q", got, "slicer 3 slices ready\n")
	}
	// Two implementations printing "slicer 3" and "slicer 4" for a
	// non-version command should report a difference.
	s := Scenario{Commands: [][]string{{"out:slicer {v}"}}}
	if report := compare(t, s, "3", "4"); report == "" {
		t.Fatal("expected non-empty report for differing version numbers without --version")
	}
}

// TestHarness_SnapshotStamps_Normalised: a snapshot names the slicer version
// that built it, and each part fingerprint hashes that version with file times
// and file numbers, so both are compared as placeholders. A null fingerprint,
// every other key and another command's output still count.
func TestHarness_SnapshotStamps_Normalised(t *testing.T) {
	indented := `out:{"slicer": "1.{v}.0", "fingerprint": "00000000000{v}"}`
	compact := `out:{"slicer":"1.{v}.0","fingerprint":"00000000000{v}"}`
	s := Scenario{Commands: [][]string{{"snapshot", indented, compact}}}
	if report := compare(t, s, "1", "2"); report != "" {
		t.Fatalf("report = %q; want empty", report)
	}
	want := `{"slicer": "<VERSION>", "fingerprint": "<FINGERPRINT>"}` + "\n" +
		`{"slicer":"<VERSION>","fingerprint":"<FINGERPRINT>"}` + "\n"
	literal := Scenario{Commands: [][]string{{"snapshot",
		`out:{"slicer": "1.4.2", "fingerprint": "0123456789ab"}`, `out:{"slicer":"1.4.2","fingerprint":"0123456789ab"}`}}}
	if got := runFake(t, literal)[0].Stdout; got != want {
		t.Fatalf("stdout = %q; want %q", got, want)
	}
	for _, c := range []struct {
		command []string
		a, b    string
	}{
		{[]string{"snapshot", `out:{"fingerprint": {v}}`}, `null`, `"000000000001"`},
		{[]string{"snapshot", `out:{"revision": "00000000000{v}"}`}, "1", "2"},
		{[]string{"snapshot", `out:{"contract": {v}}`}, "1", "2"},
		{[]string{`out:{"slicer": "{v}"}`}, "1", "2"},
		{[]string{`out:{"fingerprint": "00000000000{v}"}`}, "1", "2"},
	} {
		if report := compare(t, Scenario{Commands: [][]string{c.command}}, c.a, c.b); report == "" {
			t.Errorf("%q: a difference that counts was not reported", c.command)
		}
	}
}

func TestHarness_LoadScenario_ParsesAndValidates(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	good := write("good.json", `{"fixture": {"a/b.txt": "x"}, "commands": [["--version"], []]}`)
	got, err := LoadScenario(good)
	if err != nil {
		t.Fatalf("LoadScenario: %v", err)
	}
	want := Scenario{Fixture: map[string]string{"a/b.txt": "x"}, Commands: [][]string{{"--version"}, {}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("scenario = %#v; want %#v", got, want)
	}
	for name, content := range map[string]string{
		"unknown field":     `{"fixture": {}, "commands": [["x"]], "extra": 1}`,
		"parent path":       `{"fixture": {"../x": "x"}, "commands": [["x"]]}`,
		"absolute path":     `{"fixture": {"/x": "x"}, "commands": [["x"]]}`,
		"no commands":       `{"fixture": {}}`,
		"trailing data":     `{"fixture": {}, "commands": [["x"]]} {}`,
		"not an object":     `[]`,
		"empty fixture key": `{"fixture": {"": "x"}, "commands": [["x"]]}`,
	} {
		t.Run(name, func(t *testing.T) {
			path := write("bad.json", content)
			if _, err := LoadScenario(path); err == nil {
				t.Fatalf("LoadScenario(%s) succeeded; want an error", content)
			}
		})
	}
}

func TestHarness_LoadScenarios_SortedByName(t *testing.T) {
	dir := t.TempDir()
	if _, err := LoadScenarios(dir); err == nil {
		t.Fatal("LoadScenarios on an empty directory succeeded; want an error")
	}
	for _, name := range []string{"zeta.json", "alpha.json", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(`{"commands": [["x"]]}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := LoadScenarios(dir)
	if err != nil {
		t.Fatalf("LoadScenarios: %v", err)
	}
	var names []string
	for _, s := range got {
		names = append(names, s.Name)
	}
	if want := []string{"alpha", "zeta"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("names = %q; want %q", names, want)
	}
}

func TestHarness_UnifiedDiff_Hunks(t *testing.T) {
	var a, b strings.Builder
	for i := 1; i <= 12; i++ {
		fmt.Fprintf(&a, "%d\n", i)
		switch i {
		case 1:
			b.WriteString("one\n")
		case 12:
			b.WriteString("twelve\n")
		default:
			fmt.Fprintf(&b, "%d\n", i)
		}
	}
	want := "--- p\n+++ q\n@@ -1,4 +1,4 @@\n-1\n+one\n 2\n 3\n 4\n@@ -9,4 +9,4 @@\n 9\n 10\n 11\n-12\n+twelve\n"
	if got := unifiedDiff("p", "q", a.String(), b.String()); got != want {
		t.Fatalf("diff =\n%s\nwant\n%s", got, want)
	}
	if got, want := unifiedDiff("p", "q", "", "x\n"), "--- p\n+++ q\n@@ -0,0 +1 @@\n+x\n"; got != want {
		t.Fatalf("insert diff = %q; want %q", got, want)
	}
	if got := unifiedDiff("p", "q", "same\n", "same\n"); got != "" {
		t.Fatalf("equal diff = %q; want empty", got)
	}
}

// TestParity runs every scenario under scenarios/ through the Python slicer
// and slicer-go. It skips when the Python source or python3 is missing.
func TestParity(t *testing.T) {
	root, err := ModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	scenarios, err := LoadScenarios(filepath.Join(root, "parity", "scenarios"))
	if err != nil {
		t.Fatal(err)
	}
	python := RequirePython(t, root)
	goImpl := BuildGo(t, root)
	for _, s := range scenarios {
		t.Run(s.Name, func(t *testing.T) {
			report, err := Compare(s.Scenario, python, goImpl, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if report != "" {
				t.Fatalf("scenario %s: python and go differ\n%s", s.Name, report)
			}
		})
	}
}

func TestNormaliseChoices_QuotedAndBare_Equal(t *testing.T) {
	quoted := "error: invalid choice: 'x' (choose from 'a', 'b')\n"
	bare := "error: invalid choice: 'x' (choose from a, b)\n"
	if normaliseChoices(quoted) != normaliseChoices(bare) {
		t.Fatalf("quoted %q and bare %q differ", normaliseChoices(quoted), normaliseChoices(bare))
	}
}
