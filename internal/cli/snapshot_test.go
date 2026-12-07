package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/ai"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// topDir is a fresh directory with its symlinks resolved.
func topDir(t *testing.T) string {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return top
}

// projectsAt writes a project with one open item at each slash path under top,
// with the templates `slicer init` gives it, which snapshot's health reads.
func projectsAt(t *testing.T, top string, rels ...string) {
	t.Helper()
	for _, rel := range rels {
		root := filepath.Join(top, filepath.FromSlash(rel))
		if _, err := os.Stat(filepath.Join(root, store.DirName, store.ConfigName)); err != nil {
			if err := os.MkdirAll(root, 0o777); err != nil {
				t.Fatal(err)
			}
			if code, _, errOut := run(t, "init", "--root", root); code != 0 {
				t.Fatalf("init %s: %d, %q", root, code, errOut)
			}
		}
		writeProject(t, root, model.Item{ID: "S01", Title: "At " + rel, Status: "open", Importance: 2, Urgency: 2})
	}
}

func decodeJSON(t *testing.T, out string) jsonio.Value {
	t.Helper()
	v, err := jsonio.Decode([]byte(out))
	if err != nil {
		t.Fatalf("not JSON: %v: %q", err, out)
	}
	return v
}

// at walks v by object key or array index; a missing step fails the test.
func at(t *testing.T, v jsonio.Value, path ...string) jsonio.Value {
	t.Helper()
	for _, step := range path {
		switch c := v.(type) {
		case jsonio.Object:
			i := slices.IndexFunc(c, func(m jsonio.Member) bool { return m.Key == step })
			if i < 0 {
				t.Fatalf("no key %q on the way to %v in %s", step, path, compactJSON(t, c))
			}
			v = c[i].Value
		case jsonio.Array:
			i, err := strconv.Atoi(step)
			if err != nil || i >= len(c) {
				t.Fatalf("no element %q on the way to %v in %s", step, path, compactJSON(t, c))
			}
			v = c[i]
		default:
			t.Fatalf("cannot step %q into %#v", step, v)
		}
	}
	return v
}

func objectKeys(v jsonio.Value) []string {
	o, _ := v.(jsonio.Object)
	keys := []string{}
	for _, m := range o {
		keys = append(keys, m.Key)
	}
	return keys
}

func compactJSON(t *testing.T, v jsonio.Value) string {
	t.Helper()
	b, err := jsonio.EncodeCompact(v)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(string(b), "\n")
}

// shortHash is a snapshot revision computed independently of the product.
func shortHash(t *testing.T, v jsonio.Value) string {
	t.Helper()
	b, err := jsonio.Encode(v)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:12]
}

// snapshotOK runs `slicer snapshot --json args...`, wants success and
// returns the decoded reply.
func snapshotOK(t *testing.T, args ...string) jsonio.Value {
	t.Helper()
	code, out, errOut := run(t, append([]string{"snapshot", "--json"}, args...)...)
	if code != 0 || errOut != "" {
		t.Fatalf("snapshot %q: exit %d, stdout %q, stderr %q", args, code, out, errOut)
	}
	return decodeJSON(t, out)
}

// replyRoots lists each reply project's root relative to top.
func replyRoots(t *testing.T, top string, reply jsonio.Value) []string {
	t.Helper()
	roots := []string{}
	for _, p := range at(t, reply, "projects").(jsonio.Array) {
		rel, err := filepath.Rel(top, string(at(t, p, "root").(jsonio.String)))
		if err != nil {
			t.Fatal(err)
		}
		roots = append(roots, filepath.ToSlash(rel))
	}
	return roots
}

