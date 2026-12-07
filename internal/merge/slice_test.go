package merge

import (
	"errors"
	"io/fs"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/pytext"
)

// slice is a slice file with the given sections and notes.
func slice(title, sections, notes string) string {
	return `{"id":"S01","title":"` + title + `","sections":[` + sections + `],"notes":[` + notes + `]}`
}

// written is the file Slice writes: every key of a slice, in order.
func written(title, sections, notes string) string {
	return `{"id":"S01","title":"` + title + `","lead":[],"depends_note":null,"findings_note":"","size":"","flags":[],"trees_note":"","trees_plural":false,"boundary":"","sections":[` + sections + `],"notes":[` + notes + `]}`
}

func section(heading, body string) string {
	return `{"heading":"` + heading + `","body":"` + body + `"}`
}

func sections(s ...string) string { return strings.Join(s, ",") }

func TestMergeSlice_SectionsAndNotes(t *testing.T) {
	for _, c := range []struct{ name, base, ours, theirs, want string }{
		{"different sections",
			slice("t", sections(section("Why", "a"), section("Files", "f")), ""),
			slice("t", sections(section("Why", "b"), section("Files", "f")), ""),
			slice("T", sections(section("Why", "a"), section("Files", "g")), ""),
			written("T", sections(section("Why", "b"), section("Files", "g")), "")},
		{"repeated headings are told apart by occurrence",
			slice("t", sections(section("A", "1"), section("A", "2")), ""),
			slice("t", sections(section("A", "1x"), section("A", "2")), ""),
			slice("t", sections(section("A", "1"), section("A", "2x")), ""),
			written("t", sections(section("A", "1x"), section("A", "2x")), "")},
		{"notes both sides added",
			slice("t", "", `"n"`), slice("t", "", `"n","o"`), slice("t", "", `"n","t"`),
			written("t", "", `"n","o","t"`)},
		{"notes either side removed",
			slice("t", "", `"a","b","c"`), slice("t", "", `"c","a","o"`), slice("t", "", `"a","b","t"`),
			written("t", "", `"a","o","t"`)},
		{"repeated notes keep the larger count added",
			slice("t", "", `"a"`), slice("t", "", `"a","a","x"`), slice("t", "", `"x","x","y","y","a","a","a"`),
			written("t", "", `"a","a","x","x","y","y","a"`)},
		{"repeated notes keep the smaller count left",
			slice("t", "", `"a","a","a"`), slice("t", "", `"a","o"`), slice("t", "", `"a","a","t"`),
			written("t", "", `"a","o","t"`)},
		{"one side added a copy and the other removed one",
			slice("t", "", `"a","a"`), slice("t", "", `"a","o"`), slice("t", "", `"a","a","a","t"`),
			written("t", "", `"a","o","a","t"`)},
		{"added on both branches", "",
			slice("o", "", ""), `{"id":"S01","title":"o","lead":["x"]}`,
			strings.Replace(written("o", "", ""), `"lead":[]`, `"lead":["x"]`, 1)},
		// Step 1. The empty base holds an empty title, so only theirs changed it.
		{"added on both branches, one title still empty", "",
			slice("", "", ""), slice("x", "", ""), written("x", "", "")},
		{"unknown keys are dropped and no boundary is derived", slice("t", "", ""),
			`{"id":"S01","title":"t","extra":1,"sections":[{"heading":"A","body":"**Not in this slice:** x","level":3}]}`,
			slice("t", "", ""),
			written("t", section("A", "**Not in this slice:** x"), "")},
	} {
		b, o, th := three(t, c.base, c.ours, c.theirs)
		if err := Slice(b, o, th); err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got := compact(read(t, o)); got != c.want {
			t.Errorf("%s: merged %s\nwant %s", c.name, got, c.want)
		}
	}
}

