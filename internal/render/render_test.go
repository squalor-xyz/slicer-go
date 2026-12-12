package render

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/config"
	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/roles"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// copyTree copies every regular file under src to the same relative path
// under dst.
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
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
		target := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(target), 0o777); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o666)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// project lays a fixture's Python state tree out as a project's .slicer/
// directory and returns the project root.
func project(t *testing.T, fixture string) string {
	t.Helper()
	root := t.TempDir()
	copyTree(t, filepath.Join("testdata", fixture, "state"), filepath.Join(root, store.DirName))
	return root
}

// files maps every regular file under dir to its bytes, by slash path.
func files(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		out[filepath.ToSlash(rel)] = data
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// renderProject plans, compares and writes root's render directory, as
// `slicer render` does, and returns the comparison it wrote from.
func renderProject(t *testing.T, root string) (map[string][]byte, *Diff, []string) {
	t.Helper()
	st, err := store.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	expected, err := Plan(st)
	if err != nil {
		t.Fatal(err)
	}
	diff, err := Compare(expected, st.RenderDir())
	if err != nil {
		t.Fatal(err)
	}
	touched, err := Write(expected, st.RenderDir(), diff)
	if err != nil {
		t.Fatal(err)
	}
	return expected, diff, touched
}

// firstDiff describes the first line where got and want differ.
func firstDiff(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for n := 0; n < len(g) || n < len(w); n++ {
		var gl, wl string
		if n < len(g) {
			gl = g[n]
		}
		if n < len(w) {
			wl = w[n]
		}
		if gl != wl || n >= len(g) || n >= len(w) {
			return fmt.Sprintf("line %d: got %q, want %q", n+1, gl, wl)
		}
	}
	return "no differing line"
}

func sortedKeys(m map[string][]byte) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func codeOf(t *testing.T, err error) string {
	t.Helper()
	var se *serr.SlicerError
	if !errors.As(err, &se) {
		t.Fatalf("error %v (%T) is not a SlicerError", err, err)
	}
	return se.Code
}

func TestExpand_UnknownPlaceholder_Errors(t *testing.T) {
	_, err := Expand("# {{id}}\n\n{{ nope }}\n", map[string]string{"id": "S01"})
	if err == nil {
		t.Fatal("Expand with an unknown placeholder returned no error")
	}
	if code := codeOf(t, err); code != "render" {
		t.Errorf("code = %q, want render", code)
	}
	if want := "template uses {{nope}}, which is not a known placeholder"; err.Error() != want {
		t.Errorf("message = %q, want %q", err.Error(), want)
	}
}

func TestExpand_Substitutes(t *testing.T) {
	got, err := Expand("{{a}}|{{ a }}|{{\tb\n}}|{{ é1 }}|{{a-b}}|{ {a} }", map[string]string{"a": "1", "b": "{{a}}", "é1": "u"})
	if err != nil {
		t.Fatal(err)
	}
	// A substituted value is not expanded again, a non-word key is not a
	// placeholder, and Python's \w and \s are Unicode-aware.
	if want := "1|1|{{a}}|u|{{a-b}}|{ {a} }"; got != want {
		t.Errorf("Expand = %q, want %q", got, want)
	}
	if _, err := Expand("{{\x1fa\x1f}}", map[string]string{}); err == nil || !strings.Contains(err.Error(), "{{a}}") {
		t.Errorf("a placeholder padded with Python whitespace \\x1f: err = %v, want the unknown {{a}}", err)
	}
}

func TestRender_PythonRepo_ByteIdentical(t *testing.T) {
	for _, fixture := range []string{"python", "python-custom"} {
		t.Run(fixture, func(t *testing.T) {
			root := project(t, fixture)
			expected, _, _ := renderProject(t, root)
			want := files(t, filepath.Join("testdata", fixture, "render"))
			got := files(t, filepath.Join(root, store.DirName, store.RenderDirName))
			if !slices.Equal(sortedKeys(expected), sortedKeys(want)) {
				t.Errorf("planned files = %v, Python rendered %v", sortedKeys(expected), sortedKeys(want))
			}
			if !slices.Equal(sortedKeys(got), sortedKeys(want)) {
				t.Errorf("written files = %v, Python rendered %v", sortedKeys(got), sortedKeys(want))
			}
			for name, data := range want {
				if string(got[name]) != string(data) {
					t.Errorf("%s differs from Python's render: %s", name, firstDiff(string(got[name]), string(data)))
				}
			}
		})
	}
}

func TestRender_Orphan_Deleted_ForeignKept(t *testing.T) {
	root := project(t, "python")
	dir := filepath.Join(root, store.DirName, store.RenderDirName)
	write := func(rel, text string) {
		t.Helper()
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	write("slices/S99.md", Banner(".slicer/slices/S99.json")+"\n\n# S99 — gone\n")
	write("old.html", Banner(".slicer/index.json")+"\n<p>old</p>\n")
	write("NOTES.md", "My own notes.\n")
	write("slices/mine.md", "# Not generated\n")
	write("keep.txt", BannerPrefix+" but not markdown\n")

	_, diff, touched := renderProject(t, root)

	for _, rel := range []string{"slices/S99.md", "old.html"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel))); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("orphan %s still exists (err %v)", rel, err)
		}
	}
	for _, rel := range []string{"NOTES.md", "slices/mine.md", "keep.txt"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
			t.Errorf("foreign %s was not kept: %v", rel, err)
		}
	}
	if want := []string{"old.html", "slices/S99.md"}; !slices.Equal(diff.Orphans, want) {
		t.Errorf("orphans = %v, want %v", diff.Orphans, want)
	}
	if want := []string{"NOTES.md", "slices/mine.md"}; !slices.Equal(diff.Kept, want) {
		t.Errorf("kept = %v, want %v", diff.Kept, want)
	}
	if !slices.Contains(touched, "slices/S99.md") || !slices.Contains(touched, "old.html") {
		t.Errorf("touched = %v, want the deleted orphans listed", touched)
	}
}