// Repeated --root keeps argument order; -r lists each root's projects in
// sorted relative-path order, skipping dot and node_modules directories.
func TestSnapshot_TwoProjects_Ordered(t *testing.T) {
	top := topDir(t)
	projectsAt(t, top, "b", "a-b", "a/deep", ".hidden", "node_modules/x")
	dir := func(rel string) string { return filepath.Join(top, filepath.FromSlash(rel)) }

	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"--root", dir("b"), "--root", dir("a-b")}, []string{"b", "a-b"}},
		{[]string{"--root", dir("a-b"), "--root", dir("b")}, []string{"a-b", "b"}},
		{[]string{"-r", "--root", top}, []string{"a/deep", "a-b", "b"}},
		{[]string{"-r", "--root", dir("b"), "--root", dir("a")}, []string{"b", "a/deep"}},
	} {
		if got := replyRoots(t, top, snapshotOK(t, tc.args...)); !slices.Equal(got, tc.want) {
			t.Errorf("snapshot %q: roots %q, want %q", tc.args, got, tc.want)
		}
	}
	// A --root before the command is read first.
	code, out, errOut := run(t, "--root", dir("a-b"), "snapshot", "--json", "--root", dir("b"))
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	if got := replyRoots(t, top, decodeJSON(t, out)); !slices.Equal(got, []string{"a-b", "b"}) {
		t.Errorf("--root before snapshot: roots %q", got)
	}
}

// Without --root the snapshot reads the working directory.
func TestSnapshot_DefaultRootIsWorkingDirectory(t *testing.T) {
	top := topDir(t)
	projectsAt(t, top, "p")
	t.Chdir(filepath.Join(top, "p"))
	if got := replyRoots(t, top, snapshotOK(t)); !slices.Equal(got, []string{"p"}) {
		t.Errorf("roots %q, want p", got)
	}
}

// The reply's keys, and each part holding what its command prints.
func TestSnapshot_PartsMatchCommands(t *testing.T) {
	root := topDir(t)
	renderedProject(t, root,
		model.Item{ID: "S01", Title: "One", Status: "open", Importance: 2, Urgency: 2},
		model.Item{ID: "S02", Title: "Two", Status: "open", DependsOn: []string{"S01"}, Importance: 2, Urgency: 2})
	// One run is active and the others are stale or ended, so `runs` differs
	// without --active.
	writeFile(t, filepath.Join(root, store.DirName, "relay-runs.jsonl"), seededLedger)
	reply := snapshotOK(t, "--root", root)
	if got, want := objectKeys(reply), []string{"snapshot", "slicer", "contract", "projects"}; !slices.Equal(got, want) {
		t.Fatalf("reply keys %q, want %q", got, want)
	}
	head := compactJSON(t, jsonio.Array{at(t, reply, "snapshot"), at(t, reply, "slicer"), at(t, reply, "contract")})
	if want := `[2,"` + Version + `",` + strconv.Itoa(ai.ContractVersion()) + `]`; head != want {
		t.Errorf("snapshot, slicer, contract = %s, want %s", head, want)
	}
	project := at(t, reply, "projects", "0")
	if got, want := objectKeys(project), []string{"root", "revision", "parts", "error"}; !slices.Equal(got, want) {
		t.Fatalf("project keys %q, want %q", got, want)
	}
	if got := compactJSON(t, at(t, project, "error")); got != "null" {
		t.Errorf("error = %s", got)
	}
	parts := at(t, project, "parts")
	if got, want := objectKeys(parts), []string{"items", "goals", "runs", "status", "health"}; !slices.Equal(got, want) {
		t.Fatalf("default parts %q, want %q", got, want)
	}

	revisions := jsonio.Object{}
	for _, name := range objectKeys(parts) {
		part := at(t, parts, name)
		if got, want := objectKeys(part), []string{"revision", "fingerprint", "value"}; !slices.Equal(got, want) {
			t.Errorf("%s keys %q, want %q", name, got, want)
		}
		rev := at(t, part, "revision")
		if want := shortHash(t, at(t, part, "value")); rev != jsonio.String(want) {
			t.Errorf("%s revision %v, want %q", name, rev, want)
		}
		_, isNull := at(t, part, "fingerprint").(jsonio.Null)
		if want := name == "runs" || name == "health"; isNull != want {
			t.Errorf("%s fingerprint null = %v, want %v", name, isNull, want)
		}
		revisions = append(revisions, jsonio.Member{Key: name, Value: rev})
	}
	if got, want := at(t, project, "revision"), shortHash(t, revisions); got != jsonio.String(want) {
		t.Errorf("project revision %v, want %q", got, want)
	}

	for part, command := range map[string][]string{
		"items": {"list", "--json", "--lean"},
		"goals": {"goals", "--json"},
		"runs":  {"relay-run", "list", "--json", "--active"},
	} {
		_, out, _ := run(t, append(command, "--root", root)...)
		if got, want := compactJSON(t, at(t, parts, part, "value")), compactJSON(t, decodeJSON(t, out)); got != want {
			t.Errorf("%s = %s\nwant %s", part, got, want)
		}
	}
	if got, want := compactJSON(t, at(t, parts, "status", "value")), `{"next":"S01","blocked":["S02"],"held":[]}`; got != want {
		t.Errorf("status = %s, want %s", got, want)
	}

	// --parts picks the parts and their order; --lean only compacts the reply.
	code, lean, errOut := run(t, "snapshot", "--json", "--lean", "--parts", "deps,items", "--root", root)
	if code != 0 || errOut != "" || strings.Count(lean, "\n") != 1 {
		t.Fatalf("--lean: exit %d, stdout %q, stderr %q; want one line", code, lean, errOut)
	}
	leanParts := at(t, decodeJSON(t, lean), "projects", "0", "parts")
	if got := objectKeys(leanParts); !slices.Equal(got, []string{"deps", "items"}) {
		t.Errorf("--parts deps,items gave %q", got)
	}
	if got, want := at(t, leanParts, "items", "revision"), at(t, parts, "items", "revision"); got != want {
		t.Errorf("items revision under --lean %v, without %v", got, want)
	}
	_, out, _ := run(t, "deps", "--json", "--root", root)
	if got, want := compactJSON(t, at(t, leanParts, "deps", "value")), compactJSON(t, decodeJSON(t, out)); got != want {
		t.Errorf("deps = %s\nwant %s", got, want)
	}
}

