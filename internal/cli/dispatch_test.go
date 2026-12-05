package cli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// newProject creates a directory that store discovery accepts as a project
// root and returns it.
func newProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, store.DirName)
	if err := os.MkdirAll(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, store.ConfigName), []byte("{}\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	return root
}

// lockHeld reports whether another holder has root's project lock, by trying
// to take it without waiting.
func lockHeld(t *testing.T, root string) bool {
	t.Helper()
	release, err := store.FileLock(filepath.Join(root, store.DirName, store.LockName), 0)
	var se *serr.SlicerError
	if errors.As(err, &se) && se.Code == "locked" {
		return true
	}
	if err != nil {
		t.Fatalf("FileLock: %v", err)
	}
	release()
	return false
}

// lockingWorks reports whether a held project lock refuses a second taker.
// It does not where there is no flock (Windows), as in Python.
func lockingWorks(t *testing.T, root string) bool {
	t.Helper()
	release, err := store.FileLock(filepath.Join(root, store.DirName, store.LockName), 0)
	if err != nil {
		t.Fatalf("FileLock: %v", err)
	}
	defer release()
	return lockHeld(t, root)
}

func TestDispatch_Mutating_TakesLock(t *testing.T) {
	root := newProject(t)
	t.Setenv(store.LockTimeoutEnv, "0")
	if !lockingWorks(t, root) {
		t.Skip("no flock on this platform; locking is a no-op, as in Python")
	}
	var heldDuring []bool
	d := &Dispatcher{Root: Root(), Handlers: map[string]Handler{
		"add": {
			Locks: func(*Args) bool { return true },
			Run: func(*Context) (int, error) {
				heldDuring = append(heldDuring, lockHeld(t, root))
				return 0, nil
			},
		},
		"show": {
			Run: func(*Context) (int, error) {
				heldDuring = append(heldDuring, lockHeld(t, root))
				return 0, nil
			},
		},
	}}
	var stdout, stderr bytes.Buffer
	if code := d.Run([]string{"--root", root, "add", "Title"}, &stdout, &stderr); code != 0 {
		t.Fatalf("add exit = %d; stderr %q", code, stderr.String())
	}
	if code := d.Run([]string{"show", "S01", "--root", root}, &stdout, &stderr); code != 0 {
		t.Fatalf("show exit = %d; stderr %q", code, stderr.String())
	}
	if len(heldDuring) != 2 || !heldDuring[0] || heldDuring[1] {
		t.Fatalf("lock held during add, show = %v; want [true false]", heldDuring)
	}
	if lockHeld(t, root) {
		t.Fatalf("lock still held after the mutating command returned")
	}
}

func TestDispatch_Unimplemented_NotImplemented(t *testing.T) {
	d := &Dispatcher{Root: Root(), Handlers: map[string]Handler{}}
	var stdout, stderr bytes.Buffer
	code := d.Run([]string{"relay-roles", "show", "--json"}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("exit = %d; want 2", code)
	}
	want := "{\n  \"error\": {\n    \"code\": \"not_implemented\",\n" +
		"    \"message\": \"slicer-go does not implement `slicer relay-roles show` yet\",\n" +
		"    \"command\": \"relay-roles\"\n  }\n}\n"
	if stdout.String() != want {
		t.Errorf("stdout = %q; want %q", stdout.String(), want)
	}
	if stderr.String() != "slicer: slicer-go does not implement `slicer relay-roles show` yet\n" {
		t.Errorf("stderr = %q", stderr.String())
	}
}

func TestDispatch_StrictWithoutRender_Usage(t *testing.T) {
	ran := false
	d := &Dispatcher{Root: Root(), Handlers: map[string]Handler{
		"add":    {Mutating: true, Run: func(*Context) (int, error) { ran = true; return 0, nil }},
		"done":   {Mutating: true, Run: func(*Context) (int, error) { ran = true; return 0, nil }},
		"import": {Mutating: true, Run: func(*Context) (int, error) { ran = true; return 0, nil }},
	}}
	for _, c := range []struct {
		argv []string
		msg  string
	}{
		{[]string{"add", "X", "--strict", "--json"}, "--strict has no effect without --render"},
		{[]string{"done", "S01", "--check", "--json"}, "--check has no effect without --render"},
		// A dry run does not render, so --render does not count.
		{[]string{"import", "o.md", "--dry-run", "--render", "--strict", "--json"}, "--strict has no effect without --render"},
	} {
		var stdout, stderr bytes.Buffer
		if code := d.Run(c.argv, &stdout, &stderr); code != 2 {
			t.Errorf("%q exit = %d; want 2", c.argv, code)
		}
		if stderr.String() != "slicer: "+c.msg+"\n" {
			t.Errorf("%q stderr = %q", c.argv, stderr.String())
		}
		if !strings.Contains(stdout.String(), "\"code\": \"usage\",\n    \"message\": \""+c.msg+"\"") {
			t.Errorf("%q stdout = %q", c.argv, stdout.String())
		}
	}
	if ran {
		t.Errorf("handler ran despite the usage error")
	}
}

