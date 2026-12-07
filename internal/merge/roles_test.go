package merge

import (
	"errors"
	"slices"
	"strings"
	"testing"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
)

// matrix is a relay-roles.json of the given schema version.
func matrix(version, rows, rules, nextRow, nextRule string) string {
	return `{"version":` + version + `,"rows":[` + rows + `],"rules":[` + rules + `],"next_row":` + nextRow + `,"next_rule":` + nextRule + `}`
}

// role is a row; when holds the keys of "when" that the schema has.
func role(id, when, model string) string {
	return `{"id":"` + id + `","role":"gate","when":{` + when + `},"agent":"a","vendor":"v","model":"` + model + `","reasoning":"low","note":""}`
}

const (
	whenV1 = `"size":[],"effort":[],"importance":[],"urgency":[],"well_specified":null,"split":null`
	whenV3 = whenV1 + `,"sliver":null`
)

func rule(id, text string) string { return `{"id":"` + id + `","text":"` + text + `"}` }

func slicerCode(err error) (string, string) {
	var se *serr.SlicerError
	if errors.As(err, &se) {
		return se.Code, se.Message
	}
	return "", ""
}

// Inputs of schema 1, 2 and 3 are all read as schema 3, so edits made under
// different schemas merge and the result is written as schema 3. A side that
// predates the sliver condition does not undo it. This follows Python's
// test_MergeRelayRoles_VersionOneSideWithCurrentSide_MergesIntoCurrentVersion.
func TestMergeRoles_MixedSchemas_LiftsAll(t *testing.T) {
	sliver := whenV1 + `,"sliver":true`
	sized := strings.Replace(whenV1, `"size":[]`, `"size":["L"]`, 1)
	base := matrix("1", role("r1", whenV1, "m"), "", "2", "1")
	model := matrix("1", role("r1", whenV1, "m2"), "", "2", "1")
	size := matrix("2", role("r1", sized, "m"), "", "2", "1")
	current := matrix("3", role("r1", sliver, "m"), "", "2", "1")
	lifted := func(when, model string) string {
		return matrix("3", role("r1", when, model), "", "2", "1")
	}
	for _, c := range []struct{ name, ours, theirs, want string }{
		{"1 and 3", model, current, lifted(sliver, "m2")},
		{"3 and 1", current, model, lifted(sliver, "m2")},
		{"2 and 3", size, current, lifted(strings.Replace(sized, `"split":null`, `"split":null,"sliver":true`, 1), "m")},
		{"1 and 2", model, size, lifted(sized+`,"sliver":null`, "m2")},
	} {
		b, o, th := three(t, base, c.ours, c.theirs)
		reissued, err := Roles(b, o, th)
		if err != nil || len(reissued) != 0 {
			t.Errorf("%s: Roles = %v, %v; want a clean merge", c.name, reissued, err)
			continue
		}
		got := read(t, o)
		if compact(got) != c.want {
			t.Errorf("%s: merged %s\nwant %s", c.name, compact(got), c.want)
		}
		if !strings.HasPrefix(got, "{\n  \"version\": 3,\n") || !strings.HasSuffix(got, "\n}\n") {
			t.Errorf("%s: not written in the state format:\n%s", c.name, got)
		}
	}
}

// One id issued on both sides: the record merged in takes the next number,
// rows before rules; identical records are one.
func TestMergeRoles_SameNewID_Renumbers(t *testing.T) {
	base := matrix("3", "", "", "1", "1")
	ours := matrix("3", role("r1", whenV3, "o"), rule("u1", "o")+","+rule("u2", "same"), "2", "3")
	theirs := matrix("3", role("r1", whenV3, "t"), rule("u1", "t")+","+rule("u2", "same"), "2", "3")
	b, o, th := three(t, base, ours, theirs)
	reissued, err := Roles(b, o, th)
	if err != nil {
		t.Fatal(err)
	}
	if want := []Reissue{{"row", "r1", "r2"}, {"rule", "u1", "u3"}}; !slices.Equal(reissued, want) {
		t.Errorf("reissued = %v; want %v", reissued, want)
	}
	want := matrix("3", role("r1", whenV3, "o")+","+role("r2", whenV3, "t"),
		rule("u1", "o")+","+rule("u2", "same")+","+rule("u3", "t"), "3", "4")
	if got := compact(read(t, o)); got != want {
		t.Errorf("merged %s\nwant %s", got, want)
	}
}

