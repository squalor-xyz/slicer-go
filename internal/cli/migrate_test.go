package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/legacy"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// legacyProject is a new directory holding the legacy fixture tree in dir.
func legacyProject(t *testing.T, dir string) string {
	t.Helper()
	root := resolved(t, t.TempDir())
	src := os.DirFS(filepath.Join("..", "legacy", "testdata", "legacy"))
	if err := os.CopyFS(filepath.Join(root, filepath.FromSlash(dir)), src); err != nil {
		t.Fatal(err)
	}
	return root
}

// oneSliceTree writes a legacy tree of one slice, S1, with the given index
// status, as the whole of root/docs/slices.
func oneSliceTree(t *testing.T, root, status, lead string) {
	t.Helper()
	dir := filepath.Join(root, "docs", "slices")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "README.md"), "# Pass 1\n\n"+legacy.TableHeader+"\n"+legacy.TableSep+
		"\n| [S1](S1.md) | one | S | a | x | "+status+" |\n")
	writeFile(t, filepath.Join(dir, "S1.md"), "# S1 — one\n\n"+lead+"**Findings:** x · **Size: S** · **Tree:** a\n")
}

func fixtureReport(source string) string {
	return "source     " + source + "\n" +
		"index      4 passes, 5 group rows, 14 items, next id S15\n" +
		"status     done 8 · — 3 · parked 2 · later 1\n" +
		"sizes      M 7 · S 3 · L 2 · M [OWNER] 2\n" +
		"slices     14 parsed, 15 round-trip byte-identical\n" +
		"sections   2 off-schema: Code review (same slice) 1, What landed 1\n" +
		"depends    1 edges\n" +
		"reconcile  13 title, 0 findings, 0 trees differences - both sides kept\n"
}

func TestMigrate_Command_WritesTheRoadmap(t *testing.T) {
	root := legacyProject(t, "docs/slices")
	base := filepath.Join(root, store.DirName)
	want := fixtureReport(filepath.Join(root, "docs", "slices")) + "wrote      20 files under " + base + "\n"
	if code, out, errOut := run(t, "migrate", "--root", root); code != 0 || out != want || errOut != "" {
		t.Fatalf("migrate = %d, %q, %q\nwant %q", code, out, errOut, want)
	}
	for _, rel := range []string{"config.json", "index.json", "templates/slice.md", "templates/roadmap.md",
		"templates/row.md", "templates/relay-brief.md", "slices/S09.json", "slices/done/S01.json"} {
		if !exists(filepath.Join(base, filepath.FromSlash(rel))) {
			t.Errorf("no %s", rel)
		}
	}
	for _, rel := range []string{"render", "log.jsonl", "slices/S01.json", "slices/done/S09.json"} {
		if exists(filepath.Join(base, filepath.FromSlash(rel))) {
			t.Errorf("migrate wrote %s", rel)
		}
	}
	if ix := readIndex(t, root); len(ix.Items) != 14 || ix.NextID != 15 {
		t.Errorf("index: %d items, next %d", len(ix.Items), ix.NextID)
	}
	mustRun(t, "render", "--root", root)
	mustRun(t, "check", "--root", root)
}

func TestMigrate_Command_DryRun(t *testing.T) {
	root := legacyProject(t, "docs/slices")
	want := fixtureReport(filepath.Join(root, "docs", "slices")) +
		"would write .slicer/ under " + root + " (nothing written)\n"
	// A dry run renders nothing, so --render is accepted and ignored.
	if code, out, errOut := run(t, "migrate", "--dry-run", "--render", "--root", root); code != 0 || out != want || errOut != "" {
		t.Errorf("migrate --dry-run = %d, %q, %q\nwant %q", code, out, errOut, want)
	}
	if exists(filepath.Join(root, store.DirName)) {
		t.Error("--dry-run created .slicer/")
	}
}

func TestMigrate_Command_From(t *testing.T) {
	root := legacyProject(t, "old/tree")
	source := filepath.Join(root, "old", "tree")
	for _, from := range []string{"old/tree", source} {
		out := mustRun(t, "migrate", "--from", from, "--dry-run", "--root", root)
		if !strings.HasPrefix(out, fixtureReport(source)) {
			t.Errorf("--from %s: %q", from, out)
		}
	}
}

func TestMigrate_Command_JSON(t *testing.T) {
	root := legacyProject(t, "docs/slices")
	doc := jsonOf(t, mustRun(t, "migrate", "--json", "--render", "--root", root))
	for key, want := range map[string]any{"items": 14.0, "roundtrip_ok": 15.0, "next_id": "S15"} {
		if doc[key] != want {
			t.Errorf("%s = %v, want %v", key, doc[key], want)
		}
	}
	if !exists(filepath.Join(root, store.DirName, store.RenderDirName, "ROADMAP.md")) {
		t.Error("--render rendered nothing")
	}
}