func TestMergeSlice_Conflict_ReportsPaths(t *testing.T) {
	const tail = ". Nothing was merged and the file is unchanged; keep one side with `git checkout --ours|--theirs` on the slice file, " +
		"`git add` it, finish the merge, then re-apply the other side's changes (every section and field it changed, not only the conflicting value) with `slicer edit`."
	for _, c := range []struct{ name, base, ours, theirs, want string }{
		{"fields, section body and order",
			slice("t", sections(section("A", "a"), section("B", "b"), section("C", "c")), ""),
			slice("o", sections(section("C", "c"), section("A", "o"), section("B", "b")), ""),
			slice("x", sections(section("B", "b"), section("A", "x"), section("C", "c")), ""),
			"conflict at title, conflict at sections/A/body, conflict at sections/order"},
		{"section removed and edited",
			slice("t", section("A", "a"), ""), slice("t", "", ""), slice("t", section("A", "x"), ""),
			"conflict at sections/A"},
		{"second occurrence",
			slice("t", sections(section("A", "1"), section("A", "2")), ""),
			slice("t", sections(section("A", "1"), section("A", "o")), ""),
			slice("t", sections(section("A", "1"), section("A", "x")), ""),
			"conflict at sections/A[2]/body"},
		{"missing and null differ from empty",
			`{"id":"S01","title":"t","depends_note":""}`, `{"id":"S01","title":"t"}`,
			`{"id":"S01","title":"t","depends_note":"x"}`,
			"conflict at depends_note"},
	} {
		b, o, th := three(t, c.base, c.ours, c.theirs)
		code, message := slicerCode(Slice(b, o, th))
		want := "both sides changed the same slice value differently: " + c.want + tail
		if code != "merge_conflict" || message != want {
			t.Errorf("%s: error = %q %q; want merge_conflict %q", c.name, code, message, want)
		}
		if got := read(t, o); got != c.ours {
			t.Errorf("%s: ours was rewritten: %s", c.name, got)
		}
	}
}

func TestMergeSlice_BadInput_NamesSide(t *testing.T) {
	good := `{"id":"S01","title":"t"}`
	for _, c := range []struct{ bad, want string }{
		{"", "Expecting value: line 1 column 1 (char 0)"},
		{"[1]", "not an object"},
		{`{"id":5}`, "id is not a string"},
		{`{"findings_note":1}`, "findings_note is not a string"},
		{`{"id":"S","depends_note":1}`, "id and title are required"},
		{`{"id":"","title":"t"}`, "id and title are required"},
		{`{"id":"S","title":"t","depends_note":1,"size":1}`, "size is not a string"},
		{`{"id":"S","title":"t","boundary":null}`, "boundary is not a string"},
		{`{"id":"S","title":"t","depends_note":1,"trees_plural":1}`, "depends_note is not a string"},
		{`{"id":"S","title":"t","trees_plural":null,"lead":1}`, "trees_plural is not a boolean"},
		{`{"id":"S","title":"t","lead":"abc","flags":1}`, "lead is not a list of strings"},
		{`{"id":"S","title":"t","notes":[1],"sections":1}`, "notes is not a list of strings"},
		{`{"id":"S","title":"t","sections":[{"body":"x"}]}`, "sections is not a list of heading and body"},
		{`{"id":"S","title":"t","sections":[{"heading":"A","body":null}]}`, "sections is not a list of heading and body"},
		{`{"id":"S","title":"t","sections":null}`, "sections is not a list of heading and body"},
	} {
		b, o, th := three(t, good, c.bad, good)
		code, message := slicerCode(Slice(b, o, th))
		want := "the ours version of the slice file is not a slice (" + c.want + "); nothing was merged and the file is unchanged"
		if code != "corrupt" || message != want {
			t.Errorf("%q: error = %q %q; want corrupt %q", c.bad, code, message, want)
		}
		if got := read(t, o); got != c.bad {
			t.Errorf("%q: ours was rewritten: %s", c.bad, got)
		}
	}
}

// A missing input is reported as Python reports the OSError, and bytes that
// are not UTF-8 leave ours alone.
func TestMerge_UnreadableFiles(t *testing.T) {
	good := `{"id":"S01","title":"t","items":[]}`
	for _, driver := range []struct {
		name string
		run  func(b, o, th string) error
	}{
		{"index", func(b, o, th string) error { _, err := Index(b, o, th); return err }},
		{"roles", func(b, o, th string) error { _, err := Roles(b, o, th); return err }},
		{"slice", Slice},
	} {
		base := good
		if driver.name == "roles" {
			base = ""
			good = matrix("3", "", "", "1", "1")
		}
		b, o, th := three(t, base, good, good)
		if err := os.Remove(th); err != nil {
			t.Fatal(err)
		}
		err := driver.run(b, o, th)
		want := "[Errno 2] No such file or directory: " + pytext.Repr(th)
		if runtime.GOOS == "windows" {
			want = "[WinError 2] The system cannot find the file specified: " + pytext.Repr(th)
		}
		if err == nil || err.Error() != want {
			t.Errorf("%s: error = %v; want %q", driver.name, err, want)
		}
		b, o, th = three(t, base, "\xff", good)
		err = driver.run(b, o, th)
		var notText *NotTextError
		if !errors.As(err, &notText) || notText.Path != o {
			t.Errorf("%s: error = %v; want NotTextError for ours", driver.name, err)
		}
		if got := read(t, o); got != "\xff" {
			t.Errorf("%s: ours was rewritten: %q", driver.name, got)
		}
		if errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: %v reads as a missing file", driver.name, err)
		}
		good = `{"id":"S01","title":"t","items":[]}`
	}
}
