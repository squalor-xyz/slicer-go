package ids

import (
	"encoding/hex"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
)

// idPattern is Python's ID_RE, ^[A-Za-z0-9][A-Za-z0-9._-]*$, used with
// re.match. Python's $ also matches before one final newline, so "S01\n"
// passes there; \n?\z keeps that behaviour.
var idPattern = regexp.MustCompile(`\A[A-Za-z0-9][A-Za-z0-9._-]*\n?\z`)

// IsValid reports whether id can safely be a filename and a markdown link
// target: it starts with an ASCII letter or digit, holds only ASCII letters,
// digits, '.', '-' and '_', and never contains "..".
func IsValid(id string) bool {
	return idPattern.MatchString(id) && !strings.Contains(id, "..")
}

// RequireValid refuses an id IsValid rejects, with code bad_id.
func RequireValid(id string) error {
	if IsValid(id) {
		return nil
	}
	return &serr.SlicerError{Code: "bad_id", Message: repr(id) +
		" is not a usable id: an id must start with a letter or digit and contain only letters, digits, '.', '-' and '_', and never '..'"}
}

// repr returns s as Python repr() writes a str.
func repr(s string) string {
	quote := byte('\'')
	if strings.Contains(s, "'") && !strings.Contains(s, "\"") {
		quote = '"'
	}
	b := []byte{quote}
	for _, r := range s {
		switch {
		case r == '\\':
			b = append(b, `\\`...)
		case r == rune(quote):
			b = append(b, '\\', quote)
		case r == '\t':
			b = append(b, `\t`...)
		case r == '\n':
			b = append(b, `\n`...)
		case r == '\r':
			b = append(b, `\r`...)
		case unicode.IsPrint(r):
			b = utf8.AppendRune(b, r)
		case r < 0x100:
			b = fmt.Appendf(b, `\x%02x`, r)
		case r < 0x10000:
			b = fmt.Appendf(b, `\u%04x`, r)
		default:
			b = fmt.Appendf(b, `\U%08x`, r)
		}
	}
	return string(append(b, quote))
}

// FormatID writes number after prefix, zero-padded to width digits, as
// format_id's f"{prefix}{number:0{width}d}".
func FormatID(prefix string, number, width int) string {
	return fmt.Sprintf("%s%0*d", prefix, width, number)
}

// FloorFrom returns the largest NextID among the sibling indexes whose
// prefix equals prefix without case, or 0, as floor_from. Sibling checkouts
// hand out ids from their own next_id; starting above them avoids filing two
// items under one id.
func FloorFrom(indexes []model.Index, prefix string) int {
	floor := 0
	for _, ix := range indexes {
		if pytext.Casefold(ix.IDPrefix) == pytext.Casefold(prefix) && ix.NextID > floor {
			floor = ix.NextID
		}
	}
	return floor
}

// FormatNext returns the id Allocate would hand out next, without consuming
// it, as format_next: max(NextID, floor) formatted with the index's prefix and
// width. It refuses, in this order, an invalid id (bad_id), an id an item
// already has (corrupt: next_id fell below an id handed out) and an id that
// differs from an item's only in case (case_collision).
func FormatNext(index *model.Index, floor int) (string, error) {
	number := max(index.NextID, floor)
	newID := FormatID(index.IDPrefix, number, index.IDWidth)
	if err := RequireValid(newID); err != nil {
		return "", err
	}
	if hasID(index, newID) {
		return "", &serr.SlicerError{Code: "corrupt", Message: fmt.Sprintf(
			"next_id (%d) would reuse the existing id %s; the index is inconsistent -- run `slicer verify`", number, newID)}
	}
	if err := refuseCaseClash(index, newID); err != nil {
		return "", err
	}
	return newID, nil
}

// hasID reports whether an item of index has exactly id, as index.get.
func hasID(index *model.Index, id string) bool {
	for i := range index.Items {
		if index.Items[i].ID == id {
			return true
		}
	}
	return false
}

