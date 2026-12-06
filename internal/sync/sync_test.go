package sync_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
	"github.com/squalor-xyz/slicer-go/internal/sync"
)

func item(id, title, status string) model.Item {
	return model.Item{ID: id, Title: title, Status: status, Importance: 2, Urgency: 2}
}

// project writes config (the config.json text) and an index holding items
// under a fresh root and returns the root.
func project(t *testing.T, config string, items ...model.Item) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, store.DirName)
	if err := os.MkdirAll(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, store.ConfigName), config)
	ix := &model.Index{Version: model.SchemaVersion, IDPrefix: "S", IDWidth: 2, NextID: 10,
		Items: items, Catalog: model.Catalog{NextID: 1, IDPrefix: "C", IDWidth: 2}}
	if err := jsonio.WriteJSON(filepath.Join(dir, store.IndexName), ix.ToDict()); err != nil {
		t.Fatal(err)
	}
	return root
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func load(t *testing.T, root string) *store.State {
	t.Helper()
	st, err := store.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// syncTo runs Sync over one target, PLAN.md matching ^Next: .*$ with
// template, whose file starts as "Next: old\n", and returns the file after.
func syncTo(t *testing.T, config, template string, items ...model.Item) string {
	t.Helper()
	root := project(t, `{`+config+`"sync": {"targets": [{"name": "plan", "path": "PLAN.md", "match": "^Next: .*$", "template": "`+template+`"}]}}`, items...)
	writeFile(t, filepath.Join(root, "PLAN.md"), "# Plan\n\nNext: old\n")
	if _, err := sync.Sync(load(t, root)); err != nil {
		t.Fatal(err)
	}
	return readFile(t, filepath.Join(root, "PLAN.md"))
}

// TestSyncNextItem_TableOrder_NotRanked: the sync next pointer names the
// first open, non-excluded row in table order, even when that row is blocked
// by a dependency and ranked below a later row (Python
// test_Next_BlockedFirstOpenItem_IsStillNamedBySync).
func TestSyncNextItem_TableOrder_NotRanked(t *testing.T) {
	blocked := item("S01", "Blocked low", "open")
	blocked.Importance, blocked.Urgency, blocked.DependsOn = 1, 1, []string{"S02"}
	ranked := item("S02", "Ranked high", "open")
	ranked.Importance, ranked.Urgency = 3, 3
	got := syncTo(t, "", "Next: {{next}}", blocked, ranked)
	if want := "# Plan\n\nNext: **S01** Blocked low\n"; got != want {
		t.Errorf("PLAN.md = %q, want %q", got, want)
	}
}

// The next pointer skips rows that are not open or carry an exclude flag; a
// hold flag does not exclude. The title is the short title when set.
func TestSyncNext_SkipsExcludedAndNotOpen(t *testing.T) {
	excluded := item("S01", "Excluded", "open")
	excluded.Flags = []string{"skip"}
	held := item("S03", "Held", "open")
	held.Flags, held.ShortTitle = []string{"needs-owner"}, jsonio.String("Short")
	got := syncTo(t, `"exclude_flags": ["skip"], `, "Next: {{next}}",
		excluded, item("S02", "Started", "started"), held, item("S04", "Later", "open"))
	if want := "# Plan\n\nNext: **S03** Short\n"; got != want {
		t.Errorf("PLAN.md = %q, want %q", got, want)
	}
}

// With no open row, next is pointers.next_empty as written: it is not
// expanded, and next_format is not checked.
func TestSyncNext_Empty_UsesNextEmpty(t *testing.T) {
	got := syncTo(t, `"pointers": {"next_format": "{{nope}}", "next_empty": "{{none}} left"}, `, "Next: {{next}}",
		item("S01", "Done", "done"))
	if want := "# Plan\n\nNext: {{none}} left\n"; got != want {
		t.Errorf("PLAN.md = %q, want %q", got, want)
	}
}

// pointers.next_format takes {{id}} and {{title}}; the expanded value is not
// expanded again in the target template.
func TestSyncNext_Format(t *testing.T) {
	got := syncTo(t, `"pointers": {"next_format": "<{{id}}> {{title}}"}, `, "Next: {{next}} {{later}}",
		item("S01", "Uses {{later}}", "open"))
	if want := "# Plan\n\nNext: <S01> Uses {{later}} \n"; got != want {
		t.Errorf("PLAN.md = %q, want %q", got, want)
	}
}

// The default later groups: open rows after the first, then parked, then
// later, each in table order, excluded rows dropped and empty groups left out.
func TestSyncLater_DefaultGroups(t *testing.T) {
	excluded := item("S05", "Excluded parked", "parked")
	excluded.Flags = []string{"skip"}
	excludedOpen := item("S00", "Excluded open", "open")
	excludedOpen.Flags = []string{"skip"}
	got := syncTo(t, `"exclude_flags": ["skip"], `, "Next: {{later}}",
		excludedOpen, item("S01", "First", "open"), item("S02", "P", "parked"), item("S03", "Second", "open"),
		excluded, item("S06", "Third", "open"), item("S07", "P2", "parked"), item("S08", "Done", "done"))
	if want := "# Plan\n\nNext: S03/S06; parked S02/S07\n"; got != want {
		t.Errorf("PLAN.md = %q, want %q", got, want)
	}
}

// Custom later groups: each group's own prefix and skip_first, the
// configured separators, and a suffix joined as one more part.
func TestSyncLater_CustomGroupsAndSuffix(t *testing.T) {
	later := `"pointers": {"later": {"group_sep": " ; ", "item_sep": ",", "groups": [` +
		`{"status": "open", "skip_first": true, "prefix": "o:"}, {"status": "later", "skip_first": true, "prefix": "l:"}, ` +
		`{"status": "started", "skip_first": false, "prefix": "s:"}], "suffix": " END"}}, `
	got := syncTo(t, later, "Next: [{{later}}]", item("S01", "Started", "started"), item("S02", "Open", "open"),
		item("S03", "L1", "later"), item("S04", "Open2", "open"), item("S05", "L2", "later"))
	if want := "# Plan\n\nNext: [o:S04 ; l:S05 ; s:S01 ;  END]\n"; got != want {
		t.Errorf("PLAN.md = %q, want %q", got, want)
	}
}

// Missing later keys take defaults ("; ", "/", no skip, no prefix, no
// suffix); a group without a status matches no row; with every group empty
// a suffix stands alone.
func TestSyncLater_Defaults(t *testing.T) {
	items := []model.Item{item("S01", "A", "open"), item("S02", "B", "open"), item("S03", "C", "started")}
	got := syncTo(t, `"pointers": {"later": {"groups": [{"status": "open"}, {"prefix": "x"}, {"status": "started"}]}}, `,
		"Next: [{{later}}]", items...)
	if want := "# Plan\n\nNext: [S01/S02; S03]\n"; got != want {
		t.Errorf("PLAN.md = %q, want %q", got, want)
	}
	got = syncTo(t, `"pointers": {"later": {"suffix": "END"}}, `, "Next: [{{later}}]", items...)
	if want := "# Plan\n\nNext: [END]\n"; got != want {
		t.Errorf("PLAN.md with only a suffix = %q, want %q", got, want)
	}
}

// A later value of the wrong shape is code config, where Python fails with
// an AttributeError.
func TestSyncLater_Malformed_Config(t *testing.T) {
	root := project(t, `{"pointers": {"later": ["x"]}, "sync": {"targets": [{"name": "a", "path": "A.md", "match": "^L", "template": "{{later}}"}]}}`)
	writeFile(t, filepath.Join(root, "A.md"), "L\n")
	_, err := sync.Check(load(t, root))
	wantCode(t, err, "config", "pointers.later must be an object")
}

// Sync replaces each match, not the whole line, with the expanded template
// taken literally (no backslash escapes), and adds no newline.
func TestSync_ReplacesEachMatchLiterally(t *testing.T) {
	root := project(t, `{"sync": {"targets": [{"name": "a", "path": "A.md", "match": "(N)ext", "count": 2, "template": "R\\t\\1 {{next}}"}]}}`)
	writeFile(t, filepath.Join(root, "A.md"), "Next here\n  Next there")
	plans, err := sync.Sync(load(t, root))
	if err != nil {
		t.Fatal(err)
	}
	if want := "R\\t\\1 nothing unmarked here\n  R\\t\\1 nothing unmarked there"; readFile(t, filepath.Join(root, "A.md")) != want {
		t.Errorf("A.md = %q, want %q", readFile(t, filepath.Join(root, "A.md")), want)
	}
	if len(plans) != 1 || plans[0] != (sync.Plan{Target: "a", Path: "A.md", Stale: true, Detail: "line is stale"}) {
		t.Errorf("plans = %+v", plans)
	}
}

// Check plans every target against the files on disk and writes nothing; a
// current target is not stale and has no detail.
func TestSyncCheck_ReadsDriftWithoutWriting(t *testing.T) {
	root := project(t, `{"sync": {"targets": [`+
		`{"name": "a", "path": "A.md", "match": "^Next: .*$", "template": "Next: {{next}}"}, `+
		`{"name": "b", "path": "docs/B.md", "match": "^Next: .*$", "template": "Next: {{next}}"}]}}`,
		item("S01", "One", "open"))
	writeFile(t, filepath.Join(root, "A.md"), "Next: old\n")
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o777); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "docs", "B.md"), "Next: **S01** One\n")
	plans, err := sync.Check(load(t, root))
	if err != nil {
		t.Fatal(err)
	}
	want := []sync.Plan{
		{Target: "a", Path: "A.md", Stale: true, Detail: "line is stale"},
		{Target: "b", Path: "docs/B.md", Stale: false, Detail: ""},
	}
	if len(plans) != 2 || plans[0] != want[0] || plans[1] != want[1] {
		t.Errorf("plans = %+v, want %+v", plans, want)
	}
	if got := readFile(t, filepath.Join(root, "A.md")); got != "Next: old\n" {
		t.Errorf("check wrote A.md: %q", got)
	}
}