// health.render_stale covers stale and orphaned render files, and
// merge_in_progress follows git's MERGE_HEAD.
func TestSnapshot_Health(t *testing.T) {
	root := topDir(t)
	if code, _, errOut := run(t, "init", "--root", root); code != 0 {
		t.Fatalf("init: %d, %q", code, errOut)
	}
	projectsAt(t, root, ".")
	health := func() string {
		return compactJSON(t, at(t, snapshotOK(t, "--root", root, "--parts", "health"),
			"projects", "0", "parts", "health", "value"))
	}
	expect := func(step, want string) {
		t.Helper()
		if got := health(); got != want {
			t.Errorf("%s: health = %s, want %s", step, got, want)
		}
	}
	expect("never rendered", `{"render_stale":true,"merge_in_progress":false}`)
	if code, _, errOut := run(t, "render", "--root", root); code != 0 {
		t.Fatalf("render: %d, %q", code, errOut)
	}
	expect("rendered", `{"render_stale":false,"merge_in_progress":false}`)
	orphan := filepath.Join(root, store.DirName, store.RenderDirName, "slices", "S99.md")
	// A file with the render banner that no item plans.
	writeFile(t, orphan, readFile(t, filepath.Join(root, store.DirName, store.RenderDirName, "ROADMAP.md")))
	expect("orphan", `{"render_stale":true,"merge_in_progress":false}`)
	if err := os.Remove(orphan); err != nil {
		t.Fatal(err)
	}
	gitT(t, root, "init", "-q")
	writeFile(t, filepath.Join(root, ".git", "MERGE_HEAD"), "0123456789abcdef0123456789abcdef01234567\n")
	expect("merging", `{"render_stale":false,"merge_in_progress":true}`)
}