// refuseCaseClash refuses newID when an item's id equals it without case, as
// _refuse_case_clash, naming the first such item. The two would be one file
// on a case-insensitive filesystem.
func refuseCaseClash(index *model.Index, newID string) error {
	for i := range index.Items {
		if clash := index.Items[i].ID; pytext.Casefold(clash) == pytext.Casefold(newID) {
			return &serr.SlicerError{Code: "case_collision", Message: fmt.Sprintf(
				"id %s differs from %s only in case; on a case-insensitive filesystem they would be the same file", newID, clash)}
		}
	}
	return nil
}

// ParseID returns the number in itemID when itemID is prefix, compared without
// case, followed by digits and nothing else, as parse_id's re.fullmatch. S07
// and s07 are one scheme because a prefix can only change its case.
func ParseID(itemID, prefix string) (int, bool) {
	m := regexp.MustCompile(`(?i)\A` + regexp.QuoteMeta(prefix) + `([0-9]+)\z`).FindStringSubmatch(itemID)
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, false
	}
	return n, true
}

// HighWater is one above the largest number among the ids of prefix, or 1,
// as Python's ids.high_water.
func HighWater(list []string, prefix string) int {
	water := 1
	for _, id := range list {
		if n, ok := ParseID(id, prefix); ok && n+1 > water {
			water = n + 1
		}
	}
	return water
}

// StartingNumber, Python's starting_number, returns the number of the
// starting id `slicer init --id` gives. The id must be usable (RequireValid)
// and be exactly what FormatID writes for its number under prefix and width,
// so S7 and T.0042 at width 3 are refused while S100 at width 2 is taken. An
// id of another form is bad_id "... is not an id of this scheme; expected the
// form ..." naming its own number in that form, or number 1 when it has none.
func StartingNumber(id, prefix string, width int) (int, error) {
	if err := RequireValid(id); err != nil {
		return 0, err
	}
	n, ok := ParseID(id, prefix)
	if ok && FormatID(prefix, n, width) == id {
		return n, nil
	}
	if !ok {
		n = 1
	}
	return 0, &serr.SlicerError{Code: "bad_id", Message: fmt.Sprintf(
		"%s is not an id of this scheme; expected the form %s (prefix %s, width %d)",
		repr(id), FormatID(prefix, n, width), repr(prefix), width)}
}

// Allocate returns an id for a new item, as allocate. With explicit nil it
// takes FormatNext(index, floor) and sets NextID to max(NextID, floor)+1. An
// explicit id is taken as given once it is valid, no item has it and no item
// has it in another case; floor does not apply, and NextID rises to one above
// its number only when it is of the index's scheme and at or above NextID.
// Ids are never reused, so NextID never goes down. A refusal leaves index
// unchanged.
func Allocate(index *model.Index, explicit *string, floor int) (string, error) {
	if explicit != nil {
		id := *explicit
		if err := RequireValid(id); err != nil {
			return "", err
		}
		if hasID(index, id) {
			return "", &serr.SlicerError{Code: "already_exists", Message: fmt.Sprintf(
				"id %s already exists; ids are never reused", id)}
		}
		if err := refuseCaseClash(index, id); err != nil {
			return "", err
		}
		if n, ok := ParseID(id, index.IDPrefix); ok && n >= index.NextID {
			index.NextID = n + 1
		}
		return id, nil
	}
	newID, err := FormatNext(index, floor)
	if err != nil {
		return "", err
	}
	index.NextID = max(index.NextID, floor) + 1
	return newID, nil
}

// Provisional returns a provisional id for a new item, as adj 10 defines it: the
// index's prefix, an underscore and 3 bytes read from random as 6 lowercase
// hex digits, so S_3f9a2c. It draws again while an item's id or an entry of
// drawn equals the result without case. An unusable prefix is refused as
// RequireValid refuses it, and a failed read is code io. It changes nothing
// in index: ParseID never counts the result, so next_id does not move.
func Provisional(index *model.Index, drawn []string, random io.Reader) (string, error) {
	if err := RequireValid(index.IDPrefix + "_000000"); err != nil {
		return "", err
	}
	for {
		var b [3]byte
		if _, err := io.ReadFull(random, b[:]); err != nil {
			return "", &serr.SlicerError{Code: "io", Message: "cannot draw a provisional id: " + err.Error()}
		}
		id := index.IDPrefix + "_" + hex.EncodeToString(b[:])
		if !provisionalTaken(index, drawn, id) {
			return id, nil
		}
	}
}

