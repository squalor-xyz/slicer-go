package migrator_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/cli"
	"github.com/squalor-xyz/slicer-go/internal/config"
	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/legacy"
	"github.com/squalor-xyz/slicer-go/internal/migrator"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

const metaLine = "**Findings:** x · **Size: S** · **Tree:** a"

// project makes a temporary root, with symlinks resolved, holding files.
func project(t *testing.T, files map[string]string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// fixture is a project holding the legacy fixture tree in docs/slices.
func fixture(t *testing.T) string {
	t.Helper()
	root := project(t, nil)
	if err := os.CopyFS(filepath.Join(root, "docs", "slices"), os.DirFS(filepath.Join("..", "legacy", "testdata", "legacy"))); err != nil {
		t.Fatal(err)
	}
	return root
}

func build(root string) (*model.Index, []model.Slice, *migrator.Report, error) {
	render := filepath.Join(root, ".slicer", "render")
	return migrator.Build(filepath.Join(root, "docs", "slices"), config.New(), filepath.Join(render, "slices"), render)
}

func mustBuild(t *testing.T, root string) (*model.Index, []model.Slice, *migrator.Report) {
	t.Helper()
	index, slices, report, err := build(root)
	if err != nil {
		t.Fatal(err)
	}
	return index, slices, report
}

// TestMigrateToSplitLayout: a schema-11 index, its items inline, moves to the
// split layout on its first save with no item lost, one file per item; a
// second save changes no byte.
func TestMigrateToSplitLayout(t *testing.T) {
	cfg, err := jsonio.Encode(config.New().ToDict())
	if err != nil {
		t.Fatal(err)
	}
	root := project(t, map[string]string{
		".slicer/config.json": string(cfg),
		".slicer/index.json": `{"version": 11, "id_prefix": "S", "id_width": 2, "next_id": 3, "items": [` +
			`{"id": "S01", "title": "one", "status": "open", "has_slice": false}, ` +
			`{"id": "S02", "title": "two", "status": "done", "has_slice": false}]}`,
	})
	st, err := store.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	inline := st.Index.Items
	if err := st.SaveIndex(); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"S01", "S02"} {
		if _, err := os.Stat(filepath.Join(root, ".slicer", "items", id+".json")); err != nil {
			t.Fatalf("no file for %s after the first save: %v", id, err)
		}
	}
	migrated, err := store.ReadIndex(root)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(migrated.Items, inline) {
		t.Fatalf("items after the migration = %+v, want %+v", migrated.Items, inline)
	}
	first := readTree(t, filepath.Join(root, ".slicer"))
	st, err = store.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveIndex(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(readTree(t, filepath.Join(root, ".slicer")), first) {
		t.Fatal("a second save changed bytes under .slicer/")
	}
}

// readTree maps every file under dir to its text.
func readTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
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

func wantRefusal(t *testing.T, err error, message string) {
	t.Helper()
	var se *serr.SlicerError
	if !errors.As(err, &se) {
		t.Fatalf("error %v, want legacy_format %q", err, message)
	}
	if se.Code != "legacy_format" || se.Message != message {
		t.Errorf("error %s %q\nwant legacy_format %q", se.Code, se.Message, message)
	}
}

func TestMigrate_Unreproducible_Refused(t *testing.T) {
	row := "| [S1](S1.md) | one | S | a | x | — |\n"
	index := "# Pass 1\n\n" + legacy.TableHeader + "\n" + legacy.TableSep + "\n" + row
	good := "# S1 — one\n\n" + metaLine + "\n"
	header := "--- original\n+++ re-emitted\n@@ -1,4 +1,3 @@\n # S1 — one\n"
	for _, tc := range []struct{ name, text, hint, diff string }{
		{"doubled blank line", "# S1 — one\n\n\n" + metaLine + "\n", "", header + " \n-\n " + metaLine},
		{"trailing blank line", good + "\n", "; only trailing blank lines differ", header + " \n " + metaLine + "\n-"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := project(t, map[string]string{"docs/slices/README.md": index, "docs/slices/S1.md": tc.text})
			path := filepath.Join(root, "docs", "slices", "S1.md")
			want := path + ": does not round-trip; slicer would lose content" + tc.hint +
				" (see docs/migrate-format.md)\n" + tc.diff
			_, _, _, err := build(root)
			wantRefusal(t, err, want)

			var stdout, stderr bytes.Buffer
			code := cli.Run([]string{"migrate", "--root", root, "--json"}, &stdout, &stderr)
			var envelope struct {
				Error struct{ Code, Message string }
			}
			if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
				t.Fatalf("stdout %q: %v", stdout.String(), err)
			}
			if code != 2 || envelope.Error.Code != "legacy_format" || envelope.Error.Message != want {
				t.Errorf("migrate = %d, %s %q", code, envelope.Error.Code, envelope.Error.Message)
			}
			if _, err := os.Lstat(filepath.Join(root, ".slicer")); !os.IsNotExist(err) {
				t.Errorf(".slicer after a refusal: %v", err)
			}

			// The same tree with that one file reproducible migrates.
			if err := os.WriteFile(path, []byte(good), 0o666); err != nil {
				t.Fatal(err)
			}
			stdout.Reset()
			stderr.Reset()
			if code := cli.Run([]string{"migrate", "--root", root}, &stdout, &stderr); code != 0 {
				t.Fatalf("migrate of the good tree = %d, %q, %q", code, stdout.String(), stderr.String())
			}
			if _, err := os.Stat(filepath.Join(root, ".slicer", "slices", "S1.json")); err != nil {
				t.Error(err)
			}
		})
	}
}

