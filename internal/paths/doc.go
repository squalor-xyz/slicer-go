// Package paths is the Go port of Python slicer/paths.py: the project paths a
// section body names in backticks, so two items can be compared by file.
//
// The package is pure: text in, values out, no I/O and no check that a path
// exists. Which section holds the paths belongs to the project
// (files_section); callers pass its body and the project's root names.
//
// Extract lists the backticked paths in a body, first appearance first, each
// once. A span is trimmed of surrounding whitespace; a span holding a space,
// quote or bracket is not a path. A :N, :N-M, :~N or :~N-M line anchor is
// dropped. A token needs a slash plus a file extension, a trailing slash, or
// a first component among the root names together with a slash or an
// extension; a leading "./" marks a path outright and is not part of the
// name. BadAnchors reports each span whose anchor makes Extract drop a path
// (":L12", ":12:30", "::Cls", a comma list), with that path; a URL is not
// reported. PathToken applies the rule to one word.
//
// Python's \w and \d are Unicode classes; the port uses letters, numbers and
// '_' for \w and decimal digits for \d.
package paths
