package ops

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// project copies the render package's python-custom state tree (a Python
// project with one slice, S01) into a new project's .slicer/, renders it,
// and returns the project root.
func project(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	src := filepath.Join("..", "render", "testdata", "python-custom", "state")
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		target := filepath.Join(root, store.DirName, rel)
		if err := os.MkdirAll(filepath.Dir(target), 0o777); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o666)
	})
	if err != nil {
		t.Fatal(err)
	}
	st := load(t, root)
	if _, err := RenderGated(st, SaveThenRender, func() error { return nil }); err != nil {
		t.Fatalf("initial render: %v", err)
	}
	return root
}

func load(t *testing.T, root string) *store.State {
	t.Helper()
	st, err := store.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// snapshot maps every file under dir, by slash path, to its content.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		out[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// changed lists the paths whose presence or content differs.
func changed(before, after map[string]string) []string {
	var out []string
	for k, v := range before {
		if w, ok := after[k]; !ok || w != v {
			out = append(out, k)
		}
	}
	for k := range after {
		if _, ok := before[k]; !ok {
			out = append(out, k)
		}
	}
	return out
}

// retitle is a mutation that saves the index, a slice and a history line.
func retitle(st *store.State, title string) func() error {
	return func() error {
		st.Index.Items[0].Title = title
		if err := st.SaveIndex(); err != nil {
			return err
		}
		sl, ok, err := st.Slices.Get("S01")
		if err != nil || !ok {
			return errors.New("S01 has no slice")
		}
		edited := *sl
		edited.Title = title
		if _, err := st.SaveSlice(&edited); err != nil {
			return err
		}
		return Record(st, "S01", "edit", "", "", "title", "")
	}
}

// breakSliceTemplate makes slice.md use an unknown placeholder, so planning
// the render fails.
func breakSliceTemplate(t *testing.T, root string) {
	t.Helper()
	path := filepath.Join(root, store.DirName, store.TemplatesDirName, "slice.md")
	if err := os.WriteFile(path, []byte("# {{id}}\n\n{{nope}}\n"), 0o666); err != nil {
		t.Fatal(err)
	}
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var se *serr.SlicerError
	if !errors.As(err, &se) || se.Code != code {
		t.Fatalf("error = %v; want code %s", err, code)
	}
}

// TestOps_StrictRenderFailure_LeavesStateUntouched: under --render --strict
// (and done --render) the render is planned before anything is saved, so a
// render failure returns the render error and leaves index.json, the slice
// files, log.jsonl and render/ byte for byte as they were.
func TestOps_StrictRenderFailure_LeavesStateUntouched(t *testing.T) {
	root := project(t)
	breakSliceTemplate(t, root)
	dir := filepath.Join(root, store.DirName)
	if err := os.WriteFile(filepath.Join(dir, store.LogName), []byte(`{"when": "w", "item": "S01", "action": "add", "from": "", "to": "", "note": ""}`+"\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, dir)
	for _, name := range []string{"index.json", "slices/S01.json", "log.jsonl", "render/ROADMAP.md", "render/slices/S01.md"} {
		if _, ok := before[name]; !ok {
			t.Fatalf("fixture lacks %s", name)
		}
	}
	st := load(t, root)
	_, err := RenderGated(st, ModeFor(true, true), retitle(st, "Renamed"))
	wantCode(t, err, "render")
	if err.Error() != "template uses {{nope}}, which is not a known placeholder" {
		t.Errorf("error message = %q", err.Error())
	}
	if diff := changed(before, snapshot(t, dir)); len(diff) != 0 {
		t.Fatalf("a failed render-first mutation changed %q", diff)
	}
}

// A render-first mutation whose render write fails partway also saves
// nothing, and the files the write had replaced are restored.
func TestOps_RenderFirst_WriteFailure_LeavesStateUntouched(t *testing.T) {
	root := project(t)
	dir := filepath.Join(root, store.DirName)
	slicePath := filepath.Join(dir, store.RenderDirName, "slices", "S01.md")
	if err := os.Remove(slicePath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(slicePath, 0o777); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, dir)
	st := load(t, root)
	_, err := RenderGated(st, RenderFirst, retitle(st, "Renamed"))
	wantCode(t, err, "render")
	if diff := changed(before, snapshot(t, dir)); len(diff) != 0 {
		t.Fatalf("a render-first mutation whose write failed changed %q", diff)
	}
}

// Without --strict the mutation is saved first; the render error still comes
// back.
func TestOps_RenderWithoutStrict_SavesThenReportsRenderError(t *testing.T) {
	root := project(t)
	breakSliceTemplate(t, root)
	dir := filepath.Join(root, store.DirName)
	before := snapshot(t, dir)
	st := load(t, root)
	_, err := RenderGated(st, ModeFor(true, false), retitle(st, "Renamed"))
	wantCode(t, err, "render")
	after := snapshot(t, dir)
	for _, name := range []string{"index.json", "slices/S01.json", "log.jsonl"} {
		if after[name] == before[name] {
			t.Errorf("%s was not saved before the render", name)
		}
	}
	if after["render/ROADMAP.md"] != before["render/ROADMAP.md"] {
		t.Errorf("render/ROADMAP.md changed although the render failed at planning")
	}
}

// A render-first mutation that renders cleanly saves the state and writes the
// render it planned.
func TestOps_RenderFirst_SavesAndRenders(t *testing.T) {
	root := project(t)
	st := load(t, root)
	touched, err := RenderGated(st, RenderFirst, retitle(st, "Renamed"))
	if err != nil {
		t.Fatal(err)
	}
	if len(touched) == 0 {
		t.Fatalf("touched = %q; want the re-rendered files", touched)
	}
	fresh := load(t, root)
	if fresh.Index.Items[0].Title != "Renamed" {
		t.Errorf("index title = %q; want Renamed", fresh.Index.Items[0].Title)
	}
	expected, err := render.Plan(fresh)
	if err != nil {
		t.Fatal(err)
	}
	diff, err := render.Compare(expected, fresh.RenderDir())
	if err != nil {
		t.Fatal(err)
	}
	if diff.Stale() {
		t.Errorf("render is stale after a render-first mutation: %+v", diff)
	}
	history, err := fresh.History()
	if err != nil || len(history) != 1 || history[0].Action != "edit" {
		t.Errorf("history = %v, %v; want the edit line", history, err)
	}
}

// Without --render the mutation saves and nothing renders.
func TestOps_SaveOnly_DoesNotRender(t *testing.T) {
	root := project(t)
	breakSliceTemplate(t, root)
	dir := filepath.Join(root, store.DirName)
	before := snapshot(t, dir)
	st := load(t, root)
	touched, err := RenderGated(st, ModeFor(false, false), retitle(st, "Renamed"))
	if err != nil || touched != nil {
		t.Fatalf("RenderGated = %q, %v; want no render and no error", touched, err)
	}
	after := snapshot(t, dir)
	if after["index.json"] == before["index.json"] {
		t.Error("index.json was not saved")
	}
	if after["render/ROADMAP.md"] != before["render/ROADMAP.md"] {
		t.Error("render/ROADMAP.md changed without --render")
	}
}

// A mutation that fails saves nothing, whatever the mode.
func TestOps_MutationError_SavesNothing(t *testing.T) {
	for _, mode := range []Mode{SaveThenRender, RenderFirst} {
		root := project(t)
		dir := filepath.Join(root, store.DirName)
		before := snapshot(t, dir)
		st := load(t, root)
		boom := errors.New("boom")
		_, err := RenderGated(st, mode, func() error {
			if err := retitle(st, "Renamed")(); err != nil {
				return err
			}
			return boom
		})
		if err != boom {
			t.Fatalf("mode %d: error = %v; want the mutation's", mode, err)
		}
		if mode == RenderFirst {
			if diff := changed(before, snapshot(t, dir)); len(diff) != 0 {
				t.Errorf("mode %d: a failed mutation changed %q", mode, diff)
			}
		}
	}
}

func TestOps_ModeFor(t *testing.T) {
	for _, c := range []struct {
		render, strict bool
		want           Mode
	}{
		{false, false, SaveOnly},
		{true, false, SaveThenRender},
		{true, true, RenderFirst},
		{false, true, SaveOnly},
	} {
		if got := ModeFor(c.render, c.strict); got != c.want {
			t.Errorf("ModeFor(%v, %v) = %d; want %d", c.render, c.strict, got, c.want)
		}
	}
}

// TestHistory_Record_PythonLine: a history line has Python's fields in
// Python's order, a UTC timestamp to the second, and "by" only when set.
func TestHistory_Record_PythonLine(t *testing.T) {
	defer func(saved func() time.Time) { now = saved }(now)
	now = func() time.Time { return time.Date(2026, 12, 5, 3, 4, 5, 999, time.FixedZone("X", 3600)) }
	root := project(t)
	st := load(t, root)
	if err := Record(st, "S01", "status", "open", "started", "", "Ann"); err != nil {
		t.Fatal(err)
	}
	if err := Record(st, "S01", "edit", "", "", "Check", ""); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(st.Dir(), store.LogName))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"when": "2026-12-05T02:04:05Z", "item": "S01", "action": "status", "from": "open", "to": "started", "note": "", "by": "Ann"}` + "\n" +
		`{"when": "2026-12-05T02:04:05Z", "item": "S01", "action": "edit", "from": "", "to": "", "note": "Check"}` + "\n"
	if string(data) != want {
		t.Errorf("log.jsonl =\n%s\nwant\n%s", data, want)
	}
}

// TestHistory_Actor_OwnerThenEnvThenConfig: --owner wins, then
// SLICER_CLAIM_OWNER, then the claim_owner setting.
func TestHistory_Actor_OwnerThenEnvThenConfig(t *testing.T) {
	st := load(t, project(t))
	st.Config.ClaimOwner = "Configured"
	t.Setenv("SLICER_CLAIM_OWNER", "From env")
	if got, err := Actor(st, " Flag "); err != nil || got != "Flag" {
		t.Errorf("Actor with --owner = %q, %v; want Flag", got, err)
	}
	if got, err := Actor(st, ""); err != nil || got != "From env" {
		t.Errorf("Actor with the env = %q, %v; want From env", got, err)
	}
	t.Setenv("SLICER_CLAIM_OWNER", "")
	if got, err := Actor(st, ""); err != nil || got != "Configured" {
		t.Errorf("Actor with claim_owner = %q, %v; want Configured", got, err)
	}
	if _, err := Actor(st, "two\nlines"); err == nil {
		t.Error("a multi-line --owner was accepted")
	} else {
		wantCode(t, err, "usage")
	}
}