func TestMigrate_Command_Problems(t *testing.T) {
	root := resolved(t, t.TempDir())
	oneSliceTree(t, root, "done", "**Parked** for now.\n\n")
	// Under --render --strict a refusal prints nothing at all, as Python.
	if code, out, errOut := run(t, "migrate", "--render", "--strict", "--root", root); code != 1 || out != "" || errOut != "" {
		t.Errorf("strict = %d, %q, %q", code, out, errOut)
	}
	if exists(filepath.Join(root, store.DirName)) {
		t.Fatal("a refused strict migration left .slicer/")
	}
	tail := "reconcile  0 title, 0 findings, 0 trees differences - both sides kept\n" +
		"warn       S1: prose says 'parked' but the index says 'done'; index wins\n" +
		"PROBLEM    S1: status 'done' disagrees with its location (open)\n" +
		"refusing to write: fix the problems above, or re-run with --dry-run to inspect\n"
	for _, args := range [][]string{nil, {"--dry-run"}, {"--render"}} {
		code, out, errOut := run(t, append([]string{"migrate", "--root", root}, args...)...)
		if code != 1 || !strings.HasSuffix(out, tail) || errOut != "" {
			t.Errorf("%q = %d, %q, %q", args, code, out, errOut)
		}
		if exists(filepath.Join(root, store.DirName)) {
			t.Fatalf("%q wrote .slicer/", args)
		}
	}
}

func TestMigrate_Command_ExistingRoadmap(t *testing.T) {
	root := legacyProject(t, "docs/slices")
	mustRun(t, "init", "--root", root)
	// An initialised project without items is the init-then-migrate path.
	mustRun(t, "migrate", "--root", root)
	base := filepath.Join(root, store.DirName)
	before := slicerTree(t, root)
	code, out, _ := run(t, "migrate", "--json", "--root", root)
	want := base + " already has a roadmap (14 items); migrate would replace it " +
		"-- pass --force to overwrite, or --dry-run to preview"
	if c, message := errorOf(t, out); code != 2 || c != "already_exists" || message != want {
		t.Errorf("migrate over a roadmap = %d, %s %q", code, c, message)
	}
	unchangedTree(t, root, before, "a refused migrate")
	mustRun(t, "migrate", "--dry-run", "--root", root)
	unchangedTree(t, root, before, "migrate --dry-run")
	oneSliceTree(t, root, "—", "")
	mustRun(t, "migrate", "--force", "--root", root)
	if n := len(readIndex(t, root).Items); n != 1 {
		t.Errorf("--force left %d items", n)
	}
}

// The existing config governs the migration, so it is read and kept.
func TestMigrate_Command_UsesTheProjectConfig(t *testing.T) {
	root := legacyProject(t, "docs/slices")
	writeFile(t, filepath.Join(root, store.DirName, store.ConfigName), `{"done_dir": "finished"}`+"\n")
	dir := filepath.Join(root, "docs", "slices")
	if err := os.Rename(filepath.Join(dir, "done"), filepath.Join(dir, "finished")); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "migrate", "--root", root)
	if !exists(filepath.Join(root, store.DirName, store.SlicesDirName, "finished", "S01.json")) {
		t.Error("done_dir of the existing config was not used")
	}
}

func TestMigrate_Command_Strict(t *testing.T) {
	root := legacyProject(t, "docs/slices")
	code, out, errOut := run(t, "migrate", "--render", "--strict", "--root", root)
	head := fixtureReport(filepath.Join(root, "docs", "slices")) +
		"wrote      20 files under " + filepath.Join(root, store.DirName) + "\nrendered "
	if code != 0 || !strings.HasPrefix(out, head) || !strings.HasSuffix(out, " file(s)\n") || errOut != "" {
		t.Fatalf("migrate --render --strict = %d, %q, %q", code, out, errOut)
	}
	mustRun(t, "check", "--root", root)

	code, out, errOut = run(t, "migrate", "--force", "--render", "--strict", "--json", "--root", root)
	if code != 0 || errOut != "" || jsonOf(t, out)["items"] != 14.0 {
		t.Errorf("strict --json = %d, %q, %q", code, out, errOut)
	}
}

// A render that cannot be written takes the whole migration back: the old
// files return, new ones go.
func TestMigrate_Strict_RenderFailure_RestoresTheProject(t *testing.T) {
	root := legacyProject(t, "docs/slices")
	mustRun(t, "init", "--root", root)
	blocked := filepath.Join(root, store.DirName, store.RenderDirName, "ROADMAP.md")
	if err := os.MkdirAll(blocked, 0o777); err != nil {
		t.Fatal(err)
	}
	before := slicerTree(t, root)
	code, out, errOut := run(t, "migrate", "--render", "--strict", "--root", root)
	if code == 0 || out != "" || !strings.HasPrefix(errOut, "slicer: ") || !strings.Contains(errOut, "ROADMAP.md") {
		t.Errorf("strict migrate = %d, %q, %q", code, out, errOut)
	}
	unchangedTree(t, root, before, "a failed strict migrate")
}