// TestDispatch_UnwrappedHandler_OwnsRenderFlags covers handlers Python does
// not wrap in _mutating (config, sync): the dispatcher leaves --strict and
// --check to them and does not buffer their output.
func TestDispatch_UnwrappedHandler_OwnsRenderFlags(t *testing.T) {
	ran := 0
	d := &Dispatcher{Root: Root(), Handlers: map[string]Handler{
		"sync": {Run: func(*Context) (int, error) { ran++; return 0, nil }},
		"config": {Run: func(ctx *Context) (int, error) {
			ran++
			fmt.Fprintln(ctx.Stdout, "id_prefix = S")
			return 0, &serr.SlicerError{Code: "usage", Message: "own check"}
		}},
	}}
	var stdout, stderr bytes.Buffer
	if code := d.Run([]string{"sync", "--check"}, &stdout, &stderr); code != 0 || ran != 1 {
		t.Fatalf("sync --check: exit %d, ran %d, stderr %q", code, ran, stderr.String())
	}
	d.Run([]string{"config", "id_prefix", "--strict"}, &stdout, &stderr)
	if ran != 2 || stdout.String() != "id_prefix = S\n" {
		t.Fatalf("config --strict: ran %d, stdout %q; want the handler to run unbuffered", ran, stdout.String())
	}
}

// TestDispatch_PassAlias_Note covers the deprecation note --pass prints once
// the command line has parsed.
func TestDispatch_PassAlias_Note(t *testing.T) {
	d := &Dispatcher{Root: Root(), Handlers: map[string]Handler{
		"list": {Run: func(*Context) (int, error) { return 0, nil }},
	}}
	var stdout, stderr bytes.Buffer
	d.Run([]string{"list", "--pass", "v1"}, &stdout, &stderr)
	want := "slicer: --pass is deprecated; use --release-target (same value). " +
		"The `pass` JSON field and `by_pass` stay as aliases of `release_target` and `by_release_target`.\n"
	if stderr.String() != want {
		t.Errorf("stderr = %q; want %q", stderr.String(), want)
	}
	stderr.Reset()
	d.Run([]string{"list", "--release-target", "v1"}, &stdout, &stderr)
	if stderr.Len() != 0 {
		t.Errorf("--release-target stderr = %q; want empty", stderr.String())
	}
}

