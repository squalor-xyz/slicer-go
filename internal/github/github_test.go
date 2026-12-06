package github

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
)

const repo = "octo/widgets"

// fakeGh replaces Runner for a test and records every argv it is handed.
type fakeGh struct {
	calls  [][]string
	bodies []string
	result Result
	err    error
	during func()
}

func useFake(t *testing.T, f *fakeGh) {
	t.Helper()
	old := Runner
	t.Cleanup(func() { Runner = old })
	Runner = func(argv []string) (Result, error) {
		f.calls = append(f.calls, append([]string(nil), argv...))
		if len(argv) == 8 && argv[0] == "issue" && argv[1] == "create" {
			data, _ := os.ReadFile(argv[7])
			f.bodies = append(f.bodies, string(data))
		}
		if f.during != nil {
			f.during()
		}
		return f.result, f.err
	}
}

func wantCode(t *testing.T, err error, code string) *serr.SlicerError {
	t.Helper()
	var se *serr.SlicerError
	if !errors.As(err, &se) {
		t.Fatalf("error = %v; want a SlicerError with code %q", err, code)
	}
	if se.Code != code {
		t.Fatalf("code = %q (%s); want %q", se.Code, se.Message, code)
	}
	return se
}

// TestGh_OtherArgv_Refused: gh is reached in two exact argv forms only; every
// other argv is refused before anything runs.
func TestGh_OtherArgv_Refused(t *testing.T) {
	list := []string{"issue", "list", "--repo", repo, "--state", "open", "--limit", "30", "--json", "number,title,url"}
	with := func(i int, v string) []string {
		out := append([]string(nil), list...)
		out[i] = v
		return out
	}
	refused := [][]string{
		nil,
		{"issue", "list", "--repo", repo},
		{"issue", "create", "--repo", repo, "--title", "t"},
		{"issue", "create", "--repo", repo, "--title", "t", "--body", "x"},
		{"issue", "create", "--repo", repo, "--title", "t", "--body-file", "p", "--label", "x"},
		{"issue", "create", "--title", "t", "--repo", repo, "--body-file", "p"},
		{"issue", "create", "--repo", "a/b/c", "--title", "t", "--body-file", "p"},
		{"issue", "create", "--repo", repo, "--title", "--web", "--body-file", "p"},
		{"issue", "create", "--repo", repo, "--title", "t", "--body-file", "-p"},
		{"pr", "create", "--repo", repo, "--title", "t", "--body-file", "p"},
		{"api", "repos/x", "--method", "DELETE", "--title", "t", "--body-file", "p"},
		with(9, "number,title,url,body"),
		with(5, "all"),
		with(7, "-1"),
		with(7, "--web"),
		with(7, ""),
		with(7, "３０"),
		with(3, "a/b/c"),
		{"issue", "list", "--state", "open", "--repo", repo, "--limit", "30", "--json", "number,title,url"},
		append(append([]string(nil), list...), "--web"),
	}
	f := &fakeGh{}
	useFake(t, f)
	for _, argv := range refused {
		if _, err := run(argv); err == nil {
			t.Errorf("run(%q) succeeded; want it refused", argv)
		} else {
			wantCode(t, err, "state")
		}
	}
	if len(f.calls) != 0 {
		t.Fatalf("gh was run %d time(s) for refused argv: %q", len(f.calls), f.calls)
	}
}

func TestGh_RefusalNamesTheArgv(t *testing.T) {
	useFake(t, &fakeGh{})
	_, err := run([]string{"pr", "create"})
	se := wantCode(t, err, "state")
	want := "gh 'pr create' is not permitted; slicer only runs `gh issue create` and `gh issue list`"
	if se.Message != want {
		t.Fatalf("message = %q; want %q", se.Message, want)
	}
}

