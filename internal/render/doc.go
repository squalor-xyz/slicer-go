// Package render is the Go port of Python slicer/render.py and
// templates.py: the generated views under .slicer/render/, byte-identical
// to Python's.
//
// Expand substitutes {{key}} placeholders and nothing else; an unknown key is
// code render. Python's \w and \s are Unicode-aware, so a placeholder key is
// letters, numbers and underscores, padded with any Python whitespace.
//
// Plan returns every expected file, keyed by slash path under
// .slicer/render/: ROADMAP.md (from the project's roadmap.md and row.md
// templates), ROADMAP.html (built in, no template) and slices/<ID>.md (from
// slice.md) for each item with a slice body. Each file starts with the
// generated banner carrying RenderFormat. Templates are read from
// .slicer/templates/ through store.State, so a render-first mutation renders
// a template write it holds; a missing one is code state, never a fallback,
// and one that is not UTF-8 is code io. The
// embedded templates/*.md are the defaults Python `slicer init` writes and
// `slicer template reset` restores. When .slicer/relay-roles.json exists,
// Plan also returns RELAY-ROLES.md, the banner and roles.RenderMarkdown of the
// matrix the state holds; a corrupt matrix fails the render with its code.
//
// Compare reads the render directory: a planned file is missing or
// differing, and any other .md or .html file is an orphan when its first
// line is the banner and kept otherwise. A differing file's StaleDetail
// cause is conflict_markers when merge conflict markers appear anywhere in
// the file; otherwise it comes from the render format on its first line
// (unknown_provenance, renderer_format or content). Write writes the missing and differing files and
// deletes orphans, and is not atomic; WriteAtomic restores the directory and
// reports code render when a write fails. `slicer check` reuses Plan and
// Compare.
//
// Python's whitespace (str.split, strip, and re \s) also counts \x1c-\x1f,
// and html.escape spells quotes as &quot; and &#x27;; the helpers in text.go
// keep those rules.
package render