// An index row that is not spelled as the emitter spells it is refused too.
func TestMigrate_UnreproducibleIndex_Refused(t *testing.T) {
	index := legacy.TableHeader + "\n" + legacy.TableSep + "\n|a|b|c|d|e|f|\n"
	root := project(t, map[string]string{"docs/slices/README.md": index})
	_, _, _, err := build(root)
	wantRefusal(t, err, filepath.Join(root, "docs", "slices", "README.md")+
		": does not round-trip; slicer would lose content (see docs/migrate-format.md)\n"+
		"--- original\n+++ re-emitted\n@@ -1,3 +1,3 @@\n "+legacy.TableHeader+"\n "+legacy.TableSep+
		"\n-|a|b|c|d|e|f|\n+| a | b | c | d | e | f |")
}

// The diff of a refusal stops after 20 lines.
func TestMigrate_Unreproducible_DiffIsCut(t *testing.T) {
	text := "# S1 — one\n\n" + metaLine + "\n\n## Why\n" + strings.Repeat("\nx\n\n## H\n\n\n", 8)
	root := project(t, map[string]string{"docs/slices/README.md": "", "docs/slices/S1.md": text})
	_, _, _, err := build(root)
	var se *serr.SlicerError
	if !errors.As(err, &se) {
		t.Fatal(err)
	}
	_, diff, _ := strings.Cut(se.Message, "\n")
	if got := len(strings.Split(diff, "\n")); got != 20 {
		t.Errorf("%d diff lines, want 20:\n%s", got, diff)
	}
}

