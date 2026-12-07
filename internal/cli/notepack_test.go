package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// packProject is nextProject with the default slice template and these
// slices.
func packProject(t *testing.T, items []model.Item, bodies ...model.Slice) string {
	t.Helper()
	root := nextProject(t, items...)
	dir := filepath.Join(root, store.DirName)
	for _, sl := range bodies {
		if err := jsonio.WriteJSON(filepath.Join(dir, "slices", sl.ID+".json"), sl.ToDict()); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "templates"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "templates", "slice.md"), []byte(render.Default("slice.md")), 0o666); err != nil {
		t.Fatal(err)
	}
	return root
}

func packItem(id string, notes ...model.NoteRecord) model.Item {
	return model.Item{ID: id, Title: "Item " + id, Status: "open", HasSlice: true, Importance: 2, Urgency: 2,
		NoteRecords: notes}
}

func packSlice(id string, notes ...string) model.Slice {
	return model.Slice{ID: id, Title: "Item " + id, Notes: notes, Sections: []model.Section{
		{Heading: "Implement", Body: "impl body"}, {Heading: "Check", Body: "check body"}}}
}

// jsonAt returns the compact JSON of the value at the path of keys in the
// JSON document, or "absent".
func jsonAt(t *testing.T, doc string, path ...string) string {
	t.Helper()
	v, err := jsonio.Decode([]byte(doc))
	if err != nil {
		t.Fatalf("decode %q: %v", doc, err)
	}
next:
	for _, key := range path {
		if list, ok := v.(jsonio.Array); ok {
			n := int(key[0] - '0')
			v = list[n]
			continue
		}
		object, _ := v.(jsonio.Object)
		for _, m := range object {
			if m.Key == key {
				v = m.Value
				continue next
			}
		}
		return "absent"
	}
	b, err := jsonio.EncodeCompact(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(bytes.TrimSuffix(b, []byte("\n")))
}

func expectJSON(t *testing.T, doc, want string, path ...string) {
	t.Helper()
	if got := jsonAt(t, doc, path...); got != want {
		t.Errorf("%q = %s, want %s", path, got, want)
	}
}

// keysOf returns the keys of the object at the path, in order.
func keysOf(t *testing.T, doc string, path ...string) []string {
	t.Helper()
	v, err := jsonio.Decode([]byte(jsonAt(t, doc, path...)))
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	object, _ := v.(jsonio.Object)
	for _, m := range object {
		keys = append(keys, m.Key)
	}
	return keys
}

// show --min-trust keeps the notes at or above the level, in the payload and
// in the rendered slice, and adds the note_pack manifest, which --lean keeps
// whole.
func TestShow_MinTrust_EmitsNotePackManifest(t *testing.T) {
	root := packProject(t, []model.Item{packItem("S01",
		model.NoteRecord{ID: "low", Text: "Unverified words"},
		model.NoteRecord{ID: "né", Text: "Reviewed words", VerifiedBy: "human:bo"})},
		packSlice("S01", "Legacy words"))
	manifest := `{"selected_ids":["né"],"omitted":[{"id":"low","reason":"trust"},{"id":"slice-legacy-1","reason":"trust"}],` +
		`"characters":14,"budget":null,"min_trust":"human-reviewed"}`

	out := mustRun(t, "show", "S01", "--root", root, "--min-trust", "human-reviewed", "--json")
	expectJSON(t, out, manifest, "note_pack")
	expectJSON(t, out, `["Reviewed words"]`, "notes")
	expectJSON(t, out, `"né"`, "note_records", "0", "id")
	expectJSON(t, out, `[]`, "slice", "notes")
	keys := keysOf(t, out)
	if at := slices.Index(keys, "note_pack"); at < 1 || keys[at-1] != "fields" || keys[at+1] != "ready" {
		t.Errorf("note_pack is not between fields and ready: %q", keys)
	}

	lean := mustRun(t, "show", "S01", "--root", root, "--min-trust", "human-reviewed", "--json", "--lean")
	expectJSON(t, lean, manifest, "note_pack")

	text := mustRun(t, "show", "S01", "--root", root, "--min-trust", "human-reviewed")
	line := `Note pack  {"selected_ids": ["né"], "omitted": [{"id": "low", "reason": "trust"}, ` +
		`{"id": "slice-legacy-1", "reason": "trust"}], "characters": 14, "budget": null, "min_trust": "human-reviewed"}` + "\n"
	if !strings.HasSuffix(text, "records one)\n"+line) || !strings.Contains(text, "Reviewed words") ||
		strings.Contains(text, "Unverified words") || strings.Contains(text, "Legacy words") {
		t.Errorf("show text:\n%s", text)
	}
	// Without a packing flag there is no manifest.
	expectJSON(t, mustRun(t, "show", "S01", "--root", root, "--json"), "absent", "note_pack")
}

// The section views add the packed notes and the manifest, and print the
// selected notes before the manifest line, with --notes-kind applied as a
// packing reason. An item with no slice still gets its manifest.
func TestShow_NotePack_SectionViewsAndNoSlice(t *testing.T) {
	root := packProject(t, []model.Item{
		packItem("S01", model.NoteRecord{ID: "old", Text: "Old", CreatedAt: "2026-01-01T00:00:00Z"},
			model.NoteRecord{ID: "new", Text: "New", CreatedAt: "2026-02-01T00:00:00Z"},
			model.NoteRecord{ID: "rev", Kind: "review", Text: "Review"}),
		{ID: "S02", Title: "Bare", Status: "open", Importance: 2, Urgency: 2,
			NoteRecords: []model.NoteRecord{{ID: "bare", Text: "Bare note"}}},
	}, packSlice("S01", "Legacy"))
	manifest := `{"selected_ids":["new","old","slice-legacy-1"],"omitted":[{"id":"rev","reason":"kind"}],` +
		`"characters":14,"budget":100,"min_trust":"unverified"}`
	line := `Note pack  {"selected_ids": ["new", "old", "slice-legacy-1"], "omitted": [{"id": "rev", "reason": "kind"}], ` +
		`"characters": 14, "budget": 100, "min_trust": "unverified"}`
	notes := "New\nOld\nLegacy\n" + line + "\n"
	for _, tc := range []struct {
		args []string
		text string
	}{
		{[]string{"--section", "Implement"}, "impl body\n" + notes},
		{[]string{"--section", "Implement", "--section", "Check"},
			"## Implement\nimpl body\n\n## Check\ncheck body\n" + notes},
		{[]string{"--section", "Implement", "--context"},
			"S01  Item S01\ndepends    (none)\nboundary   (none)\n\n## Implement\nimpl body\n" + notes},
	} {
		argv := append([]string{"show", "S01", "--root", root, "--notes-budget", "100", "--notes-kind", ""}, tc.args...)
		expectRun(t, 0, tc.text, "", argv...)
		out := mustRun(t, append(argv, "--json")...)
		expectJSON(t, out, manifest, "note_pack")
		expectJSON(t, out, `["New","Old"]`, "notes")
		expectJSON(t, out, `["Legacy"]`, "slice_notes")
		keys := keysOf(t, out)
		if got := keys[len(keys)-4:]; !slices.Equal(got, []string{"notes", "note_records", "note_pack", "slice_notes"}) {
			t.Errorf("%q ends %q", tc.args, got)
		}
	}
	// A pack adds the note fields without --notes-kind too.
	packed := mustRun(t, "show", "S01", "--root", root, "--section", "Check", "--min-trust", "unverified", "--json")
	expectJSON(t, packed, `["New","Old","[review] Review"]`, "notes")
	expectJSON(t, packed, `["new","old","rev","slice-legacy-1"]`, "note_pack", "selected_ids")
	bare := `{"selected_ids":["bare"],"omitted":[],"characters":9,"budget":100,"min_trust":"unverified"}`
	out := mustRun(t, "show", "S02", "--root", root, "--notes-budget", "100", "--json")
	expectJSON(t, out, bare, "note_pack")
	text := mustRun(t, "show", "S02", "--root", root, "--notes-budget", "0")
	want := "S02  Bare\n(no slice yet; run `slicer promote S02`)\n" +
		`Note pack  {"selected_ids": [], "omitted": [{"id": "bare", "reason": "budget"}], "characters": 0, "budget": 0, "min_trust": "unverified"}` + "\n"
	if text != want {
		t.Errorf("show with no slice:\n%q\nwant\n%q", text, want)
	}
}

// Each item of a batch has the whole budget to itself, and the call reads the
// clock once, so every item is judged at the same time.
func TestNextReady_Batch_IndependentBudgetsOneClock(t *testing.T) {
	start := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	calls := 0
	original := packNow
	packNow = func() time.Time {
		calls++
		return start.Add(time.Duration(calls-1) * time.Hour)
	}
	t.Cleanup(func() { packNow = original })
	stale := "2026-06-01T12:30:00Z"
	root := packProject(t, []model.Item{
		packItem("S01", model.NoteRecord{ID: "one", Text: "aaaa", StaleAfter: stale}),
		packItem("S02", model.NoteRecord{ID: "two", Text: "bbbb", StaleAfter: stale}),
	}, packSlice("S01"), packSlice("S02"))

	out := mustRun(t, "next", "--root", root, "--ready", "--batch", "2", "--notes-budget", "4", "--json")
	for n, id := range []string{"one", "two"} {
		at := string(rune('0' + n))
		expectJSON(t, out, `{"selected_ids":["`+id+`"],"omitted":[],"characters":4,"budget":4,"min_trust":"unverified"}`,
			"items", at, "item", "note_pack")
	}
	if calls != 1 {
		t.Errorf("the clock was read %d times, want once", calls)
	}
	calls = 0
	text := mustRun(t, "next", "--root", root, "--ready", "--batch", "2", "--notes-budget", "4")
	for _, want := range []string{
		"sections  Implement, Check\naaaa\nNote pack  {\"selected_ids\": [\"one\"], ",
		"sections  Implement, Check\nbbbb\nNote pack  {\"selected_ids\": [\"two\"], ",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("batch text lacks %q:\n%s", want, text)
		}
	}
}

