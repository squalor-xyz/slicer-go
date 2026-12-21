package ids

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/model"
)

// TestIDs_RequireValid_BadID covers ids.py is_valid and require_valid: an id
// must start with an ASCII letter or digit, hold only letters, digits, '.',
// '-' and '_', and never contain "..". The refusal is code bad_id with the id
// in Python repr form.
func TestIDs_RequireValid_BadID(t *testing.T) {
	for _, id := range []string{"S01", "s1", "0", "S.1", "S-1", "S_1", "a.b-c_d", "S01\n"} {
		if !IsValid(id) {
			t.Errorf("IsValid(%q) = false, want true", id)
		}
		if err := RequireValid(id); err != nil {
			t.Errorf("RequireValid(%q) = %v, want nil", id, err)
		}
	}
	for _, id := range []string{"", "../x", "S/1", "S|1", "S]1", ".S1", "-S1", "_S1", "S..1", "S 1", "S1\n\n", "\nS1", "É1", "S1é"} {
		if IsValid(id) {
			t.Errorf("IsValid(%q) = true, want false", id)
		}
		err := RequireValid(id)
		var se *serr.SlicerError
		if !errors.As(err, &se) || se.Code != "bad_id" {
			t.Fatalf("RequireValid(%q) = %v, want code bad_id", id, err)
		}
	}
	err := RequireValid("../x")
	want := `'../x' is not a usable id: an id must start with a letter or digit and contain only letters, digits, '.', '-' and '_', and never '..'`
	if err.Error() != want {
		t.Fatalf("message = %q\nwant      %q", err.Error(), want)
	}
	if got := RequireValid("it's").Error(); !strings.HasPrefix(got, `"it's" is not`) {
		t.Fatalf("repr of an id with a quote = %q, want it to start with %q", got, `"it's"`)
	}
}

// TestIDs_RequireValid_ReprEscapes: the refused id is written as Python
// repr() writes a str.
func TestIDs_RequireValid_ReprEscapes(t *testing.T) {
	for id, want := range map[string]string{
		"a\tb\r\n":      `'a\tb\r\n'`,
		`a\b`:           `'a\\b'`,
		"a'b\"":         `'a\'b"'`,
		"a\x01\u0085":   `'a\x01\x85'`,
		"a\xe2\x80\x8b": "'a\\u200b'",
		"a\U000e0001":   `'a\U000e0001'`,
		"é ü":           `'é ü'`,
	} {
		got := RequireValid(id).Error()
		if !strings.HasPrefix(got, want+" is not a usable id") {
			t.Errorf("RequireValid(%q) = %q, want it to start with %s", id, got, want)
		}
	}
}

// index builds an index with the given prefix, width 2, next_id and item ids.
func index(prefix string, next int, itemIDs ...string) *model.Index {
	ix := &model.Index{IDPrefix: prefix, IDWidth: 2, NextID: next}
	for _, id := range itemIDs {
		ix.Items = append(ix.Items, model.Item{ID: id})
	}
	return ix
}

// wantError fails unless err is a SlicerError with the given code and message.
func wantError(t *testing.T, what string, err error, code, message string) {
	t.Helper()
	var se *serr.SlicerError
	if !errors.As(err, &se) {
		t.Errorf("%s: error = %v, want code %s", what, err, code)
		return
	}
	if se.Code != code || se.Message != message {
		t.Errorf("%s: error = %s %q\nwant           %s %q", what, se.Code, se.Message, code, message)
	}
}

func explicit(id string) *string { return &id }

