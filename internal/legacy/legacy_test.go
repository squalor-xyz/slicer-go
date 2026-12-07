package legacy

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
)

const fixtureDir = "testdata/legacy"

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestLegacy_FixtureTree_RoundTrips(t *testing.T) {
	files := 0
	err := filepath.WalkDir(fixtureDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".md" {
			return err
		}
		files++
		text := read(t, path)
		var again string
		if d.Name() == "README.md" {
			index, err := ParseIndex(text, path)
			if err != nil {
				return err
			}
			again = index.Emit()
		} else {
			slice, err := ParseSlice(text, path)
			if err != nil {
				return err
			}
			again = slice.Emit()
		}
		if again != text {
			t.Errorf("%s does not round-trip:\n%q\nwant:\n%q", path, again, text)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files != 15 {
		t.Errorf("round-tripped %d files, want 15", files)
	}
}

func TestLegacy_ParseSlice_Fields(t *testing.T) {
	text := "# S9 — a title — with a dash\n\nfirst lead\nstill first\n\nsecond lead\n\n" +
		"**Findings:** `D20` · ROADMAP 6 · **Size: M** `[OWNER]` · **Trees:** a, b\n" +
		"**Depends on:** S1, S2 (why)\n\na note\n\n## Why\n\nbody one\n\n- body two\n\n## Empty\n\n## Last\n\ntail\n"
	got, err := ParseSlice(text, "p.md")
	if err != nil {
		t.Fatal(err)
	}
	want := &Slice{
		ID:      "S9",
		Title:   "a title — with a dash",
		Lead:    []string{"first lead\nstill first", "second lead"},
		Meta:    "**Findings:** `D20` · ROADMAP 6 · **Size: M** `[OWNER]` · **Trees:** a, b",
		Depends: "**Depends on:** S1, S2 (why)",
		Notes:   []string{"a note"},
		Sections: []Section{
			{Heading: "Why", Body: "body one\n\n- body two"},
			{Heading: "Empty"},
			{Heading: "Last", Body: "tail"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parsed %#v\nwant %#v", got, want)
	}
	if got.Emit() != text {
		t.Errorf("emitted %q\nwant %q", got.Emit(), text)
	}
}

func TestLegacy_ParseIndex_Rows(t *testing.T) {
	index, err := ParseIndex(read(t, filepath.Join(fixtureDir, "README.md")), "README.md")
	if err != nil {
		t.Fatal(err)
	}
	tables := index.Tables()
	if len(tables) != 4 {
		t.Fatalf("%d tables, want 4", len(tables))
	}
	group := tables[0].Rows[0]
	if id, ok := group.Item(); ok || id != "" {
		t.Errorf("group row Item() = %q, %v", id, ok)
	}
	if want := []string{"**Phase 0 — make verification possible**", "", "", "", "", ""}; !reflect.DeepEqual(group.Cells, want) {
		t.Errorf("group cells %q, want %q", group.Cells, want)
	}
	item := tables[0].Rows[2]
	if id, ok := item.Item(); !ok || id != "S02" {
		t.Errorf("item row Item() = %q, %v", id, ok)
	}
	want := []string{"[S02](done/S02-restore-the-build-gate.md)", "Restore the build gate", "M `[OWNER]`",
		"kernel, atlas", "`G3` · ROADMAP 2", "done"}
	if !reflect.DeepEqual(item.Cells, want) {
		t.Errorf("item cells %q, want %q", item.Cells, want)
	}
}

// wantRefusal fails unless err is a legacy_format SlicerError with message.
func wantRefusal(t *testing.T, err error, message string) {
	t.Helper()
	var se *serr.SlicerError
	if !errors.As(err, &se) {
		t.Errorf("error %v, want legacy_format %q", err, message)
		return
	}
	if se.Code != "legacy_format" || se.Message != message {
		t.Errorf("error %s %q, want legacy_format %q", se.Code, se.Message, message)
	}
}

func TestLegacy_ParseSlice_Refusals(t *testing.T) {
	meta := "**Findings:** `A` · **Size: S** · **Tree:** a"
	notH1 := "p.md: first line is not '# <id> — <title>'; an em dash (U+2014) is required (see docs/migrate-format.md)"
	for _, tc := range []struct{ name, text, want string }{
		{"crlf", "# S1 — t\r\n", "p.md: CRLF line endings; convert to LF first"},
		{"no final newline", "# S1 — t", "p.md: no final newline"},
		{"empty", "", "p.md: no final newline"},
		{"hyphen", "# S1 - t\n", notH1},
		{"no title", "# S1 — \n", notH1},
		{"spaced id", "# S 1 — t\n", notH1},
		{"no-break space in id", "# S 1 — t\n", notH1},
		{"no meta", "# S1 — t\n\nlead\n", "p.md: expected exactly one '**Findings:**' block, found 0"},
		{"two metas", "# S1 — t\n\n" + meta + "\n\n" + meta + "\n", "p.md: expected exactly one '**Findings:**' block, found 2"},
		{"meta after a section", "# S1 — t\n\n## Why\n\n" + meta + "\n", "p.md: expected exactly one '**Findings:**' block, found 0"},
		{"extra line", "# S1 — t\n\n" + meta + "\nmore\n", "p.md: unexpected extra lines in the '**Findings:**' block"},
		{"line after depends", "# S1 — t\n\n" + meta + "\n**Depends on:** S2\nmore\n",
			"p.md: unexpected extra lines in the '**Findings:**' block"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseSlice(tc.text, "p.md")
			wantRefusal(t, err, tc.want)
		})
	}
}

func TestLegacy_ParseIndex_Refusals(t *testing.T) {
	head := "intro\n\n" + TableHeader + "\n" + TableSep + "\n"
	for _, tc := range []struct{ name, text, want string }{
		{"crlf", "a\r\nb\n", "i.md: CRLF line endings; convert to LF first"},
		{"open row", head + "| a | b\n", "i.md:5: table row is not pipe-delimited"},
		{"few cells", head + "| a | b |\n", "i.md:5: expected 6 cells, found 2 (a cell may contain a '|')"},
		{"pipe in a cell", head + "| a | b|c | d | e | f | g |\n", "i.md:5: expected 6 cells, found 7 (a cell may contain a '|')"},
		{"lone pipe", head + "|\n", "i.md:5: expected 6 cells, found 1 (a cell may contain a '|')"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseIndex(tc.text, "i.md")
			wantRefusal(t, err, tc.want)
		})
	}
}

func TestLegacy_ParseMeta(t *testing.T) {
	got, err := ParseMeta("**Findings:** `D20` · ROADMAP 6 · **Size: M** `[OWNER]` `[HW]` · **Trees:** a, b ", "S1")
	if err != nil {
		t.Fatal(err)
	}
	want := Meta{Findings: "`D20` · ROADMAP 6", Size: "M", Flags: []string{"OWNER", "HW"}, TreesPlural: true, Trees: "a, b"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("meta %#v, want %#v", got, want)
	}
	// Python's \s is Unicode: no-break spaces around the separators match.
	got, err = ParseMeta("**Findings:** x · **Size: S** · **Tree:** a", "S1")
	if err != nil {
		t.Fatal(err)
	}
	if want := (Meta{Findings: "x", Size: "S", Trees: "a"}); !reflect.DeepEqual(got, want) {
		t.Errorf("meta %#v, want %#v", got, want)
	}
	_, err = ParseMeta("**Findings:** it's", "S1")
	wantRefusal(t, err, `S1: cannot parse metadata line: "**Findings:** it's"`)
}

func TestLegacy_RoundTrip_NamesTheMismatch(t *testing.T) {
	slice := "# S1 — t\n\n\n**Findings:** x · **Size: S** · **Tree:** a\n"
	_, err := RoundTripSlice(slice, "s.md")
	var mismatch *Mismatch
	if !errors.As(err, &mismatch) {
		t.Fatalf("error %v, want a mismatch", err)
	}
	want := &Mismatch{Path: "s.md", Original: slice, Emitted: strings.Replace(slice, "\n\n\n", "\n\n", 1)}
	if !reflect.DeepEqual(mismatch, want) {
		t.Errorf("mismatch %#v, want %#v", mismatch, want)
	}
	index := TableHeader + "\n" + TableSep + "\n|a|b|c|d|e|f|\n"
	_, err = RoundTripIndex(index, "i.md")
	if !errors.As(err, &mismatch) {
		t.Fatalf("error %v, want a mismatch", err)
	}
	if want := TableHeader + "\n" + TableSep + "\n| a | b | c | d | e | f |\n"; mismatch.Emitted != want {
		t.Errorf("emitted %q, want %q", mismatch.Emitted, want)
	}
	exact := "# S1 — t\n\n**Findings:** x · **Size: S** · **Tree:** a\n"
	if got, err := RoundTripSlice(exact, "s.md"); err != nil || got.ID != "S1" {
		t.Errorf("RoundTripSlice(exact) = %v, %v", got, err)
	}
}
