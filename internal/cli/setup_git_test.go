package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// All tests here cover Implement step 1: the drivers exit and report as
// Python's, and setup-git prints the git configuration that runs them.

// drive writes the three versions of a file and runs the merge driver on them.
// It returns the exit status, both streams and what the driver left in ours.
func drive(t *testing.T, command, base, ours, theirs string) (int, string, string, string) {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{"base": base, "ours": ours, "theirs": theirs} {
		writeFile(t, filepath.Join(dir, name), text)
	}
	code, out, errOut := run(t, command, filepath.Join(dir, "base"), filepath.Join(dir, "ours"), filepath.Join(dir, "theirs"))
	return code, out, errOut, readFile(t, filepath.Join(dir, "ours"))
}

// refuseMerges makes the git merge probe of the write path refuse, as it does
// while a merge is in progress.
func refuseMerges(t *testing.T) {
	t.Helper()
	saved := requireNoMerge
	t.Cleanup(func() { requireNoMerge = saved })
	requireNoMerge = func(string) error {
		return &serr.SlicerError{Code: "state", Message: "merge in progress"}
	}
}

func TestMergeIndexCommand_ExitAndReport(t *testing.T) {
	// Git runs the drivers in the middle of a merge, so nothing may refuse
	// them for that, and they need no project.
	refuseMerges(t)
	item := func(title, status string) string {
		return `{"items":[{"id":"S01","title":"` + title + `","status":"` + status + `"}]}`
	}
	code, out, errOut, got := drive(t, "merge-index", item("a", "open"), item("a", "done"), item("b", "open"))
	if code != 0 || out != "" || errOut != "" || !strings.Contains(got, `"title": "b"`) || !strings.Contains(got, `"status": "done"`) {
		t.Errorf("clean merge = %d, %q, %q:\n%s", code, out, errOut, got)
	}
	code, out, errOut, got = drive(t, "merge-index", item("a", "open"), item("o", "done"), item("t", "x"))
	want := "slicer merge-index: conflict at items/S01/title\nslicer merge-index: conflict at items/S01/status\n"
	if code != 1 || out != "" || errOut != want || !strings.Contains(got, "<<<<<<< ours\n") {
		t.Errorf("conflict = %d, %q, %q; want 1, %q:\n%s", code, out, errOut, want, got)
	}
	code, out, errOut, _ = drive(t, "merge-index",
		`{"items":[{"id":"A","title":"a","status":"open"},{"id":"G","title":"g","status":"open"}]}`,
		`{"items":[{"id":"G","title":"g","status":"open"}]}`,
		`{"items":[{"id":"A","title":"a","status":"open"},{"id":"G","title":"g","status":"open","depends_on":["A"]}]}`)
	if want := "slicer merge-index: G depends on unknown id A\n"; code != 1 || out != "" || errOut != want {
		t.Errorf("broken merge = %d, %q, %q; want 1, %q", code, out, errOut, want)
	}
	code, out, errOut, got = drive(t, "merge-index", item("a", "open"), "\xff", item("a", "open"))
	if code != 1 || out != "" || !strings.HasPrefix(errOut, "slicer: ") || !strings.Contains(errOut, "UTF-8") || got != "\xff" {
		t.Errorf("not text = %d, %q, %q, ours %q", code, out, errOut, got)
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	code, out, errOut, _ = drive(t, "merge-index", "a\n", "b\n", "c\n")
	if want := "slicer merge-index: an input is not a readable index; merging it as text and never as clean\n"; code != 1 || out != "" || errOut != want {
		t.Errorf("unreadable = %d, %q, %q; want 1, %q", code, out, errOut, want)
	}
}

func TestMergeSliceCommand_ExitCodes(t *testing.T) {
	refuseMerges(t)
	doc := func(title string) string { return `{"id":"S01","title":"` + title + `"}` }
	code, out, errOut, got := drive(t, "merge-slice", doc("a"), doc("a"), doc("b"))
	if code != 0 || out != "" || errOut != "" || !strings.Contains(got, `"title": "b"`) {
		t.Errorf("clean merge = %d, %q, %q:\n%s", code, out, errOut, got)
	}
	code, out, errOut, got = drive(t, "merge-slice", doc("a"), doc("o"), doc("t"))
	if code != 2 || out != "" || !strings.HasPrefix(errOut, "slicer: both sides changed the same slice value differently: conflict at title.") || got != doc("o") {
		t.Errorf("conflict = %d, %q, %q, ours %q", code, out, errOut, got)
	}
	code, _, errOut, _ = drive(t, "merge-slice", doc("a"), doc("o"), "[]")
	if code != 3 || !strings.HasPrefix(errOut, "slicer: the theirs version of the slice file is not a slice (not an object)") {
		t.Errorf("bad input = %d, %q", code, errOut)
	}
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "base"), doc("a"))
	writeFile(t, filepath.Join(dir, "ours"), doc("a"))
	missing := filepath.Join(dir, "theirs")
	code, _, errOut = run(t, "merge-slice", filepath.Join(dir, "base"), filepath.Join(dir, "ours"), missing)
	want := "slicer: [Errno 2] No such file or directory: " + pytext.Repr(missing) + "\n"
	if runtime.GOOS == "windows" {
		want = "slicer: [WinError 2] The system cannot find the file specified: " + pytext.Repr(missing) + "\n"
	}
	if code != 3 || errOut != want {
		t.Errorf("missing input = %d, %q; want 3, %q", code, errOut, want)
	}
}

