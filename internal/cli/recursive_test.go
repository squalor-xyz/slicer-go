package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// recursiveTop holds two rendered projects: a, with one open item, and b,
// whose only item is parked, so next finds nothing there.
func recursiveTop(t *testing.T) string {
	t.Helper()
	top := topDir(t)
	renderedProject(t, filepath.Join(top, "a"),
		model.Item{ID: "S01", Title: "In a", Status: "open", Importance: 2, Urgency: 2})
	renderedProject(t, filepath.Join(top, "b"),
		model.Item{ID: "S01", Title: "In b", Status: "parked", Importance: 2, Urgency: 2})
	return top
}

// renderedProject makes a project at root as `slicer init` does, with items
// and a current render.
func renderedProject(t *testing.T, root string, items ...model.Item) {
	t.Helper()
	if err := os.MkdirAll(root, 0o777); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := run(t, "init", "--root", root); code != 0 {
		t.Fatalf("init %s: %d, %q", root, code, errOut)
	}
	writeProject(t, root, items...)
	if code, _, errOut := run(t, "render", "--root", root); code != 0 {
		t.Fatalf("render %s: %d, %q", root, code, errOut)
	}
}

var recursiveReads = []string{"list", "next", "status", "stats", "check"}

// Under -r each project's entry is what the command gives alone, in text and
// in JSON, and the exit status is the worst one.
func TestRecursive_Reads_MatchEachAlone(t *testing.T) {
	top := recursiveTop(t)
	for _, command := range recursiveReads {
		var blocks, entries []string
		wantExit := 0
		for _, rel := range []string{"a", "b"} {
			root := filepath.Join(top, rel)
			code, text, _ := run(t, command, "--root", root)
			wantExit = max(wantExit, code)
			blocks = append(blocks, "== "+rel+" ==\n"+strings.TrimSuffix(text, "\n"))
			_, alone, _ := run(t, command, "--root", root, "--json", "--lean")
			entries = append(entries, `{"path":"`+rel+`","exit":`+string(rune('0'+code))+`,"result":`+
				strings.TrimSuffix(alone, "\n")+`}`)
		}
		expectRun(t, wantExit, strings.Join(blocks, "\n\n")+"\n", "", command, "-r", "--root", top)
		expectRun(t, wantExit, `{"projects":[`+strings.Join(entries, ",")+"]}\n", "",
			command, "--recursive", "--root", top, "--json", "--lean")
	}
	// next found nothing in b, which is its exit 2 with the rest printed.
	if code, _, _ := run(t, "next", "-r", "--root", top); code != 2 {
		t.Errorf("next -r exit %d, want 2", code)
	}
	// Without --lean the reply is indented and the results unshaped.
	code, out, errOut := run(t, "list", "-r", "--root", top, "--json")
	_, alone, _ := run(t, "list", "--root", filepath.Join(top, "a"), "--json")
	if code != 0 || errOut != "" || !strings.HasPrefix(out, "{\n  \"projects\": [\n") {
		t.Fatalf("list -r --json: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	got := compactJSON(t, at(t, decodeJSON(t, out), "projects", "0", "result"))
	if want := compactJSON(t, decodeJSON(t, alone)); got != want {
		t.Errorf("result %s\nwant %s", got, want)
	}
}

// Without --root, -r searches the working directory, and a project there is
// ".".
func TestRecursive_WorkingDirectoryIsDot(t *testing.T) {
	top := topDir(t)
	projectsAt(t, top, ".")
	t.Chdir(top)
	_, alone, _ := run(t, "list")
	expectRun(t, 0, "== . ==\n"+alone, "", "list", "-r")
}

// A drifted project fails check -r while the others still report.
func TestRecursive_Check_Drift(t *testing.T) {
	top := recursiveTop(t)
	writeFile(t, filepath.Join(top, "b", store.DirName, store.RenderDirName, "ROADMAP.md"), "stale\n")
	code, out, errOut := run(t, "check", "-r", "--root", top, "--json")
	if code != 1 || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	reply := decodeJSON(t, out)
	got := compactJSON(t, jsonio.Array{
		at(t, reply, "projects", "0", "exit"), at(t, reply, "projects", "0", "result", "ok"),
		at(t, reply, "projects", "1", "exit"), at(t, reply, "projects", "1", "result", "ok")})
	if got != `[0,true,1,false]` {
		t.Errorf("exits and ok = %s", got)
	}
}

// A project that cannot be loaded is an error entry; an empty result survives
// --lean.
func TestRecursive_CorruptProject(t *testing.T) {
	top := topDir(t)
	writeProject(t, filepath.Join(top, "empty"))
	projectsAt(t, top, "broken", "z")
	writeFile(t, filepath.Join(top, "broken", store.DirName, store.IndexName), "{")
	code, out, errOut := run(t, "list", "-r", "--root", top, "--json", "--lean")
	if code != 3 || errOut != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q; want 3", code, out, errOut)
	}
	reply := decodeJSON(t, out)
	broken := at(t, reply, "projects", "0")
	if got := objectKeys(broken); !slices.Equal(got, []string{"path", "exit", "error"}) {
		t.Fatalf("entry keys %q", got)
	}
	if got := objectKeys(at(t, broken, "error")); !slices.Equal(got, []string{"code", "message"}) {
		t.Errorf("error keys %q", got)
	}
	message := string(at(t, broken, "error", "message").(jsonio.String))
	if at(t, broken, "error", "code") != jsonio.String("corrupt") || !strings.Contains(message, store.IndexName) {
		t.Errorf("error = %s", compactJSON(t, at(t, broken, "error")))
	}
	if got := compactJSON(t, jsonio.Array{at(t, broken, "exit"), at(t, reply, "projects", "1", "result"),
		at(t, reply, "projects", "2", "exit")}); got != `[3,[],0]` {
		t.Errorf("exits and empty result = %s", got)
	}
	code, out, _ = run(t, "list", "-r", "--root", top)
	if code != 3 || !strings.HasPrefix(out, "== broken ==\nerror: "+message+"\n\n== empty ==\n") {
		t.Errorf("text: exit %d, %q", code, out)
	}
}

// With no project at or below the start, which is not searched upward, each
// read refuses with no_project.
func TestRecursive_NoProject(t *testing.T) {
	top := topDir(t)
	projectsAt(t, top, ".")
	below := filepath.Join(top, "below")
	if err := os.MkdirAll(below, 0o777); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(top, "file")
	writeFile(t, file, "")
	for _, command := range recursiveReads {
		for _, root := range []string{below, filepath.Join(top, "missing"), file} {
			message := "no .slicer/ found in " + root +
				" or any directory below it; run `slicer init` in a project root, or drop -r"
			expectRun(t, 2, "{\n  \"error\": {\n    \"code\": \"no_project\",\n    \"message\": \""+strings.ReplaceAll(message, `\`, `\\`)+
				"\",\n    \"command\": \""+command+"\"\n  }\n}\n", "slicer: "+message+"\n",
				command, "-r", "--root", root, "--json")
		}
	}
}

// next -r only reads: a flag that changes state is refused and nothing is
// written; its other checks run per project.
func TestRecursive_Next_ReadOnly(t *testing.T) {
	top := recursiveTop(t)
	before := tree(t, top)
	for _, tc := range []struct {
		args  []string
		flags string
	}{
		{[]string{"--start"}, "--start"},
		{[]string{"--render"}, "--render"},
		{[]string{"--owner", ""}, "--owner"},
		{[]string{"--start-to", "started"}, "--start-to"},
		{[]string{"--start", "--render", "--owner", "kim"}, "--start, --render, --owner"},
	} {
		code, out, errOut := run(t, append([]string{"next", "-r", "--root", top, "--json"}, tc.args...)...)
		want := "slicer: --recursive is read-only and cannot be combined with " + tc.flags +
			"; drop -r to change one project\n"
		if code != 2 || errOut != want || errorCode(t, out) != "usage" {
			t.Errorf("next -r %q: exit %d, stdout %q, stderr %q", tc.args, code, out, errOut)
		}
	}
	if after := tree(t, top); len(after) != len(before) {
		t.Errorf("files changed: %v", keys(after))
	}
	for path, want := range before {
		if got := tree(t, top)[path]; got != want {
			t.Errorf("%s changed", path)
		}
	}
}

// A directory the search cannot examine is an io entry and exit 3.
func TestRecursive_Unreadable(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs permissions that deny a listing")
	}
	top := topDir(t)
	locked := filepath.Join(top, "locked")
	if err := os.MkdirAll(locked, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o777) })
	code, out, errOut := run(t, "status", "-r", "--root", top, "--json", "--lean")
	if code != 3 || errOut != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q; want 3", code, out, errOut)
	}
	entry := at(t, decodeJSON(t, out), "projects", "0")
	got := compactJSON(t, jsonio.Array{at(t, entry, "path"), at(t, entry, "exit"), at(t, entry, "error", "code")})
	if got != `["locked",3,"io"]` {
		t.Errorf("entry = %s", got)
	}
	code, out, _ = run(t, "status", "-r", "--root", top)
	if code != 3 || !strings.HasPrefix(out, "== locked ==\nerror: ") {
		t.Errorf("text: exit %d, %q", code, out)
	}
}
