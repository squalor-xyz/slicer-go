package verify_test

import (
	"bytes"
	"errors"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/cli"
	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
	"github.com/squalor-xyz/slicer-go/internal/verify"
)

// noGitDir returns a fresh directory that git cannot find a repository
// from: the ceiling stops discovery at its parent.
func noGitDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	vcs.ClearCache()
	return dir
}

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

// gitRepo returns a fresh repository on branch main with no commits.
func gitRepo(t *testing.T) string {
	t.Helper()
	dir := noGitDir(t)
	gitT(t, dir, "init", "-q", "-b", "main")
	return dir
}

func item(id, title, status string) model.Item {
	return model.Item{ID: id, Title: title, Status: status, Importance: 2, Urgency: 2}
}

// writeProject writes config (the config.json text) and an index holding
// items (prefix S, width 2, next_id 10, catalog prefix C) under root.
func writeProject(t *testing.T, root, config string, items ...model.Item) {
	t.Helper()
	dir := filepath.Join(root, store.DirName)
	if err := os.MkdirAll(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, store.ConfigName), []byte(config), 0o666); err != nil {
		t.Fatal(err)
	}
	ix := &model.Index{Version: model.SchemaVersion, IDPrefix: "S", IDWidth: 2, NextID: 10,
		Items: items, Catalog: model.Catalog{NextID: 1, IDPrefix: "C", IDWidth: 2}}
	if _, err := store.WriteIndex(root, ix); err != nil {
		t.Fatal(err)
	}
}