// merge-item exits 0 with the merged row in ours, and 1 with a line for each
// field both sides changed differently, as merge-index does.
func TestMergeItemCommand_ExitCodes(t *testing.T) {
	refuseMerges(t)
	row := func(title, status string) string {
		return `{"id":"S01","title":"` + title + `","status":"` + status + `"}`
	}
	code, out, errOut, got := drive(t, "merge-item", row("a", "open"), row("a", "done"), row("b", "open"))
	if code != 0 || out != "" || errOut != "" || !strings.Contains(got, `"title": "b"`) || !strings.Contains(got, `"status": "done"`) {
		t.Errorf("clean merge = %d, %q, %q:\n%s", code, out, errOut, got)
	}
	code, out, errOut, got = drive(t, "merge-item", row("a", "open"), row("o", "open"), row("t", "open"))
	want := "slicer merge-item: conflict at items/S01/title\n"
	if code != 1 || out != "" || errOut != want || !strings.Contains(got, "<<<<<<< ours\n") {
		t.Errorf("conflict = %d, %q, %q; want 1, %q:\n%s", code, out, errOut, want, got)
	}
}

// slicerBinary builds cmd/slicer into a temporary directory, so git can run it
// as the index driver that setup-git prints.
func slicerBinary(t *testing.T) string {
	t.Helper()
	for _, tool := range []string{"git", "go"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
	}
	name := "slicer"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	bin := filepath.Join(t.TempDir(), name)
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/slicer").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

// indexDriverCommand is the index driver's command as setup-git prints it, with
// the slicer binary named by bin.
func indexDriverCommand(t *testing.T, bin string) string {
	t.Helper()
	const prefix = `git config merge.slicer-index.driver "`
	for _, c := range renderDriverCommands() {
		if rest, ok := strings.CutPrefix(c, prefix); ok {
			return strings.Replace(strings.TrimSuffix(rest, `"`), "slicer merge-index", filepath.ToSlash(bin)+" merge-index", 1)
		}
	}
	t.Fatal("setup-git prints no index driver")
	return ""
}

// TestMergeIndexDriver_RealMerge runs git merge with the built slicer as the
// index driver, configured with the command setup-git prints. Each branch files
// one item, so git calls the driver, and the merge must finish clean with both
// items. The driver runs before git writes MERGE_HEAD, and a project below the
// repository top is found from the path git passes as %P. A directory name with
// a space is one argument, and a name that holds shell syntax runs nothing.
func TestMergeIndexDriver_RealMerge(t *testing.T) {
	bin := slicerBinary(t)
	printed := indexDriverCommand(t, bin)
	index := func(next string, ids ...string) string {
		quoted := make([]string, len(ids))
		for i, id := range ids {
			quoted[i] = `"` + id + `"`
		}
		return `{"version": 12, "id_prefix": "S", "id_width": 2, "next_id": ` + next + `, "items": [` +
			strings.Join(quoted, ", ") + `]}` + "\n"
	}
	row := func(id string) string {
		return `{"id": "` + id + `", "title": "t", "status": "open"}` + "\n"
	}
	for _, tc := range []struct{ name, dir, driver string }{
		{"project at the top", "", printed},
		{"project in a directory with a space", "my proj", printed},
		{"a directory name the shell would run", "a$(touch marker)b", printed},
		{"clone with the driver line from before %P", "", filepath.ToSlash(bin) + ` merge-index %O %A %B`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := t.TempDir()
			t.Cleanup(func() {
				if _, err := os.Stat(filepath.Join(repo, "marker")); err == nil {
					t.Error("the driver ran a command named by the project's directory")
				}
			})
			write := func(rel, text string) {
				t.Helper()
				path := filepath.Join(repo, rel)
				if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
					t.Fatal(err)
				}
			}
			project := func(rel string) string { return filepath.Join(tc.dir, ".slicer", rel) }
			gitT(t, repo, "init", "-q", "-b", "main")
			write(".gitattributes", "index.json merge=slicer-index\n")
			write(project("config.json"), "{}\n")
			write(project("index.json"), index("3", "S01", "S02"))
			write(project("items/S01.json"), row("S01"))
			write(project("items/S02.json"), row("S02"))
			gitT(t, repo, "add", "-A")
			gitT(t, repo, "commit", "-q", "-m", "base")
			gitT(t, repo, "checkout", "-q", "-b", "theirs")
			write(project("index.json"), index("5", "S01", "S02", "S04"))
			write(project("items/S04.json"), row("S04"))
			gitT(t, repo, "add", "-A")
			gitT(t, repo, "commit", "-q", "-m", "theirs files S04")
			gitT(t, repo, "checkout", "-q", "main")
			write(project("index.json"), index("4", "S01", "S02", "S03"))
			write(project("items/S03.json"), row("S03"))
			gitT(t, repo, "add", "-A")
			gitT(t, repo, "commit", "-q", "-m", "ours files S03")
			gitT(t, repo, "config", "merge.slicer-index.driver", tc.driver)
			gitT(t, repo, "merge", "-q", "--no-edit", "theirs")
			st, err := store.ReadIndex(filepath.Join(repo, tc.dir))
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, it := range st.Items {
				ids = append(ids, it.ID)
			}
			if want := []string{"S01", "S02", "S03", "S04"}; !slices.Equal(ids, want) {
				t.Errorf("merged items = %q; want %q", ids, want)
			}
		})
	}
}

