package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// sliceProject is trackProject in a temp directory with its symlinks
// resolved, so printed paths match the root.
func sliceProject(t *testing.T) string {
	t.Helper()
	root := filepath.Join(realTemp(t), "p")
	items := []model.Item{
		{ID: "S01", Title: "One", ShortTitle: jsonio.String("One"), Status: "open", Importance: 2, Urgency: 2},
		{ID: "S02", Title: "Two", ShortTitle: jsonio.String("Two"), Status: "open", Importance: 2, Urgency: 2},
		{ID: "S03", Title: "Three", ShortTitle: jsonio.String("Three"), Status: "open", Importance: 2, Urgency: 2},
	}
	writeProject(t, root, items...)
	for _, name := range render.TemplateNames {
		writeFile(t, filepath.Join(root, store.DirName, store.TemplatesDirName, name), render.Default(name))
	}
	return root
}

// mustRun runs a command that must succeed and returns its stdout.
func mustRun(t *testing.T, args ...string) string {
	t.Helper()
	code, out, errOut := run(t, args...)
	if code != 0 {
		t.Fatalf("%v = %d, %q, %q", args, code, out, errOut)
	}
	return out
}

// runStdin runs a command with stdin.
func runStdin(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	d := &Dispatcher{Root: Root(), Handlers: handlers, Stdin: strings.NewReader(stdin)}
	code := d.Run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// errorCode is the code of a --json error envelope, or "".
func errorCode(t *testing.T, out string) string {
	t.Helper()
	var envelope struct {
		Error struct{ Code, Message string }
	}
	if json.Unmarshal([]byte(out), &envelope) != nil {
		return ""
	}
	return envelope.Error.Code
}

func readSlice(t *testing.T, root, id string) *model.Slice {
	t.Helper()
	st, err := store.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	sl, ok, err := st.Slices.Get(id)
	if err != nil || !ok {
		t.Fatalf("slice %s: ok %v, err %v", id, ok, err)
	}
	return sl
}

func readItem(t *testing.T, root, id string) *model.Item {
	t.Helper()
	st, err := store.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return st.Index.Get(id)
}

// TestPromote_SeedsAndRefuses: promote seeds the configured sections, prints
// the slice path and records promote; a second promote is refused with code
// state unless --force, and an unknown id is no_such_item.
func TestPromote_SeedsAndRefuses(t *testing.T) {
	root := sliceProject(t)
	out := mustRun(t, "promote", "S01", "--root", root)
	if want := "promoted S01 -> " + filepath.Join(root, store.DirName, store.SlicesDirName, "S01.json") + "\n"; out != want {
		t.Errorf("promote = %q; want %q", out, want)
	}
	sl := readSlice(t, root, "S01")
	var headings []string
	for _, s := range sl.Sections {
		headings = append(headings, s.Heading)
	}
	if strings.Join(headings, ",") != "Why,Files,Failing tests,Implement,Check,Git" || sl.Boundary != "**Not in this slice:**" {
		t.Errorf("seeded sections %q, boundary %q", headings, sl.Boundary)
	}
	if !readItem(t, root, "S01").HasSlice {
		t.Error("has_slice not set")
	}
	if !strings.Contains(history(t, root), `"item": "S01", "action": "promote"`) {
		t.Errorf("no promote history line:\n%s", history(t, root))
	}
	code, _, errOut := run(t, "promote", "S01", "--root", root)
	if code != 2 || errOut != "slicer: S01 already has a slice; pass --force to overwrite it\n" {
		t.Errorf("second promote = %d, %q", code, errOut)
	}
	mustRun(t, "edit", "S01", "--section", "Why", "--text", "kept?", "--root", root)
	mustRun(t, "promote", "S01", "--force", "--boundary", "", "--root", root)
	if sl := readSlice(t, root, "S01"); sl.Section("Why").Body != "" || sl.Boundary != "" {
		t.Errorf("--force --boundary '': Why %q, boundary %q; want both empty", sl.Section("Why").Body, sl.Boundary)
	}
	if _, out, _ := run(t, "promote", "S99", "--json", "--root", root); errorCode(t, out) != "no_such_item" {
		t.Errorf("promote S99 = %s", out)
	}
}

// TestPromote_OutlineSource: a one-item outline from --file or --stdin
// fills the sections in config order and the lead, lifting the boundary
// from the lead; --boundary overrides it. A source with leading prose, two
// items, an item field or no sections is refused and writes nothing.
func TestPromote_OutlineSource(t *testing.T) {
	root := sliceProject(t)
	source := "## Ignored title\n\n**Not in this slice:** other work.\n\nThe lead.\n\n### Check\n`go test` passes\n\n### Extra\nMore.\n"
	draft := filepath.Join(root, "draft.md")
	writeFile(t, draft, source)
	mustRun(t, "promote", "S01", "--file", draft, "--root", root)
	sl := readSlice(t, root, "S01")
	if sl.Title != "One" || strings.Join(sl.Lead, "|") != "The lead." || sl.Boundary != "**Not in this slice:** other work." {
		t.Errorf("title %q lead %q boundary %q", sl.Title, sl.Lead, sl.Boundary)
	}
	if len(sl.Sections) != 7 || sl.Sections[4].Heading != "Check" || sl.Sections[4].Body != "`go test` passes" ||
		sl.Sections[6].Heading != "Extra" || sl.Sections[6].Body != "More." {
		t.Errorf("sections %+v", sl.Sections)
	}
	if code, _, errOut := runStdin(t, source, "promote", "S02", "--stdin", "--boundary", "Scope.", "--root", root); code != 0 {
		t.Fatalf("promote --stdin = %d, %q", code, errOut)
	}
	if sl := readSlice(t, root, "S02"); sl.Boundary != "Scope." || strings.Join(sl.Lead, "|") != "The lead." {
		t.Errorf("--stdin --boundary: boundary %q lead %q", sl.Boundary, sl.Lead)
	}

	index := readFile(t, filepath.Join(root, store.DirName, store.IndexName))
	for _, c := range []struct{ source, code, message string }{
		{"Preamble.\n\n## A\n\n### Why\nw\n", "bad_promote_source",
			"<stdin>: leading prose is the roadmap preamble, not part of one slice; set it with `slicer prose edit preamble`"},
		{"## A\n\n### Why\nw\n\n## B\n\n### Why\nw\n", "bad_promote_source",
			"<stdin>: a promote source is one item, but found 2; an item is a '## ' heading and its sections are '### '"},
		{"## A\nsize: M\n\n### Why\nw\n", "field_in_promote_source",
			"<stdin>: a promote source cannot set 'size'; the item already owns its fields -- set it with `set --size`"},
		{"## A\nkey: k\n\n### Why\nw\n", "field_in_promote_source",
			"<stdin>: a promote source cannot set 'key'; the item already owns its fields -- its key is fixed once filed"},
		{"## A\n", "bad_promote_source",
			"<stdin>: the source has no sections; write them as '### ' headings, or omit --file/--stdin to seed empty ones"},
		{"## A\n\n**Not in this slice:** a.\n\n### Why\nw\n\n**Not in this slice:** b.\n", "bad_promote_source",
			"S03: boundary paragraph in the lead and in section 'Why'"},
	} {
		code, out, _ := runStdin(t, c.source, "promote", "S03", "--stdin", "--json", "--root", root)
		var envelope struct {
			Error struct{ Code, Message string }
		}
		json.Unmarshal([]byte(out), &envelope)
		if code != 2 || envelope.Error.Code != c.code || envelope.Error.Message != c.message {
			t.Errorf("source %q = %d, %s; want %s %q", c.source, code, out, c.code, c.message)
		}
	}
	if readFile(t, filepath.Join(root, store.DirName, store.IndexName)) != index {
		t.Error("a refused promote changed index.json")
	}
}

// TestEdit_SectionsLeadAndBoundary: edit replaces or appends to a section,
// adds a heading the slice lacks, splits a lead on blank lines and replaces
// the boundary; each prints what it updated and records one edit line.
func TestEdit_SectionsLeadAndBoundary(t *testing.T) {
	root := sliceProject(t)
	mustRun(t, "promote", "S01", "--root", root)
	if out := mustRun(t, "edit", "S01", "--section", "Why", "--text", "first\n", "--root", root); out !=
		"updated S01 / Why\n" {
		t.Errorf("edit = %q", out)
	}
	mustRun(t, "edit", "S01", "--section", "Why", "--append", "--text", "\n\nsecond", "--root", root)
	mustRun(t, "edit", "S01", "--section", "Why", "--append", "--text", "\n", "--root", root)
	mustRun(t, "edit", "S01", "--section", "New", "--append", "--text", "fresh", "--root", root)
	out := mustRun(t, "edit", "S01", "--lead", "--text", "one\n\n\ntwo\nlines\n", "--json", "--root", root)
	if out != "{\n  \"id\": \"S01\",\n  \"lead\": [\n    \"one\",\n    \"two\\nlines\"\n  ]\n}\n" {
		t.Errorf("edit --lead --json = %q", out)
	}
	if out := mustRun(t, "edit", "S01", "--boundary", "--text", "Scope.", "--root", root); out != "updated S01 / boundary\n" {
		t.Errorf("edit --boundary = %q", out)
	}
	sl := readSlice(t, root, "S01")
	if sl.Section("Why").Body != "first\n\nsecond" || sl.Section("New").Body != "fresh" ||
		sl.Sections[len(sl.Sections)-1].Heading != "New" || strings.Join(sl.Lead, "|") != "one|two\nlines" || sl.Boundary != "Scope." {
		t.Errorf("slice after edits: Why %q New %q lead %q boundary %q", sl.Section("Why").Body, sl.Section("New").Body,
			sl.Lead, sl.Boundary)
	}
	// The empty append changed nothing and recorded nothing.
	if got := strings.Count(history(t, root), `"action": "edit"`); got != 5 {
		t.Errorf("%d edit lines; want 5:\n%s", got, history(t, root))
	}
	for _, note := range []string{"Why", "New", "lead", "boundary"} {
		if !strings.Contains(history(t, root), `"action": "edit", "from": "", "to": "", "note": "`+note+`"`) {
			t.Errorf("no edit line for %s", note)
		}
	}
	if out := mustRun(t, "edit", "S01", "--lead", "--text", "", "--render", "--root", root); out !=
		"updated S01 / lead\nrendered 3 file(s)\n" {
		t.Errorf("edit --lead '' --render = %q", out)
	}
	if sl := readSlice(t, root, "S01"); len(sl.Lead) != 0 {
		t.Errorf("empty --lead left %q", sl.Lead)
	}
}

// TestEdit_Refusals: edit's usage checks, an unknown item and an item with
// no slice are refused before any body is read, and write nothing.
func TestEdit_Refusals(t *testing.T) {
	root := sliceProject(t)
	mustRun(t, "promote", "S01", "--root", root)
	// An editor that fails would make a refusal editor_aborted instead.
	t.Setenv("EDITOR", "slicer-test-no-such-editor")
	index := readFile(t, filepath.Join(root, store.DirName, store.IndexName))
	sl := readFile(t, filepath.Join(root, store.DirName, store.SlicesDirName, "S01.json"))
	for _, c := range []struct {
		args          []string
		code, message string
	}{
		{[]string{"S01"}, "usage", "choose exactly one of --section, --boundary, or --lead"},
		{[]string{"S01", "--boundary", "--section", "Why"}, "usage", "choose exactly one of --section, --boundary, or --lead"},
		{[]string{"S01", "--lead", "--append", "--text", "x"}, "usage", "--append cannot be used with --lead"},
		{[]string{"S01", "--boundary", "--append", "--text", "x"}, "usage", "--append cannot be used with --boundary"},
		{[]string{"S01", "--section", "Why", "--append"}, "usage", "--append requires --text, --file, or --stdin"},
		{[]string{"S01", "--section", "Why", "--text", "x", "--stdin"}, "usage", "choose only one of --text, --file, or --stdin"},
		{[]string{"S99", "--section", "Why", "--text", "x"}, "no_such_item", "no such item: S99"},
		{[]string{"S02", "--section", "Why", "--text", "x"}, "no_slice", "S02 has no slice; run `slicer promote S02` first"},
	} {
		code, out, _ := run(t, append(append([]string{"edit"}, c.args...), "--json", "--root", root)...)
		var envelope struct {
			Error struct{ Code, Message string }
		}
		json.Unmarshal([]byte(out), &envelope)
		if code != 2 || envelope.Error.Code != c.code || envelope.Error.Message != c.message {
			t.Errorf("edit %v = %d, %s; want %s %q", c.args, code, out, c.code, c.message)
		}
	}
	if readFile(t, filepath.Join(root, store.DirName, store.IndexName)) != index ||
		readFile(t, filepath.Join(root, store.DirName, store.SlicesDirName, "S01.json")) != sl {
		t.Error("a refused edit wrote")
	}
}

// TestEdit_Editor: with no body source the editor opens on the current text;
// a clean exit saves what it left, and a failing one is editor_aborted and
// writes nothing.
func TestEdit_Editor(t *testing.T) {
	// EDITOR is split on whitespace as in Python, so use the bare names: the
	// full path has a space on Windows (C:\Program Files\Git\...).
	_, okErr := exec.LookPath("true")
	_, failErr := exec.LookPath("false")
	ok, fail := "true", "false"
	if okErr != nil || failErr != nil {
		t.Skip("needs the true and false commands")
	}
	root := sliceProject(t)
	mustRun(t, "promote", "S01", "--root", root)
	mustRun(t, "edit", "S01", "--section", "Why", "--text", "kept\n\n", "--root", root)
	t.Setenv("EDITOR", ok)
	mustRun(t, "edit", "S01", "--section", "Why", "--root", root)
	if body := readSlice(t, root, "S01").Section("Why").Body; body != "kept" {
		t.Errorf("editor round trip: %q; want %q", body, "kept")
	}
	lines := history(t, root)
	t.Setenv("EDITOR", fail)
	code, _, errOut := run(t, "edit", "S01", "--boundary", "--root", root)
	if code != 2 || errOut != "slicer: editor exited non-zero; slice unchanged\n" {
		t.Errorf("failing editor = %d, %q", code, errOut)
	}
	code, _, errOut = run(t, "note", "S01", "--root", root)
	if code != 2 || errOut != "slicer: editor exited non-zero; nothing added\n" {
		t.Errorf("failing editor note = %d, %q", code, errOut)
	}
	if history(t, root) != lines {
		t.Error("an aborted edit was recorded")
	}
}

// TestEdit_FileAndStdinBodies: a --file body loses its trailing newlines,
// and a --stdin body has its line endings normalised to "\n" and loses its
// trailing newlines, as Python _body_from.
func TestEdit_FileAndStdinBodies(t *testing.T) {
	root := sliceProject(t)
	mustRun(t, "promote", "S01", "--root", root)
	body := filepath.Join(root, "body.md")
	writeFile(t, body, "From file.\n\n\n")
	mustRun(t, "edit", "S01", "--section", "Why", "--file", body, "--root", root)
	if got := readSlice(t, root, "S01").Section("Why").Body; got != "From file." {
		t.Errorf("Why from --file = %q; want %q", got, "From file.")
	}
	if code, _, errOut := runStdin(t, "A\r\nB\r\n\r\n", "edit", "S01", "--section", "Why", "--stdin", "--root", root); code != 0 {
		t.Fatalf("edit --stdin = %d, %q", code, errOut)
	}
	if got := readSlice(t, root, "S01").Section("Why").Body; got != "A\nB" {
		t.Errorf("Why from --stdin = %q; want %q", got, "A\nB")
	}
}

// TestEdit_StdinKeepsQuotingHostileText: a --stdin body with an apostrophe,
// double quotes, backticks and a $VAR is stored exactly, apart from the
// trailing-newline trim, so a body that is awkward to quote on a command line
// can be passed on stdin.
// ork:passes-on-base
func TestEdit_StdinKeepsQuotingHostileText(t *testing.T) {
	root := sliceProject(t)
	mustRun(t, "promote", "S01", "--root", root)
	body := "- the static page's pointer\n- \"double quoted\" and `backticked`\n- costs $VAR and ${HOME}"
	if code, _, errOut := runStdin(t, body+"\n", "edit", "S01", "--section", "Files", "--stdin", "--root", root); code != 0 {
		t.Fatalf("edit --stdin = %d, %q", code, errOut)
	}
	if got := readSlice(t, root, "S01").Section("Files").Body; got != body {
		t.Errorf("Files from --stdin = %q; want %q", got, body)
	}
}

// TestEdit_TextStaysLiteral: --text does no escape handling, so a backslash
// before an apostrophe is stored unchanged.
// ork:passes-on-base
func TestEdit_TextStaysLiteral(t *testing.T) {
	root := sliceProject(t)
	mustRun(t, "promote", "S01", "--root", root)
	mustRun(t, "edit", "S01", "--section", "Why", "--text", `it\'s`, "--root", root)
	if got := readSlice(t, root, "S01").Section("Why").Body; got != `it\'s` {
		t.Errorf("Why from --text = %q; want %q", got, `it\'s`)
	}
}

// TestNote_KindsOwnerAndExpiry: note appends a dated note by the actor, with
// its kind and a UTC expiry, and records its first line; blank text, a
// blank or unknown kind, a reserved actor and a bad expiry are code usage.
func TestNote_KindsOwnerAndExpiry(t *testing.T) {
	root := sliceProject(t)
	long := strings.Repeat("é", 70)
	out := mustRun(t, "note", "S01", "--text", "  "+long+"\nsecond line ", "--owner", "ann", "--kind", "report",
		"--stale-after", "2026-01-01T00:00:00.5+02:00", "--root", root)
	if out != "added note to S01; run `slicer render`\n" {
		t.Errorf("note = %q", out)
	}
	n := readItem(t, root, "S01").NoteRecords[0]
	if !strings.HasSuffix(n.Text, "** — "+long+"\nsecond line") || n.Kind != "report" || n.By != "ann" ||
		n.StaleAfter != "2025-12-31T22:00:00.500000Z" || n.Attempt == nil || *n.Attempt != 0 {
		t.Errorf("note record %+v", n)
	}
	if want := `"action": "note", "from": "", "to": "", "note": "` + strings.Repeat("é", 60) + `", "by": "ann"}`; !strings.Contains(history(t, root), want) {
		t.Errorf("history lacks %s:\n%s", want, history(t, root))
	}
	if out := mustRun(t, "note", "S01", "--text", "x", "--owner", "ann", "--json", "--root", root); out !=
		"{\n  \"id\": \"S01\",\n  \"added\": true\n}\n" {
		t.Errorf("note --json = %q", out)
	}
	writeFile(t, filepath.Join(root, store.DirName, store.ConfigName), `{"note_kinds": ["report"]}`+"\n")
	index := readFile(t, filepath.Join(root, store.DirName, store.IndexName))
	for _, c := range []struct {
		args          []string
		code, message string
	}{
		{[]string{"S01", "--text", " ", "--owner", "ann"}, "usage", "a note cannot be blank"},
		{[]string{"S01", "--text", "x", "--kind", " ", "--owner", "ann"}, "usage", "a note kind cannot be blank"},
		{[]string{"S01", "--text", "x", "--kind", "other", "--owner", "ann"}, "usage", "unknown note kind 'other'; choose from ['report']"},
		{[]string{"S01", "--text", "x", "--owner", "human:ann"}, "usage", "note actor must be a nonempty, one-line name without the reserved human: prefix"},
		{[]string{"S01", "--text", "x", "--owner", "ann", "--stale-after", "2026-01-01"}, "usage", "--stale-after must be a timezone-aware ISO8601 timestamp"},
		{[]string{"S99", "--text", "x", "--owner", "ann"}, "no_such_item", "no such item: S99"},
	} {
		code, out, _ := run(t, append(append([]string{"note"}, c.args...), "--json", "--root", root)...)
		var envelope struct {
			Error struct{ Code, Message string }
		}
		json.Unmarshal([]byte(out), &envelope)
		if code != 2 || envelope.Error.Code != c.code || envelope.Error.Message != c.message {
			t.Errorf("note %v = %d, %s; want %s %q", c.args, code, out, c.code, c.message)
		}
	}
	if readFile(t, filepath.Join(root, store.DirName, store.IndexName)) != index {
		t.Error("a refused note changed index.json")
	}
}

// TestDecide_TextAndSpecGaps: decide needs exactly one body source, prints
// the render hint and, for a slice still unspecified, what is missing; the
// JSON is the item.
func TestDecide_TextAndSpecGaps(t *testing.T) {
	t.Setenv("SLICER_CLAIM_OWNER", "owner")
	root := sliceProject(t)
	for _, id := range []string{"S01", "S02"} {
		mustRun(t, "set", id, "--add-flag", "needs-owner", "--root", root)
	}
	mustRun(t, "promote", "S01", "--root", root)
	for _, args := range [][]string{{"S01"}, {"S01", "--text", "a", "--stdin"}} {
		code, out, _ := run(t, append(append([]string{"decide"}, args...), "--json", "--root", root)...)
		if code != 2 || !strings.Contains(out, "give the answer with exactly one of --text, --file, or --stdin") {
			t.Errorf("decide %v = %d, %s", args, code, out)
		}
	}
	out := mustRun(t, "decide", "S01", "--text", "Go.", "--root", root)
	want := "recorded decision for S01; run `slicer render`\nS01 is still unspecified: Implement and Check are empty; " +
		"fill with `slicer edit S01 --section Implement` and `slicer edit S01 --section Check`\n"
	if out != want {
		t.Errorf("decide = %q; want %q", out, want)
	}
	out = mustRun(t, "decide", "S02", "--text", "Go.", "--json", "--root", root)
	if !strings.HasPrefix(out, "{\n  \"id\": \"S02\",") || strings.Contains(out, "unspecified") {
		t.Errorf("decide --json = %s", out)
	}
	if _, out, _ := run(t, "decide", "S02", "--text", "Again.", "--json", "--root", root); !strings.Contains(out,
		`"message": "S02 has no hold flag; configured hold_flags: ['needs-owner']"`) {
		t.Errorf("second decide = %s", out)
	}
}

// TestReady_RecordsDigest: ready records who checked the spec, when, a note
// and the slice's digest, and logs it; no slice, a spec gap, a blank or
// multi-line --by and an unknown id are refused and write nothing.
func TestReady_RecordsDigest(t *testing.T) {
	root := sliceProject(t)
	for _, id := range []string{"S01", "S03"} {
		mustRun(t, "promote", id, "--root", root)
	}
	mustRun(t, "edit", "S01", "--section", "Implement", "--text", "Do it.", "--root", root)
	mustRun(t, "edit", "S01", "--section", "Check", "--text", "`go test` passes", "--root", root)
	if out := mustRun(t, "ready", "S01", "--by", " ann ", "--note", "spec ok", "--root", root); out !=
		"S01 ready, recorded by ann\n" {
		t.Errorf("ready = %q", out)
	}
	it := readItem(t, root, "S01")
	if r := it.Readiness; r == nil || r.By != "ann" || r.Note != "spec ok" || r.Digest != model.SpecDigest(readSlice(t, root, "S01")) || r.At == "" {
		t.Errorf("readiness %+v", it.Readiness)
	}
	if !strings.Contains(history(t, root), `"action": "ready", "from": "", "to": "", "note": "spec ok", "by": "ann"}`) {
		t.Errorf("no ready line:\n%s", history(t, root))
	}
	out := mustRun(t, "ready", "S01", "--by", "bo", "--json", "--root", root)
	if !strings.HasSuffix(out, "\"ready\": true,\n  \"ready_reason\": \"checked\"\n}\n") {
		t.Errorf("ready --json = %s", out)
	}
	index := readFile(t, filepath.Join(root, store.DirName, store.IndexName))
	for _, c := range []struct {
		args          []string
		code, message string
	}{
		{[]string{"S02", "--by", "ann"}, "no_slice", "S02 has no slice; run `slicer promote S02` first"},
		{[]string{"S03", "--by", "ann"}, "unspecified", "S03 is unspecified: missing Implement, Check; fill them with " +
			"slicer edit S03 --section NAME before recording a spec check"},
		{[]string{"S01", "--by", " "}, "usage", "ready needs --by NAME, the one who ran the spec check"},
		{[]string{"S01", "--by", "a", "--note", "x\ny"}, "newline_in_field", "--by and --note must each be one line"},
		{[]string{"S99", "--by", "ann"}, "no_such_item", "no such item: S99"},
	} {
		code, out, _ := run(t, append(append([]string{"ready"}, c.args...), "--json", "--root", root)...)
		var envelope struct {
			Error struct{ Code, Message string }
		}
		json.Unmarshal([]byte(out), &envelope)
		if code != 2 || envelope.Error.Code != c.code || envelope.Error.Message != c.message {
			t.Errorf("ready %v = %d, %s; want %s %q", c.args, code, out, c.code, c.message)
		}
	}
	if readFile(t, filepath.Join(root, store.DirName, store.IndexName)) != index {
		t.Error("a refused ready changed index.json")
	}
}

// refsProject is sliceProject with src/app.py (open_thing on line 3,
// close_thing on line 7) and S01's Why naming references.
func refsProject(t *testing.T, why string) string {
	t.Helper()
	root := sliceProject(t)
	writeFile(t, filepath.Join(root, "src", "app.py"),
		"# app\n\ndef open_thing():\n  return 1\n\n\ndef close_thing():\n  return 2\n\n# end\n")
	mustRun(t, "promote", "S01", "--root", root)
	mustRun(t, "edit", "S01", "--section", "Why", "--text", why, "--root", root)
	return root
}

// TestRefs_ReportAndExitCodes: refs lists each reference with where it is,
// its anchor and status, and a summary; it exits 0 when nothing needs
// attention and 1 otherwise, and reads without writing.
func TestRefs_ReportAndExitCodes(t *testing.T) {
	root := refsProject(t, "`close_thing` (`src/app.py:3`) and `open_thing` (`src/app.py:3`) and `x` (`gone.py:1`) and src/app.py:4"+
		" and `twice` (`src/twice.py:5`) and `d` (`dup.py:1`)")
	writeFile(t, filepath.Join(root, "src", "twice.py"), "twice\n\n\n\n\npad\n\n\ntwice\nend\n")
	writeFile(t, filepath.Join(root, "a", "dup.py"), "d\n")
	writeFile(t, filepath.Join(root, "b", "dup.py"), "d\n")
	state := readFile(t, filepath.Join(root, store.DirName, store.IndexName)) + history(t, root)
	code, out, errOut := run(t, "refs", "--root", root)
	want := "S01   section Why:1  `close_thing` src/app.py:3  moved -> src/app.py:7\n" +
		"S01   section Why:1  `open_thing` src/app.py:3  ok\n" +
		"S01   section Why:1  `x` gone.py:1  missing_file\n" +
		"S01   section Why:1  src/app.py:4  unanchored\n" +
		"S01   section Why:1  `twice` src/twice.py:5  ambiguous_symbol (lines 1, 9)\n" +
		"S01   section Why:1  `d` dup.py:1  ambiguous_path (a/dup.py, b/dup.py)\n" +
		"6 reference(s) in 1 item(s); 4 need attention\n"
	if code != 1 || out != want || errOut != "" {
		t.Errorf("refs = %d, %q, %q; want 1, %q", code, out, errOut, want)
	}
	if readFile(t, filepath.Join(root, store.DirName, store.IndexName))+history(t, root) != state {
		t.Error("refs without --fix wrote")
	}
	code, out, _ = run(t, "refs", "S02", "S02", "--json", "--lean", "--root", root)
	wantJSON := `{"fix":false,"items":["S02"],"references":[],"counts":{"ok":0,"unanchored":0,"missing_file":0,` +
		`"ambiguous_path":0,"out_of_range":0,"moved":0,"ambiguous_symbol":0,"symbol_gone":0,"outside_root":0},"fixed":0,"drift":0}` + "\n"
	if code != 0 || out != wantJSON {
		t.Errorf("refs S02 --json --lean = %d, %q; want %q", code, out, wantJSON)
	}
	mustRun(t, "edit", "S01", "--section", "Why", "--text", "`open_thing` (`src/app.py:3`)", "--root", root)
	if out := mustRun(t, "refs", "--root", root); out != "S01   section Why:1  `open_thing` src/app.py:3  ok\n1 reference(s) in 1 item(s)\n" {
		t.Errorf("clean refs = %q", out)
	}
	// A sibling repository reference leaves the root: it is reported, not
	// read, and exits 0.
	mustRun(t, "edit", "S01", "--section", "Why", "--text", "`open_thing` (`src/app.py:3`) and `s` (`../other/x.py:1`)", "--root", root)
	code, out, errOut = run(t, "refs", "--root", root)
	if want := "S01   section Why:1  `open_thing` src/app.py:3  ok\n" +
		"S01   section Why:1  `s` ../other/x.py:1  outside_root\n" +
		"2 reference(s) in 1 item(s)\n"; code != 0 || out != want || errOut != "" {
		t.Errorf("sibling refs = %d, %q, %q; want 0, %q", code, out, errOut, want)
	}
	for _, args := range [][]string{{"--render"}, {"--strict"}, {"--fix", "--strict"}, {"S99"}} {
		code, out, _ := run(t, append(append([]string{"refs"}, args...), "--json", "--root", root)...)
		want := "usage"
		if args[0] == "S99" {
			want = "no_such_item"
		}
		if code != 2 || errorCode(t, out) != want {
			t.Errorf("refs %v = %d, %s; want %s", args, code, out, want)
		}
	}
}

// TestRefs_DefaultSelection: with no ids refs scans the items with a slice
// that are not done; a named done item is scanned.
func TestRefs_DefaultSelection(t *testing.T) {
	root := refsProject(t, "`close_thing` (`src/app.py:3`)")
	mustRun(t, "promote", "S02", "--root", root)
	mustRun(t, "edit", "S02", "--section", "Why", "--text", "`close_thing` (`src/app.py:3`)", "--root", root)
	mustRun(t, "set", "S02", "--status", "done", "--root", root)
	_, out, _ := run(t, "refs", "--json", "--lean", "--root", root)
	if !strings.Contains(out, `"items":["S01"]`) {
		t.Errorf("default refs items: %s", out)
	}
	_, out, _ = run(t, "refs", "S02", "--json", "--lean", "--root", root)
	if !strings.Contains(out, `"items":["S02"]`) || !strings.Contains(out, `"moved":1`) {
		t.Errorf("refs S02: %s", out)
	}

	// Selection follows the slice files, as Python's _refs_items: an open
	// item whose slice file is gone is not scanned, though it has_slice.
	mustRun(t, "promote", "S03", "--root", root)
	st, err := store.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	path, err := st.SlicePath("S03")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if !readItem(t, root, "S03").HasSlice {
		t.Fatal("S03 lost has_slice with its file")
	}
	_, out, _ = run(t, "refs", "--json", "--lean", "--root", root)
	if !strings.Contains(out, `"items":["S01"]`) {
		t.Errorf("default refs items with S03's slice file gone: %s", out)
	}
}

// TestRefs_FixRenders: --fix rewrites the moved references, marks them
// fixed and, under --render, renders after the report even while other
// references still need attention; with nothing to fix it renders nothing.
func TestRefs_FixRenders(t *testing.T) {
	root := refsProject(t, "`close_thing` (`src/app.py:3`) and `x` (`gone.py:1`)")
	code, out, errOut := run(t, "refs", "--fix", "--render", "--root", root)
	want := "S01   section Why:1  `close_thing` src/app.py:3  moved -> src/app.py:7 (fixed)\n" +
		"S01   section Why:1  `x` gone.py:1  missing_file\n" +
		"2 reference(s) in 1 item(s); fixed 1; 1 need attention\n" +
		"rendered 3 file(s)\n"
	if code != 1 || out != want || errOut != "" {
		t.Errorf("refs --fix --render = %d, %q, %q; want 1, %q", code, out, errOut, want)
	}
	if body := readSlice(t, root, "S01").Section("Why").Body; body != "`close_thing` (`src/app.py:7`) and `x` (`gone.py:1`)" {
		t.Errorf("Why after fix: %q", body)
	}
	code, out, _ = run(t, "refs", "--fix", "--render", "--root", root)
	if code != 1 || strings.Contains(out, "rendered") || !strings.HasSuffix(out, "2 reference(s) in 1 item(s); 1 need attention\n") {
		t.Errorf("refs --fix with nothing to fix = %d, %q", code, out)
	}
}
