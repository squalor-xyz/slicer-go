package ids

import (
	"errors"
	"strings"
	"testing"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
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