// An id between the base's counter and ours was issued by ours, whether or not
// ours still holds it, so theirs' record under it is reissued. Ids below the
// base's counter or from ours' counter on were not issued by ours.
func TestMergeRoles_IssuedByOurCounter_Renumbers(t *testing.T) {
	b, o, th := three(t,
		matrix("3", "", "", "1", "5"),
		matrix("3", "", "", "1", "7"),
		matrix("3", "", rule("u4", "t")+","+rule("u5", "t")+","+rule("u6", "t")+","+rule("u7", "t"), "1", "8"))
	reissued, err := Roles(b, o, th)
	if err != nil {
		t.Fatal(err)
	}
	if want := []Reissue{{"rule", "u5", "u8"}, {"rule", "u6", "u9"}}; !slices.Equal(reissued, want) {
		t.Errorf("reissued = %v; want %v", reissued, want)
	}
	want := matrix("3", "", rule("u4", "t")+","+rule("u8", "t")+","+rule("u9", "t")+","+rule("u7", "t"), "1", "10")
	if got := compact(read(t, o)); got != want {
		t.Errorf("merged %s\nwant %s", got, want)
	}
}

func TestMergeRoles_Conflict_LeavesOursAlone(t *testing.T) {
	base := matrix("3", role("r1", whenV3, "m"), rule("u1", "x"), "2", "2")
	ours := matrix("3", role("r1", whenV3, "o"), "", "2", "2")
	theirs := matrix("3", role("r1", whenV3, "t"), rule("u1", "y"), "2", "2")
	b, o, th := three(t, base, ours, theirs)
	_, err := Roles(b, o, th)
	code, message := slicerCode(err)
	want := "both sides changed the same relay roles value differently: conflict at rows/r1/model, conflict at rules/u1. " +
		"Nothing was merged and the file is unchanged; keep one side with `git checkout --ours|--theirs .slicer/relay-roles.json`, " +
		"`git add` it, finish the merge, then re-apply the other side's changes (every row and rule it added or edited, not only the conflicting value) with `slicer relay-roles`."
	if code != "merge_conflict" || message != want {
		t.Errorf("error = %q %q; want merge_conflict %q", code, message, want)
	}
	if got := read(t, o); got != ours {
		t.Errorf("ours was rewritten: %s", got)
	}
}

func TestMergeRoles_BadInput_NamesSide(t *testing.T) {
	good := matrix("3", "", "", "1", "1")
	for _, c := range []struct{ name, base, ours, theirs, code, want string }{
		{"not JSON", "nope", good, good, "corrupt",
			"the base version of relay-roles.json is not a relay roles matrix (Expecting value: line 1 column 1 (char 0)); nothing was merged and the file is unchanged"},
		{"empty ours", good, "", good, "corrupt",
			"the ours version of relay-roles.json is not a relay roles matrix (Expecting value: line 1 column 1 (char 0)); nothing was merged and the file is unchanged"},
		{"not an object", good, good, "[]", "corrupt",
			"the theirs version of relay-roles.json is not a relay roles matrix (not an object); nothing was merged and the file is unchanged"},
		{"missing key", good, "{}", good, "corrupt",
			"the ours version of relay-roles.json is not a relay roles matrix ('version'); nothing was merged and the file is unchanged"},
		{"counter behind its ids", matrix("3", "", rule("u007", "a"), "1", "1"), good, good, "corrupt",
			"the base version of relay-roles.json is not a relay roles matrix (next_rule 1 is at or below an id in use); nothing was merged and the file is unchanged"},
		{"row counter equal to an id", matrix("3", role("r3", whenV3, "m"), "", "3", "1"), good, good, "corrupt",
			"the base version of relay-roles.json is not a relay roles matrix (next_row 3 is at or below an id in use); nothing was merged and the file is unchanged"},
		{"newer schema", good, good, `{"version":9}`, "schema_too_new",
			"relay-roles.json: written by a newer slicer (schema 9; this build knows 3). Upgrade slicer to open this project."},
	} {
		b, o, th := three(t, c.base, c.ours, c.theirs)
		_, err := Roles(b, o, th)
		if code, message := slicerCode(err); code != c.code || message != c.want {
			t.Errorf("%s: error = %q %q; want %q %q", c.name, code, message, c.code, c.want)
		}
		if got := read(t, o); got != c.ours {
			t.Errorf("%s: ours was rewritten: %s", c.name, got)
		}
	}
}

// A file added on both branches has an empty base: what each side holds is an
// addition, and the counters start at 1.
func TestMergeRoles_EmptyBase_IsEmptyMatrix(t *testing.T) {
	b, o, th := three(t, " \n", matrix("3", "", rule("u1", "a"), "1", "2"),
		matrix("3", "", rule("u1", "a")+","+rule("u2", "b"), "1", "3"))
	reissued, err := Roles(b, o, th)
	if err != nil || len(reissued) != 0 {
		t.Fatalf("Roles = %v, %v; want a clean merge", reissued, err)
	}
	if got, want := compact(read(t, o)), matrix("3", "", rule("u1", "a")+","+rule("u2", "b"), "1", "3"); got != want {
		t.Errorf("merged %s; want %s", got, want)
	}
}