func TestGh_ExactForms_Allowed(t *testing.T) {
	forms := [][]string{
		{"issue", "create", "--repo", repo, "--title", "[bug] t", "--body-file", "/tmp/b.md"},
		{"issue", "list", "--repo", repo, "--state", "open", "--limit", "30", "--json", "number,title,url"},
	}
	for _, argv := range forms {
		f := &fakeGh{}
		useFake(t, f)
		if _, err := run(argv); err != nil {
			t.Fatalf("run(%q) = %v; want it allowed", argv, err)
		}
		if len(f.calls) != 1 || strings.Join(f.calls[0], "\x00") != strings.Join(argv, "\x00") {
			t.Fatalf("gh got %q; want exactly %q", f.calls, argv)
		}
	}
}

func TestValidRepo(t *testing.T) {
	// Python's `$` also matches before a final newline, so one newline ends a
	// part; "-x/y" is valid here and the argparse layer refuses it as a flag.
	for _, ok := range []string{"octo/widgets", "a/b", "A-b_c.d/e.f-g_h", "octo/widgets\n", "-x/y"} {
		if !ValidRepo(ok) {
			t.Errorf("ValidRepo(%q) = false; want true", ok)
		}
	}
	for _, bad := range []string{"", "octo", "octo/widgets/x", "../widgets", "octo/..", "oc to/w", "octo/", "/w", "é/b", "a/b..c", "a\n/b\n\n"} {
		if ValidRepo(bad) {
			t.Errorf("ValidRepo(%q) = true; want false", bad)
		}
	}
}

func TestRequireRepo_BadRepoIsUsage(t *testing.T) {
	wantCode(t, RequireRepo("a/b/c"), "usage")
	if err := RequireRepo(repo); err != nil {
		t.Fatalf("RequireRepo(%q) = %v", repo, err)
	}
	se := wantCode(t, RequireRepo("octo"), "usage")
	want := "'octo' is not OWNER/REPO; use letters, digits, '.', '_' or '-' in each part"
	if se.Message != want {
		t.Fatalf("message = %q; want %q", se.Message, want)
	}
}

func TestCreateIssue_FilesAndReturnsNumberAndURL(t *testing.T) {
	f := &fakeGh{result: Result{Stdout: "https://github.com/octo/widgets/issues/12\n"}}
	useFake(t, f)
	n, url, err := CreateIssue(repo, "[bug] t", "the body\n")
	if err != nil {
		t.Fatal(err)
	}
	if n != 12 || url != "https://github.com/octo/widgets/issues/12" {
		t.Fatalf("got %d %q", n, url)
	}
	call := f.calls[0]
	if len(call) != 8 || strings.Join(call[:7], " ") != "issue create --repo octo/widgets --title [bug] t --body-file" {
		t.Fatalf("argv = %q", call)
	}
	if f.bodies[0] != "the body\n" {
		t.Fatalf("body file held %q", f.bodies[0])
	}
	if _, err := os.Stat(call[7]); !os.IsNotExist(err) {
		t.Fatalf("the body file %s still exists (stat err %v)", call[7], err)
	}
}

func TestCreateIssue_BodyFileRemovedWhenGhFails(t *testing.T) {
	f := &fakeGh{err: ErrMissing}
	useFake(t, f)
	_, _, err := CreateIssue(repo, "t", "b")
	wantCode(t, err, "external")
	if _, err := os.Stat(f.calls[0][7]); !os.IsNotExist(err) {
		t.Fatalf("the body file survived a failed run (stat err %v)", err)
	}
}

func TestCreateIssue_NonzeroExit_IsExternalAndNamesAuth(t *testing.T) {
	cases := []struct {
		res  Result
		want string
	}{
		{Result{Code: 4, Stderr: "not logged in"}, "gh issue create exited 4: not logged in; run `gh auth status` and check that you can open issues on octo/widgets"},
		{Result{Code: 1, Stdout: " from stdout \n"}, "gh issue create exited 1: from stdout; run `gh auth status` and check that you can open issues on octo/widgets"},
		{Result{Code: 1}, "gh issue create exited 1: no output; run `gh auth status` and check that you can open issues on octo/widgets"},
		{Result{Code: 1, Stderr: " \n", Stdout: "ignored"}, "gh issue create exited 1: no output; run `gh auth status` and check that you can open issues on octo/widgets"},
	}
	for _, c := range cases {
		useFake(t, &fakeGh{result: c.res})
		_, _, err := CreateIssue(repo, "t", "b")
		if se := wantCode(t, err, "external"); se.Message != c.want {
			t.Errorf("message = %q; want %q", se.Message, c.want)
		}
	}
}