// TestIds_Allocate_UsesHighWater covers ids.py allocate and format_next: an
// automatic id comes from max(next_id, floor) and consumes it; an explicit id
// is taken as given when free and only raises next_id when it is of the
// scheme and at or above it; next_id that would reuse an id is corrupt.
func TestIds_Allocate_UsesHighWater(t *testing.T) {
	for _, tc := range []struct {
		name     string
		ix       *model.Index
		explicit *string
		floor    int
		want     string
		wantNext int
	}{
		{"auto from next_id", index("S", 7, "S01", "S03"), nil, 0, "S07", 8},
		{"auto lifted by floor", index("S", 7, "S01", "S03"), nil, 10, "S10", 11},
		{"auto floor below next_id", index("S", 7, "S01", "S03"), nil, 3, "S07", 8},
		{"auto wider than width", index("S", 123, "S01"), nil, 0, "S123", 124},
		{"explicit above next_id", index("S", 7, "S01"), explicit("S09"), 0, "S09", 10},
		{"explicit at next_id", index("S", 7, "S01"), explicit("S07"), 0, "S07", 8},
		{"explicit other case", index("S", 7, "S01"), explicit("s09"), 0, "s09", 10},
		{"explicit below next_id", index("S", 7, "S01"), explicit("S05"), 0, "S05", 7},
		{"explicit other prefix", index("S", 7, "S01"), explicit("T99"), 0, "T99", 7},
		{"explicit ignores floor", index("S", 7, "S01"), explicit("S05"), 20, "S05", 7},
		{"explicit with final newline", index("S", 7, "S01"), explicit("S09\n"), 0, "S09\n", 7},
	} {
		got, err := Allocate(tc.ix, tc.explicit, tc.floor)
		if err != nil {
			t.Errorf("%s: Allocate error = %v", tc.name, err)
			continue
		}
		if got != tc.want || tc.ix.NextID != tc.wantNext {
			t.Errorf("%s: Allocate = %q, next_id %d; want %q, next_id %d", tc.name, got, tc.ix.NextID, tc.want, tc.wantNext)
		}
	}

	ix := index("S", 7, "S01")
	if got, err := FormatNext(ix, 9); err != nil || got != "S09" || ix.NextID != 7 {
		t.Errorf("FormatNext(floor 9) = %q, %v, next_id %d; want S09, nil, 7", got, err, ix.NextID)
	}

	for _, tc := range []struct {
		name          string
		ix            *model.Index
		explicit      *string
		floor         int
		code, message string
	}{
		{"explicit empty", index("S", 7), explicit(""), 0, "bad_id",
			`'' is not a usable id: an id must start with a letter or digit and contain only letters, digits, '.', '-' and '_', and never '..'`},
		{"explicit exists", index("S", 7, "S01", "S03"), explicit("S03"), 0, "already_exists",
			"id S03 already exists; ids are never reused"},
		{"explicit case clash", index("S", 7, "S01", "S03"), explicit("s01"), 0, "case_collision",
			"id s01 differs from S01 only in case; on a case-insensitive filesystem they would be the same file"},
		{"auto case clash", index("S", 7, "S01", "s07"), nil, 0, "case_collision",
			"id S07 differs from s07 only in case; on a case-insensitive filesystem they would be the same file"},
		{"next_id reuses", index("S", 3, "S01", "S03"), nil, 0, "corrupt",
			"next_id (3) would reuse the existing id S03; the index is inconsistent -- run `slicer verify`"},
		{"floor reuses", index("S", 1, "S01", "S03"), nil, 3, "corrupt",
			"next_id (3) would reuse the existing id S03; the index is inconsistent -- run `slicer verify`"},
		{"invalid before corrupt", index("../", 7, "../07"), nil, 0, "bad_id",
			`'../07' is not a usable id: an id must start with a letter or digit and contain only letters, digits, '.', '-' and '_', and never '..'`},
		{"invalid before case clash", index("x/", 7, "X/07"), nil, 0, "bad_id",
			`'x/07' is not a usable id: an id must start with a letter or digit and contain only letters, digits, '.', '-' and '_', and never '..'`},
		{"corrupt before case clash", index("S", 7, "s07", "S07"), nil, 0, "corrupt",
			"next_id (7) would reuse the existing id S07; the index is inconsistent -- run `slicer verify`"},
	} {
		before := tc.ix.NextID
		_, err := Allocate(tc.ix, tc.explicit, tc.floor)
		wantError(t, tc.name, err, tc.code, tc.message)
		if tc.ix.NextID != before {
			t.Errorf("%s: next_id = %d after a refusal, want %d", tc.name, tc.ix.NextID, before)
		}
	}
}

