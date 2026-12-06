package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// The expected text and JSON in these tests is what the Python slicer prints
// for the same commands.

// removeItems are S08 and S09, each with a slice file; next_id is 10, so S09
// is the most recent id.
func removeItems() []model.Item {
	mk := func(id string) model.Item {
		return model.Item{ID: id, Title: "T" + id, Status: "open", HasSlice: true, Importance: 2, Urgency: 2}
	}
	return []model.Item{mk("S08"), mk("S09")}
}

func slicePath(root, folder, id string) string {
	return filepath.Join(root, store.DirName, store.SlicesDirName, folder, id+".json")
}

const reclaimed = "it was the most recent id and nothing refers to it"

// TestRemove_Retire_TextAndJSON: `remove ID --reason` retires the item and
// prints the id, the reason and the status label; with --json the payload is
// the item with "mode": "retire" last. `retire ID --reason` is the same
// command and prints the same.
func TestRemove_Retire_TextAndJSON(t *testing.T) {
	root := lifecycleProject(t, removeItems()...)
	code, out, errOut := run(t, "remove", "S08", "--reason", "superseded", "--root", root)
	want := "S08 retired · superseded\n     id stays claimed; still listed as retired\n"
	if code != 0 || out != want || errOut != "" {
		t.Fatalf("remove = %d, %q, %q; want 0, %q, empty", code, out, errOut, want)
	}
	if exists(slicePath(root, "", "S08")) || !exists(slicePath(root, "retired", "S08")) {
		t.Error("the slice file did not move to retired/")
	}
	if it := readIndex(t, root).Get("S08"); it == nil || it.Status != "retired" || it.Reason != "superseded" {
		t.Errorf("stored item = %+v", it)
	}
	if h := history(t, root); !strings.Contains(h, `"item": "S08", "action": "retire", "from": "open", "to": "retired", "note": "superseded"`) {
		t.Errorf("history = %q", h)
	}

	code, out, errOut = run(t, "retire", "S09", "--reason", "superseded", "--json", "--root", root)
	if code != 0 || errOut != "" || !strings.HasPrefix(out, "{\n  \"id\": \"S09\",") ||
		!strings.Contains(out, "\"status\": \"retired\"") || !strings.HasSuffix(out, ",\n  \"mode\": \"retire\"\n}\n") {
		t.Fatalf("retire --json = %d, %q, %q", code, out, errOut)
	}
}

// TestRemove_Retire_InGitRepo_StderrNamesTheMove: in a Git work tree the file
// moves on disk only, so one stderr line names the move and the staging
// command; outside Git nothing is printed.
func TestRemove_Retire_InGitRepo_StderrNamesTheMove(t *testing.T) {
	root := lifecycleProject(t, removeItems()...)
	gitT(t, root, "init", "-q")
	code, _, errOut := run(t, "remove", "S08", "--reason", "obsolete", "--root", root)
	want := "slicer: moved .slicer/slices/S08.json to .slicer/slices/retired/S08.json; git sees a delete and an " +
		"untracked file until both are staged, so stage them before committing: git add -A .slicer/slices\n"
	if code != 0 || errOut != want {
		t.Errorf("remove in git = %d, stderr %q; want 0, %q", code, errOut, want)
	}
}

// TestRemove_Retire_NoFileToMove_NoStderrHint: an item with no slice file has
// nothing to move, so even in Git no hint is printed.
func TestRemove_Retire_NoFileToMove_NoStderrHint(t *testing.T) {
	root := trackProject(t)
	gitT(t, root, "init", "-q")
	code, _, errOut := run(t, "remove", "S01", "--reason", "obsolete", "--root", root)
	if code != 0 || errOut != "" {
		t.Errorf("remove = %d, stderr %q; want 0 and none", code, errOut)
	}
}

// TestRemove_Retire_StrictRenderFails_NoHintAndNothingSaved: under --render
// --strict a failed render leaves the index and the slice file as they were
// and prints no staging hint.
func TestRemove_Retire_StrictRenderFails_NoHintAndNothingSaved(t *testing.T) {
	root := lifecycleProject(t, removeItems()...)
	gitT(t, root, "init", "-q")
	writeFile(t, filepath.Join(root, store.DirName, store.TemplatesDirName, "slice.md"), "# {{id}}\n\n{{nope}}\n")
	index := readFile(t, filepath.Join(root, store.DirName, store.IndexName))
	code, out, errOut := run(t, "remove", "S08", "--reason", "x", "--render", "--strict", "--json", "--root", root)
	if code == 0 || !strings.Contains(out, `"code": "render"`) || strings.Contains(errOut, "git add") {
		t.Errorf("strict remove = %d, %q, %q; want a render error and no hint", code, out, errOut)
	}
	if readFile(t, filepath.Join(root, store.DirName, store.IndexName)) != index || !exists(slicePath(root, "", "S08")) ||
		exists(slicePath(root, "retired", "S08")) {
		t.Error("a failed strict retire changed state")
	}
}

