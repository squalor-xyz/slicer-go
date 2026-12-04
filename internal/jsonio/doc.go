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
// Read, HasConflictMarkers and ReadJSONL port Python's read,
// has_conflict_markers and read_jsonl. Read parses the text as Python's
// json.loads(path.read_text(encoding="utf-8")) does, after turning \r\n and \r
// into \n. A state file that is not JSON, or not UTF-8, gives an
// errors.SlicerError with code corrupt, "{path}: not valid JSON: {detail}",
// plus "; it holds merge conflict markers" when it is UTF-8 and has a line
// starting with "<<<<<<< " and one starting with ">>>>>>> ". ReadJSONL splits
// lines as Python's str.splitlines() does, skips lines that are blank after
// str.strip(), returns an empty list for a missing file, gives corrupt
// "{path}: not valid UTF-8: {detail}" for bytes that are not UTF-8, and
// reports a bad line as corrupt "{path}:{n}: not valid JSON: {detail}" with n
// from 1. The detail is the text of Python's json.JSONDecodeError or UnicodeDecodeError;
// TestDetail_MatchesPython checks it against python3 when available. Python
// accepts a \u escape that is a lone surrogate; Decode reports it as
// "Lone surrogate in \u escape", which Python has no text for.
//
// testdata/gen.py produces the golden files with Python's json module;
// TestGoldens_MatchPythonGenerator checks them when python3 is available.
package jsonio