// provisionalTaken reports whether id equals an item's id or an entry of drawn
// without case.
func provisionalTaken(index *model.Index, drawn []string, id string) bool {
	folded := pytext.Casefold(id)
	for i := range index.Items {
		if pytext.Casefold(index.Items[i].ID) == folded {
			return true
		}
	}
	for _, d := range drawn {
		if pytext.Casefold(d) == folded {
			return true
		}
	}
	return false
}

// IsProvisional reports whether id is a provisional id of index's scheme, the
// form Provisional draws: the index's prefix without case, an underscore and 6
// hex digits, and nothing else. The prefix is cut at the last underscore, so a
// prefix that holds one still matches.
func IsProvisional(index *model.Index, id string) bool {
	at := strings.LastIndex(id, "_")
	if at < 0 || len(id)-at-1 != 6 || pytext.Casefold(id[:at]) != pytext.Casefold(index.IDPrefix) {
		return false
	}
	for _, c := range id[at+1:] {
		if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
			return false
		}
	}
	return true
}

// RewriteMentions returns text with each whole-id mention of a key of fromTo
// replaced by its value. A key is a mention where a word boundary lies on both
// sides, as queries' mentions tests it, so S_3f9a2c is not a mention inside
// S_3f9a2cd or xS_3f9a2c. The keys are tried in sorted order, so the output is
// the same on every run; text with no key in it comes back unchanged.
func RewriteMentions(text string, fromTo map[string]string) string {
	if len(fromTo) == 0 {
		return text
	}
	keys := slices.Sorted(maps.Keys(fromTo))
	var b strings.Builder
	last := 0
	for at := 0; at < len(text); {
		matched := ""
		for _, key := range keys {
			if key != "" && strings.HasPrefix(text[at:], key) && wholeWord(text, at, key) {
				matched = key
				break
			}
		}
		if matched == "" {
			_, size := utf8.DecodeRuneInString(text[at:])
			at += size
			continue
		}
		b.WriteString(text[last:at])
		b.WriteString(fromTo[matched])
		at += len(matched)
		last = at
	}
	b.WriteString(text[last:])
	return b.String()
}

// wholeWord reports whether key, which occurs at s[at:], has a word boundary
// on both sides: the rune before it and the rune after it differ in word-ness
// from its first and last runes.
func wholeWord(s string, at int, key string) bool {
	first, _ := utf8.DecodeRuneInString(key)
	last, _ := utf8.DecodeLastRuneInString(key)
	before, after := rune(-1), rune(-1)
	if at > 0 {
		before, _ = utf8.DecodeLastRuneInString(s[:at])
	}
	if end := at + len(key); end < len(s) {
		after, _ = utf8.DecodeRuneInString(s[end:])
	}
	return isWordRune(before) != isWordRune(first) && isWordRune(last) != isWordRune(after)
}

// isWordRune is Python's word character for str patterns: a letter, a number
// or '_'.
func isWordRune(r rune) bool {
	return r >= 0 && (r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r))
}

// CheckPrefixChange refuses a new id prefix unless it only changes the case
// of the index's current one, as check_prefix_change: an empty prefix and any
// other prefix, including one replacing an empty prefix, are usage errors,
// and the prefix must form a valid id. Every id already handed out must stay
// part of the scheme ParseID counts.
func CheckPrefixChange(index *model.Index, newPrefix string) error {
	if newPrefix == "" {
		return &serr.SlicerError{Code: "usage", Message: "the id prefix may not be empty"}
	}
	if pytext.Casefold(newPrefix) != pytext.Casefold(index.IDPrefix) {
		return &serr.SlicerError{Code: "usage", Message: fmt.Sprintf(
			"id prefix %s is not %s in another case; only the case of a prefix can change once ids exist, because ids are never reused",
			repr(newPrefix), repr(index.IDPrefix))}
	}
	return RequireValid(FormatID(newPrefix, 0, max(index.IDWidth, 1)))
}
