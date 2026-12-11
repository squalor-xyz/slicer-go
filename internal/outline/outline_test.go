package outline

import (
	"errors"
	"reflect"
	"testing"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
)

// TestParse_EveryKey: each key lands on its field; tree and trees add to one
// list, depends keeps each line whole, scores and wave are integers, a pass:
// key sets the release target and is remembered.
func TestParse_EveryKey(t *testing.T) {
	text := "## Title here\n" +
		"key:  K1 \n" +
		"short_title: Short\n" +
		"size: M\n" +
		"tree: core, cli\n" +
		"trees: docs,\n" +
		"findings: G1\n" +
		"status: parked\n" +
		"pass: v1\n" +
		"release_target: v1\n" +
		"wave: 3\n" +
		"group: Phase 0\n" +
		"depends: A, B\n" +
		"depends: ,\n" +
		"depends: C\n" +
		"discovered_from: S01\n" +
		"parent: Big\n" +
		"importance: 3\n" +
		"urgency: 1\n" +
		"effort: 2\n"
	p, err := Parse(text, "o.md")
	if err != nil {
		t.Fatal(err)
	}
	wave, effort := 3, 2
	want := &ItemSpec{Title: "Title here", Line: 1, Key: "K1", ShortTitle: "Short", Size: "M",
		Trees: []string{"core", "cli", "docs"}, Findings: "G1", Status: "parked", PassKey: "v1", Wave: &wave,
		UsedPassKey: true, Group: "Phase 0", Depends: []string{"A, B", "C"}, DiscoveredFrom: "S01", Parent: "Big",
		Importance: 3, Urgency: 1, Effort: &effort}
	if len(p.Items) != 1 {
		t.Fatalf("%d items; want 1", len(p.Items))
	}
	if !reflect.DeepEqual(p.Items[0], want) {
		t.Errorf("spec\n%+v\nwant\n%+v", p.Items[0], want)
	}
	if p.Items[0].HasSlice() {
		t.Error("an entry without lead or sections has a slice")
	}
}

// TestParse_Shape: a # title is skipped, prose before the first item is the
// preamble, comments are stripped, prose after the keys is the lead in
// paragraphs, a key line inside the prose is text, and each ### is a
// section whose body is trimmed of blank lines.
func TestParse_Shape(t *testing.T) {
	text := "# Roadmap\n" +
		"<!-- guidance\nspanning lines -->\n" +
		"\n" +
		"Context line one.\n" +
		"Context line two.\n" +
		"\n" +
		"## First\n" +
		"size: S\n" +
		"\n" +
		"Lead one\n" +
		"continues.\n" +
		"size: not a key now\n" +
		"\n" +
		"\n" +
		"Lead two.\n" +
		"### Why\n" +
		"\n" +
		"Because.\n" +
		"# Not a title inside a section\n" +
		"\n" +
		"### Empty\n" +
		"## Second\n" +
		"importance: 1\n"
	p, err := Parse(text, "o.md")
	if err != nil {
		t.Fatal(err)
	}
	if p.Preamble != "Context line one.\nContext line two." {
		t.Errorf("preamble %q", p.Preamble)
	}
	if len(p.Items) != 2 {
		t.Fatalf("%d items", len(p.Items))
	}
	first := p.Items[0]
	if !reflect.DeepEqual(first.Lead, []string{"Lead one\ncontinues.\nsize: not a key now", "Lead two."}) {
		t.Errorf("lead %q", first.Lead)
	}
	wantSections := []Section{{Heading: "Why", Body: "Because."}, {Heading: "Empty", Body: ""}}
	if !reflect.DeepEqual(first.Sections, wantSections) {
		t.Errorf("sections %q", first.Sections)
	}
	if first.Size != "S" || !first.HasSlice() || first.Line != 7 {
		t.Errorf("first %+v", first)
	}
	if second := p.Items[1]; second.Importance != 1 || second.Urgency != 2 || second.Line != 22 || second.HasSlice() {
		t.Errorf("second %+v", second)
	}
}

