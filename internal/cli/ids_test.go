package cli

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// stateFiles maps every file under root's .slicer/ to its content. The lock
// file is left out unless lock is true: a locked command that writes nothing
// still creates it.
func stateFiles(t *testing.T, root string, lock bool) map[string]string {
	t.Helper()
	out := map[string]string{}
	dir := filepath.Join(root, store.DirName)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || (!lock && d.Name() == "lock") {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = readFile(t, path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func sameFiles(t *testing.T, what string, before, after map[string]string) {
	t.Helper()
	for name, data := range before {
		if got, ok := after[name]; !ok || got != data {
			t.Errorf("%s changed or removed %s:\n%s", what, name, got)
		}
	}
	for name := range after {
		if _, ok := before[name]; !ok {
			t.Errorf("%s created %s", what, name)
		}
	}
}

// siblingCounter is a project in a git work tree whose sibling worktree has
// reached next_id 20; the project itself is at 10.
func siblingCounter(t *testing.T) string {
	t.Helper()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(parent, "main")
	if err := os.MkdirAll(main, 0o777); err != nil {
		t.Fatal(err)
	}
	gitT(t, main, "init", "-q", "-b", "main")
	gitT(t, main, "commit", "-q", "--allow-empty", "-m", "init")
	sibling := filepath.Join(parent, "wt-a")
	gitT(t, main, "worktree", "add", "-q", "-b", "a", sibling)
	one := model.Item{ID: "S01", Title: "One", Status: "open", Importance: 2, Urgency: 2}
	writeProject(t, main, one)
	writeProject(t, sibling, one)
	ix := readIndex(t, sibling)
	ix.NextID = 20
	if err := jsonio.WriteJSON(filepath.Join(sibling, store.DirName, store.IndexName), ix.ToDict()); err != nil {
		t.Fatal(err)
	}
	return main
}

// next-id prints the bare next official id, and takes no lock.
func TestNextID_Fresh_PrintsBareID(t *testing.T) {
	root := nextProject(t)
	before := stateFiles(t, root, true)
	code, out, errOut := run(t, "next-id", "--root", root)
	if code != 0 || out != "S01\n" || errOut != "" {
		t.Errorf("next-id = %d, %q, %q; want 0, %q, no stderr", code, out, errOut, "S01\n")
	}
	sameFiles(t, "next-id", before, stateFiles(t, root, true))
}

// With --json the payload is the id alone, compact under --lean.
func TestNextID_JSON_IDOnly(t *testing.T) {
	root := trackProject(t)
	code, out, errOut := run(t, "next-id", "--json", "--root", root)
	if want := "{\n  \"id\": \"S10\"\n}\n"; code != 0 || out != want || errOut != "" {
		t.Errorf("next-id --json = %d, %q, %q; want 0, %q, no stderr", code, out, errOut, want)
	}
	code, out, errOut = run(t, "next-id", "--json", "--lean", "--root", root)
	if want := "{\"id\":\"S10\"}\n"; code != 0 || out != want || errOut != "" {
		t.Errorf("next-id --json --lean = %d, %q, %q; want 0, %q, no stderr", code, out, errOut, want)
	}
}

// next-id starts above a sibling worktree's counter, as add would.
func TestNextID_SiblingCounter_ClearsIt(t *testing.T) {
	root := siblingCounter(t)
	if code, out, errOut := run(t, "next-id", "--root", root); code != 0 || out != "S20\n" {
		t.Errorf("next-id = %d, %q, %q; want 0, %q", code, out, errOut, "S20\n")
	}
}

// next-id refuses the id it cannot hand out with FormatNext's code.
func TestNextID_Refusals_Code(t *testing.T) {
	for _, c := range []struct {
		prefix, held, code string
		exit               int
	}{
		{"S", "S10", "corrupt", 3},
		{"S", "s10", "case_collision", 2},
		{"s/", "S01", "bad_id", 2},
	} {
		root := trackProject(t, model.Item{ID: c.held, Title: "One", Status: "open", Importance: 2, Urgency: 2})
		ix := readIndex(t, root)
		ix.IDPrefix = c.prefix
		if err := jsonio.WriteJSON(filepath.Join(root, store.DirName, store.IndexName), ix.ToDict()); err != nil {
			t.Fatal(err)
		}
		code, out, errOut := run(t, "next-id", "--json", "--root", root)
		if code != c.exit || !strings.Contains(out, `"code": "`+c.code+`"`) {
			t.Errorf("prefix %s holding %s: next-id = %d, %q, %q; want %d and code %s", c.prefix, c.held, code, out, errOut, c.exit, c.code)
		}
	}
}

// next-id only reads, so a merge in progress does not refuse it.
func TestNextID_DuringMerge_Reads(t *testing.T) {
	root := mergeProject(t)
	if code, out, errOut := run(t, "next-id", "--root", root); code != 0 || out != "S10\n" {
		t.Errorf("next-id during a merge = %d, %q, %q; want 0, %q", code, out, errOut, "S10\n")
	}
}

func TestIDPrefix_NoArgument_PrintsPrefix(t *testing.T) {
	root := trackProject(t)
	before := stateFiles(t, root, false)
	if code, out, errOut := run(t, "id-prefix", "--root", root); code != 0 || out != "S\n" || errOut != "" {
		t.Errorf("id-prefix = %d, %q, %q; want 0, %q, no stderr", code, out, errOut, "S\n")
	}
	code, out, errOut := run(t, "id-prefix", "--json", "--root", root)
	if want := "{\n  \"prefix\": \"S\"\n}\n"; code != 0 || out != want || errOut != "" {
		t.Errorf("id-prefix --json = %d, %q, %q; want 0, %q, no stderr", code, out, errOut, want)
	}
	sameFiles(t, "id-prefix", before, stateFiles(t, root, false))
}

// --render renders with no argument too, as Python's _mutating wrapper does.
func TestIDPrefix_NoArgument_RenderRenders(t *testing.T) {
	root := trackProject(t)
	code, out, errOut := run(t, "id-prefix", "--render", "--root", root)
	if want := "S\nrendered 2 file(s)\n"; code != 0 || out != want || errOut != "" {
		t.Errorf("id-prefix --render = %d, %q, %q; want 0, %q, no stderr", code, out, errOut, want)
	}
}

// A case change writes the index, the id.prefix of config.json with every
// other key kept where it was, and one history line.
func TestIDPrefix_CaseChange_UpdatesIndexConfigAndLog(t *testing.T) {
	root := trackProject(t)
	configPath := filepath.Join(root, store.DirName, store.ConfigName)
	writeFile(t, configPath, `{"x_extra": 1, "id": {"width": 2, "prefix": "S", "x_id": true}, "boundary": "B"}`)

	code, out, errOut := run(t, "id-prefix", "s", "--root", root)
	if want := "id prefix changed S -> s; next id s10\n"; code != 0 || out != want || errOut != "" {
		t.Fatalf("id-prefix s = %d, %q, %q; want 0, %q, no stderr", code, out, errOut, want)
	}
	ix := readIndex(t, root)
	if ix.IDPrefix != "s" || ix.NextID != 10 || ix.Items[0].ID != "S01" {
		t.Errorf("index: prefix %q, next_id %d, first item %q; want s, 10, S01", ix.IDPrefix, ix.NextID, ix.Items[0].ID)
	}
	want := "{\n  \"x_extra\": 1,\n  \"id\": {\n    \"width\": 2,\n    \"prefix\": \"s\",\n    \"x_id\": true\n  },\n  \"boundary\": \"B\"\n}\n"
	if got := readFile(t, configPath); got != want {
		t.Errorf("config.json = %q; want %q", got, want)
	}
	lines := history(t, root)
	if want := `"item": "*", "action": "id_prefix", "from": "S", "to": "s"`; strings.Count(lines, "\n") != 1 || !strings.Contains(lines, want) {
		t.Errorf("history = %q; want one line holding %s", lines, want)
	}
	if exists(filepath.Join(root, store.DirName, store.RenderDirName)) {
		t.Error("id-prefix without --render rendered")
	}

	code, out, errOut = run(t, "id-prefix", "S", "--json", "--root", root)
	if want := "{\n  \"from\": \"s\",\n  \"to\": \"S\",\n  \"changed\": true,\n  \"next_id\": \"S10\"\n}\n"; code != 0 || out != want {
		t.Errorf("id-prefix S --json = %d, %q, %q; want 0, %q", code, out, errOut, want)
	}
}

func TestIDPrefix_SamePrefix_NoOpLogsNothing(t *testing.T) {
	root := trackProject(t)
	before := stateFiles(t, root, false)
	code, out, errOut := run(t, "id-prefix", "S", "--root", root)
	if want := "id prefix is already S; next id S10\n"; code != 0 || out != want || errOut != "" {
		t.Errorf("id-prefix S = %d, %q, %q; want 0, %q, no stderr", code, out, errOut, want)
	}
	code, out, errOut = run(t, "id-prefix", "S", "--json", "--root", root)
	if want := "{\n  \"from\": \"S\",\n  \"to\": \"S\",\n  \"changed\": false,\n  \"next_id\": \"S10\"\n}\n"; code != 0 || out != want {
		t.Errorf("id-prefix S --json = %d, %q, %q; want 0, %q", code, out, errOut, want)
	}
	sameFiles(t, "id-prefix S", before, stateFiles(t, root, false))
}

// A dry run reports what would change, a lagging config included, and writes
// and renders nothing.
func TestIDPrefix_DryRun_WritesNothing(t *testing.T) {
	root := trackProject(t)
	before := stateFiles(t, root, false)
	code, out, errOut := run(t, "id-prefix", "s", "--dry-run", "--render", "--root", root)
	if want := "id prefix would change S -> s; next id s10\n"; code != 0 || out != want || errOut != "" {
		t.Errorf("--dry-run = %d, %q, %q; want 0, %q, no stderr", code, out, errOut, want)
	}
	code, out, errOut = run(t, "id-prefix", "s", "--dry-run", "--json", "--root", root)
	want := "{\n  \"from\": \"S\",\n  \"to\": \"s\",\n  \"changed\": true,\n  \"next_id\": \"s10\",\n  \"dry_run\": true\n}\n"
	if code != 0 || out != want {
		t.Errorf("--dry-run --json = %d, %q, %q; want 0, %q", code, out, errOut, want)
	}
	if code, out, errOut := run(t, "id-prefix", "S", "--dry-run", "--root", root); code != 0 || out != "id prefix is already S; next id S10\n" {
		t.Errorf("--dry-run of the same prefix = %d, %q, %q", code, out, errOut)
	}
	sameFiles(t, "a dry run", before, stateFiles(t, root, false))

	// The index already says s but the config still says S.
	ix := readIndex(t, root)
	ix.IDPrefix = "s"
	if err := jsonio.WriteJSON(filepath.Join(root, store.DirName, store.IndexName), ix.ToDict()); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := run(t, "id-prefix", "s", "--dry-run", "--root", root); code != 0 || out != "id prefix would change s -> s; next id s10\n" {
		t.Errorf("--dry-run with a lagging config = %d, %q, %q", code, out, errOut)
	}
}

func TestIDPrefix_Refusals_UsageWritesNothing(t *testing.T) {
	root := trackProject(t)
	before := stateFiles(t, root, false)
	for _, prefix := range []string{"", "T", "s/"} {
		for _, extra := range [][]string{nil, {"--dry-run"}} {
			args := append([]string{"id-prefix", prefix, "--json", "--root", root}, extra...)
			code, out, errOut := run(t, args...)
			if code != 2 || !strings.Contains(out, `"code": "usage"`) {
				t.Errorf("%q = %d, %q, %q; want 2 and code usage", args, code, out, errOut)
			}
		}
	}
	sameFiles(t, "a refused id-prefix", before, stateFiles(t, root, false))
}

// The next id it reports is this checkout's counter, not a sibling's.
func TestIDPrefix_NextID_IgnoresSiblingCounter(t *testing.T) {
	root := siblingCounter(t)
	code, out, errOut := run(t, "id-prefix", "s", "--dry-run", "--root", root)
	if want := "id prefix would change S -> s; next id s10\n"; code != 0 || out != want {
		t.Errorf("id-prefix s --dry-run = %d, %q, %q; want 0, %q", code, out, errOut, want)
	}
}

// A change goes through the render gate: --render renders after it, and
// --render --strict writes nothing when the render fails.
func TestIDPrefix_Render_StrictFailureWritesNothing(t *testing.T) {
	root := trackProject(t)
	code, out, errOut := run(t, "id-prefix", "s", "--render", "--root", root)
	if want := "id prefix changed S -> s; next id s10\nrendered 2 file(s)\n"; code != 0 || out != want || errOut != "" {
		t.Errorf("--render = %d, %q, %q; want 0, %q, no stderr", code, out, errOut, want)
	}
	writeFile(t, filepath.Join(root, store.DirName, store.TemplatesDirName, "roadmap.md"), "{{nope}}\n")
	before := stateFiles(t, root, false)
	code, out, errOut = run(t, "id-prefix", "S", "--render", "--strict", "--root", root)
	if code == 0 || out != "" {
		t.Errorf("--render --strict with a broken template = %d, %q, %q; want a failure and no stdout", code, out, errOut)
	}
	sameFiles(t, "a failed strict id-prefix", before, stateFiles(t, root, false))

	code, out, errOut = run(t, "id-prefix", "S", "--strict", "--root", root)
	// The heal of the stale render warns on stderr first.
	if code != 2 || !strings.HasSuffix(errOut, "slicer: --strict has no effect without --render\n") {
		t.Errorf("--strict without --render = %d, %q, %q; want 2 and the usage message", code, out, errOut)
	}
	sameFiles(t, "--strict without --render", before, stateFiles(t, root, false))
}

// A merge in progress refuses a change, not the read or the dry run.
func TestIDPrefix_DuringMerge_OnlyChangeRefused(t *testing.T) {
	root := mergeProject(t)
	before := stateFiles(t, root, false)
	code, out, errOut := run(t, "id-prefix", "s", "--json", "--root", root)
	if code != 2 || !strings.Contains(out, `"code": "merge_in_progress"`) {
		t.Errorf("id-prefix s = %d, %q, %q; want 2 and code merge_in_progress", code, out, errOut)
	}
	for _, args := range [][]string{{"id-prefix"}, {"id-prefix", "s", "--dry-run"}} {
		if code, out, errOut := run(t, append(args, "--root", root)...); code != 0 {
			t.Errorf("%v during a merge = %d, %q, %q; want 0", args, code, out, errOut)
		}
	}
	sameFiles(t, "id-prefix during a merge", before, stateFiles(t, root, false))
}

// renumber --dry-run lists each old and new id and changes no file; the real run
// makes the same change, renders the new ids, and exits 0 both times.
func TestRenumber_DryRunThenRun(t *testing.T) {
	root := trackProject(t, model.Item{ID: "S_3f9a2c", Title: "One", ShortTitle: jsonio.String("One"), Status: "open",
		HasSlice: true, Importance: 2, Urgency: 2})
	sl := &model.Slice{ID: "S_3f9a2c", Title: "One", Lead: []string{}, Notes: []string{}}
	b, err := jsonio.Encode(sl.ToDict())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, store.DirName, store.SlicesDirName, "S_3f9a2c.json"), string(b))
	before := stateFiles(t, root, false)

	code, out, errOut := run(t, "renumber", "--dry-run", "--root", root)
	if want := "S_3f9a2c -> S10\n"; code != 0 || out != want || errOut != "" {
		t.Errorf("renumber --dry-run = %d, %q, %q; want 0, %q, no stderr", code, out, errOut, want)
	}
	code, out, errOut = run(t, "renumber", "--dry-run", "--json", "--root", root)
	if code != 0 || errOut != "" || !strings.Contains(out, `"from": "S_3f9a2c"`) || !strings.Contains(out, `"to": "S10"`) ||
		!strings.Contains(out, `"dry_run": true`) {
		t.Errorf("renumber --dry-run --json = %d, %q, %q; want 0 with the pair and dry_run", code, out, errOut)
	}
	sameFiles(t, "renumber --dry-run", before, stateFiles(t, root, false))

	code, out, errOut = run(t, "renumber", "--json", "--render", "--root", root)
	if code != 0 || errOut != "" || !strings.Contains(out, `"to": "S10"`) || strings.Contains(out, `"dry_run"`) {
		t.Errorf("renumber --json --render = %d, %q, %q; want 0 with the pair and no dry_run", code, out, errOut)
	}
	ix := readIndex(t, root)
	if len(ix.Items) != 1 || ix.Items[0].ID != "S10" || ix.NextID != 11 {
		t.Errorf("index after renumber = %+v, next_id %d; want S10 and next_id 11", ix.Items, ix.NextID)
	}
	if exists(filepath.Join(root, store.DirName, store.SlicesDirName, "S_3f9a2c.json")) || !exists(filepath.Join(root, store.DirName, store.SlicesDirName, "S10.json")) {
		t.Error("the slice file did not move to its new id")
	}
	if !exists(filepath.Join(root, store.DirName, store.RenderDirName, "slices", "S10.md")) {
		t.Error("renumber --render did not render the new id")
	}
	if code, out, errOut := run(t, "renumber", "--dry-run", "--root", root); code != 0 || out != "no provisional ids\n" || errOut != "" {
		t.Errorf("renumber --dry-run after the run = %d, %q, %q; want 0 and no provisional ids", code, out, errOut)
	}
}

// renumber takes its ids above a sibling worktree's counter, as add does.
func TestRenumber_SiblingCounter_ClearsIt(t *testing.T) {
	root := siblingCounter(t)
	ix := readIndex(t, root)
	ix.Items = append(ix.Items, model.Item{ID: "S_3f9a2c", Title: "One", Status: "open", Importance: 2, Urgency: 2})
	if err := jsonio.WriteJSON(filepath.Join(root, store.DirName, store.IndexName), ix.ToDict()); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := run(t, "renumber", "--dry-run", "--root", root); code != 0 || out != "S_3f9a2c -> S20\n" || errOut != "" {
		t.Errorf("renumber --dry-run = %d, %q, %q; want 0 and S_3f9a2c -> S20", code, out, errOut)
	}
}

// A merge in progress refuses a real renumber, not the dry run.
func TestRenumber_DuringMerge_OnlyChangeRefused(t *testing.T) {
	root := mergeProject(t)
	if code, out, errOut := run(t, "renumber", "--json", "--root", root); code != 2 || !strings.Contains(out, `"code": "merge_in_progress"`) {
		t.Errorf("renumber during a merge = %d, %q, %q; want 2 and code merge_in_progress", code, out, errOut)
	}
	if code, out, errOut := run(t, "renumber", "--dry-run", "--root", root); code != 0 {
		t.Errorf("renumber --dry-run during a merge = %d, %q, %q; want 0", code, out, errOut)
	}
}

// Every form of id-prefix takes the project lock.
func TestIDPrefix_LockHeld_Refused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no flock, so the project lock never refuses a writer")
	}
	root := trackProject(t)
	release, err := store.ProjectLock(root, store.LockTimeout())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	t.Setenv(store.LockTimeoutEnv, "0.05")
	for _, args := range [][]string{{"id-prefix"}, {"id-prefix", "s"}, {"id-prefix", "s", "--dry-run"}} {
		code, out, errOut := run(t, append(args, "--json", "--root", root)...)
		if code != 3 || !strings.Contains(out, `"code": "locked"`) {
			t.Errorf("%v with the lock held = %d, %q, %q; want 3 and code locked", args, code, out, errOut)
		}
	}
}