// TestRemove_Purge_TextAndJSON: a purge prints whether the id was freed and
// why; with --json the payload is id, mode, id_freed, reason, file_removed in
// that order.
func TestRemove_Purge_TextAndJSON(t *testing.T) {
	root := lifecycleProject(t, removeItems()...)
	code, out, errOut := run(t, "remove", "S08", "--purge", "--root", root)
	want := "S08 deleted · id kept burned: S08 is not the most recent id\n"
	if code != 0 || out != want || errOut != "" {
		t.Fatalf("purge S08 = %d, %q, %q; want 0, %q, empty", code, out, errOut, want)
	}
	if exists(slicePath(root, "", "S08")) || readIndex(t, root).Get("S08") != nil {
		t.Error("S08 is not gone")
	}

	code, out, errOut = run(t, "remove", "S09", "--purge", "--json", "--root", root)
	want = "{\n  \"id\": \"S09\",\n  \"mode\": \"purge\",\n  \"id_freed\": true,\n  \"reason\": \"" + reclaimed +
		"\",\n  \"file_removed\": true\n}\n"
	if code != 0 || out != want || errOut != "" {
		t.Fatalf("purge S09 --json = %d, %q, %q; want 0, %q, empty", code, out, errOut, want)
	}
	if ix := readIndex(t, root); ix.NextID != 9 {
		t.Errorf("next_id = %d; want 9", ix.NextID)
	}
}

// TestRemove_Purge_BlockedWithoutForce: a purge a dependent blocks exits 2
// with the reason and "Pass --force." and changes nothing.
func TestRemove_Purge_BlockedWithoutForce(t *testing.T) {
	items := removeItems()
	items[1].DependsOn = []string{"S08"}
	root := lifecycleProject(t, items...)
	code, out, errOut := run(t, "remove", "S08", "--purge", "--root", root)
	if code != 2 || out != "" || !strings.Contains(errOut, "cannot purge S08: S09 depend(s) on it. Pass --force.") {
		t.Errorf("purge = %d, %q, %q", code, out, errOut)
	}
	if !exists(slicePath(root, "", "S08")) || readIndex(t, root).Get("S08") == nil {
		t.Error("a refused purge changed state")
	}
	if code, _, errOut := run(t, "remove", "S08", "--purge", "--force", "--root", root); code != 0 {
		t.Errorf("forced purge = %d, %q", code, errOut)
	}
}

// TestRemove_DryRun_Purge: the preview names the slice file and the id's fate
// and writes nothing; the JSON payload is id, mode, dry_run, blockers, file,
// id_freed, reason in that order.
func TestRemove_DryRun_Purge(t *testing.T) {
	root := lifecycleProject(t, removeItems()...)
	dir := filepath.Join(root, store.DirName)
	index := readFile(t, filepath.Join(dir, store.IndexName))
	// The command prints the resolved path (macOS /var is /private/var; Windows
	// expands 8.3 names), so the expectation resolves the root too.
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	file := slicePath(real, "", "S09")

	code, out, errOut := run(t, "remove", "S09", "--purge", "--dry-run", "--root", root)
	want := "S09 would be purged (dry run)\n     file: " + file + "\n     id would be freed: " + reclaimed + "\n"
	if code != 0 || out != want || errOut != "" {
		t.Fatalf("dry run = %d, %q, %q; want 0, %q, empty", code, out, errOut, want)
	}
	code, out, _ = run(t, "remove", "S08", "--purge", "--dry-run", "--json", "--root", root)
	want = "{\n  \"id\": \"S08\",\n  \"mode\": \"purge\",\n  \"dry_run\": true,\n  \"blockers\": [],\n  \"file\": " +
		quoted(slicePath(real, "", "S08")) + ",\n  \"id_freed\": false,\n  \"reason\": \"S08 is not the most recent id\"\n}\n"
	if code != 0 || out != want {
		t.Fatalf("dry run --json = %d, %q; want %q", code, out, want)
	}
	if readFile(t, filepath.Join(dir, store.IndexName)) != index || !exists(file) || exists(filepath.Join(dir, store.LogName)) {
		t.Error("a dry run wrote something")
	}
}

// TestRemove_DryRun_PurgeNoFileAndBlockers: a row with no slice file says "no
// slice file", and blockers are listed with the --force hint.
func TestRemove_DryRun_PurgeNoFileAndBlockers(t *testing.T) {
	root := trackProject(t, model.Item{ID: "S01", Title: "One", Status: "open", Importance: 2, Urgency: 2},
		model.Item{ID: "S02", Title: "Two", Status: "open", DependsOn: []string{"S01"}, Importance: 2, Urgency: 2})
	code, out, _ := run(t, "remove", "S01", "--purge", "--dry-run", "--root", root)
	want := "S01 would be purged (dry run)\n     no slice file\n     id would be kept burned: S01 is not the most recent id\n" +
		"     blockers: S02 depend(s) on it (pass --force)\n"
	if code != 0 || out != want {
		t.Errorf("dry run = %d, %q; want %q", code, out, want)
	}
}