func TestMigrate_Tree_Refusals(t *testing.T) {
	slice := "# S1 — one\n\n" + metaLine + "\n"
	row := legacy.TableHeader + "\n" + legacy.TableSep + "\n| [S1](S1.md) | one | S | a | x | — |\n"
	at := func(root, name string) string { return filepath.Join(root, "docs", "slices", filepath.FromSlash(name)) }
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  func(root string) string
	}{
		{"no index", map[string]string{"docs/slices/S1.md": slice}, func(root string) string {
			return at(root, "README.md") + ": no index found; expected README.md (see docs/migrate-format.md)"
		}},
		// Naming the index itself as the tree is an easy mistake.
		{"source is a file", map[string]string{"docs/slices": row}, func(root string) string {
			return at(root, "README.md") + ": no index found; expected README.md (see docs/migrate-format.md)"
		}},
		{"index not UTF-8", map[string]string{"docs/slices/README.md": "\xff"}, func(root string) string {
			return at(root, "README.md") + ": not valid UTF-8: 'utf-8' codec can't decode byte 0xff in position 0: invalid start byte"
		}},
		{"slice not UTF-8", map[string]string{"docs/slices/README.md": row, "docs/slices/done/S1.md": "a\xff"}, func(root string) string {
			return at(root, "done/S1.md") + ": not valid UTF-8: 'utf-8' codec can't decode byte 0xff in position 1: invalid start byte"
		}},
		{"duplicate id", map[string]string{"docs/slices/README.md": row, "docs/slices/S1.md": slice, "docs/slices/done/again.md": slice},
			func(root string) string { return at(root, "done/again.md") + ": duplicate slice id S1" }},
		{"files read in name order", map[string]string{"docs/slices/README.md": row, "docs/slices/b.md": "b\n", "docs/slices/a.md": "a"},
			func(root string) string { return at(root, "a.md") + ": no final newline" }},
		{"metadata line", map[string]string{"docs/slices/README.md": row, "docs/slices/S1.md": "# S1 — one\n\n**Findings:** x\n"},
			func(string) string { return "S1: cannot parse metadata line: '**Findings:** x'" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := project(t, tc.files)
			_, _, _, err := build(root)
			wantRefusal(t, err, tc.want(root))
		})
	}
}

// Files are read as Python reads text, so a CRLF tree migrates like an LF one.
func TestMigrate_CRLFTree_ReadAsText(t *testing.T) {
	root := project(t, map[string]string{
		"docs/slices/README.md": strings.ReplaceAll(legacy.TableHeader+"\n"+legacy.TableSep+"\n| [S1](S1.md) | one | S | a | x | — |\n", "\n", "\r\n"),
		"docs/slices/S1.md":     strings.ReplaceAll("# S1 — one\n\n"+metaLine+"\n", "\n", "\r\n"),
	})
	_, slices, report := mustBuild(t, root)
	if len(report.Problems) != 0 || len(slices) != 1 || slices[0].Title != "one" {
		t.Errorf("slices %+v, problems %q", slices, report.Problems)
	}
}

func TestMigrate_Fixture_Census(t *testing.T) {
	_, slices, report := mustBuild(t, fixture(t))
	want := &migrator.Report{
		Items: 14, Slices: 14, Passes: 4, Groups: 5, NextID: "S15",
		ByStatus: []ops.OutlineCount{{Key: "done", N: 8}, {Key: "open", N: 3}, {Key: "parked", N: 2}, {Key: "later", N: 1}},
		BySize:   []ops.OutlineCount{{Key: "M", N: 7}, {Key: "S", N: 3}, {Key: "L", N: 2}, {Key: "M [OWNER]", N: 2}},
		ByTree: []ops.OutlineCount{{Key: "atlas", N: 5}, {Key: "ledger", N: 4}, {Key: "beacon", N: 3},
			{Key: "kernel", N: 3}, {Key: "all four", N: 1}},
		OffSchemaSections: []ops.OutlineCount{{Key: "Code review (same slice)", N: 1}, {Key: "What landed", N: 1}},
		TitleDifferences:  13,
		DependsEdges:      1,
		RoundtripOK:       15,
	}
	if !reflect.DeepEqual(report, want) {
		t.Errorf("report %+v\nwant %+v", report, want)
	}
	if len(slices) != 14 || slices[0].ID != "S01" || slices[13].ID != "S14" {
		t.Errorf("%d slices", len(slices))
	}
}

