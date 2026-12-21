// Package model ports Python slicer/model.py: Item, NoteRecord, Readiness,
// Slice and its ordered Sections, Index (schema 11), Catalog, PassInfo and
// LogEntry.
//
// Each type's ToDict emits members in the order of the Python to_dict, so
// jsonio.Encode of a decoded file reproduces its bytes. Item has two forms:
// PersistedDict is what an item stores: its own file in a split index, its
// array entry in an inline one. ToDict is the public form, which
// adds derived notes strings, note trust, release_target and an explicit
// null wave.
//
// The FromDict decoders lift older schemas in memory without writing:
// legacy notes strings become NoteRecords with ids ID:legacy:N, a missing
// slice boundary is taken from the first paragraph that starts with the
// marker, and absent catalog, cites, parent, readiness and retraction fields
// load empty. An index whose version exceeds SchemaVersion fails with
// schema_too_new; malformed input fails with corrupt. As in Python, an item's
// short_title, fields.size and fields.findings are not type-checked: Item
// keeps whatever JSON value is stored (jsonio.Value) and writes it back
// unchanged. A slice boundary that is present but not a string, null
// included, fails with corrupt where Python raises TypeError.
//
// SpecDigest and ReadinessOf/ReadinessReason are derived on read and never
// stored beyond the digest a readiness record carries.
package model