// A target whose file does not exist is stale with "file not found" in both
// modes; Sync does not create the file, and goes on to the next target.
func TestSync_MissingFile(t *testing.T) {
	root := project(t, `{"sync": {"targets": [`+
		`{"name": "m", "path": "MISSING.md", "match": "x", "template": "{{nope}}"}, `+
		`{"name": "a", "path": "A.md", "match": "^Next: .*$", "template": "Next: {{next}}"}]}}`)
	writeFile(t, filepath.Join(root, "A.md"), "Next: old\n")
	missing := sync.Plan{Target: "m", Path: "MISSING.md", Stale: true, Detail: "file not found"}
	plans, err := sync.Check(load(t, root))
	if err != nil || len(plans) != 2 || plans[0] != missing {
		t.Fatalf("check = %+v, %v", plans, err)
	}
	plans, err = sync.Sync(load(t, root))
	if err != nil || len(plans) != 2 || plans[0] != missing || !plans[1].Stale {
		t.Fatalf("sync = %+v, %v", plans, err)
	}
	if _, err := os.Stat(filepath.Join(root, "MISSING.md")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("sync created MISSING.md: %v", err)
	}
	if got := readFile(t, filepath.Join(root, "A.md")); got != "Next: nothing unmarked\n" {
		t.Errorf("A.md = %q", got)
	}
}