// A refused snapshot command line prints one line to stderr and nothing on
// stdout.
func TestSnapshot_Usage(t *testing.T) {
	root := nextProject(t)
	choose := "; choose items,goals,runs,status,health,deps\n"
	for _, tc := range []struct {
		args   []string
		stderr string
	}{
		{[]string{}, "slicer: snapshot requires --json\n"},
		{[]string{"--json", "--parts", ""}, "slicer: usage: empty snapshot part name in --parts ''" + choose},
		{[]string{"--json", "--parts", "items,,nope"}, "slicer: usage: empty snapshot part name in --parts 'items,,nope'" + choose},
		{[]string{"--json", "--parts", "items,nope,zzz"}, "slicer: usage: unknown snapshot part(s) nope,zzz" + choose},
		{[]string{"--json", "--parts", "goals,items,goals,items,goals"}, "slicer: usage: repeated snapshot part(s) goals,items" + choose},
	} {
		expectRun(t, 2, "", tc.stderr, append([]string{"snapshot", "--root", root}, tc.args...)...)
	}
}

// A root that cannot be read is an error entry; the others still print, and
// the exit status is the worst one.
func TestSnapshot_ErrorEntries(t *testing.T) {
	top := topDir(t)
	projectsAt(t, top, "good", "broken")
	writeFile(t, filepath.Join(top, "broken", store.DirName, store.IndexName), "{")
	if err := os.MkdirAll(filepath.Join(top, "empty"), 0o777); err != nil {
		t.Fatal(err)
	}
	dir := func(rel string) string { return filepath.Join(top, rel) }

	// entries checks each project's error code, "" for none.
	entries := func(wantExit int, wantCodes []string, args ...string) jsonio.Value {
		t.Helper()
		code, out, errOut := run(t, append([]string{"snapshot", "--json"}, args...)...)
		if code != wantExit || errOut != "" {
			t.Fatalf("%q: exit %d, stderr %q; want %d", args, code, errOut, wantExit)
		}
		reply := decodeJSON(t, out)
		codes := []string{}
		for _, p := range at(t, reply, "projects").(jsonio.Array) {
			code := ""
			if e, ok := at(t, p, "error").(jsonio.Object); ok {
				code = string(at(t, e, "code").(jsonio.String))
				if got := objectKeys(e); !slices.Equal(got, []string{"code", "message", "command"}) {
					t.Errorf("error keys %q", got)
				}
				if got := at(t, e, "command"); got != jsonio.String("snapshot") {
					t.Errorf("error command %v", got)
				}
				if got := compactJSON(t, jsonio.Array{at(t, p, "revision"), at(t, p, "parts")}); got != "[null,{}]" {
					t.Errorf("error entry revision and parts = %s", got)
				}
			}
			codes = append(codes, code)
		}
		if !slices.Equal(codes, wantCodes) {
			t.Errorf("%q: codes %q, want %q", args, codes, wantCodes)
		}
		return reply
	}

	reply := entries(2, []string{"no_project", ""}, "--root", dir("missing"), "--root", dir("good"))
	if got := at(t, reply, "projects", "0", "root"); got != jsonio.String(dir("missing")) {
		t.Errorf("missing root reported as %v", got)
	}
	entries(2, []string{"state"}, "--root", dir("empty"))
	entries(3, []string{"corrupt", "no_project"}, "--root", dir("broken"), "--root", dir("missing"))
	reply = entries(2, []string{"no_project"}, "-r", "--root", dir("empty"), "--lean")
	if got, want := at(t, reply, "projects", "0", "error", "message"), "no project at or below "+dir("empty"); got != jsonio.String(want) {
		t.Errorf("message %v, want %q", got, want)
	}

	// A project whose index is gone is an error naming it.
	if err := os.Remove(filepath.Join(top, "good", store.DirName, store.IndexName)); err != nil {
		t.Fatal(err)
	}
	reply = entries(2, []string{"state"}, "--root", dir("good"))
	if got := string(at(t, reply, "projects", "0", "error", "message").(jsonio.String)); !strings.Contains(got, store.IndexName) {
		t.Errorf("message %q does not name %s", got, store.IndexName)
	}
}