// A single pickup packs the item's records and the slice's notes, with or
// without --section, and an item with no slice still gets its manifest.
func TestNextReady_SectionAndNoSlice_NotePack(t *testing.T) {
	root := packProject(t, []model.Item{packItem("S01",
		model.NoteRecord{ID: "low", Text: "Low"},
		model.NoteRecord{ID: "high", Text: "High", VerifiedBy: "ci"})}, packSlice("S01", "Legacy"))
	manifest := `{"selected_ids":["high","low"],"omitted":[{"id":"slice-legacy-1","reason":"budget"}],` +
		`"characters":8,"budget":8,"min_trust":"unverified"}`
	for _, extra := range [][]string{nil, {"--section", "Check"}} {
		argv := append([]string{"next", "--root", root, "--ready", "--notes-budget", "8", "--json"}, extra...)
		out := mustRun(t, argv...)
		expectJSON(t, out, manifest, "item", "note_pack")
		expectJSON(t, out, `["High","Low"]`, "item", "notes")
		expectJSON(t, out, `[]`, "slice", "notes")
		keys := keysOf(t, out, "item")
		if at := slices.Index(keys, "note_pack"); at < 1 || keys[at-1] != "note_records" || keys[at+1] != "effective_score" {
			t.Errorf("note_pack is not between note_records and effective_score: %q", keys)
		}
	}
	out := mustRun(t, "next", "--root", root, "--ready", "--min-trust", "unverified", "--section", "Check", "--json")
	expectJSON(t, out, `["Legacy"]`, "slice", "notes")

	bare := packProject(t, []model.Item{{ID: "S01", Title: "Bare", Status: "open", Importance: 2, Urgency: 2,
		NoteRecords: []model.NoteRecord{{ID: "bare", Text: "Bare note"}}}})
	expectRun(t, 0, "S01  Bare\n     score 22 · —\n     (no slice yet; run `slicer promote S01`)\nBare note\n"+
		`Note pack  {"selected_ids": ["bare"], "omitted": [], "characters": 9, "budget": null, "min_trust": "unverified"}`+
		"\nBlocked   none\n", "", "next", "--root", bare, "--ready", "--min-trust", "unverified")
}

// A pick whose notes cannot be packed fails the call before --start claims
// any item.
func TestNextStart_BadExpiry_ClaimsNothing(t *testing.T) {
	root := packProject(t, []model.Item{
		packItem("S01", model.NoteRecord{ID: "fine", Text: "x"}),
		packItem("S02", model.NoteRecord{ID: "bad", Text: "x", StaleAfter: "soon"}),
	}, packSlice("S01"), packSlice("S02"))
	index := filepath.Join(root, store.DirName, store.IndexName)
	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	for _, extra := range [][]string{{"--batch", "2"}, {"-n", "1"}} {
		argv := append([]string{"next", "--root", root, "--ready", "--start", "--owner", "ann", "--notes-budget", "9"}, extra...)
		expectRun(t, 3, "", "slicer: note bad has invalid stale_after; repair its timestamp\n", argv...)
		after, err := os.ReadFile(index)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Fatalf("%q claimed an item:\n%s", extra, after)
		}
	}
}