// writeSplitProject writes a schema-12 project under root: the index names its
// items by id, and each item sits in items/ID.json.
func writeSplitProject(t *testing.T, root string, items ...model.Item) {
	t.Helper()
	dir := filepath.Join(root, store.DirName)
	if err := os.MkdirAll(filepath.Join(dir, "items"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, store.ConfigName), []byte("{}\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, len(items))
	for _, it := range items {
		ids = append(ids, `"`+it.ID+`"`)
		if err := jsonio.WriteJSON(filepath.Join(dir, "items", it.ID+".json"), it.PersistedDict()); err != nil {
			t.Fatal(err)
		}
	}
	index := `{"version": 12, "id_prefix": "S", "id_width": 2, "next_id": 10, "items": [` + strings.Join(ids, ", ") + `]}`
	if err := os.WriteFile(filepath.Join(dir, store.IndexName), []byte(index), 0o666); err != nil {
		t.Fatal(err)
	}
}

// TestVerifySplitLayout: verify reads the committed split layout, the index
// naming its items and each item in its own file, and reports no false
// difference: a done item committed on HEAD is landed.
func TestVerifySplitLayout(t *testing.T) {
	repo := gitRepo(t)
	writeSplitProject(t, repo, item("S01", "One", "done"), item("S02", "Two", "open"))
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-q", "-m", "split layout")
	commit := gitT(t, repo, "rev-parse", "HEAD")
	st := load(t, repo)
	ix, err := verify.IndexAt(st, commit)
	if err != nil {
		t.Fatalf("IndexAt: %v", err)
	}
	if got := []string{ix.Items[0].ID, ix.Items[1].ID}; !reflect.DeepEqual(got, []string{"S01", "S02"}) {
		t.Fatalf("committed ids = %v, want S01 and S02", got)
	}
	row, err := verify.ItemAt(st, commit, ix, "S01")
	if err != nil || row == nil || row.Title != "One" || row.Status != "done" {
		t.Fatalf("ItemAt(S01) = %+v, %v; want title One, done", row, err)
	}
	got, err := verify.Landed(st, "S01", "HEAD")
	if err != nil || !got.Landed {
		t.Fatalf("Landed(S01) = %+v, %v; want landed", got, err)
	}
}

// TestLandedReadsOnlyTheRowItAsks: a row of another item that cannot be read at
// the commit does not stop verify from reading the item it asks about.
func TestLandedReadsOnlyTheRowItAsks(t *testing.T) {
	repo := gitRepo(t)
	writeSplitProject(t, repo, item("S01", "One", "done"), item("S02", "Two", "open"))
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-q", "-m", "split layout")
	st := load(t, repo)
	if err := os.WriteFile(filepath.Join(repo, ".slicer", "items", "S02.json"), []byte("{not json"), 0o666); err != nil {
		t.Fatal(err)
	}
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-q", "-m", "S02 unreadable")
	got, err := verify.Landed(st, "S01", "HEAD")
	if err != nil || !got.Landed {
		t.Fatalf("Landed(S01) = %+v, %v; want landed", got, err)
	}
}

// TestVerifyReportsItemFileTheIndexDoesNotName: an item file no index names, as
// a merge can leave it, is never deleted by a save, so verify reports it.
func TestVerifyReportsItemFileTheIndexDoesNotName(t *testing.T) {
	repo := gitRepo(t)
	writeSplitProject(t, repo, item("S01", "One", "done"))
	stray := item("S03", "Three", "open")
	if err := jsonio.WriteJSON(filepath.Join(repo, ".slicer", "items", "S03.json"), stray.PersistedDict()); err != nil {
		t.Fatal(err)
	}
	report, err := verify.Offline(load(t, repo))
	if err != nil {
		t.Fatal(err)
	}
	want := verify.Finding{Level: "error", Item: "S03", Message: "item file has no index row"}
	if !slices.Contains(report.Findings, want) {
		t.Fatalf("findings = %+v; want %+v", report.Findings, want)
	}
}

// writeSlice writes a minimal slice file for id, with the default boundary,
// at rel under .slicer/slices.
func writeSlice(t *testing.T, root, rel, id string) {
	t.Helper()
	writeSliceBoundary(t, root, rel, id, "**Not in this slice:**")
}

func writeSliceBoundary(t *testing.T, root, rel, id, boundary string) {
	t.Helper()
	path := filepath.Join(root, store.DirName, store.SlicesDirName, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		t.Fatal(err)
	}
	sl := &model.Slice{ID: id, Title: id, Boundary: boundary}
	if err := jsonio.WriteJSON(path, sl.ToDict()); err != nil {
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

// snapshot maps every file under root, git's own directory aside, to its
// content.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		data, err := os.ReadFile(path)
		out[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// run runs slicer with argv and returns its exit status, stdout and stderr.
func run(argv ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := cli.Run(argv, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

const noGitLine = "info  -     not a git repository, or no history; git checks skipped\n"

// TestVerify_DanglingCite_Fails: an item that cites an id the catalog does
// not have is an error naming the item and the missing id. verify writes
// nothing, and `slicer verify` prints Python's lines and exits 1.
func TestVerify_DanglingCite_Fails(t *testing.T) {
	root := noGitDir(t)
	citing := item("S01", "One", "open")
	citing.Cites = []string{"C07"}
	writeProject(t, root, "{}\n", citing, item("S02", "Two", "open"))
	before := snapshot(t, root)

	report, err := verify.Offline(load(t, root))
	if err != nil {
		t.Fatal(err)
	}
	want := []verify.Finding{{Level: "error", Item: "S01", Message: "cites unknown id C07"}}
	if !reflect.DeepEqual(report.Findings, want) {
		t.Errorf("findings = %+v; want %+v", report.Findings, want)
	}
	if len(report.Problems()) != 1 {
		t.Errorf("problems = %+v; want the one error", report.Problems())
	}

	code, stdout, stderr := run("verify", "--root", root)
	if code != serr.CheckFailed || stdout != "error S01   cites unknown id C07\n"+noGitLine || stderr != "" {
		t.Errorf("slicer verify = %d, %q, %q", code, stdout, stderr)
	}
	code, stdout, _ = run("verify", "--root", root, "--json")
	wantJSON := `{
  "checked": 2,
  "git": false,
  "errors": 1,
  "findings": [
    {
      "level": "error",
      "item": "S01",
      "message": "cites unknown id C07"
    },
    {
      "level": "info",
      "item": "",
      "message": "not a git repository, or no history; git checks skipped"
    }
  ]
}
`
	if code != serr.CheckFailed || stdout != wantJSON {
		t.Errorf("slicer verify --json = %d, %s", code, stdout)
	}
	if after := snapshot(t, root); !maps.Equal(before, after) {
		t.Errorf("verify wrote files")
	}
}

// TestVerifyLanded_NoHistory_Passes: the landed-history comparison (done
// items against commit subjects) reports no problem and `slicer verify`
// exits 0 both in a project that is not a git repository and in a repository
// with git_check false, where it does not compare at all.
func TestVerifyLanded_NoHistory_Passes(t *testing.T) {
	root := noGitDir(t)
	writeProject(t, root, "{}\n", item("S01", "One", "done"))
	report := verify.AgainstGit(load(t, root))
	want := []verify.Finding{{Level: "info", Message: "not a git repository, or no history; git checks skipped"}}
	if !reflect.DeepEqual(report.Findings, want) || report.Git || len(report.Problems()) != 0 {
		t.Errorf("no git: report = %+v; want only the info line", report)
	}
	if code, stdout, stderr := run("verify", "--root", root); code != serr.OK || stdout != noGitLine || stderr != "" {
		t.Errorf("no git: slicer verify = %d, %q, %q", code, stdout, stderr)
	}

	repo := gitRepo(t)
	gitT(t, repo, "commit", "-q", "--allow-empty", "-m", "unrelated work")
	writeProject(t, repo, "{\"git_check\": false}\n", item("S01", "One", "done"))
	report = verify.AgainstGit(load(t, repo))
	if len(report.Findings) != 0 || report.Git {
		t.Errorf("git_check false: report = %+v; want no findings", report)
	}
	if code, stdout, stderr := run("verify", "--root", repo); code != serr.OK ||
		stdout != "1 items verified; nothing to report\n" || stderr != "" {
		t.Errorf("git_check false: slicer verify = %d, %q, %q", code, stdout, stderr)
	}
}

// TestAgainstGit_DoneWithoutCommit_Warns: with git_check on, a done item no
// commit subject names is a warning, not an error, so verify still exits 0;
// a subject that names the id as a word clears it.
func TestAgainstGit_DoneWithoutCommit_Warns(t *testing.T) {
	repo := gitRepo(t)
	gitT(t, repo, "commit", "-q", "--allow-empty", "-m", "S011 and xS02 are other words")
	gitT(t, repo, "commit", "-q", "--allow-empty", "-m", "Finish S03.")
	writeProject(t, repo, "{}\n", item("S01", "One", "done"), item("S02", "Two", "done"),
		item("S03", "Three", "done"), item("S04", "Four", "open"))
	report := verify.AgainstGit(load(t, repo))
	want := []verify.Finding{
		{Level: "warn", Item: "S01", Message: "recorded done, but no commit subject mentions it"},
		{Level: "warn", Item: "S02", Message: "recorded done, but no commit subject mentions it"},
	}
	if !reflect.DeepEqual(report.Findings, want) || !report.Git {
		t.Errorf("report = %+v; want %+v with git true", report, want)
	}
	code, stdout, _ := run("verify", "--root", repo)
	wantOut := "warn  S01   recorded done, but no commit subject mentions it\n" +
		"warn  S02   recorded done, but no commit subject mentions it\n"
	if code != serr.OK || stdout != wantOut {
		t.Errorf("slicer verify = %d, %q", code, stdout)
	}
}

// TestOffline_Findings covers verify.py offline's checks with Python's
// messages, in its order.
func TestOffline_Findings(t *testing.T) {
	root := noGitDir(t)
	cyc1, cyc2 := item("S09", "Nine", "open"), item("S10", "Ten", "open")
	cyc1.DependsOn, cyc2.DependsOn = []string{"S10"}, []string{"S09"}
	dangling := item("S03", "Three", "open")
	dangling.DependsOn = []string{"S99"}
	self := item("S05", "Five", "open")
	self.Parent = "S05"
	disc := item("S06", "Six", "open")
	disc.DiscoveredFrom = "S98"
	k1, k2 := item("S07", "Seven", "open"), item("S08", "Eight", "open")
	k1.Key, k2.Key = "k", "k"
	marked := item("S02", "Two", "open")
	marked.HasSlice = true
	unmarked := item("S11", "Eleven", "open")
	onRetired := item("S12", "Twelve", "open")
	onRetired.DependsOn = []string{"S13"}
	wave := 2
	waved := item("S14", "Fourteen", "open")
	waved.Wave = &wave
	undeclared := item("S15", "Fifteen", "open")
	undeclared.PassKey = "v9"
	misfiled := item("S16", "Sixteen", "done")
	misfiled.HasSlice = true
	unbounded := item("S17", "Seventeen", "open")
	unbounded.HasSlice = true
	writeSplitProject(t, root,
		item("S01", "One", "open"), marked, dangling, item("S04", "Four", "bogus"), self, disc, k1, k2,
		cyc1, cyc2, unmarked, onRetired, item("S13", "Thirteen", "retired"), waved, undeclared,
		misfiled, unbounded, item("S01", "Again", "open"), item("bad id", "Bad", "open"))
	writeSlice(t, root, "S11.json", "S11")
	writeSlice(t, root, "S16.json", "S16")
	writeSliceBoundary(t, root, "S17.json", "S17", "")
	writeSlice(t, root, "S20.json", "S20")
	writeSlice(t, root, "done/S30.json", "S21")
	before := snapshot(t, root)

	report, err := verify.Offline(load(t, root))
	if err != nil {
		t.Fatal(err)
	}
	e := func(id, msg string) verify.Finding { return verify.Finding{Level: "error", Item: id, Message: msg} }
	w := func(id, msg string) verify.Finding { return verify.Finding{Level: "warn", Item: id, Message: msg} }
	want := []verify.Finding{
		e("", "next_id is 10, at or below an id already in use (it should be at least 18); "+
			"the next `add` would reuse an id. Set next_id to 18 in index.json."),
		e("S02", "marked as having a slice, but no file exists"),
		e("S04", "unknown status 'bogus'"),
		e("S08", "duplicate filing key 'k'"),
		e("S11", "has a slice file on disk but is not marked as having a slice"),
		e("S16", "slice file is in the wrong folder for status 'done': .slicer/slices/S16.json belongs at "+
			".slicer/slices/done/S16.json; move it with git mv .slicer/slices/S16.json .slicer/slices/done/S16.json "+
			"(or move the file by hand outside git)"),
		w("S17", "no **Not in this slice:** boundary; scope is unbounded"),
		e("S01", "duplicate id in the index"),
		e("bad id", "id cannot be used as a filename; it must start with a letter or digit and contain only "+
			"letters, digits, '.', '-' and '_'. An id is never renamed, so the fix is `slicer remove --purge` and add it again"),
		e("S05", "parent is itself"),
		e("S06", "discovered_from unknown id S98"),
		e("S03", "depends on unknown id S99"),
		e("S12", "depends on S13, which is retired and can never be done -- this item can never be started; "+
			"drop the dependency or restore S13"),
		e("S09", "dependency cycle: S09 -> S10 -> S09"),
		e("S20", "slice file has no index row"),
		e("S21", "slice file has no index row"),
		e("S21", "slice file S30.json contains id 'S21'; the name and the id disagree"),
		w("", "release target v9 is not declared, and 1 item(s) not done or retired sit in it; the queue orders "+
			"its items by score among other undeclared release targets; declare it with "+
			"`slicer prose add-pass v9 --after <release target>`."),
		w("S14", "has wave 2 but no release target, so no listing groups it by wave; "+
			"set one with `slicer set S14 --release-target <key>`."),
	}
	if !reflect.DeepEqual(report.Findings, want) {
		t.Errorf("findings:\n got  %+v\n want %+v", report.Findings, want)
	}
	if report.Checked != 19 {
		t.Errorf("checked = %d; want 19", report.Checked)
	}
	if after := snapshot(t, root); !maps.Equal(before, after) {
		t.Errorf("verify wrote files")
	}
}

// TestOffline_Catalog covers the catalog checks: a retired record with no
// reason, an active one with a reason, an unknown or wrong-kind successor,
// ids that differ only in case, a successor loop and next_id.
func TestOffline_Catalog(t *testing.T) {
	root := noGitDir(t)
	writeProject(t, root, "{}\n")
	st := load(t, root)
	st.Index.Catalog = model.Catalog{NextID: 2, IDPrefix: "C", IDWidth: 2, Records: []model.CatalogRecord{
		{ID: "C01", Kind: "goal", Title: "a", Status: "retired"},
		{ID: "C02", Kind: "goal", Title: "b", Status: "active", Reason: "why"},
		{ID: "C03", Kind: "goal", Title: "c", Status: "active", Successor: "C09"},
		{ID: "C04", Kind: "goal", Title: "d", Status: "active", Successor: "C05"},
		{ID: "C05", Kind: "non_goal", Title: "e", Status: "active"},
		{ID: "c04", Kind: "goal", Title: "f", Status: "active"},
		{ID: "C06", Kind: "goal", Title: "g", Status: "active", Successor: "C07"},
		{ID: "C07", Kind: "goal", Title: "h", Status: "active", Successor: "C06"},
	}}
	report, err := verify.Offline(st)
	if err != nil {
		t.Fatal(err)
	}
	e := func(id, msg string) verify.Finding { return verify.Finding{Level: "error", Item: id, Message: msg} }
	want := []verify.Finding{
		e("C01", "retired catalog record has a blank reason"),
		e("C02", "active catalog record has a retire reason"),
		e("C03", "successor unknown id C09"),
		e("C04", "successor C05 is a non_goal; a successor has to be a goal"),
		e("C04", "catalog ids C04 and c04 differ only in case"),
		e("C06", "successor cycle: C06 -> C07 -> C06"),
		e("", "catalog next_id is 2, at or below an id already in use (it should be at least 8); "+
			"the next catalog add would reuse an id"),
	}
	if !reflect.DeepEqual(report.Findings, want) {
		t.Errorf("findings:\n got  %+v\n want %+v", report.Findings, want)
	}
}

// landedRepo is a repository whose main branch committed S01 done without a
// slice, S04 done with its slice, and S02 and S03 open; branch feature marks
// S02 done; main's working tree marks S03 done without committing. It
// returns the repository and main's commit.
func landedRepo(t *testing.T) (string, string) {
	t.Helper()
	repo := gitRepo(t)
	four := item("S04", "Four", "done")
	four.HasSlice = true
	writeProject(t, repo, "{}\n", item("S01", "One", "done"), item("S02", "Two", "open"),
		item("S03", "Three", "open"), four)
	writeSlice(t, repo, "done/S04.json", "S04")
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-q", "-m", "base")
	base := gitT(t, repo, "rev-parse", "HEAD")
	gitT(t, repo, "checkout", "-q", "-b", "feature")
	writeProject(t, repo, "{}\n", item("S01", "One", "done"), item("S02", "Two", "done"),
		item("S03", "Three", "open"), four)
	gitT(t, repo, "commit", "-q", "-am", "finish two")
	gitT(t, repo, "checkout", "-q", "main")
	writeProject(t, repo, "{}\n", item("S01", "One", "done"), item("S02", "Two", "open"),
		item("S03", "Three", "done"), four)
	return repo, base
}

// TestLanded_Reasons covers verify.landed: done in REF's index, done and
// committed with the commit that added the slice, done only on another
// branch, done only in the working tree, and not done.
func TestLanded_Reasons(t *testing.T) {
	repo, base := landedRepo(t)
	st := load(t, repo)
	short := base[:12]
	for _, c := range []struct {
		id, ref string
		want    verify.LandedReport
	}{
		{"S01", "HEAD", verify.LandedReport{ID: "S01", Ref: "HEAD", RefCommit: base, Landed: true,
			Message: "S01 is done in the index at HEAD (" + short + ")"}},
		{"S04", "HEAD", verify.LandedReport{ID: "S04", Ref: "HEAD", RefCommit: base, Landed: true,
			Message: "S04 is done and committed on HEAD (" + short + ")", Commit: base}},
		{"S02", "main", verify.LandedReport{ID: "S02", Ref: "main", RefCommit: base, Reason: "other_branch",
			Message: "S02 is done on another branch, not on main; merge that branch into main and check again"}},
		{"S03", "HEAD", verify.LandedReport{ID: "S03", Ref: "HEAD", RefCommit: base, Reason: "working_tree_only",
			Message: "S03 is done only in the working tree; commit it, and merge it into HEAD if that is another branch"}},
	} {
		got, err := verify.Landed(st, c.id, c.ref)
		if err != nil {
			t.Fatalf("%s on %s: %v", c.id, c.ref, err)
		}
		if *got != c.want {
			t.Errorf("%s on %s:\n got  %+v\n want %+v", c.id, c.ref, *got, c.want)
		}
	}
	feature := gitT(t, repo, "rev-parse", "feature")
	got, err := verify.Landed(st, "S02", "feature")
	if err != nil || !got.Landed || got.RefCommit != feature {
		t.Errorf("S02 on feature = %+v, %v; want landed", got, err)
	}
	// Open everywhere: not done, with its status.
	writeProject(t, repo, "{}\n", item("S01", "One", "done"), item("S02", "Two", "open"),
		item("S03", "Three", "open"))
	got, err = verify.Landed(load(t, repo), "S03", "HEAD")
	if err != nil || got.Landed || got.Reason != "not_done" || got.Message != "S03 is not done (status open)" {
		t.Errorf("S03 open = %+v, %v; want not_done", got, err)
	}
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var se *serr.SlicerError
	if !errors.As(err, &se) || se.Code != code {
		t.Fatalf("error = %v; want code %s", err, code)
	}
}

// TestLanded_Refusals: a non-repository is not_git, a ref that names no
// commit bad_ref, an unknown id no_such_item and an unusable id bad_id.
func TestLanded_Refusals(t *testing.T) {
	plain := noGitDir(t)
	writeProject(t, plain, "{}\n", item("S01", "One", "done"))
	_, err := verify.Landed(load(t, plain), "S01", "HEAD")
	wantCode(t, err, "not_git")
	if want := plain + " is not inside a git repository; `--landed` reads commits and has nothing to read"; err.Error() != want {
		t.Errorf("not_git message = %q; want %q", err.Error(), want)
	}

	repo, _ := landedRepo(t)
	st := load(t, repo)
	_, err = verify.Landed(st, "S01", "nope")
	wantCode(t, err, "bad_ref")
	if want := "'nope' does not name a commit; pass a branch, tag or commit with `--on`"; err.Error() != want {
		t.Errorf("bad_ref message = %q", err.Error())
	}
	_, err = verify.Landed(st, "S77", "HEAD")
	wantCode(t, err, "no_such_item")
	_, err = verify.Landed(st, "../x", "HEAD")
	wantCode(t, err, "bad_id")
}

// TestVerifyCLI_Landed covers `slicer verify --landed ID [--on REF]`: the
// message and exit 0 when landed, exit 1 when not, the report under --json,
// and --on without --landed as usage.
func TestVerifyCLI_Landed(t *testing.T) {
	repo, base := landedRepo(t)
	if code, stdout, _ := run("verify", "--root", repo, "--landed", "S01"); code != serr.OK ||
		stdout != "S01 is done in the index at HEAD ("+base[:12]+")\n" {
		t.Errorf("--landed S01 = %d, %q", code, stdout)
	}
	if code, _, _ := run("verify", "--root", repo, "--landed", "S03"); code != serr.CheckFailed {
		t.Errorf("--landed S03 exit = %d; want 1", code)
	}
	code, stdout, _ := run("verify", "--root", repo, "--landed", "S02", "--on", "feature", "--json")
	feature := gitT(t, repo, "rev-parse", "feature")
	want := "{\n  \"id\": \"S02\",\n  \"ref\": \"feature\",\n  \"ref_commit\": \"" + feature + "\",\n" +
		"  \"landed\": true,\n  \"reason\": \"\",\n  \"message\": \"S02 is done in the index at feature (" +
		feature[:12] + ")\",\n  \"commit\": \"\"\n}\n"
	if code != serr.OK || stdout != want {
		t.Errorf("--landed S02 --on feature --json = %d, %s", code, stdout)
	}
	code, _, stderr := run("verify", "--root", repo, "--on", "main")
	if code != serr.Usage || stderr != "slicer: --on only applies to `verify --landed ID`\n" {
		t.Errorf("--on alone = %d, %q", code, stderr)
	}
}