// TestIds_PrefixCase_MatchesPython covers ids.py check_prefix_change,
// parse_id, format_id and floor_from: a prefix compares without case, and
// only the case of a prefix may change.
func TestIds_PrefixCase_MatchesPython(t *testing.T) {
	for _, tc := range []struct{ old, new string }{{"S", "s"}, {"S", "S"}, {"ab", "Ab"}} {
		if err := CheckPrefixChange(index(tc.old, 1), tc.new); err != nil {
			t.Errorf("CheckPrefixChange(%q -> %q) = %v, want nil", tc.old, tc.new, err)
		}
	}
	for _, tc := range []struct{ old, new, code, message string }{
		{"S", "", "usage", "the id prefix may not be empty"},
		{"S", "T", "usage", "id prefix 'T' is not 'S' in another case; only the case of a prefix can change once ids exist, because ids are never reused"},
		{"", "S", "usage", "id prefix 'S' is not '' in another case; only the case of a prefix can change once ids exist, because ids are never reused"},
		{"x/", "X/", "bad_id", `'X/00' is not a usable id: an id must start with a letter or digit and contain only letters, digits, '.', '-' and '_', and never '..'`},
	} {
		err := CheckPrefixChange(index(tc.old, 1), tc.new)
		wantError(t, "CheckPrefixChange("+repr(tc.old)+" -> "+repr(tc.new)+")", err, tc.code, tc.message)
	}

	for _, tc := range []struct {
		id, prefix string
		want       int
		ok         bool
	}{
		{"S07", "S", 7, true},
		{"s07", "S", 7, true},
		{"S07", "s", 7, true},
		{"S.07", "S.", 7, true},
		{"0123", "", 123, true},
		{"T07", "S", 0, false},
		{"S07\n", "S", 0, false},
		{"S", "S", 0, false},
		{"S0x", "S", 0, false},
		{"xS07", "S", 0, false},
		{"SX07", "S.", 0, false},
	} {
		n, ok := ParseID(tc.id, tc.prefix)
		if n != tc.want || ok != tc.ok {
			t.Errorf("ParseID(%q, %q) = %d, %v; want %d, %v", tc.id, tc.prefix, n, ok, tc.want, tc.ok)
		}
	}

	for _, tc := range []struct {
		prefix        string
		number, width int
		want          string
	}{{"S", 7, 2, "S07"}, {"S", 123, 2, "S123"}, {"S", 7, 0, "S7"}, {"", 7, 3, "007"}} {
		if got := FormatID(tc.prefix, tc.number, tc.width); got != tc.want {
			t.Errorf("FormatID(%q, %d, %d) = %q, want %q", tc.prefix, tc.number, tc.width, got, tc.want)
		}
	}

	siblings := []model.Index{*index("S", 5), *index("T", 10), *index("s", 9), *index("S", 7), *index("", 4)}
	for _, tc := range []struct {
		prefix string
		want   int
	}{{"S", 9}, {"t", 10}, {"", 4}, {"U", 0}} {
		if got := FloorFrom(siblings, tc.prefix); got != tc.want {
			t.Errorf("FloorFrom(siblings, %q) = %d, want %d", tc.prefix, got, tc.want)
		}
	}
	if got := FloorFrom(nil, "S"); got != 0 {
		t.Errorf("FloorFrom(nil, \"S\") = %d, want 0", got)
	}
}

// TestIds_Provisional_PrefixHexSkipsTaken covers a provisional id: the prefix,
// an underscore and 3 bytes as 6 lowercase hex digits. A draw an item holds,
// also in another case, or one already drawn is skipped. The index is not
// changed, and ParseID does not count the id.
func TestIds_Provisional_PrefixHexSkipsTaken(t *testing.T) {
	for _, tc := range []struct {
		name  string
		items []string
		drawn []string
		draws []byte
		want  string
	}{
		{"first draw", nil, nil, []byte{0x3f, 0x9a, 0x2c}, "S_3f9a2c"},
		{"item holds draw in another case", []string{"S_3F9A2C"}, nil,
			[]byte{0x3f, 0x9a, 0x2c, 0x00, 0x00, 0x01}, "S_000001"},
		{"draw already drawn", nil, []string{"S_3f9a2c"},
			[]byte{0x3f, 0x9a, 0x2c, 0x00, 0x00, 0x02}, "S_000002"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ix := index("S", 7, tc.items...)
			got, err := Provisional(ix, tc.drawn, bytes.NewReader(tc.draws))
			if err != nil || got != tc.want {
				t.Fatalf("Provisional = %q, %v; want %q, nil", got, err, tc.want)
			}
			if ix.NextID != 7 || len(ix.Items) != len(tc.items) {
				t.Errorf("index changed: next_id %d, %d items; want 7, %d", ix.NextID, len(ix.Items), len(tc.items))
			}
			if _, ok := ParseID(got, "S"); ok {
				t.Errorf("ParseID(%q) counted the provisional id", got)
			}
		})
	}
}

