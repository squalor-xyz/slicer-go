// Package sync is the Go port of Python slicer/sync.py: it rewrites the
// derived lines that config sync.targets name in project documents slicer
// does not otherwise own.
//
// Each target names a file (relative to the project root), a regular
// expression (multiline: ^ and $ match at line ends), the number of matches
// it must find (count, default 1) and a template that may use {{next}},
// {{later}}, {{count}}, {{open}} and {{done}}. Every match, not its whole
// line, is replaced by the expanded template, taken literally; nothing else
// in the file changes but its line endings (see below).
//
// {{count}} is the number of rows; {{open}} and {{done}} count the rows whose
// status is open_status or done_status, exclude flags or not.
//
// {{next}} is pointers.next_format expanded with {{id}} and {{title}} (the
// short title when set) of the first row in table order whose status is
// open_status and that has no exclude flag, or pointers.next_empty as written
// when there is none. It deliberately differs from `slicer next`: it does not
// rank, and it names a blocked or held row. {{later}} summarises the
// pointers.later groups (see LaterPointer).
//
// Check and Sync split planning from writing. Check plans every target
// against the files on disk and writes nothing. Sync plans and writes each
// target in turn, so a later target on the same file sees an earlier one's
// write, and a failure leaves the earlier writes in place. For each target, in
// Python's order: a stat error Python's Path.is_file ignores (ENOENT, ENOTDIR,
// EBADF, ELOOP, and on Windows ERROR_NOT_READY 21, ERROR_INVALID_NAME 123 and
// ERROR_CANT_RESOLVE_FILENAME 1921) or a non-regular file is a stale plan
// ("file not found") and is never created; any other stat error (EACCES, for
// one) is code io; a match count other than count is code config; an unknown
// placeholder in a pointer or the template is code render; a file the template
// would change is stale ("line is stale"). As Python's
// read_text and write_text(newline="\n") do, a file is read with universal
// newlines (CRLF and a lone CR become LF), compared in that form, so a current
// CRLF file is not stale, and written with LF only. The write is not atomic.
package sync
