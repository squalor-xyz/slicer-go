package parity

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// e2eDir holds the sign-off scenarios. LoadScenarios reads only the top of
// scenarios/, so these files run through the tests in this file alone.
const e2eDir = "scenarios/e2e"

// ownRoadmapIDLimit bounds how many of the roadmap's slice files the
// per-item read commands visit, so the run stays short on a large roadmap.
const ownRoadmapIDLimit = 8

// copyTree returns every regular file under dir as a fixture map whose keys
// are prefix plus the slash-separated path inside dir. Symlinks and other
// irregular files are left out.
func copyTree(dir, prefix string) (map[string]string, error) {
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files[prefix+filepath.ToSlash(rel)] = string(data)
		return nil
	})
	return files, err
}

// sampleSliceIDs picks up to limit item ids from the .slicer/slices/ files of
// fixture: all of them when there are few, else evenly spread ones including
// the first and the last. The order is sorted, so the choice is stable.
func sampleSliceIDs(fixture map[string]string, limit int) []string {
	var ids []string
	for p := range fixture {
		if dir, file := path.Split(p); dir == ".slicer/slices/" && strings.HasSuffix(file, ".json") {
			ids = append(ids, strings.TrimSuffix(file, ".json"))
		}
	}
	sort.Strings(ids)
	if len(ids) <= limit {
		return ids
	}
	picked := make([]string, 0, limit)
	for i := range limit {
		picked = append(picked, ids[i*(len(ids)-1)/(limit-1)])
	}
	return picked
}

// ownRoadmapCommands is the scenario's command list followed by the per-item
// reads for the sampled ids.
func ownRoadmapCommands(base [][]string, ids []string) [][]string {
	cmds := append([][]string{}, base...)
	for _, id := range ids {
		cmds = append(cmds,
			[]string{"show", id},
			[]string{"show", id, "--json"},
			[]string{"show", id, "--context"},
			[]string{"deps", id},
			[]string{"deps", id, "--json"},
		)
	}
	if len(ids) >= 2 {
		cmds = append(cmds, append([]string{"deps", "--overlap"}, ids...))
	}
	return cmds
}

func TestHarness_SampleSliceIDs(t *testing.T) {
	fixture := map[string]string{".slicer/index.json": "{}", ".slicer/slices/notes.txt": "", "x/slices/S9.json": ""}
	for i := 1; i <= 10; i++ {
		fixture[fmt.Sprintf(".slicer/slices/S%02d.json", i)] = "{}"
	}
	if got, want := strings.Join(sampleSliceIDs(fixture, 20), " "), "S01 S02 S03 S04 S05 S06 S07 S08 S09 S10"; got != want {
		t.Errorf("all ids = %q; want %q", got, want)
	}
	got := sampleSliceIDs(fixture, 4)
	if want := "S01 S04 S07 S10"; strings.Join(got, " ") != want {
		t.Errorf("sampled ids = %q; want %q", strings.Join(got, " "), want)
	}
}