// TestIds_Provisional_Refusals: an unusable prefix is refused as RequireValid
// refuses it, and a read that runs short is code io; neither draws an id.
func TestIds_Provisional_Refusals(t *testing.T) {
	if _, err := Provisional(index("", 7), nil, bytes.NewReader([]byte{1, 2, 3})); err == nil {
		t.Fatal("Provisional with an empty prefix succeeded")
	} else {
		var se *serr.SlicerError
		if !errors.As(err, &se) || se.Code != "bad_id" {
			t.Errorf("empty prefix: error = %v, want code bad_id", err)
		}
	}
	_, err := Provisional(index("S", 7), nil, io.LimitReader(bytes.NewReader([]byte{1, 2, 3}), 2))
	var se *serr.SlicerError
	if !errors.As(err, &se) || se.Code != "io" {
		t.Errorf("short read: error = %v, want code io", err)
	}
}

// TestCheckPrefixChange_SharpS_BadID covers ids.py check_prefix_change with
// sharp-s: casefold("ß") == casefold("SS") is true, so the case check passes
// and the error code is bad_id (because "ß00" is not a valid Go id), not
// usage.
func TestCheckPrefixChange_SharpS_BadID(t *testing.T) {
	err := CheckPrefixChange(index("SS", 1), "ß")
	wantError(t, "CheckPrefixChange(index('SS', 1), 'ß')", err, "bad_id", "'ß00' is not a usable id: an id must start with a letter or digit and contain only letters, digits, '.', '-' and '_', and never '..'")
}

// TestFloorFrom_SharpSMatches verifies FloorFrom matches sharp-s ß against
// prefix SS, matching Python's casefold semantics.
func TestFloorFrom_SharpSMatches(t *testing.T) {
	// Before fix: EqualFold("ß", "SS") = false, so SS's next_id is not seen.
	// After fix: Casefold("ß") == Casefold("SS") = true, floor is 9.
	siblings := []model.Index{*index("SS", 9), *index("T", 5)}
	got := FloorFrom(siblings, "ß")
	if got != 9 {
		t.Errorf("FloorFrom(siblings, 'ß') = %d, want 9", got)
	}
}

// TestRefuseCaseClash_SharpS verifies refuseCaseClash detects a clash when
// sharp-s casefolds to match an existing id.
func TestRefuseCaseClash_SharpS(t *testing.T) {
	ix := index("SS", 2, "SS01")
	err := refuseCaseClash(ix, "ß01")
	if err == nil {
		t.Error("refuseCaseClash: expected case_collision error for sharp-s clash")
		return
	}
	var se *serr.SlicerError
	if !errors.As(err, &se) || se.Code != "case_collision" {
		t.Errorf("refuseCaseClash: error = %v, want case_collision", err)
	}
}

// TestIds_IsProvisional_FormOnly: a provisional id is the index's prefix (without
// case), an underscore and 6 hex digits, and nothing else.
func TestIds_IsProvisional_FormOnly(t *testing.T) {
	ix := index("S", 7)
	for _, id := range []string{"S_3f9a2c", "s_3F9A2C"} {
		if !IsProvisional(ix, id) {
			t.Errorf("IsProvisional(%q) = false, want true", id)
		}
	}
	for _, id := range []string{"S_3f9a2", "S_3f9a2cd", "S_zzzzzz", "S0010", "T_3f9a2c", ""} {
		if IsProvisional(ix, id) {
			t.Errorf("IsProvisional(%q) = true, want false", id)
		}
	}
}

// TestIds_RewriteMentions_WholeIdOnly: only whole-id mentions of a map key are
// replaced; a longer token or a longer word that starts with the key is not.
func TestIds_RewriteMentions_WholeIdOnly(t *testing.T) {
	from := map[string]string{"S_3f9a2c": "S0042"}
	if got, want := RewriteMentions("see S_3f9a2c, and (S_3f9a2c).", from), "see S0042, and (S0042)."; got != want {
		t.Errorf("RewriteMentions = %q; want %q", got, want)
	}
	for _, text := range []string{"S_3f9a2cd", "xS_3f9a2c", "S_000001"} {
		if got := RewriteMentions(text, from); got != text {
			t.Errorf("RewriteMentions(%q) = %q; want it unchanged", text, got)
		}
	}
	if got := RewriteMentions("see S_3f9a2c", nil); got != "see S_3f9a2c" {
		t.Errorf("RewriteMentions with no map = %q; want it unchanged", got)
	}
}