func TestDispatch_Strict_BuffersOutputUntilSuccess(t *testing.T) {
	fail := false
	d := &Dispatcher{Root: Root(), Handlers: map[string]Handler{
		"add": {Mutating: true, Run: func(ctx *Context) (int, error) {
			fmt.Fprintln(ctx.Stdout, "added S01  Title")
			fmt.Fprintln(ctx.Stderr, "slicer: a warning")
			if fail {
				return 0, &serr.SlicerError{Code: "render", Message: "render failed"}
			}
			return 0, nil
		}},
	}}
	var stdout, stderr bytes.Buffer
	if code := d.Run([]string{"add", "Title", "--render", "--strict"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit = %d", code)
	}
	if stdout.String() != "added S01  Title\n" || stderr.String() != "slicer: a warning\n" {
		t.Errorf("success: stdout %q stderr %q; want the handler's output", stdout.String(), stderr.String())
	}

	fail = true
	stdout.Reset()
	stderr.Reset()
	if code := d.Run([]string{"add", "Title", "--render", "--strict"}, &stdout, &stderr); code != 2 {
		t.Fatalf("exit = %d; want 2", code)
	}
	if stdout.String() != "" || stderr.String() != "slicer: render failed\n" {
		t.Errorf("failure: stdout %q stderr %q; want only the error", stdout.String(), stderr.String())
	}

	// Without --strict the output streams as the handler writes it.
	stdout.Reset()
	stderr.Reset()
	d.Run([]string{"add", "Title", "--render"}, &stdout, &stderr)
	if stdout.String() != "added S01  Title\n" || stderr.String() != "slicer: a warning\nslicer: render failed\n" {
		t.Errorf("no --strict: stdout %q stderr %q", stdout.String(), stderr.String())
	}
}

// TestDispatch_CheckAfterMutation_NotImplemented: --render --check on a
// wrapped mutation is refused before the handler runs until the check gate
// is ported (S28).
func TestDispatch_CheckAfterMutation_NotImplemented(t *testing.T) {
	ran := false
	d := &Dispatcher{Root: Root(), Handlers: map[string]Handler{
		"done": {Mutating: true, Run: func(*Context) (int, error) { ran = true; return 0, nil }},
	}}
	var stdout, stderr bytes.Buffer
	code := d.Run([]string{"done", "S01", "--render", "--check", "--json"}, &stdout, &stderr)
	message := "slicer-go does not implement --check after a mutation yet"
	if code != 2 || stderr.String() != "slicer: "+message+"\n" ||
		!strings.Contains(stdout.String(), "\"code\": \"not_implemented\",\n    \"message\": \""+message+"\"") {
		t.Errorf("done --render --check = %d, %q, %q", code, stdout.String(), stderr.String())
	}
	if ran {
		t.Error("the handler ran despite the refused --check")
	}
}

// TestContext_RenderMode: a wrapped mutation reads its ops mode from
// --render and --strict; a dry run renders nothing.
func TestContext_RenderMode(t *testing.T) {
	var got []ops.Mode
	d := &Dispatcher{Root: Root(), Handlers: map[string]Handler{
		"start":  {Mutating: true, Run: func(ctx *Context) (int, error) { got = append(got, ctx.RenderMode()); return 0, nil }},
		"import": {Mutating: true, Run: func(ctx *Context) (int, error) { got = append(got, ctx.RenderMode()); return 0, nil }},
	}}
	for _, argv := range [][]string{
		{"start", "S01"},
		{"start", "S01", "--render"},
		{"start", "S01", "--render", "--strict"},
		{"import", "o.md", "--dry-run", "--render"},
	} {
		var stdout, stderr bytes.Buffer
		if code := d.Run(argv, &stdout, &stderr); code != 0 {
			t.Fatalf("%q = %d, %q", argv, code, stderr.String())
		}
	}
	want := []ops.Mode{ops.SaveOnly, ops.SaveThenRender, ops.RenderFirst, ops.SaveOnly}
	if !slices.Equal(got, want) {
		t.Errorf("modes = %v; want %v", got, want)
	}
}

func TestDispatch_VersionAndAbout(t *testing.T) {
	d := &Dispatcher{Root: Root(), Handlers: map[string]Handler{}}
	var stdout, stderr bytes.Buffer
	if code := d.Run([]string{"--version"}, &stdout, &stderr); code != 0 || stdout.String() != "slicer 0.0.0-dev\n" {
		t.Errorf("--version: exit %d stdout %q", code, stdout.String())
	}
	stdout.Reset()
	if code := d.Run([]string{"--about"}, &stdout, &stderr); code != 0 {
		t.Errorf("--about: exit %d", code)
	}
	want := "slicer 0.0.0-dev\nroadmap and slice manager\n" +
		"Source: https://github.com/squalor-xyz/slicer\n" +
		"Issues: https://github.com/squalor-xyz/slicer/issues\n"
	if stdout.String() != want {
		t.Errorf("--about stdout = %q; want %q", stdout.String(), want)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q", stderr.String())
	}

	// --about takes --json and --lean, and nothing else.
	stdout.Reset()
	if code := d.Run([]string{"--about", "--json", "--lean"}, &stdout, &stderr); code != 0 {
		t.Errorf("--about --json: exit %d", code)
	}
	wantJSON := `{"name":"slicer","version":"0.0.0-dev","description":"roadmap and slice manager",` +
		`"url":"https://github.com/squalor-xyz/slicer","issues":"https://github.com/squalor-xyz/slicer/issues"}` + "\n"
	if stdout.String() != wantJSON {
		t.Errorf("--about --json --lean stdout = %q; want %q", stdout.String(), wantJSON)
	}
	stdout.Reset()
	if code := d.Run([]string{"show", "S01", "--about"}, &stdout, &stderr); code != 2 {
		t.Errorf("show --about: exit %d; want 2", code)
	}
	if !strings.HasSuffix(stderr.String(), "slicer: error: unrecognized arguments: show S01\n") ||
		!strings.HasPrefix(stderr.String(), "usage: slicer [-h] [--about] [--root ROOT] [--json] [--lean]\n") {
		t.Errorf("show --about stderr = %q", stderr.String())
	}
}