// --since drops the value of each part the caller still holds, from a file or
// stdin, and keeps the value of a part that changed.
func TestSnapshot_Since(t *testing.T) {
	root := topDir(t)
	renderedProject(t, root, model.Item{ID: "S01", Title: "One", Status: "open", Importance: 2, Urgency: 2})
	code, first, errOut := run(t, "snapshot", "--json", "--root", root)
	if code != 0 {
		t.Fatalf("exit %d, %q", code, errOut)
	}
	held := filepath.Join(topDir(t), "held.json")
	writeFile(t, held, first)

	unchanged := func(reply jsonio.Value, name string) bool {
		t.Helper()
		keys := objectKeys(at(t, reply, "projects", "0", "parts", name))
		switch {
		case slices.Equal(keys, []string{"revision", "fingerprint", "unchanged"}):
			return true
		case slices.Equal(keys, []string{"revision", "fingerprint", "value"}):
			return false
		}
		t.Fatalf("%s keys %q", name, keys)
		return false
	}
	reply := snapshotOK(t, "--root", root, "--since", held)
	for _, name := range []string{"items", "goals", "runs", "status", "health"} {
		if !unchanged(reply, name) {
			t.Errorf("%s was sent again", name)
		}
		if got, want := at(t, reply, "projects", "0", "parts", name, "revision"),
			at(t, decodeJSON(t, first), "projects", "0", "parts", name, "revision"); got != want {
			t.Errorf("%s revision %v, want %v", name, got, want)
		}
	}
	code, out, errOut := runStdin(t, first, "snapshot", "--json", "--root", root, "--since", "-")
	if code != 0 || errOut != "" || !unchanged(decodeJSON(t, out), "goals") {
		t.Errorf("--since -: exit %d, stdout %q, stderr %q", code, out, errOut)
	}

	if code, _, errOut := run(t, "set", "S01", "--title", "Renamed", "--root", root); code != 0 {
		t.Fatalf("set: %d, %q", code, errOut)
	}
	reply = snapshotOK(t, "--root", root, "--since", held)
	// items shows the title; goals does not, so its revision still matches
	// although its fingerprint moved.
	if unchanged(reply, "items") || !unchanged(reply, "goals") {
		t.Errorf("after a rename: items unchanged = %v, goals unchanged = %v",
			unchanged(reply, "items"), unchanged(reply, "goals"))
	}
}

// A part whose fingerprint still matches is answered from the held revision
// without loading the project: the index here cannot be read.
func TestSnapshot_Since_FingerprintSkipsLoad(t *testing.T) {
	root := nextProject(t)
	fingerprint := string(at(t, snapshotOK(t, "--root", root, "--parts", "goals"),
		"projects", "0", "parts", "goals", "fingerprint").(jsonio.String))
	// Break the index in place keeping its size and time, so that the
	// fingerprint still matches.
	index := filepath.Join(root, store.DirName, store.IndexName)
	info, err := os.Stat(index)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, index, strings.Repeat("{", int(info.Size())))
	if err := os.Chtimes(index, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	reply := func(print string) string {
		return `{"projects":[{"root":` + compactJSON(t, jsonio.String(root)) +
			`,"parts":{"goals":{"revision":"held","fingerprint":"` + print + `"}},"error":null}]}`
	}
	args := []string{"snapshot", "--json", "--lean", "--parts", "goals", "--root", root, "--since", "-"}
	code, out, errOut := runStdin(t, reply(fingerprint), args...)
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	want := `{"revision":"held","fingerprint":"` + fingerprint + `","unchanged":true}`
	if got := compactJSON(t, at(t, decodeJSON(t, out), "projects", "0", "parts", "goals")); got != want {
		t.Errorf("goals = %s, want %s", got, want)
	}
	// With another fingerprint the part is built, and the load fails.
	code, out, _ = runStdin(t, reply("000000000000"), args...)
	if code != 3 || at(t, decodeJSON(t, out), "projects", "0", "error", "code") != jsonio.String("corrupt") {
		t.Errorf("stale fingerprint: exit %d, stdout %q; want 3 and corrupt", code, out)
	}
}

