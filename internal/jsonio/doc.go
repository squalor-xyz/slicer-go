// Package jsonio is the Go port of Python slicer/jsonio.py: deterministic,
// ordered JSON and atomic, durable file writes.
//
// Encode writes a Value byte for byte as Python's
// json.dumps(obj, ensure_ascii=False, indent=2) does, plus one trailing
// newline: one item per line with a two-space indent per level, "," after
// each item but the last, ": " after keys, "{}" and "[]" for empty containers, non-ASCII text
// kept as it is, and control characters escaped as \b \f \n \r \t or \u00xx.
// Floats use Python's repr digits. Object keeps member order; nothing is
// sorted.
//
// Decode parses JSON into the same Value types, keeping key order and the text
// of each number (Number), so that decoding a file Encode wrote and encoding
// it again gives the same bytes. Encoding a Number gives what Python writes
// after json.loads of that text.
//
// WriteAtomic and WriteJSON create missing parent directories, then replace
// the file through a temporary file in the same directory: write, fsync
// (F_FULLFSYNC on macOS), rename, then fsync of the directory. AppendJSONL appends one log record as Python's
// json.dumps(obj, ensure_ascii=False) writes it (one line, ", " and ": "
// separators) plus a newline, creating missing parent directories; as in
// Python, the append is not fsynced.
//
// testdata/gen.py produces the golden files with Python's json module;
// TestGoldens_MatchPythonGenerator checks them when python3 is available.
package jsonio