func TestMergeRelayRolesCommand_ReportsReissue(t *testing.T) {
	refuseMerges(t)
	matrix := func(text, next string) string {
		rules := ""
		if text != "" {
			rules = `{"id":"u1","text":"` + text + `"}`
		}
		return `{"version":3,"rows":[],"rules":[` + rules + `],"next_row":1,"next_rule":` + next + `}`
	}
	code, out, errOut, got := drive(t, "merge-relay-roles", matrix("", "1"), matrix("o", "2"), matrix("t", "2"))
	want := "slicer merge-relay-roles: rule u1 was issued on both sides; the one merged in is now u2\n"
	if code != 0 || out != "" || errOut != want || !strings.Contains(got, `"id": "u2"`) {
		t.Errorf("reissue = %d, %q, %q; want 0, %q:\n%s", code, out, errOut, want, got)
	}
	code, out, errOut, got = drive(t, "merge-relay-roles", matrix("a", "2"), matrix("o", "2"), matrix("t", "2"))
	if code != 2 || out != "" || !strings.HasPrefix(errOut, "slicer: both sides changed the same relay roles value differently: ") || got != matrix("o", "2") {
		t.Errorf("conflict = %d, %q, %q, ours %q", code, out, errOut, got)
	}
}

// The commands setup-git prints name only drivers this build runs.
func TestSetupGit_PrintsDriverCommands(t *testing.T) {
	nowhere := filepath.Join(realTemp(t), "absent")
	text := strings.Join(renderDriverCommands(), "\n") + "\n"
	code, out, errOut := run(t, "setup-git", "--root", nowhere)
	if code != 0 || out != text || errOut != "" {
		t.Fatalf("setup-git = %d, %q, %q; want %q", code, out, errOut, text)
	}
	drivers := regexp.MustCompile(`\.driver "slicer (\S+) %O %A %B(?: %P)?"`).FindAllStringSubmatch(out, -1)
	if len(drivers) != 4 {
		t.Fatalf("setup-git names %d slicer drivers; want 4:\n%s", len(drivers), out)
	}
	for _, d := range drivers {
		if _, ok := handlers[d[1]]; !ok {
			t.Errorf("no handler for the driver %q", d[1])
		}
	}
	for _, flags := range [][]string{{"--json"}, {"--json", "--lean"}} {
		code, out, errOut = run(t, append([]string{"setup-git"}, flags...)...)
		var got []string
		if err := json.Unmarshal([]byte(out), &got); err != nil || code != 0 || errOut != "" || !slices.Equal(got, renderDriverCommands()) {
			t.Errorf("setup-git %v = %d, %q, %q (%v)", flags, code, out, errOut, err)
		}
		if lean := len(flags) == 2; lean != (strings.Count(out, "\n") == 1) {
			t.Errorf("setup-git %v layout: %q", flags, out)
		}
	}
}