func TestMigrate_Fixture_State(t *testing.T) {
	index, slices, _ := mustBuild(t, fixture(t))
	if index.NextID != 15 || index.IDPrefix != "S" || index.IDWidth != 2 || index.Version != model.SchemaVersion {
		t.Errorf("scheme %d %q %d %d", index.NextID, index.IDPrefix, index.IDWidth, index.Version)
	}

	preamble := osLinks("Current pass is **4**: [`20260420-pass4-architect-review.md`](../../20260420-pass4-architect-review.md)\n" +
		"(atlas, then ledger). Passes 1–3 below are history. Parked beacon capture stays parked.")
	if index.Preamble != preamble {
		t.Errorf("preamble %q", index.Preamble)
	}
	var keys []string
	for _, pass := range index.Passes {
		keys = append(keys, pass.Key)
	}
	if want := []string{"1", "2", "3", "4"}; !reflect.DeepEqual(keys, want) {
		t.Fatalf("pass keys %q", keys)
	}
	first := index.Passes[0]
	if first.Heading != "# Slice index — review pass 1 (2026-01-05)" ||
		!strings.HasPrefix(first.Intro, osLinks("Findings: [`20260105-architect-review.md`](../../20260105-architect-review.md).\n"+
			"Standing rules: [`../review-protocol.md`](../../docs/review-protocol.md).")) ||
		!strings.HasSuffix(first.Intro, "Confirm before you start. If it does not match, stop and ask.") ||
		first.Outro != "Pass 1 rows are all **done**.\n\n---" {
		t.Errorf("first pass %+v", first)
	}
	if last := index.Passes[3].Outro; last != osLinks("Not slices: goldens `[OWNER]`; lasso; host CI feed. "+
		"Toolbox design: [`../toolbox.md`](../../docs/toolbox.md).") {
		t.Errorf("last outro %q", last)
	}
	if !strings.HasPrefix(index.Epilogue, "## If you only get through three\n") ||
		!strings.HasSuffix(index.Epilogue, "decision — expect to split it and say so.") {
		t.Errorf("epilogue %q", index.Epilogue)
	}

	item := model.Item{
		ID: "S02", Title: "restore the build gate and build the hosts",
		ShortTitle: jsonio.String("Restore the build gate"), Status: "done", HasSlice: true, DependsOn: []string{"S01"},
		Size: jsonio.String("M"), Flags: []string{"OWNER"}, Trees: []string{"kernel", "atlas"},
		Findings: jsonio.String("`G3` · ROADMAP 2"), PassKey: "1", Group: "**Phase 0 — make verification possible**",
		Importance: 2, Urgency: 2,
	}
	if !reflect.DeepEqual(index.Items[1], item) {
		t.Errorf("S02 item %#v\nwant %#v", index.Items[1], item)
	}
	if s11 := index.Items[10]; !s11.TreesLiteral || !reflect.DeepEqual(s11.Trees, []string{"all four"}) ||
		s11.Status != "later" || s11.PassKey != "3" || s11.Group != "**Phase 3 — tests that can fail**" {
		t.Errorf("S11 item %+v", s11)
	}

	s02 := slices[1]
	if s02.ID != "S02" || s02.Title != "restore the build gate and build the hosts" ||
		s02.DependsNote == nil || *s02.DependsNote != "**Depends on:** S01 (the entry point the workflow calls)" ||
		s02.FindingsNote != "`G3` · ROADMAP 2" || s02.Size != "M" || !reflect.DeepEqual(s02.Flags, []string{"OWNER"}) ||
		s02.TreesNote != "kernel, atlas" || !s02.TreesPlural ||
		s02.Boundary != "**Not in this slice:** the sampling path." {
		t.Errorf("S02 slice %+v", s02)
	}
	if why := s02.Section("Why"); why == nil || !strings.Contains(why.Body, osLinks("[the pass-2 review](../../../20260209-architect-review.md)")) {
		t.Errorf("S02 Why %+v", why)
	}
	if implement := s02.Section("Implement"); implement == nil || implement.Body != "Build the hosts, then call S01's entry point." {
		t.Errorf("S02 Implement %+v", implement)
	}
	if s01 := slices[0]; s01.DependsNote != nil || s01.TreesPlural {
		t.Errorf("S01 slice %+v", s01)
	}
}