func TestCreateIssue_SuccessWithoutAnIssueURL_IsExternal(t *testing.T) {
	for _, out := range []string{"created\n", "https://github.com/someone/else/issues/3\n"} {
		useFake(t, &fakeGh{result: Result{Stdout: out}})
		_, _, err := CreateIssue(repo, "t", "b")
		se := wantCode(t, err, "external")
		if !strings.Contains(se.Message, "duplicate") || !strings.Contains(se.Message, "printed no issue URL for octo/widgets") {
			t.Errorf("message = %q", se.Message)
		}
	}
}

func TestCreateIssue_URLMatchIsCaseInsensitiveAndKeepsItsCase(t *testing.T) {
	useFake(t, &fakeGh{result: Result{Stdout: "see HTTPS://GITHUB.COM/OCTO/Widgets/issues/7 ok"}})
	n, url, err := CreateIssue(repo, "t", "b")
	if err != nil || n != 7 || url != "HTTPS://GITHUB.COM/OCTO/Widgets/issues/7" {
		t.Fatalf("got %d %q %v", n, url, err)
	}
}

func TestCreateIssue_BadRepoIsUsageBeforeGh(t *testing.T) {
	f := &fakeGh{}
	useFake(t, f)
	_, _, err := CreateIssue("a/b/c", "t", "b")
	wantCode(t, err, "usage")
	if len(f.calls) != 0 {
		t.Fatalf("gh was run: %q", f.calls)
	}
}

func TestCreateIssue_TitleStartingWithDashIsRefused(t *testing.T) {
	f := &fakeGh{}
	useFake(t, f)
	_, _, err := CreateIssue(repo, "--web", "b")
	wantCode(t, err, "state")
	if len(f.calls) != 0 {
		t.Fatalf("gh was run: %q", f.calls)
	}
}

func TestListOpenIssues_ReturnsOnlyNumberTitleURL(t *testing.T) {
	f := &fakeGh{result: Result{Stdout: `[{"number": 1, "title": "One", "url": "https://github.com/octo/widgets/issues/1", "labels": ["bug"], "body": "x"}]`}}
	useFake(t, f)
	got, err := ListOpenIssues(repo, 30)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"issue", "list", "--repo", repo, "--state", "open", "--limit", "30", "--json", "number,title,url"}
	if strings.Join(f.calls[0], "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("argv = %q; want %q", f.calls[0], want)
	}
	if len(got) != 1 || got[0].Number != jsonio.Number("1") || got[0].Title != jsonio.String("One") ||
		got[0].URL != jsonio.String("https://github.com/octo/widgets/issues/1") {
		t.Fatalf("got %#v", got)
	}
}

func TestListOpenIssues_EmptyListIsAnEmptySlice(t *testing.T) {
	useFake(t, &fakeGh{result: Result{Stdout: "[]"}})
	got, err := ListOpenIssues(repo, 5)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("got %#v, %v; want an empty non-nil list", got, err)
	}
}

func TestListOpenIssues_BadRepoIsUsageBeforeGh(t *testing.T) {
	f := &fakeGh{}
	useFake(t, f)
	_, err := ListOpenIssues("a/b/c", 30)
	wantCode(t, err, "usage")
	if len(f.calls) != 0 {
		t.Fatalf("gh was run: %q", f.calls)
	}
}

