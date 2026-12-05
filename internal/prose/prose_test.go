package prose

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
)

// The expectations below are the Python slicer's output for the same text.

func TestLines_CountsNewlines(t *testing.T) {
	for text, want := range map[string]int{"": 0, "\t": 1, "a": 1, "a\n": 2, "a\n\n": 3, "\rX\ry": 1} {
		if got := Lines(text); got != want {
			t.Errorf("Lines(%q) = %d; want %d", text, got, want)
		}
	}
}

func TestPreview_FirstNonBlankLineCut(t *testing.T) {
	long := strings.Repeat("x", 48)
	for text, want := range map[string]string{
		"":                        "",
		"\t":                      "",
		" \n  \nreal":             "real",
		"\n\n  Indented first.\n": "Indented first.",
		"\rX\ry":                  "X\ry",
		" Z":                      "Z",
		long + "\nnext":           long,
		long + "y":                strings.Repeat("x", 47) + "…",
		strings.Repeat("ü", 49):   strings.Repeat("ü", 47) + "…",
	} {
		if got := Preview(text); got != want {
			t.Errorf("Preview(%q) = %q; want %q", text, got, want)
		}
	}
}

func TestBlocks_Order(t *testing.T) {
	ix := &model.Index{Preamble: "p", Goals: "g", NonGoals: "n", Epilogue: "e",
		Passes: []model.PassInfo{{Key: "v1", Heading: "h", Intro: "i", Outro: "o"}}}
	want := []Block{{"preamble", "p"}, {"goals", "g"}, {"non_goals", "n"},
		{"pass.v1.heading", "h"}, {"pass.v1.intro", "i"}, {"pass.v1.outro", "o"}, {"epilogue", "e"}}
	if got := Blocks(ix); !reflect.DeepEqual(got, want) {
		t.Errorf("Blocks = %v; want %v", got, want)
	}
}

func TestResolve_RefsAndErrors(t *testing.T) {
	ix := &model.Index{Preamble: "p", Goals: "g", NonGoals: "n", Epilogue: "e", Passes: []model.PassInfo{
		{Key: "v1", Heading: "h1", Intro: "i1", Outro: "o1"}, {Key: "a.b", Intro: "dotted"}}}
	for ref, want := range map[string]string{"preamble": "p", "goals": "g", "non_goals": "n", "epilogue": "e",
		"pass.v1.heading": "h1", "pass.v1.intro": "i1", "pass.v1.outro": "o1", "pass.a.b.intro": "dotted"} {
		if got, err := Resolve(ix, ref); err != nil || got != want {
			t.Errorf("Resolve(%q) = %q, %v; want %q", ref, got, err, want)
		}
	}
	forms := "; valid forms: preamble, goals, non_goals, epilogue, pass.<key>.heading, pass.<key>.intro, pass.<key>.outro"
	for ref, want := range map[string]string{
		"Goals":           "unknown prose block 'Goals'" + forms,
		"pass.v1":         "unknown prose block 'pass.v1'" + forms,
		"pass.":           "unknown prose block 'pass.'" + forms,
		"xpass.v1.intro":  "unknown prose block 'xpass.v1.intro'" + forms,
		"pass.v1.body":    "unknown prose field 'body'" + forms,
		"pass.v1.":        "unknown prose field ''" + forms,
		"pass.v1.intro.x": "unknown prose field 'x'" + forms,
		"pass..body":      "unknown prose field 'body'" + forms,
		"pass..intro":     "a pass reference needs a key" + forms,
		"pass.v9.intro":   "no pass 'v9'; declared passes: v1, a.b",
	} {
		_, err := Resolve(ix, ref)
		se, ok := err.(*serr.SlicerError)
		if !ok || se.Code != "state" || se.Message != want {
			t.Errorf("Resolve(%q) error = %#v; want code state, %q", ref, err, want)
		}
	}
	if _, err := Resolve(&model.Index{}, "pass.x.intro"); err == nil || err.Error() != "no pass 'x'; declared passes: none" {
		t.Errorf("Resolve with no passes = %v", err)
	}
}