// Lead and note paragraphs have their links re-based like section bodies.
func TestMigrate_LeadAndNotes_LinksRebased(t *testing.T) {
	root := project(t, map[string]string{
		"docs/slices/README.md": legacy.TableHeader + "\n" + legacy.TableSep + "\n| [S1](S1.md) | one | S | a | x | — |\n",
		"docs/slices/S1.md":     "# S1 — one\n\n[lead](a.md)\n\n" + metaLine + "\n\n[note](b.md)\n",
	})
	_, slices, _ := mustBuild(t, root)
	if len(slices) != 1 {
		t.Fatalf("%d slices", len(slices))
	}
	if got, want := slices[0].Lead, []string{osLinks("[lead](../../../docs/slices/a.md)")}; !reflect.DeepEqual(got, want) {
		t.Errorf("lead %q", got)
	}
	if got, want := slices[0].Notes, []string{osLinks("[note](../../../docs/slices/b.md)")}; !reflect.DeepEqual(got, want) {
		t.Errorf("notes %q", got)
	}
}

func TestMigrate_Problems(t *testing.T) {
	slice := func(id, lead, depends string) string {
		return "# " + id + " — t\n\n" + lead + metaLine + depends + "\n"
	}
	row := func(id, status string) string {
		return "| [" + id + "](" + id + ".md) | t | S | a | x | " + status + " |\n"
	}
	root := project(t, map[string]string{
		"docs/slices/README.md": legacy.TableHeader + "\n" + legacy.TableSep + "\n" +
			row("../x", "—") + row("S1", "—") + row("S1", "—") + row("S2", "nope") + row("S3", "—") + row("S4", "done") + row("S5", "—"),
		"docs/slices/S1.md":      slice("S1", "**Parked** for now.\n\n**Status: done**\n\n**Status: nonsense**\n\n**Status: —**\n\n", "\n**Depends on:** S4 , S9, (why)"),
		"docs/slices/S2.md":      slice("S2", "", ""),
		"docs/slices/S4.md":      slice("S4", "", ""),
		"docs/slices/done/S5.md": slice("S5", "**Status: later**\n\n", ""),
		"docs/slices/S7.md":      slice("S7", "", ""),
		"docs/slices/S10.md":     slice("S10", "", ""),
	})
	_, _, report := mustBuild(t, root)
	noRow := func(id string) string {
		return id + ": slice file has no index row; expected an index row for " + id + " (see docs/migrate-format.md)"
	}
	want := []string{
		"'../x' is not a usable id: it would be written as a filename",
		"duplicate id S1 in the index",
		"unknown status 'nope'; known: ['done', 'later', 'parked', '—']",
		"S3: index row has no slice file",
		"S4: status 'done' disagrees with its location (open)",
		"S5: status 'open' disagrees with its location (done/)",
		"S1: depends on unknown id S9",
		noRow("S10"), noRow("S2"), noRow("S7"),
	}
	if !reflect.DeepEqual(report.Problems, want) {
		t.Errorf("problems %q\nwant %q", report.Problems, want)
	}
	warnings := []string{
		"S1: prose says 'parked' but the index says 'open'; index wins",
		"S1: prose says 'done' but the index says 'open'; index wins",
		"S5: prose says 'later' but the index says 'open'; index wins",
	}
	if !reflect.DeepEqual(report.Warnings, warnings) {
		t.Errorf("warnings %q\nwant %q", report.Warnings, warnings)
	}
}

func TestMigrate_NoTable_Reported(t *testing.T) {
	noTable := "no index table was found; expected a header '" + legacy.TableHeader + "' (see docs/migrate-format.md)"
	slice := "# S1 — one\n\n" + metaLine + "\n"
	noRow := "S1: slice file has no index row; expected an index row for S1 (see docs/migrate-format.md)"
	for _, index := range []string{
		"# Index\n\n| Slice | Status |\n|---|---|\n",
		legacy.TableHeader + "\n" + legacy.TableSep + "\n| a group | | | | | |\n",
	} {
		root := project(t, map[string]string{"docs/slices/README.md": index, "docs/slices/S1.md": slice})
		ix, _, report := mustBuild(t, root)
		if want := []string{noTable, noRow}; !reflect.DeepEqual(report.Problems, want) {
			t.Errorf("%q: problems %q", index, report.Problems)
		}
		if ix.NextID != 1 || report.NextID != "S01" {
			t.Errorf("next id %d %q", ix.NextID, report.NextID)
		}
	}
}