// A --since that cannot be read as a reply is refused before any project is.
func TestSnapshot_Since_Refused(t *testing.T) {
	root := nextProject(t)
	missing := filepath.Join(topDir(t), "no-such.json")
	for _, tc := range []struct {
		since, stdin, prefix string
	}{
		{missing, "", "slicer: usage: --since " + missing + ": cannot read a snapshot reply: "},
		{"-", "{", "slicer: usage: --since stdin: cannot read a snapshot reply: "},
		{"-", "\"\xff\"", "slicer: usage: --since stdin: cannot read a snapshot reply: "},
		{"-", "[]", "slicer: usage: --since stdin: not a snapshot reply: no `projects` list\n"},
		{"-", `{"projects":{}}`, "slicer: usage: --since stdin: not a snapshot reply: no `projects` list\n"},
	} {
		code, out, errOut := runStdin(t, tc.stdin, "snapshot", "--json", "--root", root, "--since", tc.since)
		if code != 2 || out != "" || !strings.HasPrefix(errOut, tc.prefix) || strings.Count(errOut, "\n") != 1 {
			t.Errorf("--since %s %q: exit %d, stdout %q, stderr %q", tc.since, tc.stdin, code, out, errOut)
		}
	}
}

// Another checkout's index and config are inputs of items and status, and a
// sibling input that is missing leaves those parts built with no fingerprint.
func TestSnapshot_SiblingFingerprint(t *testing.T) {
	root := siblingProject(t)
	prints := func() map[string]string {
		reply := snapshotOK(t, "--root", root, "--parts", "items,goals,status,deps")
		out := map[string]string{}
		for _, name := range []string{"items", "goals", "status", "deps"} {
			out[name] = compactJSON(t, at(t, reply, "projects", "0", "parts", name, "fingerprint"))
		}
		return out
	}
	changed := func(a, b map[string]string) []string {
		names := []string{}
		for _, name := range []string{"items", "goals", "status", "deps"} {
			if a[name] != b[name] {
				names = append(names, name)
			}
		}
		return names
	}
	sibling := filepath.Join(filepath.Dir(root), "wt-a", store.DirName)
	before := prints()
	index := filepath.Join(sibling, store.IndexName)
	writeFile(t, index, readFile(t, index)+"\n")
	after := prints()
	if got := changed(before, after); !slices.Equal(got, []string{"items", "status"}) {
		t.Errorf("sibling index change moved %q, want items and status", got)
	}
	config := filepath.Join(sibling, store.ConfigName)
	writeFile(t, config, "{ }\n")
	if got := changed(after, prints()); !slices.Equal(got, []string{"items", "status"}) {
		t.Errorf("sibling config change moved %q, want items and status", got)
	}
	if err := os.Remove(index); err != nil {
		t.Fatal(err)
	}
	reply := snapshotOK(t, "--root", root, "--parts", "items")
	part := at(t, reply, "projects", "0", "parts", "items")
	if got := objectKeys(part); !slices.Equal(got, []string{"revision", "fingerprint", "value"}) ||
		compactJSON(t, at(t, part, "fingerprint")) != "null" {
		t.Errorf("items without a sibling input = %s", compactJSON(t, part))
	}
}

// Every part's command reads the state loaded for the project, not the disk
// again, so the parts of one reply cannot disagree.
func TestSnapshot_Readers_ShareOneState(t *testing.T) {
	root := topDir(t)
	projectsAt(t, root, ".")
	st, err := store.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, store.DirName, store.IndexName)); err != nil {
		t.Fatal(err)
	}
	read := projectReader(&Context{Stderr: io.Discard}, root, func() (*store.State, error) { return st, nil })
	for _, argv := range [][]string{{"list", "--lean"}, {"goals"}, {"status"}, {"deps"}} {
		if v, err := read(argv...); err != nil || v == nil {
			t.Errorf("%q: %v, %v", argv, v, err)
		}
	}
}

// Snapshot takes no lock and writes nothing.
func TestSnapshot_WhileLocked_WritesNothing(t *testing.T) {
	root := topDir(t)
	projectsAt(t, root, ".")
	release, err := store.ProjectLock(root, store.LockTimeout())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	before := tree(t, root)
	snapshotOK(t, "--root", root, "--parts", "items,goals,runs,status,health,deps")
	if after := tree(t, root); !maps.Equal(before, after) {
		t.Errorf("tree changed: %v, was %v", after, before)
	}
}