// A match count other than the target's count is code config, checked
// before the template is expanded, and counts matches, not lines.
func TestSync_CountMismatch_Config(t *testing.T) {
	root := project(t, `{"sync": {"targets": [{"name": "m", "path": "A.md", "match": "e", "template": "{{nope}}"}]}}`)
	writeFile(t, filepath.Join(root, "A.md"), "Next: none\n")
	_, err := sync.Check(load(t, root))
	wantCode(t, err, "config", "sync target 'm': pattern 'e' matched 2 lines in A.md, expected 1")
	_, err = sync.Sync(load(t, root))
	wantCode(t, err, "config", "sync target 'm': pattern 'e' matched 2 lines in A.md, expected 1")
}

// An unknown placeholder in the target template is code render.
func TestSync_TemplateError_Render(t *testing.T) {
	root := project(t, `{"sync": {"targets": [{"name": "m", "path": "A.md", "match": "^N", "template": "{{nope}}"}]}}`)
	writeFile(t, filepath.Join(root, "A.md"), "N\n")
	_, err := sync.Check(load(t, root))
	wantCode(t, err, "render", "template uses {{nope}}, which is not a known placeholder")
}

// Both pointers are worked out for every target whose file is read, so a
// bad next_format fails a target that uses only {{later}}.
func TestSync_NextFormatCheckedForEveryTarget(t *testing.T) {
	root := project(t, `{"pointers": {"next_format": "{{zz}}"}, "sync": {"targets": [{"name": "m", "path": "A.md", "match": "^N", "template": "N{{later}}"}]}}`,
		item("S01", "One", "open"))
	writeFile(t, filepath.Join(root, "A.md"), "N\n")
	_, err := sync.Check(load(t, root))
	wantCode(t, err, "render", "template uses {{zz}}, which is not a known placeholder")
}