// TestParse_Errors: text the parser cannot read is code outline, naming the
// path and, where there is one, the line.
func TestParse_Errors(t *testing.T) {
	for _, tc := range []struct{ name, text, want string }{
		{"crlf", "## A\r\n", "o.md: CRLF line endings; convert to LF first"},
		{"no items", "# Title\n\nprose\n", "o.md: no items; an item is a '## ' heading"},
		{"empty title", "##  \n", "o.md:1: '##' with no title"},
		{"section first", "### Why\n", "o.md:1: '###' section before any '##' item"},
		{"empty heading", "## A\n###  \n", "o.md:2: '###' with no heading"},
		{"title in item", "## A\nsize: S\n# B\n", "o.md:3: '# ' heading inside item 'A'; use '##' for an item"},
		{"unknown key", "## A\nsizes: S\n", "o.md:2: unknown key 'sizes'; known: key, short_title, size, tree, trees, " +
			"findings, status, release_target, pass, wave, group, depends, discovered_from, parent, importance, urgency, effort"},
		{"no value", "## A\nsize:  \n", "o.md:2: 'size' has no value"},
		{"key twice", "## A\nkey: a\nkey: b\n", "o.md:3: key may appear only once per item"},
		{"pass differs", "## A\nrelease_target: v1\npass: v2\n", "o.md:3: release_target and pass name different " +
			"values ('v1' and 'v2'); `pass` is the old name for release_target, give one"},
		{"wave zero", "## A\nwave: 0\n", "o.md:2: wave must be an integer >= 1, not '0'"},
		{"wave text", "## A\nwave: two\n", "o.md:2: wave must be an integer >= 1, not 'two'"},
		{"score", "## A\nurgency: 4\n", "o.md:2: urgency must be 1, 2 or 3, not '4'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(tc.text, "o.md")
			var se *serr.SlicerError
			if !errors.As(err, &se) || se.Code != "outline" || se.Message != tc.want {
				t.Errorf("error %v; want code outline, %q", err, tc.want)
			}
		})
	}
}

// TestParse_FencedHeadingsAreBody: column-0 #, ## and ### lines inside a fence
// in a section are body text, fence lines included; the item and the section
// stay whole.
func TestParse_FencedHeadingsAreBody(t *testing.T) {
	body := "Run:\n\n```sh\n# note\n## Item\n### Sub\n```"
	p, err := Parse("## A\n\n### Check\n"+body+"\n", "o.md")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 1 || len(p.Items[0].Sections) != 1 {
		t.Fatalf("items %d, sections %+v; want 1 item with 1 section", len(p.Items), p.Items[0].Sections)
	}
	if got := p.Items[0].Sections[0]; got.Heading != "Check" || got.Body != body {
		t.Errorf("section %q body %q; want Check, %q", got.Heading, got.Body, body)
	}
}

// TestParse_FenceStaysOpenUntilClosed: a ~~~ fence is not closed by a backtick
// line, a shorter line does not close a longer opener, the first valid closer
// ends it, and a ### line after it opens a section again.
func TestParse_FenceStaysOpenUntilClosed(t *testing.T) {
	body := "~~~~\n```\n### one\n~~~\n### two\n~~~~\n"
	p, err := Parse("## A\n### Check\n"+body+"### After\ntext\n", "o.md")
	if err != nil {
		t.Fatal(err)
	}
	want := []Section{{Heading: "Check", Body: "~~~~\n```\n### one\n~~~\n### two\n~~~~"}, {Heading: "After", Body: "text"}}
	if len(p.Items) != 1 || !reflect.DeepEqual(p.Items[0].Sections, want) {
		t.Errorf("sections %q; want %q", p.Items[0].Sections, want)
	}
}

// TestParse_UnclosedFenceRunsToEnd: an unclosed fence keeps every later
// heading line as body text, and that is not an error.
func TestParse_UnclosedFenceRunsToEnd(t *testing.T) {
	p, err := Parse("## A\n### Check\n```\n# a\n## B\n### C\n", "o.md")
	if err != nil {
		t.Fatal(err)
	}
	want := []Section{{Heading: "Check", Body: "```\n# a\n## B\n### C"}}
	if len(p.Items) != 1 || !reflect.DeepEqual(p.Items[0].Sections, want) {
		t.Errorf("items %d, sections %q; want 1 item, %q", len(p.Items), p.Items[0].Sections, want)
	}
}

// TestParse_FencedHashInLead: a fence in the lead, before any ###, keeps a
// # line inside it as lead text.
func TestParse_FencedHashInLead(t *testing.T) {
	p, err := Parse("## A\nsize: S\n\n```sh\n# note\n```\n", "o.md")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"```sh\n# note\n```"}; !reflect.DeepEqual(p.Items[0].Lead, want) {
		t.Errorf("lead %q; want %q", p.Items[0].Lead, want)
	}
}

// TestSplitListAndBlocks: the comma split drops blank pieces; blocks splits
// on blank lines and drops them.
func TestSplitListAndBlocks(t *testing.T) {
	if got := SplitList(" a, ,b ,"); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("SplitList = %q", got)
	}
	if got := Blocks([]string{"", "a", "b", " ", "c", ""}); !reflect.DeepEqual(got, []string{"a\nb", "c"}) {
		t.Errorf("Blocks = %q", got)
	}
}