func TestListOpenIssues_Failures_AreExternal(t *testing.T) {
	cases := []struct {
		name string
		f    *fakeGh
		want string
	}{
		{"missing gh", &fakeGh{err: ErrMissing}, "cli.github.com"},
		{"exit 4", &fakeGh{result: Result{Code: 4, Stderr: "not logged in"}},
			"gh issue list exited 4: not logged in; run `gh auth status` and check that you can read issues on octo/widgets"},
		{"not json", &fakeGh{result: Result{Stdout: "not json"}}, "gh issue list printed output that is not JSON ("},
		{"object", &fakeGh{result: Result{Stdout: `{"number": 1}`}}, "did not print a list of {number, title, url} objects; nothing was filed"},
		{"missing key", &fakeGh{result: Result{Stdout: `[{"number": 1, "title": "t"}]`}}, "did not print a list of {number, title, url} objects; nothing was filed"},
		{"not objects", &fakeGh{result: Result{Stdout: `["x"]`}}, "did not print a list of {number, title, url} objects; nothing was filed"},
	}
	for _, c := range cases {
		useFake(t, c.f)
		_, err := ListOpenIssues(repo, 30)
		if se := wantCode(t, err, "external"); !strings.Contains(se.Message, c.want) {
			t.Errorf("%s: message = %q; want it to contain %q", c.name, se.Message, c.want)
		}
	}
}

func TestMissingGh_MessageNamesTheInstallPage(t *testing.T) {
	useFake(t, &fakeGh{err: ErrMissing})
	_, _, err := CreateIssue(repo, "t", "b")
	se := wantCode(t, err, "external")
	want := "gh (the GitHub CLI) is not installed or not on PATH; install it from https://cli.github.com, run `gh auth login`, then run this again"
	if se.Message != want {
		t.Fatalf("message = %q; want %q", se.Message, want)
	}
}

func TestRunner_OtherErrorsPassThrough(t *testing.T) {
	boom := errors.New("boom")
	useFake(t, &fakeGh{err: boom})
	_, _, err := CreateIssue(repo, "t", "b")
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v; want the runner's own error", err)
	}
}

// TestDefaultRunner_MissingGh_IsExternal runs the real runner with no gh on
// PATH.
func TestDefaultRunner_MissingGh_IsExternal(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := ListOpenIssues(repo, 30)
	wantCode(t, err, "external")
}

// TestDefaultRunner_RunsGhWithTheArgvAndNoShell runs the real runner against a
// stub gh on PATH, which records its argv one word per line.
func TestDefaultRunner_RunsGhWithTheArgvAndNoShell(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stub is a shell script")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "argv.txt")
	script := "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\" >> '" + log + "'; done\nprintf '[]'\necho warn >&2\n"
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	if _, err := ListOpenIssues(repo, 7); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	want := "issue\nlist\n--repo\nocto/widgets\n--state\nopen\n--limit\n7\n--json\nnumber,title,url\n"
	if string(data) != want {
		t.Fatalf("gh argv = %q; want %q", data, want)
	}
}

// TestDefaultRunner_GhInheritsStdin: Python's subprocess.run passes the
// process's stdin on, so a gh that prompts reads what the user types.
func TestDefaultRunner_GhInheritsStdin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stub is a shell script")
	}
	dir := t.TempDir()
	script := "#!/bin/sh\nread line\nprintf 'got:%s' \"$line\"\n"
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	input := filepath.Join(dir, "stdin.txt")
	if err := os.WriteFile(input, []byte("typed answer\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(input)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	old := os.Stdin
	os.Stdin = f
	defer func() { os.Stdin = old }()
	res, err := Runner([]string{"x"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stdout != "got:typed answer" {
		t.Fatalf("gh read %q from stdin; want \"typed answer\"", res.Stdout)
	}
}

func TestDefaultRunner_DecodesInvalidUTF8AndUniversalNewlines(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stub is a shell script")
	}
	dir := t.TempDir()
	script := "#!/bin/sh\nprintf 'a\\r\\nb\\rc\\377d' >&2\nexit 3\n"
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	res, err := Runner([]string{"x"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Code != 3 || res.Stderr != "a\nb\nc�d" {
		t.Fatalf("got code %d stderr %q", res.Code, res.Stderr)
	}
}