func TestMigrate_Strict_RenderFailure_RemovesANewDirectory(t *testing.T) {
	root := legacyProject(t, "docs/slices")
	var wroteState bool
	writeRender = func(map[string][]byte, string, *render.Diff) ([]string, error) {
		wroteState = exists(filepath.Join(root, store.DirName, store.IndexName))
		return nil, &serr.SlicerError{Code: "render", Message: "boom"}
	}
	t.Cleanup(func() { writeRender = render.WriteAtomic })
	code, out, errOut := run(t, "migrate", "--render", "--strict", "--root", root)
	if code == 0 || out != "" || errOut != "slicer: boom\n" {
		t.Errorf("strict migrate = %d, %q, %q", code, out, errOut)
	}
	if !wroteState {
		t.Error("the render ran before the state was written")
	}
	if exists(filepath.Join(root, store.DirName)) {
		t.Error("the new .slicer/ stayed")
	}
}

// Without --strict the migration stays and only the render is reported.
func TestMigrate_Command_RenderFailure(t *testing.T) {
	root := legacyProject(t, "docs/slices")
	mustRun(t, "init", "--root", root)
	if err := os.MkdirAll(filepath.Join(root, store.DirName, store.RenderDirName, "ROADMAP.md"), 0o777); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run(t, "migrate", "--render", "--root", root)
	if code != 1 || !strings.Contains(out, "wrote      20 files") ||
		!strings.Contains(errOut, "slicer: saved, but render failed: ") {
		t.Errorf("migrate --render = %d, %q, %q", code, out, errOut)
	}
	if n := len(readIndex(t, root).Items); n != 14 {
		t.Errorf("%d items", n)
	}
}

func TestMigrate_Command_StrictNeedsRender(t *testing.T) {
	root := legacyProject(t, "docs/slices")
	for _, args := range [][]string{{"--strict"}, {"--strict", "--render", "--dry-run"}} {
		code, _, errOut := run(t, append([]string{"migrate", "--root", root}, args...)...)
		if code != 2 || errOut != "slicer: --strict has no effect without --render\n" {
			t.Errorf("%q = %d, %q", args, code, errOut)
		}
	}
}

// Creating a roadmap belongs to the named directory, never to a project above
// it: nothing of the ancestor is locked, healed or changed.
func TestMigrate_Command_IgnoresAnAncestorProject(t *testing.T) {
	outer := resolved(t, t.TempDir())
	mustRun(t, "init", "--root", outer)
	before := slicerTree(t, outer)
	root := filepath.Join(outer, "inner")
	oneSliceTree(t, root, "—", "")
	t.Setenv(store.LockTimeoutEnv, "0")
	release, err := store.FileLock(filepath.Join(outer, store.DirName, store.LockName), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	mustRun(t, "migrate", "--root", root)
	unchangedTree(t, outer, before, "a migration below the project")
	if n := len(readIndex(t, root).Items); n != 1 {
		t.Errorf("%d items", n)
	}
}

func TestMigrate_Command_LocksAConfiguredProject(t *testing.T) {
	root := legacyProject(t, "docs/slices")
	mustRun(t, "init", "--root", root)
	t.Setenv(store.LockTimeoutEnv, "0")
	if !lockingWorks(t, root) {
		t.Skip("no flock on this platform; locking is a no-op, as in Python")
	}
	release, err := store.FileLock(filepath.Join(root, store.DirName, store.LockName), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	// A dry run reads the config and the index, so it waits for a writer too.
	for _, args := range [][]string{nil, {"--dry-run"}} {
		code, out, _ := run(t, append([]string{"migrate", "--json", "--root", root}, args...)...)
		if code == 0 {
			t.Errorf("%q under a held lock = 0, %q", args, out)
			continue
		}
		if c, _ := errorOf(t, out); c != "locked" {
			t.Errorf("%q under a held lock = %d, %s", args, code, c)
		}
	}
}

func TestMigrate_Command_MergeInProgress(t *testing.T) {
	root := legacyProject(t, "docs/slices")
	var asked []string
	old := requireNoMerge
	requireNoMerge = func(dir string) error {
		asked = append(asked, dir)
		return &serr.SlicerError{Code: "state", Message: "merge in progress"}
	}
	t.Cleanup(func() { requireNoMerge = old })
	code, out, _ := run(t, "migrate", "--json", "--root", root)
	if c, _ := errorOf(t, out); code == 0 || c != "state" {
		t.Errorf("migrate during a merge = %d, %s", code, c)
	}
	if exists(filepath.Join(root, store.DirName)) {
		t.Error("migrate wrote during a merge")
	}
	mustRun(t, "migrate", "--dry-run", "--root", root)
	if !slices.Equal(asked, []string{root}) {
		t.Errorf("merge probe asked for %q", asked)
	}
}
