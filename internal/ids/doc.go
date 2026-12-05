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
// parse_id, floor_from, format_next, allocate and check_prefix_change. A
// prefix compares without case, so S07 and s07 are one scheme, and a prefix
// may only change its case. Comparisons without case use Go's simple Unicode
// case folding where Python uses str.casefold, and ParseID reads ASCII digits
// that fit in an int where Python's \d and int() take any decimal digits of
// any size. The two differ only for text no valid id holds and for numbers
// too large for an int, which ParseID does not count. starting_number,
// high_water and slug are not ported yet.
package ids