// Version keys sort newest first as integer tuples (v1.10 above v1.2, v1
// below v1.1, equal versions in discovery order), then other keys.
func TestDisplayGroups_VersionOrder(t *testing.T) {
	ix := &model.Index{Passes: []model.PassInfo{{Key: "beta"}}}
	for n, key := range []string{"v1.2", "v1", "v1.10", "1.10", "V2", "v1.1", "v01.1", "rc", "v1.2-rc1"} {
		ix.Items = append(ix.Items, model.Item{ID: fmt.Sprintf("S%02d", n), PassKey: key, Status: "open"})
	}
	var got []string
	for _, g := range displayGroups(ix, &config.Config{DoneStatus: "done"}) {
		got = append(got, g.key)
	}
	want := []string{"V2", "v1.10", "1.10", "v1.2", "v1.1", "v01.1", "v1", "beta", "rc", "v1.2-rc1"}
	if !slices.Equal(got, want) {
		t.Errorf("group order = %v, want %v", got, want)
	}
}

// Python sorts the generated paths as Path objects, part by part, so a file
// in a subdirectory sorts before a sibling whose name extends the directory's.
func TestCompare_OrphansInPathOrder(t *testing.T) {
	dir := t.TempDir()
	for _, rel := range []string{"slices-x.md", "slices/S01.md", "a.html"} {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(BannerPrefix+"\n"), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	diff, err := Compare(map[string][]byte{}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a.html", "slices/S01.md", "slices-x.md"}; !slices.Equal(diff.Orphans, want) {
		t.Errorf("orphans = %v, want %v", diff.Orphans, want)
	}
}

func TestCompare_StaleCauses(t *testing.T) {
	dir := t.TempDir()
	put := func(rel, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(text), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	banner := Banner(".slicer/index.json")
	put("content.md", banner+"\n\nold\n")
	put("format.md", strings.Replace(banner, "Render format: 1.", "Render format: 7.", 1)+"\n\nold\n")
	put("legacy.md", "<!-- GENERATED by slicer. Do not edit. -->\n\nold\n")
	put("conflict.md", "<<<<<<< ours\na\n=======\nb\n>>>>>>> theirs\n")
	put("same.md", banner+"\n\nsame\n")
	expected := map[string][]byte{
		"content.md": []byte(banner + "\n\nnew\n"), "format.md": []byte("x"), "legacy.md": []byte("x"),
		"conflict.md": []byte("x"), "missing.md": []byte("x"), "same.md": []byte(banner + "\n\nsame\n"),
	}
	diff, err := Compare(expected, dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"missing.md"}; !slices.Equal(diff.Missing, want) {
		t.Errorf("missing = %v, want %v", diff.Missing, want)
	}
	if want := []string{"conflict.md", "content.md", "format.md", "legacy.md"}; !slices.Equal(diff.Differing, want) {
		t.Errorf("differing = %v, want %v", diff.Differing, want)
	}
	causes := map[string]string{}
	for _, d := range diff.Details {
		causes[d.File] = d.Cause
	}
	want := map[string]string{"conflict.md": "conflict_markers", "content.md": "content", "format.md": "renderer_format", "legacy.md": "unknown_provenance", "missing.md": "missing"}
	for file, cause := range want {
		if causes[file] != cause {
			t.Errorf("cause of %s = %q, want %q", file, causes[file], cause)
		}
	}
	if !diff.Stale() {
		t.Error("Stale() = false with missing and differing files")
	}
	for _, d := range diff.Details {
		if d.File != "format.md" {
			continue
		}
		if d.Rendered == nil || *d.Rendered != 7 || d.Running == nil || *d.Running != RenderFormat {
			t.Errorf("format detail = %+v, want rendered 7 and running %d", d, RenderFormat)
		}
		wantDetail := "rendered with render format 7, running render format 1; the renderer format differs, and state or templates may also have changed; run `slicer render`"
		if d.Detail() != wantDetail {
			t.Errorf("detail = %q, want %q", d.Detail(), wantDetail)
		}
		got, err := jsonio.EncodeCompact(d.ToDict())
		if err != nil {
			t.Fatal(err)
		}
		if w := `{"file":"format.md","cause":"renderer_format","rendered_format":7,"running_format":1,"detail":"` + wantDetail + "\"}\n"; string(got) != w {
			t.Errorf("ToDict = %s, want %s", got, w)
		}
	}
}

func TestRender_SecondRun_WritesNothing(t *testing.T) {
	root := project(t, "python")
	if _, _, first := renderProject(t, root); len(first) != 8 {
		t.Fatalf("first render touched %v, want the 8 planned files", first)
	}
	_, diff, touched := renderProject(t, root)
	if diff.Stale() || len(touched) != 0 {
		t.Errorf("second render: stale %v, touched %v; want nothing", diff.Stale(), touched)
	}
}

func TestPlan_MissingTemplate_StateError(t *testing.T) {
	root := project(t, "python")
	path := filepath.Join(root, store.DirName, store.TemplatesDirName, "row.md")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	st, err := store.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Plan(st)
	if err == nil {
		t.Fatal("Plan with no row.md returned no error")
	}
	if code := codeOf(t, err); code != "state" {
		t.Errorf("code = %q, want state", code)
	}
	want := filepath.Join(st.Root, store.DirName, store.TemplatesDirName, "row.md")
	if want := want + ": template missing; run `slicer template reset row.md` to restore it"; err.Error() != want {
		t.Errorf("message = %q, want %q", err.Error(), want)
	}
}

// The embedded defaults are what Python `slicer init` writes.
func TestDefaults_MatchPythonInit(t *testing.T) {
	if strings.Contains(Default("row.md"), "{{position}}") {
		t.Error("default row.md contains position")
	}
	if want := []string{"slice.md", "roadmap.md", "row.md", "relay-brief.md"}; !slices.Equal(TemplateNames, want) {
		t.Errorf("TemplateNames = %v, want %v", TemplateNames, want)
	}
	for _, name := range TemplateNames {
		// S101: the owner accepted a different default row on 2026-12-12.
		if name == "row.md" {
			continue
		}
		want, err := os.ReadFile(filepath.Join("testdata", "python", "state", "templates", name))
		if err != nil {
			t.Fatal(err)
		}
		if got := Default(name); got != string(want) {
			t.Errorf("Default(%s) = %q, want Python's %q", name, got, want)
		}
	}
}

func TestRoadmapPositionColumnFollowsRowTemplate(t *testing.T) {
	st, err := store.Load(project(t, "python"))
	if err != nil {
		t.Fatal(err)
	}
	st.Index.Items[0].Group = "Group"
	st.Index.Items[1].Group = "Group"
	row := strings.Replace(Default("row.md"), "| {{position}} ", "", 1)
	for _, tc := range []struct {
		name, row string
		position  bool
	}{
		{"without", row, false}, {"with", "| {{position}} " + row, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			md, err := RenderRoadmap(st.Index, st.Config, "{{groups}}", tc.row)
			if err != nil {
				t.Error(err)
			}
			header := "\n| Slice | Title |"
			if tc.position {
				header = "\n| # | Slice | Title |"
			}
			if !strings.Contains(string(md), header) {
				t.Errorf("missing header %q", header)
			}
			if !tc.position && strings.Contains(string(md), "\n| # |") {
				t.Error("unexpected position column in Markdown header")
			}
			html, err := RenderHTML(st.Index, st.Config, tc.row)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(html), "<th>#</th>") != tc.position {
				t.Errorf("HTML position header presence = %v, want %v", !tc.position, tc.position)
			}
			group := `<tr class="group"><td colspan="7"><strong>Group</strong>`
			if tc.position {
				group = `<tr class="group"><td></td><td colspan="7"><strong>Group</strong>`
			}
			if !strings.Contains(string(html), group) {
				t.Errorf("missing HTML group row %q", group)
			}
			if tc.position && (!strings.Contains(string(md), "| 1 |") || !strings.Contains(string(md), "| 2 |")) {
				t.Error("missing numbered Markdown rows")
			}
		})
	}
}