func TestHarness_PySrc(t *testing.T) {
	getenv := func(v string) func(string) string {
		return func(string) string { return v }
	}
	if got, want := PySrc("/m", getenv("")), filepath.Join("/m", "../slicer/src"); got != want {
		t.Errorf("default PySrc = %q; want %q", got, want)
	}
	if got, want := PySrc("/m", getenv("rel/src")), filepath.Join("/m", "rel/src"); got != want {
		t.Errorf("relative PySrc = %q; want %q", got, want)
	}
	abs := filepath.Join(t.TempDir(), "src")
	if got := PySrc("/m", getenv(abs)); got != abs {
		t.Errorf("absolute PySrc = %q; want %q", got, abs)
	}

	// In a linked worktree with SLICER_PY_SRC unset, the Python source is the
	// one beside the main checkout: MAIN/../slicer/src, since the worktree's own
	// ../slicer/src does not exist. SLICER_PY_SRC still wins over it.
	base := t.TempDir()
	main := filepath.Join(base, "slicer-go")
	src := filepath.Join(base, "slicer", "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(main, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=parity", "-c", "user.email=parity@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	gitRun(main, "init", "-q")
	gitRun(main, "commit", "-q", "--allow-empty", "-m", "init")
	worktree := filepath.Join(main, ".worktrees", "w")
	gitRun(main, "worktree", "add", "-q", worktree)
	if got := PySrc(worktree, getenv("")); !sameDir(got, src) {
		t.Errorf("worktree PySrc = %q; want the main checkout's sibling %q", got, src)
	}
	if got, want := PySrc(worktree, getenv("rel/src")), filepath.Join(worktree, "rel/src"); got != want {
		t.Errorf("worktree relative PySrc = %q; want %q", got, want)
	}
}

// sameDir reports whether got and want name the same directory, after symbolic
// links are resolved.
func sameDir(got, want string) bool {
	g, errG := filepath.EvalSymlinks(got)
	w, errW := filepath.EvalSymlinks(want)
	return errG == nil && errW == nil && g == w
}

// The mutation journey is a clean one: slicer-go, alone, exits 0 on every
// step, so a step that stops working shows without Python.
func TestHarness_E2E_MutationJourney_CleanOnGo(t *testing.T) {
	root, err := ModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	scenario, err := LoadScenario(filepath.Join(e2eDir, "mutation.json"))
	if err != nil {
		t.Fatal(err)
	}
	outs, err := Run(scenario, BuildGo(t, root), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for i, o := range outs {
		if o.ExitCode != 0 {
			t.Errorf("step %d %q exited %d: %s%s", i+1, o.Args, o.ExitCode, o.Stdout, o.Stderr)
		}
	}
}

// Every command of the own-roadmap scenario parses: none ends in a usage
// error. The commands run on a one-item project; their results do not matter.
func TestHarness_E2E_OwnRoadmapCommands_Parse(t *testing.T) {
	root, err := ModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	scenario, err := LoadScenario(filepath.Join(e2eDir, "python-own-roadmap.json"))
	if err != nil {
		t.Fatal(err)
	}
	setup := [][]string{{"init"}, {"add", "One", "--section", "Why", "--text", "w", "--importance", "3", "--urgency", "3", "--effort", "1"}}
	cmds := append(setup, ownRoadmapCommands(scenario.Commands, []string{"S01", "S02"})...)
	outs, err := Run(Scenario{Commands: cmds}, BuildGo(t, root), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for i, o := range outs {
		if strings.HasPrefix(o.Stderr, "usage:") {
			t.Errorf("command %d %q is a usage error: %s", i+1, o.Args, o.Stderr)
		}
	}
}

// TestParity_E2E_PythonOwnRoadmap runs every read command on a copy of the
// Python slicer's own .slicer/ through both implementations, one subtest per
// command. The roadmap is the one beside SLICER_PY_SRC, so the check follows
// Python main. It skips without Python, or when the checkout has no .slicer/.
func TestParity_E2E_PythonOwnRoadmap(t *testing.T) {
	root, err := ModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	scenario, err := LoadScenario(filepath.Join(e2eDir, "python-own-roadmap.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(scenario.Fixture) != 0 {
		t.Fatal("python-own-roadmap.json must leave the fixture empty: the test copies it from the Python checkout")
	}
	python := RequirePython(t, root)
	slicerDir := filepath.Join(filepath.Dir(PySrc(root, os.Getenv)), ".slicer")
	if info, err := os.Stat(slicerDir); err != nil || !info.IsDir() {
		t.Skipf("parity: the Python checkout has no .slicer/ at %s", slicerDir)
	}
	fixture, err := copyTree(slicerDir, ".slicer/")
	if err != nil {
		t.Fatal(err)
	}
	if len(fixture) == 0 {
		t.Fatalf("%s holds no files", slicerDir)
	}
	goImpl := BuildGo(t, root)
	for _, args := range ownRoadmapCommands(scenario.Commands, sampleSliceIDs(fixture, ownRoadmapIDLimit)) {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			one := Scenario{Fixture: fixture, Commands: [][]string{args}}
			report, err := Compare(one, python, goImpl, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if report != "" {
				t.Fatalf("python and go differ\n%s", report)
			}
		})
	}
}

// TestParity_E2E_Mutation runs one project from init to done through both
// implementations: add, edit, ready, start, note, handoff, done, render, sync,
// changelog and the reads in between.
func TestParity_E2E_Mutation(t *testing.T) {
	root, err := ModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	scenario, err := LoadScenario(filepath.Join(e2eDir, "mutation.json"))
	if err != nil {
		t.Fatal(err)
	}
	python := RequirePython(t, root)
	goImpl := BuildGo(t, root)
	report, err := Compare(scenario, python, goImpl, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if report != "" {
		t.Fatalf("python and go differ\n%s", report)
	}
}
