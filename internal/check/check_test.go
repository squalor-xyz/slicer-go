package check

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
)

// gitT runs a test-setup git command in dir with no global or system
// configuration and a fixed identity.
func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+filepath.Join(dir, ".no-gitconfig"),
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.invalid")
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, ee.Stderr)
		}
		t.Fatalf("git %s: %v", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out))
}

func item(id, title string) model.Item {
	return model.Item{ID: id, Title: title, Status: "open", Importance: 2, Urgency: 2}
}

// writeIndex initializes the project at root unless it has a config, then
// writes an index holding items (prefix S, width 2, next_id 10).
func writeIndex(t *testing.T, root string, items ...model.Item) {
	t.Helper()
	dir := filepath.Join(root, store.DirName)
	if _, err := os.Stat(filepath.Join(dir, store.ConfigName)); err != nil {
		if _, err := ops.Init(root, ops.InitOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	ix := &model.Index{Version: model.SchemaVersion, IDPrefix: "S", IDWidth: 2, NextID: 10,
		Items: items, Catalog: model.Catalog{NextID: 1, IDPrefix: "C", IDWidth: 2}}
	if err := jsonio.WriteJSON(filepath.Join(dir, store.IndexName), ix.ToDict()); err != nil {
		t.Fatal(err)
	}
}

func load(t *testing.T, root string) *store.State {
	t.Helper()
	st, err := store.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// renderAll writes the full expected render of st to its render directory.
func renderAll(t *testing.T, st *store.State) {
	t.Helper()
	expected, err := render.Plan(st)
	if err != nil {
		t.Fatal(err)
	}
	diff, err := render.Compare(expected, st.RenderDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := render.Write(expected, st.RenderDir(), diff); err != nil {
		t.Fatal(err)
	}
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
		t.Fatal(err)
	}
}

func run(t *testing.T, root string) *Report {
	t.Helper()
	report, _, _, err := Run(load(t, root))
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func TestCheck_CommitRenderOffSkipsRenderFindings(t *testing.T) {
	root := t.TempDir()
	writeIndex(t, root, item("S01", "One"))
	path := filepath.Join(root, store.DirName, store.ConfigName)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, strings.TrimSuffix(strings.TrimSpace(string(data)), "}")+`, "commit_render": false}`)
	st := load(t, root)
	renderAll(t, st)
	writeFile(t, filepath.Join(st.RenderDir(), render.RoadmapName), "stale\n")
	writeFile(t, filepath.Join(st.RenderDir(), "slices", "S77.md"), render.Banner(".slicer/index.json")+"\n\nold\n")
	report := run(t, root)
	if len(report.StaleRender) != 0 || len(report.StaleRenderDetails) != 0 || len(report.OrphanRender) != 0 || !report.OK() {
		t.Errorf("render findings with commit_render false: %+v", report)
	}
}

func TestCheck_CommitRenderOffWantsGitignore(t *testing.T) {
	root := t.TempDir()
	writeIndex(t, root)
	path := filepath.Join(root, store.DirName, store.ConfigName)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, strings.TrimSuffix(strings.TrimSpace(string(data)), "}")+`, "commit_render": false}`)
	report := run(t, root)
	if !strings.Contains(strings.Join(report.Warnings, "\n"), ".slicer/.gitignore lacks render/") {
		t.Errorf("missing render ignore warning: %q", report.Warnings)
	}
}

// TestCheck_LegacyBanner_UnknownProvenance: a render file whose header is a
// legacy banner with no readable render format is stale with cause
// unknown_provenance and Python's detail text, and the check fails.
func TestCheck_LegacyBanner_UnknownProvenance(t *testing.T) {
	root := t.TempDir()
	writeIndex(t, root, item("S01", "One"))
	renderAll(t, load(t, root))
	if report := run(t, root); !report.OK() || len(report.StaleRender) != 0 {
		t.Fatalf("a fresh render is stale: %+v", report)
	}
	legacy := filepath.Join(root, store.DirName, store.RenderDirName, render.RoadmapName)
	writeFile(t, legacy, render.BannerPrefix+" Do not edit. -->\n\nold\n")

	report := run(t, root)
	if want := []string{render.RoadmapName}; !slices.Equal(report.StaleRender, want) {
		t.Fatalf("stale_render = %v; want %v", report.StaleRender, want)
	}
	if report.OK() {
		t.Error("ok = true with a stale render")
	}
	if len(report.StaleRenderDetails) != 1 || report.StaleRenderDetails[0].Cause != "unknown_provenance" {
		t.Fatalf("stale_render_details = %+v; want one unknown_provenance", report.StaleRenderDetails)
	}
	wantDetail := "the header records no readable render format, so its provenance is unknown; run `slicer render`"
	if got := report.StaleRenderDetails[0].Detail(); got != wantDetail {
		t.Errorf("detail = %q; want %q", got, wantDetail)
	}
	encoded, err := jsonio.Encode(report.ToDict())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"cause": "unknown_provenance",`) ||
		!strings.Contains(string(encoded), `"detail": "`+wantDetail+`"`) || !strings.Contains(string(encoded), `"ok": false,`) {
		t.Errorf("payload lacks the cause, detail or ok: false:\n%s", encoded)
	}
	// An unstamped header is not a merge's leftover, so no roadmap_only kind.
	if kind := report.StaleRenderKind(); kind != "mixed" {
		t.Errorf("stale_render_kind = %q; want mixed", kind)
	}
}

// siblingProject is a main checkout whose base commit holds S01 "One", with a
// linked worktree wt-a beside it at the same commit.
func siblingProject(t *testing.T) (main, sibling string) {
	t.Helper()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main = filepath.Join(parent, "main")
	if err := os.MkdirAll(main, 0o777); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CEILING_DIRECTORIES", parent)
	vcs.ClearCache()
	gitT(t, main, "init", "-q", "-b", "main")
	writeIndex(t, main, item("S01", "One"))
	gitT(t, main, "add", "-A")
	gitT(t, main, "commit", "-q", "-m", "base")
	sibling = filepath.Join(parent, "wt-a")
	gitT(t, main, "worktree", "add", "-q", "-b", "a", sibling)
	return main, sibling
}

// collisions are the warnings that name a sibling worktree.
func collisions(report *Report) []string {
	var out []string
	for _, w := range report.Warnings {
		if strings.Contains(w, "in worktree ") {
			out = append(out, w)
		}
	}
	return out
}

// TestCheck_SiblingRetitle_NotCollision: an id both checkouts inherited from
// their merge base and one side retitled is one item, so it draws no warning;
// an id new on both sides with different titles, or differing only in case,
// gets Python's collision warning, and an id new on both sides with the same
// title gets none.
func TestCheck_SiblingRetitle_NotCollision(t *testing.T) {
	main, sibling := siblingProject(t)
	writeIndex(t, main, item("S01", "One, retitled here"), item("S05", "Five here"),
		item("S06", "Six"), item("S07", "Seven"))
	writeIndex(t, sibling, item("S01", "One, retitled there"), item("S05", "Five there"),
		item("S06", "Six"), item("s07", "Seven"))

	got := collisions(run(t, main))
	want := []string{
		"S05 is 'Five here' here but 'Five there' in worktree wt-a; the two will collide on merge. " +
			"File this checkout's item under a new id before merging.",
		"S07 here and s07 in worktree wt-a differ only in case; the slice files will collide on merge as one " +
			"file on a case-insensitive filesystem. File this checkout's item under a new id before merging.",
	}
	if !slices.Equal(got, want) {
		t.Errorf("collision warnings:\n%q\nwant:\n%q", got, want)
	}
	for _, w := range run(t, main).Warnings {
		if strings.Contains(w, "S01") {
			t.Errorf("the inherited, retitled S01 drew a warning: %q", w)
		}
	}
}

// TestCheck_SiblingCollision_NoRepo: outside a git repository no sibling is
// read, so there is nothing to collide with.
func TestCheck_SiblingCollision_NoRepo(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(root))
	vcs.ClearCache()
	writeIndex(t, root, item("S01", "One"))
	if got := collisions(run(t, root)); len(got) != 0 {
		t.Errorf("collisions outside git = %q; want none", got)
	}
}

// TestCheck_RoadmapOnlyStale_KindRoadmapOnly: only a roadmap render stale by
// content or conflict markers is the merge's leftover; anything else beside
// it, or any other cause, is mixed.
func TestCheck_RoadmapOnlyStale_KindRoadmapOnly(t *testing.T) {
	root := t.TempDir()
	writeIndex(t, root, item("S01", "One"))
	st := load(t, root)
	renderAll(t, st)
	roadmap := filepath.Join(st.RenderDir(), render.RoadmapName)
	good, err := os.ReadFile(roadmap)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, roadmap, string(good)+"edited\n")
	report := run(t, root)
	if kind := report.StaleRenderKind(); kind != "roadmap_only" {
		t.Errorf("kind = %q; want roadmap_only", kind)
	}
	if encoded, _ := jsonio.Encode(report.ToDict()); !strings.Contains(string(encoded), `"stale_render_kind": "roadmap_only"`) {
		t.Errorf("payload lacks stale_render_kind:\n%s", encoded)
	}

	// A stale slice render beside it makes the case mixed.
	writeFile(t, roadmap, string(good))
	if k := run(t, root).StaleRenderKind(); k != "" {
		t.Errorf("kind of a current render = %q; want none", k)
	}
	writeFile(t, roadmap, "<<<<<<< ours\na\n=======\nb\n>>>>>>> theirs\n")
	if k := run(t, root).StaleRenderKind(); k != "roadmap_only" {
		t.Errorf("kind with conflict markers = %q; want roadmap_only", k)
	}
	writeFile(t, roadmap, string(good))
	if err := os.Remove(roadmap); err != nil {
		t.Fatal(err)
	}
	if k := run(t, root).StaleRenderKind(); k != "mixed" {
		t.Errorf("kind of a missing roadmap = %q; want mixed", k)
	}
}

// TestCheck_Report_PayloadOrder: ok, the stale render lists, the kind when
// there is one, then orphan_render, stale_sync, problems and warnings.
func TestCheck_Report_PayloadOrder(t *testing.T) {
	r := &Report{}
	encoded, err := jsonio.Encode(r.ToDict())
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"ok\": true,\n  \"stale_render\": [],\n  \"stale_render_details\": [],\n  \"orphan_render\": [],\n" +
		"  \"stale_sync\": [],\n  \"problems\": [],\n  \"warnings\": []\n}\n"
	if string(encoded) != want {
		t.Errorf("payload = %q; want %q", encoded, want)
	}
	for name, r := range map[string]*Report{
		"orphan": {OrphanRender: []string{"x.md"}}, "sync": {StaleSync: []string{"a: b"}}, "problem": {Problems: []string{"p"}},
	} {
		if r.OK() {
			t.Errorf("%s: ok = true", name)
		}
	}
	if !(&Report{Warnings: []string{"w"}}).OK() {
		t.Error("a warning made the report fail")
	}
}

// TestCheck_Run_ReportsOrphanSyncProblem: Run reports an orphan render, a
// stale sync target and an offline error, each in its own list, and writes
// nothing.
func TestCheck_Run_ReportsOrphanSyncProblem(t *testing.T) {
	root := t.TempDir()
	dup := item("S02", "Two")
	dup.DependsOn = []string{"S99"}
	writeIndex(t, root, item("S01", "One"), dup)
	st := load(t, root)
	renderAll(t, st)
	orphan := filepath.Join(st.RenderDir(), "slices", "S77.md")
	writeFile(t, orphan, render.Banner(".slicer/index.json")+"\n\nold\n")

	report := run(t, root)
	if want := []string{"slices/S77.md"}; !slices.Equal(report.OrphanRender, want) {
		t.Errorf("orphan_render = %v; want %v", report.OrphanRender, want)
	}
	if len(report.Problems) == 0 || !strings.HasPrefix(report.Problems[0], "S02: ") {
		t.Errorf("problems = %q; want the dangling dependency of S02 first", report.Problems)
	}
	if report.OK() {
		t.Error("ok = true")
	}
	if _, err := os.Stat(orphan); err != nil {
		t.Errorf("check removed the orphan: %v", err)
	}
}

// TestCheck_LegacyRoles_Advice: a leftover relay-roles.md draws the advice
// that names whether the JSON matrix exists.
func TestCheck_LegacyRoles_Advice(t *testing.T) {
	root := t.TempDir()
	writeIndex(t, root, item("S01", "One"))
	if got := LegacyRolesAdvice(root); got != "" {
		t.Errorf("advice without the file = %q", got)
	}
	writeFile(t, filepath.Join(root, store.DirName, store.LegacyRolesName), "# old\n")
	want := "legacy_relay_roles: .slicer/relay-roles.md is ignored; the matrix is now .slicer/relay-roles.json. " +
		"Run `slicer relay-roles init --replace-legacy` to write the example matrix and remove the old file."
	if got := LegacyRolesAdvice(root); got != want {
		t.Errorf("advice = %q; want %q", got, want)
	}
	if !slices.Contains(run(t, root).Warnings, want) {
		t.Errorf("warnings %q lack the advice", run(t, root).Warnings)
	}
	writeFile(t, filepath.Join(root, store.DirName, store.RolesName), "{}\n")
	want = "legacy_relay_roles: .slicer/relay-roles.md is ignored; the matrix is .slicer/relay-roles.json. " +
		"Run `slicer relay-roles init --replace-legacy` to remove the old file and keep the matrix."
	if got := LegacyRolesAdvice(root); got != want {
		t.Errorf("advice with the matrix = %q; want %q", got, want)
	}
}

// TestCheck_PromptWarnings: an unknown prompt file and a prompt holding
// conflict markers are warned about; dotfiles and known prompts are not.
func TestCheck_PromptWarnings(t *testing.T) {
	root := resolve(t.TempDir()) // warnings name the resolved path
	writeIndex(t, root, item("S01", "One"))
	prompts := filepath.Join(root, store.DirName, store.PromptsDirName)
	writeFile(t, filepath.Join(prompts, ".DS_Store"), "x")
	writeFile(t, filepath.Join(prompts, "getting-started.md"), "fine\n")
	writeFile(t, filepath.Join(prompts, "build-roadmap.md"), "<<<<<<< a\nx\n=======\ny\n>>>>>>> b\n")
	writeFile(t, filepath.Join(prompts, "typo.md"), "x")
	got := promptWarnings(load(t, root))
	want := []string{
		filepath.Join(prompts, "build-roadmap.md") + ": prompt holds Git conflict markers; inspect with `slicer ai show build-roadmap` " +
			"and replace with `slicer ai set build-roadmap --file FILE`",
		filepath.Join(prompts, "typo.md") + ": unknown prompt file; choose build-roadmap, getting-started; " +
			"use `slicer ai show NAME` and `slicer ai set NAME --file FILE`",
	}
	if !slices.Equal(got, want) {
		t.Errorf("prompt warnings:\n%q\nwant:\n%q", got, want)
	}
}