// The hook never fails the merge: it regenerates a render that only the
// roadmap made stale and otherwise says what to do.
func TestSetupGit_Hook_Behaviour(t *testing.T) {
	code, script, errOut := run(t, "setup-git", "--hook")
	if code != 0 || errOut != "" || !strings.HasPrefix(script, "#!/bin/sh\n") || !strings.HasSuffix(script, "\nexit 0\n") {
		t.Fatalf("setup-git --hook = %d, %q, %q", code, script, errOut)
	}
	code, out, errOut := run(t, "setup-git", "--hook", "--json")
	var doc struct{ Hook, Install string }
	if err := json.Unmarshal([]byte(out), &doc); err != nil || code != 0 || errOut != "" {
		t.Fatalf("setup-git --hook --json = %d, %q, %q (%v)", code, out, errOut, err)
	}
	if doc.Hook != script || !strings.HasPrefix(doc.Install, "slicer setup-git --hook > ") || !strings.Contains(script, "): "+doc.Install+"\n") {
		t.Errorf("payload = %+v", doc)
	}

	if runtime.GOOS == "windows" {
		t.Skip("the stub slicer is a shell script that Windows cannot exec by its shebang")
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh is not on PATH")
	}
	stub, none := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(stub, "slicer"), "#!"+sh+"\n"+
		`if [ "$1" = check ]; then printf '%s\n' "$REPORT"; exit "$STATUS"; fi`+"\n"+
		`echo "ran $*"; exit "$RENDER"`+"\n")
	if err := os.Chmod(filepath.Join(stub, "slicer"), 0o755); err != nil {
		t.Fatal(err)
	}
	const roadmap = "{\n  \"stale_render_kind\": \"roadmap_only\",\n  \"ok\": false\n}"
	const attention = "slicer: merge check needs attention; run slicer check.\n"
	for _, c := range []struct{ name, path, status, report, render, out, errOut string }{
		{"clean", stub, "0", roadmap, "0", "", ""},
		{"no slicer", none, "0", "", "0", "", "slicer: slicer was not found on PATH; install it or add it to PATH, then run slicer check.\n"},
		{"stale roadmap", stub, "1", roadmap, "0", "ran render\nslicer: regenerated roadmap render; review and commit the rewritten files.\n", ""},
		{"render fails", stub, "1", roadmap, "1", "ran render\n", "slicer: render failed; run slicer check and repair it.\n"},
		{"other failure", stub, "1", "{}", "0", "", attention},
		{"corrupt state", stub, "3", roadmap, "0", "", attention},
	} {
		cmd := exec.Command(sh, "-c", script)
		cmd.Env = []string{"PATH=" + c.path, "STATUS=" + c.status, "REPORT=" + c.report, "RENDER=" + c.render}
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		got := stderr.String()
		if c.path == none {
			// The shell reports the missing command first, in its own words.
			_, got, _ = strings.Cut(got, "\n")
		}
		if err != nil || stdout.String() != c.out || got != c.errOut {
			t.Errorf("%s: %v, %q, %q; want %q, %q", c.name, err, stdout.String(), got, c.out, c.errOut)
		}
	}
}