func TestMigrate_RowWithoutSlice_UsesItsCells(t *testing.T) {
	root := project(t, map[string]string{
		"docs/slices/README.md": legacy.TableHeader + "\n" + legacy.TableSep +
			"\n| [S3](S3.md) | short | `[HW]` | allied, , b | x | — |\n| [S4](S4.md) | t | | All of it | | — |\n",
	})
	ix, _, report := mustBuild(t, root)
	if len(ix.Items) != 2 {
		t.Fatalf("%d items", len(ix.Items))
	}
	three, four := ix.Items[0], ix.Items[1]
	if three.Title != "short" || three.HasSlice || !reflect.DeepEqual(three.Trees, []string{"allied", "b"}) || three.TreesLiteral ||
		!reflect.DeepEqual(three.Flags, []string{"HW"}) {
		t.Errorf("S3 %+v", three)
	}
	if !four.TreesLiteral || !reflect.DeepEqual(four.Trees, []string{"All of it"}) {
		t.Errorf("S4 %+v", four)
	}
	if len(report.BySize) != 0 {
		t.Errorf("an empty size is not tallied: %+v", report.BySize)
	}
}

func TestMigrate_Reconcile_IgnoresMarkup(t *testing.T) {
	row := legacy.TableHeader + "\n" + legacy.TableSep + "\n| [S1](S1.md) | %s | S | %s | %s | — |\n"
	slice := "# S1 — a **bold**  title\n\n**Findings:** `F1` · **Size: S** · **Tree:** `a`\n"
	for _, tc := range []struct {
		cells                 [3]string
		title, findings, tree int
	}{
		{[3]string{"a bold `title`", "a", "F1"}, 0, 0, 0},
		{[3]string{"a title", "a", "F1"}, 1, 0, 0},
		{[3]string{"a bold title", "b", "F1"}, 0, 0, 1},
		{[3]string{"a bold title", "a", "F2"}, 0, 1, 0},
	} {
		index := strings.Replace(row, "%s", tc.cells[0], 1)
		index = strings.Replace(index, "%s", tc.cells[1], 1)
		index = strings.Replace(index, "%s", tc.cells[2], 1)
		_, _, report := mustBuild(t, project(t, map[string]string{"docs/slices/README.md": index, "docs/slices/S1.md": slice}))
		if report.TitleDifferences != tc.title || report.FindingsDifferences != tc.findings || report.TreesDifferences != tc.tree {
			t.Errorf("%q: %d title, %d findings, %d trees", tc.cells, report.TitleDifferences, report.FindingsDifferences, report.TreesDifferences)
		}
	}
}

func TestMigrate_SplitProse(t *testing.T) {
	table := legacy.TableHeader + "\n" + legacy.TableSep + "\n| g | | | | | |\n"
	split := func(text string) (string, []model.PassInfo, string) {
		ix, err := legacy.ParseIndex(text, "README.md")
		if err != nil {
			t.Fatal(err)
		}
		return migrator.SplitProse(ix)
	}
	check := func(text, preamble string, passes []model.PassInfo, epilogue string) {
		t.Helper()
		gotPre, gotPasses, gotEpi := split(text)
		if gotPre != preamble || !reflect.DeepEqual(gotPasses, passes) || gotEpi != epilogue {
			t.Errorf("split(%q) = %q, %+v, %q", text, gotPre, gotPasses, gotEpi)
		}
	}
	check("\njust prose\n\n", "just prose", nil, "")
	check("", "", nil, "")
	check("pre\n\n# First (PASS 7b)\n\nintro\n\n"+table+"\nout one\n\n# Second\n"+table+"\nlast out\n\n## Tail\n\nx\n",
		"pre", []model.PassInfo{
			{Key: "7b", Heading: "# First (PASS 7b)", Intro: "intro", Outro: "out one"},
			{Key: "2", Heading: "# Second", Intro: "", Outro: "last out"},
		}, "## Tail\n\nx")
	check("only prose before\n"+table+"\n## not split\n", "only prose before",
		[]model.PassInfo{{Key: "1", Outro: ""}}, "## not split")
	check("# H\n"+table+"\nafter\n# not a pass\n", "",
		[]model.PassInfo{{Key: "1", Heading: "# H", Outro: "after\n# not a pass"}}, "")
}