// TestRemove_DryRun_Retire: a retire preview says the id stays claimed and the
// file would move, and its JSON has no id fate.
func TestRemove_DryRun_Retire(t *testing.T) {
	root := lifecycleProject(t, removeItems()...)
	code, out, errOut := run(t, "retire", "S08", "--reason", "x", "--dry-run", "--root", root)
	want := "S08 would be retired (dry run)\n     id stays claimed; slice would move to the retired folder\n"
	if code != 0 || out != want || errOut != "" {
		t.Fatalf("retire dry run = %d, %q, %q; want 0, %q", code, out, errOut, want)
	}
	if !exists(slicePath(root, "", "S08")) || readIndex(t, root).Get("S08").Status != "open" {
		t.Error("a dry run changed state")
	}
	_, out, _ = run(t, "remove", "S08", "--reason", "x", "--dry-run", "--json", "--root", root)
	if !strings.Contains(out, "\"mode\": \"retire\"") || !strings.Contains(out, "\"id_freed\": false,\n  \"reason\": \"\"\n}") {
		t.Errorf("retire dry run --json = %q", out)
	}
}

// TestRemove_Strict_PurgeDeletesFileAfterRender: `remove --purge --render
// --strict` deletes the file and renders; a failed render keeps the file.
func TestRemove_Strict_PurgeDeletesFileAfterRender(t *testing.T) {
	root := lifecycleProject(t, removeItems()...)
	tmpl := filepath.Join(root, store.DirName, store.TemplatesDirName, "slice.md")
	good := readFile(t, tmpl)
	writeFile(t, tmpl, "# {{id}}\n\n{{nope}}\n")
	if code, out, _ := run(t, "remove", "S08", "--purge", "--render", "--strict", "--json", "--root", root); code == 0 ||
		!strings.Contains(out, `"code": "render"`) || !exists(slicePath(root, "", "S08")) || readIndex(t, root).Get("S08") == nil {
		t.Fatalf("failed strict purge = %d, %q; want a render error and S08 kept", code, out)
	}
	writeFile(t, tmpl, good)
	code, out, errOut := run(t, "remove", "S08", "--purge", "--render", "--strict", "--root", root)
	if code != 0 || errOut != "" || !strings.HasPrefix(out, "S08 deleted · id kept burned") || !strings.Contains(out, "rendered ") {
		t.Fatalf("strict purge = %d, %q, %q", code, out, errOut)
	}
	if exists(slicePath(root, "", "S08")) || readIndex(t, root).Get("S08") != nil {
		t.Error("S08 is not gone")
	}
}

// TestRemove_Usage: remove needs exactly one of --reason and --purge, retire
// needs --reason and has no --purge, and --strict needs --render.
func TestRemove_Usage(t *testing.T) {
	root := lifecycleProject(t, removeItems()...)
	index := readFile(t, filepath.Join(root, store.DirName, store.IndexName))
	for _, args := range [][]string{
		{"remove", "S08"},
		{"remove", "S08", "--purge", "--reason", "x"},
		{"retire", "S08"},
		{"retire", "S08", "--reason", "x", "--purge"},
		{"remove", "S08", "--reason", "x", "--strict"},
		{"remove", "S08", "--purge", "--dry-run", "--strict"},
	} {
		if code, _, _ := run(t, append(args, "--root", root)...); code != 2 {
			t.Errorf("%v exited %d; want 2", args, code)
		}
	}
	if readFile(t, filepath.Join(root, store.DirName, store.IndexName)) != index {
		t.Error("a usage error changed the index")
	}
	if _, err := os.Stat(slicePath(root, "", "S08")); err != nil {
		t.Error("a usage error removed the slice file")
	}
}

// TestRemove_UnknownItem_NoSuchItem: an unknown id is code no_such_item for
// both modes and both command names.
func TestRemove_UnknownItem_NoSuchItem(t *testing.T) {
	root := lifecycleProject(t, removeItems()...)
	for _, args := range [][]string{
		{"remove", "S99", "--purge"}, {"remove", "S99", "--reason", "x"}, {"retire", "S99", "--reason", "x"},
		{"remove", "S99", "--purge", "--dry-run"},
	} {
		code, out, _ := run(t, append(args, "--json", "--root", root)...)
		if code != 2 || !strings.Contains(out, `"code": "no_such_item"`) || !strings.Contains(out, `"command": "`+args[0]+`"`) {
			t.Errorf("%v = %d, %q", args, code, out)
		}
	}
}

// quoted is s as a JSON string, as the command prints it (a Windows path holds
// backslashes).
func quoted(s string) string {
	data, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(data)
}