func TestSetupGit_Attributes_Refreshes(t *testing.T) {
	root := realTemp(t)
	if code, _, errOut := run(t, "init", "--root", root); code != 0 {
		t.Fatal(errOut)
	}
	if code, _, errOut := run(t, "render", "--root", root); code != 0 {
		t.Fatal(errOut)
	}
	dir := filepath.Join(root, store.DirName)
	attributes, ignore := filepath.Join(dir, ".gitattributes"), filepath.Join(dir, ".gitignore")
	roadmap := filepath.Join(dir, "render", "ROADMAP.md")
	writeFile(t, attributes, "old\n")
	writeFile(t, ignore, "a\fb\r\nmine")
	writeFile(t, roadmap, "stale\n")
	// Only the project is needed: its config and index are not read.
	writeFile(t, filepath.Join(dir, "config.json"), "{")
	writeFile(t, filepath.Join(root, "sub", "x"), "")
	commands := strings.Join(renderDriverCommands(), "\n") + "\n"
	want := goAttributes(t)

	code, out, errOut := run(t, "setup-git", "--attributes", "--root", filepath.Join(root, "sub"))
	added := "feedback.md, feedback-reported.json, relay-runs.jsonl"
	if !lockingWorks(t, root) {
		added += ", lock" // no project lock ran first to add its line
	}
	report := "wrote " + attributes + "\nadded " + added + " to " + ignore + "\n"
	if code != 0 || out != commands || errOut != report {
		t.Fatalf("setup-git --attributes = %d, %q, %q; want %q", code, out, errOut, report)
	}
	if got := readFile(t, attributes); got != want {
		t.Errorf(".gitattributes = %q", got)
	}
	lines := "a\fb\nmine\nlock\nfeedback.md\nfeedback-reported.json\nrelay-runs.jsonl\n"
	if !lockingWorks(t, root) {
		lines = "a\fb\nmine\nfeedback.md\nfeedback-reported.json\nrelay-runs.jsonl\nlock\n"
	}
	if got := readFile(t, ignore); got != lines {
		t.Errorf(".gitignore = %q; want %q", got, lines)
	}
	if got := readFile(t, roadmap); got != "stale\n" {
		t.Errorf("setup-git healed the render: %q", got)
	}

	code, out, errOut = run(t, "setup-git", "--attributes", "--root", root)
	if code != 0 || out != commands || errOut != "unchanged "+attributes+"\n" {
		t.Errorf("second run = %d, %q, %q", code, out, errOut)
	}
	for _, changed := range []bool{false, true} {
		if changed {
			writeFile(t, attributes, strings.ReplaceAll(want, "\n", "\r\n"))
		}
		code, out, errOut = run(t, "setup-git", "--attributes", "--root", root, "--json", "--lean")
		var doc struct {
			Commands   []string
			Attributes struct {
				Path    string
				Changed bool
			}
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil || code != 0 || errOut != "" {
			t.Fatalf("--json = %d, %q, %q (%v)", code, out, errOut, err)
		}
		if !slices.Equal(doc.Commands, renderDriverCommands()) || doc.Attributes.Path != attributes || doc.Attributes.Changed != changed {
			t.Errorf("payload = %+v; want changed %v", doc, changed)
		}
	}
	if got := readFile(t, attributes); got != want {
		t.Errorf(".gitattributes with CRLF was not rewritten: %q", got)
	}
}

// init adds the .gitignore lines as setup-git --attributes does: only "\r\n"
// and "\r" are rewritten, and a file that is not UTF-8 is refused and kept.
func TestInit_Gitignore_KeepsSeparatorsRefusesNonText(t *testing.T) {
	root := realTemp(t)
	ignore := filepath.Join(root, store.DirName, ".gitignore")
	writeFile(t, ignore, "a b")
	if code, _, errOut := run(t, "init", "--root", root); code != 0 {
		t.Fatalf("init = %d, %q", code, errOut)
	}
	if got, want := readFile(t, ignore), "a b\nfeedback.md\nfeedback-reported.json\nrelay-runs.jsonl\nlock\n"; got != want {
		t.Errorf(".gitignore = %q; want %q", got, want)
	}

	writeFile(t, ignore, "\xff\n")
	code, out, errOut := run(t, "init", "--root", root, "--force")
	if code == 0 || out != "" || !strings.Contains(errOut, ignore+": not valid UTF-8") {
		t.Errorf("init over a file that is not text = %d, %q, %q", code, out, errOut)
	}
	if got := readFile(t, ignore); got != "\xff\n" {
		t.Errorf(".gitignore = %q; want it kept", got)
	}
}

func TestSetupGit_Attributes_Refused(t *testing.T) {
	nowhere := realTemp(t)
	code, out, errOut := run(t, "setup-git", "--attributes", "--root", nowhere)
	want := "slicer: no .slicer/ found in " + nowhere + " or any parent; run `slicer init` in the project root\n"
	if code != 2 || out != "" || errOut != want {
		t.Errorf("no project = %d, %q, %q; want %q", code, out, errOut, want)
	}

	root := newProject(t)
	attributes := filepath.Join(root, store.DirName, ".gitattributes")
	writeFile(t, attributes, "old\n")
	// The merge is looked for under the project lock, as Python does it.
	refuseMerges(t)
	refuse := requireNoMerge
	var heldWhenAsked []bool
	requireNoMerge = func(dir string) error {
		heldWhenAsked = append(heldWhenAsked, lockHeld(t, root))
		return refuse(dir)
	}
	locking := lockingWorks(t, root)
	if locking {
		t.Setenv(store.LockTimeoutEnv, "0")
		release, err := store.FileLock(filepath.Join(root, store.DirName, store.LockName), 0)
		if err != nil {
			t.Fatal(err)
		}
		code, out, errOut = run(t, "setup-git", "--attributes", "--root", root)
		release()
		if code != 3 || out != "" || readFile(t, attributes) != "old\n" {
			t.Errorf("locked = %d, %q, %q", code, out, errOut)
		}
	}
	code, out, errOut = run(t, "setup-git", "--attributes", "--root", root)
	if code != 2 || out != "" || errOut != "slicer: merge in progress\n" || readFile(t, attributes) != "old\n" {
		t.Errorf("during a merge = %d, %q, %q", code, out, errOut)
	}
	if want := []bool{locking}; !slices.Equal(heldWhenAsked, want) {
		t.Errorf("lock held when the merge was looked for: %v; want %v", heldWhenAsked, want)
	}
	if code, _, errOut := run(t, "setup-git", "--root", root); code != 0 {
		t.Errorf("plain setup-git during a merge = %d, %q", code, errOut)
	}
}