func TestEffective_IsCustomized(t *testing.T) {
	custom := "custom\n"
	def := Default("row.md")
	if Effective("row.md", nil) != def || Effective("row.md", &custom) != custom {
		t.Error("Effective does not fall back to the default only for a missing file")
	}
	if IsCustomized("row.md", nil) || IsCustomized("row.md", &def) || !IsCustomized("row.md", &custom) {
		t.Error("IsCustomized is not true only for a present copy that differs from the default")
	}
	if d := Defaults(); len(d) != len(TemplateNames) || d["slice.md"] != Default("slice.md") {
		t.Errorf("Defaults = %v", d)
	}
}

func TestRequire_UnknownTemplate(t *testing.T) {
	if err := Require("row.md"); err != nil {
		t.Errorf("Require(row.md) = %v", err)
	}
	err := Require("nope.md")
	if err == nil {
		t.Fatal("Require(nope.md) returned no error")
	}
	if code := codeOf(t, err); code != "unknown_template" {
		t.Errorf("code = %q, want unknown_template", code)
	}
	if want := "'nope.md' is not a template; the templates are slice.md, roadmap.md, row.md, relay-brief.md"; err.Error() != want {
		t.Errorf("message = %q, want %q", err.Error(), want)
	}
}

func TestValidateTemplate(t *testing.T) {
	st, err := store.Load(project(t, "python"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range TemplateNames {
		if err := ValidateTemplate(name, Default(name), st.Config, st.Index); err != nil {
			t.Errorf("ValidateTemplate(%s, default) = %v", name, err)
		}
		if err := ValidateTemplate(name, Default(name)+"{{bogus}}", st.Config, st.Index); err == nil || codeOf(t, err) != "render" {
			t.Errorf("ValidateTemplate(%s, unknown placeholder) = %v, want code render", name, err)
		}
	}
	err = ValidateTemplate("row.md", "| {{position}} | {{id}} |\n", st.Config, st.Index)
	if err == nil || codeOf(t, err) != "render" || !strings.HasPrefix(err.Error(), "generated table row has 2 cells, header has 7: ") {
		t.Errorf("ValidateTemplate(row.md, two cells) = %v, want the cell-count render error", err)
	}
	if err := ValidateTemplate("other.md", "", st.Config, st.Index); err == nil || err.Error() != "other.md is not a template" {
		t.Errorf("ValidateTemplate(other.md) = %v", err)
	}
}

// Python's str.split() and rstrip() count \x1c-\x1f as whitespace; Go's
// unicode.IsSpace does not.
func TestCell_PythonWhitespace(t *testing.T) {
	if got, want := cell(" a\x1fb c　|d\n"), `a b c \|d`; got != want {
		t.Errorf("cell = %q, want %q", got, want)
	}
	if got, want := tidy("a \x1f\n\n\n\nb\x0b\n\n"), "a\n\nb\n"; got != want {
		t.Errorf("tidy = %q, want %q", got, want)
	}
}

func TestEscapeHTML_LikePython(t *testing.T) {
	if got, want := escapeHTML(`<a href="x">'&'</a>`), "&lt;a href=&quot;x&quot;&gt;&#x27;&amp;&#x27;&lt;/a&gt;"; got != want {
		t.Errorf("escapeHTML = %q, want %q", got, want)
	}
}

func TestRenderedFormat(t *testing.T) {
	if n, ok := RenderedFormat(Banner("x")); !ok || n != RenderFormat {
		t.Errorf("RenderedFormat(banner) = %d, %v", n, ok)
	}
	for _, head := range []string{"<!-- GENERATED by slicer. Do not edit. -->", "# Roadmap", "<!-- GENERATED by slicer. Render format: x. ", "<!-- Mine. Render format: 1. -->"} {
		if _, ok := RenderedFormat(head); ok {
			t.Errorf("RenderedFormat(%q) reported a format", head)
		}
	}
}

func TestWriteAtomic_RestoresOnFailure(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.md"), []byte("old a\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	// "b" is a file, so b/c.md cannot be created.
	if err := os.WriteFile(filepath.Join(dir, "b"), []byte("blocker\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "orphan.md"), []byte(BannerPrefix+"\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	expected := map[string][]byte{"a.md": []byte("new a\n"), "b/c.md": []byte("c\n"), "0.md": []byte("zero\n")}
	diff, err := Compare(expected, dir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = WriteAtomic(expected, dir, diff)
	if err == nil {
		t.Fatal("WriteAtomic returned no error")
	}
	if code := codeOf(t, err); code != "render" || !strings.HasPrefix(err.Error(), "could not write render output, left it unchanged: ") {
		t.Errorf("error = %v (%s), want the render rollback error", err, code)
	}
	got := files(t, dir)
	want := map[string]string{"a.md": "old a\n", "b": "blocker\n", "orphan.md": BannerPrefix + "\n"}
	if len(got) != len(want) {
		t.Errorf("files after rollback = %v, want %v", sortedKeys(got), want)
	}
	for name, text := range want {
		if string(got[name]) != text {
			t.Errorf("%s after rollback = %q, want %q", name, got[name], text)
		}
	}
}

func TestWrite_PartialOnFailure_IOError(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "b"), []byte("blocker\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	expected := map[string][]byte{"a.md": []byte("a\n"), "b/c.md": []byte("c\n")}
	diff, err := Compare(expected, dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Write(expected, dir, diff); err == nil {
		t.Fatal("Write returned no error")
	}
	// Python's write is not atomic: a.md sorts first and stays written.
	if data, err := os.ReadFile(filepath.Join(dir, "a.md")); err != nil || string(data) != "a\n" {
		t.Errorf("a.md = %q, %v; want it written before the failure", data, err)
	}
}

// TestPlan_RelayRoles_MatchesPython: with the example matrix in
// .slicer/relay-roles.json, Plan renders RELAY-ROLES.md byte for byte as
// Python's render.plan does (banner, blank line, roles.render_markdown). The
// golden file is derived from Python's render_markdown and skeleton.
func TestPlan_RelayRoles_MatchesPython(t *testing.T) {
	root := project(t, "python")
	if err := jsonio.WriteJSON(filepath.Join(root, store.DirName, RelayRolesName), roles.Skeleton(1, 1).ToDict()); err != nil {
		t.Fatal(err)
	}
	st, err := store.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := Plan(st)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("testdata", "python-relay-roles", RelayRolesRenderName))
	if err != nil {
		t.Fatal(err)
	}
	if got := plan[RelayRolesRenderName]; string(got) != string(want) {
		t.Errorf("RELAY-ROLES.md =\n%s\nwant\n%s", got, want)
	}
}

// Without relay-roles.json Plan has no RELAY-ROLES.md, and a corrupt one
// fails the plan with code corrupt.
func TestPlan_RelayRoles_AbsentOrCorrupt(t *testing.T) {
	root := project(t, "python")
	st, err := store.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := Plan(st)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := plan[RelayRolesRenderName]; ok {
		t.Errorf("Plan without relay-roles.json has %s", RelayRolesRenderName)
	}
	if err := os.WriteFile(filepath.Join(root, store.DirName, RelayRolesName), []byte("{}\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	if st, err = store.Load(root); err != nil {
		t.Fatal(err)
	}
	if _, err := Plan(st); err == nil || codeOf(t, err) != "corrupt" {
		t.Errorf("Plan with a corrupt relay-roles.json = %v, want code corrupt", err)
	}
}
