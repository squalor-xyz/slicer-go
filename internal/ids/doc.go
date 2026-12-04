// Package ids is the Go port of the id rules in Python slicer/ids.py.
//
// IsValid and RequireValid port is_valid and require_valid: an id becomes a
// filename and a markdown link target, so it must start with an ASCII letter
// or digit, hold only ASCII letters, digits, '.', '-' and '_', and never
// contain "..". As with Python's ID_RE and re.match, one final newline is
// accepted. RequireValid refuses any other id with code bad_id, naming the id
// as Python repr() writes it. Allocation, parsing and slugs are not ported
// yet.
package ids
