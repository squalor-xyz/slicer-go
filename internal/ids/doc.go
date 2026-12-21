// Package ids is the Go port of the id rules in Python slicer/ids.py.
//
// IsValid and RequireValid port is_valid and require_valid: an id becomes a
// filename and a markdown link target, so it must start with an ASCII letter
// or digit, hold only ASCII letters, digits, '.', '-' and '_', and never
// contain "..". As with Python's ID_RE and re.match, one final newline is
// accepted. RequireValid refuses any other id with code bad_id, naming the id
// as Python repr() writes it.
//
// Ids are never reused, so allocation reads the index's next_id high-water
// mark rather than counting the items that exist now. FormatID, ParseID,
// FloorFrom, FormatNext, Allocate and CheckPrefixChange port format_id,
// parse_id, floor_from, format_next, allocate and check_prefix_change.
// Provisional has no Python counterpart: it draws the id a linked git worktree
// files for a new item, the prefix, an underscore and 6 hex digits (adj 10),
// which ParseID does not count, so next_id does not move. A prefix compares
// without case, so S07 and s07 are one scheme, and a prefix
// may only change its case. Comparisons without case use Go's simple Unicode
// case folding where Python uses str.casefold, and ParseID reads ASCII digits
// that fit in an int where Python's \d and int() take any decimal digits of
// any size. The two differ only for text no valid id holds and for numbers
// too large for an int, which ParseID does not count. high_water and slug
// are not ported yet.
//
// IsProvisional reports whether an id has the form Provisional draws, in the
// index's scheme, so renumber can find the ids to replace. RewriteMentions
// replaces whole-id mentions of a map of old ids to new ones, in sorted key
// order; it is the text step of renumber, and a longer token that merely
// starts with an old id is left alone.
//
// StartingNumber ports starting_number: it checks the starting id of `slicer
// init --id`, with Python's messages: it must be usable, then be exactly what
// FormatID writes for its
// number (S7 and T.0042 at width 3 are refused, S100 at width 2 is taken).
// Otherwise it is bad_id "... is not an id of this scheme; expected the form
// ..." naming the id's own number in that form, or 1. A number too large for
// an int, which Python accepts, is refused.
package ids