func TestMigrate_RewriteLinks(t *testing.T) {
	root := project(t, nil)
	from := filepath.Join(root, "docs", "slices")
	to := filepath.Join(root, ".slicer", "render", "slices")
	for _, tc := range []struct{ in, want string }{
		{"[a](../../20260420-architect-review.md)", "[a](../../../20260420-architect-review.md)"},
		{"[a](../toolbox.md)", "[a](../../../docs/toolbox.md)"},
		{"[a](S02.md#part) [b](x/y.md \"T\")", "[a](../../../docs/slices/S02.md#part) [b](../../../docs/slices/x/y.md \"T\")"},
		{"[a](http://x/y) [b](https://x) [c](#here) [d](/abs)", "[a](http://x/y) [b](https://x) [c](#here) [d](/abs)"},
		{"[a](httpd.conf)", "[a](../../../docs/slices/httpd.conf)"},
		{"[a](two words) [b]()", "[a](two words) [b]()"},
		{"`[a](x.md)` [b](y.md)", "`[a](x.md)` [b](../../../docs/slices/y.md)"},
		{"``a ` [a](x.md)`` b", "``a ` [a](x.md)`` b"},
		{"``a [a](x.md)`` b", "``a [a](x.md)`` b"},
		{"``[a](x.md)` b", "``[a](../../../docs/slices/x.md)` b"},
		{"`open\n[a](x.md)\nclose` [b](y.md)", "`open\n[a](x.md)\nclose` [b](../../../docs/slices/y.md)"},
		{"```\n[a](x.md)\n```\n[b](y.md)", "```\n[a](x.md)\n```\n[b](../../../docs/slices/y.md)"},
		{"~~~sh\n[a](x.md)\n~~~ end\n[b](y.md)", "~~~sh\n[a](x.md)\n~~~ end\n[b](../../../docs/slices/y.md)"},
		{"~~~\n[a](x.md)\n", "~~~\n[a](../../../docs/slices/x.md)\n"},
		{"[`code`](y.md)", "[`code`](../../../docs/slices/y.md)"},
		{"lone ` tick [b](y.md)", "lone ` tick [b](../../../docs/slices/y.md)"},
		{"](#a](y.md)", "](#a](../../../docs/slices/y.md)"},
		{"](a`.md)` x", "](a`.md)` x"},
		{"](/a](y.md)", "](/a](../../../docs/slices/y.md)"},
	} {
		if want := osLinks(tc.want); migrator.RewriteLinks(tc.in, from, to) != want {
			t.Errorf("RewriteLinks(%q) = %q, want %q", tc.in, migrator.RewriteLinks(tc.in, from, to), want)
		}
	}
	if got := migrator.RewriteLinks("[a](./x/../y.md)", from, from); got != "[a](./x/../y.md)" {
		t.Errorf("same directory: %q", got)
	}
}

// A symlinked directory is followed before a ".." after it, as Path.resolve.
func TestMigrate_RewriteLinks_FollowsSymlinks(t *testing.T) {
	root := project(t, map[string]string{"real/deep/x.md": ""})
	from := filepath.Join(root, "docs")
	if err := os.MkdirAll(from, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "real", "deep"), filepath.Join(from, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	got := migrator.RewriteLinks("[a](link/../y.md)", from, filepath.Join(root, "out"))
	if want := "[a](../real/y.md)"; got != filepath.FromSlash(want) && got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// osLinks turns the relative link targets in text into what Python's
// os.path.relpath gives on this platform: the platform separator.
func osLinks(text string) string {
	return regexp.MustCompile(`\]\((\.\.[^)\s"]*)`).ReplaceAllStringFunc(text, func(m string) string {
		return "](" + filepath.FromSlash(m[2:])
	})
}