// Sync plans and writes each target in turn: a later target reads what an
// earlier one wrote to the same file, and a failing target leaves the
// earlier targets' writes in place.
func TestSync_TargetsRunInOrder(t *testing.T) {
	root := project(t, `{"sync": {"targets": [`+
		`{"name": "a", "path": "A.md", "match": "^R.*$", "count": 2, "template": "R {{next}}"}, `+
		`{"name": "b", "path": "A.md", "match": "^R n.*$", "count": 2, "template": "R2 {{next}}"}, `+
		`{"name": "c", "path": "A.md", "match": "^Z", "template": "Z"}]}}`)
	writeFile(t, filepath.Join(root, "A.md"), "R one\nR nothing unmarked\n")
	// Against the file on disk b matches once, so check fails there.
	_, err := sync.Check(load(t, root))
	wantCode(t, err, "config", "sync target 'b': pattern '^R n.*$' matched 1 lines in A.md, expected 2")
	_, err = sync.Sync(load(t, root))
	wantCode(t, err, "config", "sync target 'c': pattern '^Z' matched 0 lines in A.md, expected 1")
	if got := readFile(t, filepath.Join(root, "A.md")); got != "R2 nothing unmarked\nR2 nothing unmarked\n" {
		t.Errorf("A.md = %q", got)
	}
}

// A current target is left alone: Sync does not rewrite it.
func TestSync_CurrentTarget_NotWritten(t *testing.T) {
	root := project(t, `{"sync": {"targets": [{"name": "a", "path": "A.md", "match": "^Next: .*$", "template": "Next: {{next}}"}]}}`)
	path := filepath.Join(root, "A.md")
	writeFile(t, path, "Next: nothing unmarked\n")
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	plans, err := sync.Sync(load(t, root))
	if err != nil || len(plans) != 1 || plans[0].Stale {
		t.Fatalf("sync = %+v, %v", plans, err)
	}
}

// The template also takes {{count}} (every row), {{open}} and {{done}} (rows
// with open_status and done_status, exclude flags or not).
func TestSync_CountOpenDonePlaceholders(t *testing.T) {
	excluded := item("S03", "Excluded", "open")
	excluded.Flags = []string{"skip"}
	got := syncTo(t, `"exclude_flags": ["skip"], `, "Next: {{count}} items, {{open}} open, {{done}} done",
		item("S01", "One", "open"), item("S02", "Two", "done"), excluded, item("S04", "Four", "parked"))
	if want := "# Plan\n\nNext: 4 items, 2 open, 1 done\n"; got != want {
		t.Errorf("PLAN.md = %q, want %q", got, want)
	}
}