func TestNormalizeKind(t *testing.T) {
	for raw, want := range map[string]string{"": "", "goal": "goal", " goal": "goal", "NON-GOAL": "non_goal", " Non-Goal ": "non_goal"} {
		if got, err := NormalizeKind(raw); err != nil || got != want {
			t.Errorf("NormalizeKind(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	known := "; known: goal, non_goal, requirement, constraint, decision, assumption"
	for _, raw := range []string{"  ", "non goal", "non--goal", "Bogus-X"} {
		_, err := NormalizeKind(raw)
		se, ok := err.(*serr.SlicerError)
		if want := "unknown catalog kind " + pytext.Repr(raw) + known; !ok || se.Code != "usage" || se.Message != want {
			t.Errorf("NormalizeKind(%q) error = %#v; want usage, %q", raw, err, want)
		}
	}
}

// A kind is casefolded as Python's str.casefold, so the long s reads as s;
// CanonicalKind, unlike NormalizeKind, refuses an empty kind.
func TestCanonicalKind_CasefoldsAndRefusesEmpty(t *testing.T) {
	for _, raw := range []string{"deciſion", "DECIſION"} {
		if got, err := CanonicalKind(raw); err != nil || got != "decision" {
			t.Errorf("CanonicalKind(%q) = %q, %v; want decision", raw, got, err)
		}
		if got, err := NormalizeKind(raw); err != nil || got != "decision" {
			t.Errorf("NormalizeKind(%q) = %q, %v; want decision", raw, got, err)
		}
	}
	_, err := CanonicalKind("")
	se, ok := err.(*serr.SlicerError)
	if want := "unknown catalog kind ''; known: goal, non_goal, requirement, constraint, decision, assumption"; !ok ||
		se.Code != "usage" || se.Message != want {
		t.Errorf("CanonicalKind(\"\") error = %#v; want usage, %q", err, want)
	}
}

func TestPut_ReplacesTheResolvedBlock(t *testing.T) {
	ix := &model.Index{Preamble: "p", Goals: "g", Passes: []model.PassInfo{{Key: "v1", Heading: "h", Intro: "i", Outro: "o"}}}
	for ref, text := range map[string]string{"preamble": "P", "goals": "G", "non_goals": "N", "epilogue": "E",
		"pass.v1.heading": "H", "pass.v1.intro": "I", "pass.v1.outro": "O"} {
		if err := Put(ix, ref, text); err != nil {
			t.Fatalf("Put(%q): %v", ref, err)
		}
		if got, _ := Resolve(ix, ref); got != text {
			t.Errorf("after Put(%q, %q), Resolve = %q", ref, text, got)
		}
	}
	before := *ix
	before.Passes = slices.Clone(ix.Passes)
	if err := Put(ix, "pass.v9.intro", "X"); err == nil || err.Error() != "no pass 'v9'; declared passes: v1" {
		t.Errorf("Put(pass.v9.intro) error = %v", err)
	}
	if !reflect.DeepEqual(*ix, before) {
		t.Errorf("a refused Put changed the index: %+v", *ix)
	}
}

func TestPrompt_Embedded(t *testing.T) {
	for name, start := range map[string]string{
		"getting-started": "Get started with slicer in this project.\n",
		"build-roadmap":   "Review the documentation for this project and use it to build the roadmap",
	} {
		if got := Prompt(name); !strings.HasPrefix(got, start) || !strings.HasSuffix(got, "\n") {
			t.Errorf("Prompt(%q) = %.60q...; want the embedded prompt", name, got)
		}
	}
	if got := Prompt("nope"); got != "" {
		t.Errorf("Prompt(nope) = %q; want empty", got)
	}
}

func TestRecords_KindOrderActiveThenRetired(t *testing.T) {
	c := &model.Catalog{Records: []model.CatalogRecord{
		{ID: "C01", Kind: "goal", Status: "retired"},
		{ID: "C02", Kind: "assumption", Status: "active"},
		{ID: "C03", Kind: "goal", Status: "active"},
		{ID: "C04", Kind: "non_goal", Status: "active"},
	}}
	ids := func(rs []model.CatalogRecord) []string {
		out := []string{}
		for _, r := range rs {
			out = append(out, r.ID)
		}
		return out
	}
	for _, tc := range []struct {
		kind    string
		retired bool
		want    []string
	}{
		{"", false, []string{"C03", "C04", "C02"}},
		{"", true, []string{"C03", "C01", "C04", "C02"}},
		{"goal", true, []string{"C03", "C01"}},
		{"decision", true, []string{}},
	} {
		if got := ids(Records(c, tc.kind, tc.retired)); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("Records(%q, %v) = %v; want %v", tc.kind, tc.retired, got, tc.want)
		}
	}
}

func TestRecordLines(t *testing.T) {
	for _, tc := range []struct {
		record model.CatalogRecord
		want   []string
	}{
		{model.CatalogRecord{ID: "C01", Title: "T", Body: "\n\nX\n\n", Status: "active"},
			[]string{"  C01  T", "    ", "    ", "    X", "    "}},
		{model.CatalogRecord{ID: "C02", Title: "T", Body: "One\rTwo\n", Status: "active"},
			[]string{"  C02  T", "    One", "    Two"}},
		{model.CatalogRecord{ID: "C03", Title: "Odd", Body: " ", Status: "retired"},
			[]string{"  C03  Odd  retired", "    Retired: ."}},
		{model.CatalogRecord{ID: "C04", Title: "Old", Status: "retired", Reason: "Superseded.", Successor: "C01"},
			[]string{"  C04  Old  retired", "    Retired: Superseded.. Successor: C01."}},
	} {
		if got := RecordLines(tc.record); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("RecordLines(%+v) = %q; want %q", tc.record, got, tc.want)
		}
	}
}

func TestCitedBy_IndexOrder(t *testing.T) {
	ix := &model.Index{Items: []model.Item{
		{ID: "S01", Cites: []string{"C02"}}, {ID: "S02", Cites: []string{"C01"}}, {ID: "S03", Cites: []string{"C02", "C01"}}}}
	if got, want := CitedBy(ix, "C01"), []string{"S02", "S03"}; !reflect.DeepEqual(got, want) {
		t.Errorf("CitedBy(C01) = %v; want %v", got, want)
	}
	if got := CitedBy(ix, "C09"); len(got) != 0 || got == nil {
		t.Errorf("CitedBy(C09) = %#v; want an empty list", got)
	}
}

func TestRecommendedWorkflow_Embedded(t *testing.T) {
	if !strings.HasPrefix(RecommendedWorkflow, "# Recommended project workflow\n") ||
		!strings.HasSuffix(RecommendedWorkflow, "itself never commits, pushes, or tags.\n") {
		t.Errorf("RecommendedWorkflow = %.60q...; want the embedded workflow file", RecommendedWorkflow)
	}
}
