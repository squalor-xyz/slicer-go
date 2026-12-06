package feedback

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
)

const stamp = "2026-10-06T18:07:07Z"

// project is a temporary project root with a .slicer/ directory.
func project(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".slicer"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := Now
	Now = func() string { return stamp }
	t.Cleanup(func() { Now = old })
	return root
}

func logText(t *testing.T, root string) string {
	t.Helper()
	data, err := os.ReadFile(LogPath(root))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func writeLog(t *testing.T, root, text string) {
	t.Helper()
	if err := os.WriteFile(LogPath(root), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func gitignoreLines(t *testing.T, root string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, ".slicer", ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

// keyOf computes the shared key apart from EntryKey.
func keyOf(slug, kind, proposal string) string {
	sum := sha256.Sum256([]byte(slug + "\x00" + kind + "\x00" + proposal))
	return "tool-feedback-" + slug + "-" + hex.EncodeToString(sum[:])[:8]
}

func wantUsage(t *testing.T, err error, code string) {
	t.Helper()
	var se *serr.SlicerError
	if !errors.As(err, &se) || se.Code != code {
		t.Fatalf("error = %v; want code %q", err, code)
	}
}

func TestEntryKey_DocExample_MatchesOrk(t *testing.T) {
	for _, proposal := range []string{"show prints no date for a note", "  Show prints\tNO date  for a NOTE \n"} {
		if got, want := EntryKey("slicer", "friction", proposal), "tool-feedback-slicer-26996c1a"; got != want {
			t.Errorf("EntryKey(%q) = %s; want %s", proposal, got, want)
		}
	}
}

func TestEntryKey_Slug_FoldsOddCharactersAndEmptyIsTool(t *testing.T) {
	if got := ToolSlug(" Ork/CLI! "); got != "ork-cli" {
		t.Errorf("ToolSlug = %q; want ork-cli", got)
	}
	if got := ToolSlug("!!"); got != "tool" {
		t.Errorf("ToolSlug(!!) = %q; want tool", got)
	}
	if got, want := EntryKey("!!", "feature", "p"), keyOf("tool", "feature", "p"); got != want {
		t.Errorf("EntryKey = %s; want %s", got, want)
	}
}

func TestEntryKey_Bug_KeysAsFriction(t *testing.T) {
	if EntryKey("slicer", "bug", "a proposal") != EntryKey("slicer", "friction", "a proposal") {
		t.Error("a bug does not key as a friction")
	}
	if EntryKey("slicer", "feature", "a proposal") == EntryKey("slicer", "friction", "a proposal") {
		t.Error("a feature keys as a friction")
	}
}

func TestRequireKind(t *testing.T) {
	for _, kind := range Kinds {
		if err := RequireKind(kind); err != nil {
			t.Errorf("RequireKind(%q) = %v", kind, err)
		}
	}
	err := RequireKind("nope")
	wantUsage(t, err, "usage")
	if want := "unknown feedback kind 'nope'; choose one of friction, bug, feature, deterministic-check"; err.Error() != want {
		t.Errorf("message = %q; want %q", err, want)
	}
}

func TestAppend_EachKindStoresOneEntryAndKeepsEarlierBytes(t *testing.T) {
	root := project(t)
	previous := ""
	for n, kind := range Kinds {
		entry, existing, err := Append(root, kind, "a "+kind+" note", "", nil)
		if err != nil || existing {
			t.Fatalf("Append(%s) = %v, existing %v", kind, err, existing)
		}
		if entry.Kind != kind {
			t.Fatalf("entry kind = %q", entry.Kind)
		}
		now := logText(t, root)
		if !strings.HasPrefix(now, previous) {
			t.Fatalf("the log no longer starts with its earlier bytes:\n%s", now)
		}
		if got := strings.Count(now, "<!-- slicer-feedback"); got != n+1 {
			t.Fatalf("%d entries after %d appends", got, n+1)
		}
		previous = now
	}
	want := "<!-- slicer-feedback at=" + stamp + " kind=friction -->\na friction note\n\n" +
		"<!-- slicer-feedback at=" + stamp + " kind=bug -->\na bug note\n\n" +
		"<!-- slicer-feedback at=" + stamp + " kind=feature -->\na feature note\n\n" +
		"<!-- slicer-feedback at=" + stamp + " kind=deterministic-check -->\na deterministic-check note\n"
	if got := logText(t, root); got != want {
		t.Fatalf("log = %q; want %q", got, want)
	}
}

func TestAppend_LegacyEntryDictAndItem(t *testing.T) {
	root := project(t)
	entry, existing, err := Append(root, "bug", "x\n\n", "s219", nil)
	if err != nil || existing {
		t.Fatal(err, existing)
	}
	want := jsonio.Object{
		{Key: "at", Value: jsonio.String(stamp)}, {Key: "kind", Value: jsonio.String("bug")},
		{Key: "key", Value: jsonio.String(keyOf("slicer", "friction", "x"))}, {Key: "text", Value: jsonio.String("x")},
		{Key: "item", Value: jsonio.String("s219")},
	}
	if got := entry.ToDict(); !reflect.DeepEqual(got, want) {
		t.Fatalf("entry = %#v; want %#v", got, want)
	}
	if got, want := logText(t, root), "<!-- slicer-feedback at="+stamp+" kind=bug item=s219 -->\nx\n"; got != want {
		t.Fatalf("log = %q; want %q", got, want)
	}
}

func TestAppend_RejectsEmptyTextAndUnknownKindWithoutWriting(t *testing.T) {
	root := project(t)
	for _, text := range []string{"", " \n", "\n\n"} {
		_, _, err := Append(root, "bug", text, "", nil)
		wantUsage(t, err, "usage")
		if err.Error() != "feedback text is empty" {
			t.Errorf("message = %q", err)
		}
	}
	_, _, err := Append(root, "other", "x", "", nil)
	wantUsage(t, err, "usage")
	if _, err := os.Stat(LogPath(root)); !os.IsNotExist(err) {
		t.Fatalf("the log exists after refused appends (%v)", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".slicer", ".gitignore")); !os.IsNotExist(err) {
		t.Fatalf(".gitignore exists after refused appends (%v)", err)
	}
}

func TestAppend_ItemIsStoredVerbatimAndEmptyIsNone(t *testing.T) {
	root := project(t)
	for _, c := range []struct{ text, item string }{{"a", "no-such-item"}, {"b", ""}} {
		if _, _, err := Append(root, "bug", c.text, c.item, nil); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := Read(root)
	if err != nil {
		t.Fatal(err)
	}
	if entries[0].Item != "no-such-item" || entries[1].Item != "" {
		t.Fatalf("items = %q, %q", entries[0].Item, entries[1].Item)
	}
	if strings.Contains(strings.SplitN(logText(t, root), "\n\n", 2)[1], "item=") {
		t.Fatal("an empty item was written to the header")
	}
}

func TestAppend_AddsTheLogLineToGitignoreOnce(t *testing.T) {
	root := project(t)
	if err := os.WriteFile(filepath.Join(root, ".slicer", ".gitignore"), []byte("scratch"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"x", "y"} {
		if _, _, err := Append(root, "bug", text, "", nil); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := gitignoreLines(t, root), []string{"scratch", "feedback.md"}; !reflect.DeepEqual(got, want) {
		t.Fatalf(".gitignore lines = %q; want %q", got, want)
	}
}

func TestAppend_LegacySameFirstLine_Dedupes(t *testing.T) {
	root := project(t)
	first, _, err := Append(root, "friction", "Slow  render\nmore", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	before := logText(t, root)
	for _, c := range []struct{ kind, text string }{{"friction", "  \n slow RENDER \nother detail"}, {"bug", "slow render"}} {
		got, existing, err := Append(root, c.kind, c.text, "", nil)
		if err != nil || !existing {
			t.Fatalf("Append(%s %q) = %v, existing %v; want the held entry", c.kind, c.text, err, existing)
		}
		if !reflect.DeepEqual(got, first) {
			t.Fatalf("held entry = %#v; want %#v", got, first)
		}
	}
	if logText(t, root) != before {
		t.Fatal("a dedupe wrote to the log")
	}
}

const (
	proposal = "Check the render by script"
	evidence = "Ran render by hand | twice\nand diffed it"
)

func TestAppend_SharedEntryStoresAllFields(t *testing.T) {
	root := project(t)
	run := "run-1"
	shared := &Shared{Proposal: proposal, Evidence: evidence, Tool: "slicer", By: "Jon Robbins", Project: "slicer", Run: &run}
	entry, existing, err := Append(root, "deterministic-check", "", "s1", shared)
	if err != nil || existing {
		t.Fatal(err, existing)
	}
	key := keyOf("slicer", "deterministic-check", "check the render by script")
	want := jsonio.Object{
		{Key: "at", Value: jsonio.String(stamp)}, {Key: "kind", Value: jsonio.String("deterministic-check")},
		{Key: "key", Value: jsonio.String(key)}, {Key: "text", Value: jsonio.String(proposal + "\n\n" + evidence)},
		{Key: "tool", Value: jsonio.String("slicer")}, {Key: "proposal", Value: jsonio.String(proposal)},
		{Key: "evidence", Value: jsonio.String(evidence)}, {Key: "by", Value: jsonio.String("Jon Robbins")},
		{Key: "project", Value: jsonio.String("slicer")}, {Key: "item", Value: jsonio.String("s1")},
		{Key: "run", Value: jsonio.String("run-1")},
	}
	if got := entry.ToDict(); !reflect.DeepEqual(got, want) {
		t.Fatalf("entry = %#v; want %#v", got, want)
	}
	wantLog := "<!-- slicer-feedback at=" + stamp + " kind=deterministic-check key=" + key + " tool=slicer " +
		"by=Jon%20Robbins project=slicer run=run-1 item=s1 -->\n" + proposal + "\n\n" + evidence + "\n"
	if got := logText(t, root); got != wantLog {
		t.Fatalf("log = %q; want %q", got, wantLog)
	}
	read, err := Read(root)
	if err != nil || len(read) != 1 || !reflect.DeepEqual(read[0].ToDict(), want) {
		t.Fatalf("Read = %#v, %v; want the appended entry", read, err)
	}
}

func TestAppend_SharedEntryWithoutItemOrRunOmitsThem(t *testing.T) {
	root := project(t)
	entry, _, err := Append(root, "friction", "", "", &Shared{Proposal: proposal, Evidence: evidence, Tool: "slicer", By: "b", Project: "p"})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range entry.ToDict() {
		if m.Key == "item" || m.Key == "run" {
			t.Fatalf("entry carries %q", m.Key)
		}
	}
	if strings.Contains(logText(t, root), " run=") || strings.Contains(logText(t, root), " item=") {
		t.Fatalf("header carries run or item: %q", logText(t, root))
	}
}

func TestAppend_SharedEntry_SameKeyWritesNothingAndReportsExisting(t *testing.T) {
	root := project(t)
	shared := func(p, e string) *Shared {
		return &Shared{Proposal: p, Evidence: e, Tool: "slicer", By: "b", Project: "p"}
	}
	first, _, err := Append(root, "friction", "", "", shared(proposal, evidence))
	if err != nil {
		t.Fatal(err)
	}
	before := logText(t, root)
	if err := os.WriteFile(filepath.Join(root, ".slicer", ".gitignore"), []byte("lock\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	Now = func() string { return "2026-12-03T00:00:00Z" }
	got, existing, err := Append(root, "friction", "", "", shared("  check THE render\tby script ", "other evidence"))
	if err != nil || !existing {
		t.Fatalf("Append = %v, existing %v", err, existing)
	}
	if !reflect.DeepEqual(got, first) || got.At != stamp {
		t.Fatalf("held entry = %#v; want the first, at %s", got, stamp)
	}
	if logText(t, root) != before {
		t.Fatal("a dedupe wrote to the log")
	}
	if data, _ := os.ReadFile(filepath.Join(root, ".slicer", ".gitignore")); string(data) != "lock\n" {
		t.Fatalf(".gitignore = %q; a dedupe must not touch it", data)
	}
}

func TestAppend_SharedEntry_DifferentKindOrToolIsANewEntry(t *testing.T) {
	root := project(t)
	for _, c := range []struct{ kind, tool string }{{"friction", "slicer"}, {"feature", "slicer"}, {"friction", "ork"}} {
		_, existing, err := Append(root, c.kind, "", "", &Shared{Proposal: proposal, Evidence: evidence, Tool: c.tool, By: "b", Project: "p"})
		if err != nil || existing {
			t.Fatalf("%v: %v existing %v", c, err, existing)
		}
	}
	entries, _ := Read(root)
	keys := map[string]bool{}
	for _, e := range entries {
		keys[e.Key] = true
	}
	if len(entries) != 3 || len(keys) != 3 || !strings.HasPrefix(entries[2].Key, "tool-feedback-ork-") {
		t.Fatalf("entries = %#v", entries)
	}
}

func TestAppend_SharedEntry_RequiresProposalAndEvidence(t *testing.T) {
	root := project(t)
	for _, s := range []*Shared{
		{Proposal: "  ", Evidence: "E"},
		{Proposal: "P", Evidence: " \n"},
		{Proposal: "P"},
	} {
		_, _, err := Append(root, "friction", "", "", s)
		wantUsage(t, err, "usage")
		if err.Error() != "a shared feedback entry needs a proposal and evidence" {
			t.Errorf("message = %q", err)
		}
	}
	if _, err := os.Stat(LogPath(root)); !os.IsNotExist(err) {
		t.Fatal("the log exists after refused appends")
	}
}

func TestAppend_SharedValuesWithSpacesRoundTripThroughTheHeader(t *testing.T) {
	root := project(t)
	run := "run 1%"
	_, _, err := Append(root, "friction", "", "", &Shared{Proposal: proposal, Evidence: evidence, Tool: "my tool",
		By: "Jon Robbins", Project: "my proj", Run: &run})
	if err != nil {
		t.Fatal(err)
	}
	entries, _ := Read(root)
	e := entries[0]
	if e.By != "Jon Robbins" || e.Project != "my proj" || e.Tool != "my tool" || e.Run == nil || *e.Run != "run 1%" {
		t.Fatalf("entry = %#v", e)
	}
	if e.Key != keyOf("my-tool", "friction", "check the render by script") {
		t.Fatalf("key = %q", e.Key)
	}
	if !strings.Contains(logText(t, root), "by=Jon%20Robbins project=my%20proj run=run%201%25") {
		t.Fatalf("header = %q", logText(t, root))
	}
}

func TestAppend_AppendsAfterALogWithoutAFinalNewline(t *testing.T) {
	root := project(t)
	writeLog(t, root, "<!-- slicer-feedback at="+stamp+" kind=bug -->\nfirst")
	if _, _, err := Append(root, "bug", "second", "", nil); err != nil {
		t.Fatal(err)
	}
	want := "<!-- slicer-feedback at=" + stamp + " kind=bug -->\nfirst\n\n<!-- slicer-feedback at=" + stamp + " kind=bug -->\nsecond\n"
	if got := logText(t, root); got != want {
		t.Fatalf("log = %q; want %q", got, want)
	}
}

func TestRead_LegacyEntryCarriesKeyFromFirstLine(t *testing.T) {
	root := project(t)
	writeLog(t, root, "<!-- slicer-feedback at="+stamp+" kind=bug item=s7 -->\n   \n First  Line \nsecond\n\n"+
		"<!-- slicer-feedback at="+stamp+" kind=feature -->\nan idea\n")
	entries, err := Read(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []jsonio.Object{
		{
			{Key: "at", Value: jsonio.String(stamp)}, {Key: "kind", Value: jsonio.String("bug")},
			{Key: "key", Value: jsonio.String(keyOf("slicer", "friction", "first line"))},
			{Key: "text", Value: jsonio.String("   \n First  Line \nsecond")}, {Key: "item", Value: jsonio.String("s7")},
		},
		{
			{Key: "at", Value: jsonio.String(stamp)}, {Key: "kind", Value: jsonio.String("feature")},
			{Key: "key", Value: jsonio.String(keyOf("slicer", "feature", "an idea"))},
			{Key: "text", Value: jsonio.String("an idea")},
		},
	}
	if len(entries) != 2 || !reflect.DeepEqual(entries[0].ToDict(), want[0]) || !reflect.DeepEqual(entries[1].ToDict(), want[1]) {
		t.Fatalf("entries = %#v", entries)
	}
}

// TestRead_HeaderFieldsEndAtPythonWhitespace: Python's \S treats every
// str.isspace character as a separator, a no-break space and \x1f included, so
// such a line is body text and not a header.
func TestRead_HeaderFieldsEndAtPythonWhitespace(t *testing.T) {
	root := project(t)
	writeLog(t, root, "<!-- slicer-feedback at="+stamp+" kind=bug -->\nbody\n"+
		"<!-- slicer-feedback at="+stamp+" kind=b ug -->\n<!-- slicer-feedback at=a\x1fb kind=bug -->\n"+
		"<!-- slicer-feedback at="+stamp+" kind=bug item=x y -->\nlast\n")
	entries, _ := Read(root)
	if len(entries) != 2 || entries[0].Text != "body\n<!-- slicer-feedback at="+stamp+" kind=b ug -->\n<!-- slicer-feedback at=a\x1fb kind=bug -->" ||
		entries[1].Item != "x y" {
		t.Fatalf("entries = %#v", entries)
	}
}

func TestUnquote(t *testing.T) {
	for in, want := range map[string]string{
		"a%20b": "a b", "100%": "100%", "%zz": "%zz", "%2": "%2", "%e2%82%ac": "€", "%e9": "�", "%25": "%", "": "",
	} {
		if got := unquote(in); got != want {
			t.Errorf("unquote(%q) = %q; want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"a b": "a%20b", "a_b.c-d~e": "a_b.c-d~e", "€|": "%E2%82%AC%7C", "": ""} {
		if got := quote(in); got != want {
			t.Errorf("quote(%q) = %q; want %q", in, got, want)
		}
	}
}

func TestRead_MissingLogIsNoEntries(t *testing.T) {
	root := project(t)
	entries, err := Read(root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("Read = %v, %v", entries, err)
	}
}

func TestRead_TextBeforeTheFirstHeaderIsIgnored(t *testing.T) {
	root := project(t)
	writeLog(t, root, "stray\n<!-- slicer-feedback at="+stamp+" kind=bug -->\nbody\n")
	entries, _ := Read(root)
	if len(entries) != 1 || entries[0].Text != "body" {
		t.Fatalf("entries = %#v", entries)
	}
}

func TestRead_InvalidUTF8IsIO(t *testing.T) {
	root := project(t)
	writeLog(t, root, "<!-- slicer-feedback at="+stamp+" kind=bug -->\n\xff\n")
	_, err := Read(root)
	wantUsage(t, err, "io")
}

func TestHashed_LegacyEntry_HashIsUnchanged(t *testing.T) {
	root := project(t)
	header := "<!-- slicer-feedback at=" + stamp + " kind=bug item=s7 -->"
	writeLog(t, root, header+"\nfirst\n\nsecond\n")
	hashed, err := HashedEntries(root)
	if err != nil || len(hashed) != 1 {
		t.Fatal(hashed, err)
	}
	sum := sha256.Sum256([]byte(header + "\nfirst\n\nsecond"))
	if hashed[0].Hash != hex.EncodeToString(sum[:]) {
		t.Fatalf("hash = %s", hashed[0].Hash)
	}
	if hashed[0].Entry.Key != keyOf("slicer", "friction", "first") {
		t.Fatalf("key = %s", hashed[0].Entry.Key)
	}
}

func TestIssueTitle_TruncatesToTheLimit(t *testing.T) {
	long := Entry{Kind: "feature", At: stamp, Text: strings.Repeat("w", 300) + "\nsecond line"}
	title := IssueTitle(long)
	if n := len([]rune(title)); n != TitleLimit {
		t.Fatalf("title has %d characters; want %d", n, TitleLimit)
	}
	if !strings.HasPrefix(title, "[feature] www") || !strings.HasSuffix(title, "w…") {
		t.Fatalf("title = %q", title)
	}
	if got := IssueTitle(Entry{Kind: "bug", At: stamp, Text: "  short  \nx"}); got != "[bug] short" {
		t.Fatalf("title = %q", got)
	}
	if got := IssueTitle(Entry{Kind: "bug", At: stamp, Text: " \n "}); got != "[bug]" {
		t.Fatalf("title of a blank entry = %q; want %q", got, "[bug]")
	}
}

func TestIssueBody(t *testing.T) {
	e := Entry{Kind: "bug", At: stamp, Text: "first bug\nmore detail", Item: "s7"}
	want := "Kind: bug\nAt: " + stamp + "\nItem: s7\n\nfirst bug\nmore detail\n\n" +
		"Filed by `slicer feedback-report` from a local `slicer feedback` entry.\n"
	if got := IssueBody(e); got != want {
		t.Fatalf("body = %q; want %q", got, want)
	}
	e.Item = ""
	if strings.Contains(IssueBody(e), "Item:") {
		t.Fatal("an entry with no item has an Item line")
	}
}

func TestSidecar_RecordThenReportedHashes(t *testing.T) {
	root := project(t)
	if err := os.WriteFile(filepath.Join(root, ".slicer", ".gitignore"), []byte("feedback.md\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := ReportedHashes(root, "owner/repo"); err != nil || len(got) != 0 {
		t.Fatalf("ReportedHashes with no sidecar = %v, %v", got, err)
	}
	if err := RecordFiled(root, "abc", "Owner/Repo", 7, "https://example.invalid/7"); err != nil {
		t.Fatal(err)
	}
	if err := RecordFiled(root, "def", "other/place", 8, "https://example.invalid/8"); err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"version\": 1,\n  \"reported\": [\n    {\n      \"entry\": \"abc\",\n      \"repo\": \"Owner/Repo\",\n" +
		"      \"issue\": 7,\n      \"url\": \"https://example.invalid/7\"\n    },\n    {\n      \"entry\": \"def\",\n" +
		"      \"repo\": \"other/place\",\n      \"issue\": 8,\n      \"url\": \"https://example.invalid/8\"\n    }\n  ]\n}\n"
	data, _ := os.ReadFile(SidecarPath(root))
	if string(data) != want {
		t.Fatalf("sidecar = %q; want %q", data, want)
	}
	got, err := ReportedHashes(root, "owner/REPO")
	if err != nil || !reflect.DeepEqual(got, map[string]bool{"abc": true}) {
		t.Fatalf("ReportedHashes = %v, %v; want only abc, compared case-insensitively", got, err)
	}
	if lines := gitignoreLines(t, root); !reflect.DeepEqual(lines, []string{"feedback.md", "feedback-reported.json"}) {
		t.Fatalf(".gitignore lines = %q", lines)
	}
}

func TestSidecar_ShapeAndVersionAreChecked(t *testing.T) {
	root := project(t)
	for text, code := range map[string]string{
		`[]`:                             "corrupt",
		`{"version": 1}`:                 "corrupt",
		`{"reported": {}}`:               "corrupt",
		`not json`:                       "corrupt",
		`{"version": 2, "reported": []}`: "schema_too_new",
	} {
		if err := os.WriteFile(SidecarPath(root), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := Reported(root)
		wantUsage(t, err, code)
	}
	if err := os.WriteFile(SidecarPath(root), []byte(`{"version": 1, "reported": ["x", 3, {"entry": "abc", "repo": "a/b"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ReportedHashes(root, "a/b")
	if err != nil || !reflect.DeepEqual(got, map[string]bool{"abc": true}) {
		t.Fatalf("ReportedHashes = %v, %v; records that are not objects are skipped", got, err)
	}
}

func TestSidecar_RecordKeepsEarlierRecordsAsTheyAre(t *testing.T) {
	root := project(t)
	if err := os.WriteFile(SidecarPath(root), []byte(`{"version": 1, "reported": [{"entry": "abc", "extra": true}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RecordFiled(root, "def", "a/b", 1, "u"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(SidecarPath(root))
	if !strings.Contains(string(data), `"extra": true`) {
		t.Fatalf("the earlier record was rewritten: %s", data)
	}
}

func TestExport_WritesExactBytesInsideAndOutsideTheRepo(t *testing.T) {
	root := project(t)
	Append(root, "bug", "one", "", nil)
	Append(root, "feature", "two", "", nil)
	for _, dest := range []string{filepath.Join(root, "exports", "deep", "log.md"), filepath.Join(t.TempDir(), "a", "log.md")} {
		if err := Export(root, dest, false); err != nil {
			t.Fatal(err)
		}
		data, _ := os.ReadFile(dest)
		if string(data) != logText(t, root) {
			t.Fatalf("%s = %q", dest, data)
		}
	}
}

func TestExport_NoLogIsUsageAndWritesNothing(t *testing.T) {
	root := project(t)
	dest := filepath.Join(root, "exports", "log.md")
	err := Export(root, dest, false)
	wantUsage(t, err, "usage")
	if want := "no feedback log at " + LogPath(root) + "; nothing to write"; err.Error() != want {
		t.Errorf("message = %q; want %q", err, want)
	}
	if _, err := os.Stat(filepath.Dir(dest)); !os.IsNotExist(err) {
		t.Fatal("the destination directory was created")
	}
}

func TestExport_RefusesTheLogItself(t *testing.T) {
	root := project(t)
	Append(root, "bug", "one", "", nil)
	before := logText(t, root)
	for _, dest := range []string{LogPath(root), filepath.Join(root, ".", ".slicer", "feedback.md")} {
		err := Export(root, dest, true)
		wantUsage(t, err, "state")
		if err.Error() != "--out cannot be the feedback log itself" {
			t.Errorf("message = %q", err)
		}
	}
	if logText(t, root) != before {
		t.Fatal("the log changed")
	}
}

func TestExport_DifferentExistingDestinationNeedsForce(t *testing.T) {
	root := project(t)
	Append(root, "bug", "one", "", nil)
	dest := filepath.Join(root, "dest.md")
	os.WriteFile(dest, []byte("other"), 0o644)
	err := Export(root, dest, false)
	wantUsage(t, err, "state")
	if !strings.Contains(err.Error(), "--force") {
		t.Errorf("message = %q", err)
	}
	if data, _ := os.ReadFile(dest); string(data) != "other" {
		t.Fatalf("dest = %q; want it untouched", data)
	}
	if err := Export(root, dest, true); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(dest); string(data) != logText(t, root) {
		t.Fatalf("dest = %q", data)
	}
	// A destination that is a directory needs force too, and cannot be replaced.
	dir := filepath.Join(root, "adir")
	os.Mkdir(dir, 0o755)
	wantUsage(t, Export(root, dir, false), "state")
}

func TestExport_IdenticalDestinationIsRewritten(t *testing.T) {
	root := project(t)
	Append(root, "bug", "one", "", nil)
	dest := filepath.Join(root, "copy.md")
	for range 2 {
		if err := Export(root, dest, false); err != nil {
			t.Fatal(err)
		}
	}
}