// Files are read with Python's universal newlines: CRLF and a lone CR count
// as LF, so a current CRLF file is not stale, and a stale one is written with
// LF only.
func TestSync_CRLF_NormalizedLikePython(t *testing.T) {
	root := project(t, `{"sync": {"targets": [`+
		`{"name": "a", "path": "A.md", "match": "^Next: .*$", "template": "Next: {{next}}"}, `+
		`{"name": "b", "path": "B.md", "match": "^Next: .*$", "template": "Next: {{next}}"}]}}`,
		item("S01", "One", "open"))
	writeFile(t, filepath.Join(root, "A.md"), "# Plan\r\n\r\nNext: **S01** One\r\n")
	writeFile(t, filepath.Join(root, "B.md"), "# Plan\r\rNext: old\r\nEnd\r\n")
	want := []sync.Plan{
		{Target: "a", Path: "A.md"},
		{Target: "b", Path: "B.md", Stale: true, Detail: "line is stale"},
	}
	plans, err := sync.Check(load(t, root))
	if err != nil || len(plans) != 2 || plans[0] != want[0] || plans[1] != want[1] {
		t.Fatalf("check = %+v, %v; want %+v", plans, err, want)
	}
	if _, err := sync.Sync(load(t, root)); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(root, "A.md")); got != "# Plan\r\n\r\nNext: **S01** One\r\n" {
		t.Errorf("sync rewrote the current CRLF file: %q", got)
	}
	if got := readFile(t, filepath.Join(root, "B.md")); got != "# Plan\n\nNext: **S01** One\nEnd\n" {
		t.Errorf("B.md = %q, want LF only", got)
	}
}

// A target path that is not a regular file, such as a directory, is stale
// with "file not found", as Python's is_file check makes it.
func TestSync_DirectoryTarget_FileNotFound(t *testing.T) {
	root := project(t, `{"sync": {"targets": [{"name": "d", "path": "DIR", "match": "x", "template": "x"}]}}`)
	if err := os.MkdirAll(filepath.Join(root, "DIR"), 0o777); err != nil {
		t.Fatal(err)
	}
	want := sync.Plan{Target: "d", Path: "DIR", Stale: true, Detail: "file not found"}
	for name, run := range map[string]func(*store.State) ([]sync.Plan, error){"check": sync.Check, "sync": sync.Sync} {
		plans, err := run(load(t, root))
		if err != nil || len(plans) != 1 || plans[0] != want {
			t.Errorf("%s = %+v, %v; want %+v", name, plans, err, want)
		}
	}
}

// A sync target whose parent path is a regular file (ENOTDIR) is reported
// the same way as a missing file, not as code io.
func TestSync_TargetUnderFile_NotFound(t *testing.T) {
	root := project(t, `{"sync": {"targets": [{"name": "t", "path": "F/A.md", "match": "x", "template": "x"}]}}`)
	writeFile(t, filepath.Join(root, "F"), "x")
	want := sync.Plan{Target: "t", Path: "F/A.md", Stale: true, Detail: "file not found"}
	for name, run := range map[string]func(*store.State) ([]sync.Plan, error){"check": sync.Check, "sync": sync.Sync} {
		plans, err := run(load(t, root))
		if err != nil || len(plans) != 1 || plans[0] != want {
			t.Errorf("%s = %+v, %v; want %+v", name, plans, err, want)
		}
	}
}

// Plan.ToDict is {target, path, stale, detail}.
func TestPlan_ToDict(t *testing.T) {
	b, err := jsonio.EncodeCompact(sync.Plan{Target: "a", Path: "A.md", Stale: true, Detail: "line is stale"}.ToDict())
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"target":"a","path":"A.md","stale":true,"detail":"line is stale"}` + "\n"; string(b) != want {
		t.Errorf("ToDict = %s, want %s", b, want)
	}
}

func wantCode(t *testing.T, err error, code, message string) {
	t.Helper()
	var se *serr.SlicerError
	if !errors.As(err, &se) || se.Code != code || se.Message != message {
		t.Fatalf("error = %v; want code %s, %q", err, code, message)
	}
}
