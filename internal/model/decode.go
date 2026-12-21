package model

import (
	"fmt"
	"strconv"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
)

// reader shares its first error with children so malformed objects never panic.
type reader struct {
	obj jsonio.Object
	err *error
}

func corrupt(message string) error { return &serr.SlicerError{Code: "corrupt", Message: message} }
func read(v jsonio.Value) reader   { var err error; return child(v, &err) }
func child(v jsonio.Value, err *error) reader {
	o, ok := v.(jsonio.Object)
	if !ok && *err == nil {
		*err = corrupt("expected an object")
	}
	return reader{o, err}
}
func (r reader) fail(s string) {
	if *r.err == nil {
		*r.err = corrupt(s)
	}
}
func (r reader) get(k string) jsonio.Value {
	for _, p := range r.obj {
		if p.Key == k {
			return p.Value
		}
	}
	return nil
}
func (r reader) text(k, def string) string {
	v := r.get(k)
	if v == nil {
		return def
	}
	s, ok := v.(jsonio.String)
	if !ok {
		r.fail(k + " must be a string")
	}
	return string(s)
}

// untyped returns the stored value of k, whatever its type, or "" when k is
// missing: Python's d.get(k, "") with no type check.
func (r reader) untyped(k string) jsonio.Value {
	if v := r.get(k); v != nil {
		return v
	}
	return jsonio.String("")
}
func (r reader) required(k string) string {
	if r.get(k) == nil {
		r.fail(k + " is required")
	}
	return r.text(k, "")
}
func (r reader) array(k string) jsonio.Array {
	v := r.get(k)
	if v == nil {
		return jsonio.Array{}
	}
	a, ok := v.(jsonio.Array)
	if !ok {
		r.fail(k + " must be an array")
	}
	return a
}
func (r reader) texts(k string) []string {
	out := []string{}
	for _, v := range r.array(k) {
		s, ok := v.(jsonio.String)
		if !ok {
			r.fail(k + " must contain strings")
		}
		out = append(out, string(s))
	}
	return out
}
func (r reader) object(k string) reader {
	v := r.get(k)
	if v == nil {
		v = jsonio.Object{}
	}
	return child(v, r.err)
}
func (r reader) integer(k string, def int, strict bool) int {
	v := r.get(k)
	if v == nil {
		return def
	}
	var s string
	switch n := v.(type) {
	case jsonio.Number:
		s = string(n)
	case jsonio.Int:
		return int(n)
	case jsonio.String:
		if !strict {
			s = string(n)
		}
	case jsonio.Bool:
		if !strict {
			if n {
				return 1
			}
			return 0
		}
	}
	n, e := strconv.Atoi(s)
	if e != nil {
		r.fail(k + " must be an integer")
	}
	return n
}
func (r reader) optional(k string, min, max int, strict bool) *int {
	v := r.get(k)
	if v == nil {
		return nil
	}
	if _, ok := v.(jsonio.Null); ok {
		return nil
	}
	n := r.integer(k, 0, strict)
	if n < min || (max > 0 && n > max) {
		r.fail(k + " outside allowed range")
	}
	return &n
}
func (r reader) boolean(k string) bool {
	switch v := r.get(k).(type) {
	case nil, jsonio.Null:
		return false
	case jsonio.Bool:
		return bool(v)
	case jsonio.String:
		return len(v) > 0
	case jsonio.Array:
		return len(v) > 0
	case jsonio.Object:
		return len(v) > 0
	case jsonio.Number:
		return string(v) != "0"
	case jsonio.Int:
		return v != 0
	}
	return false
}

func SectionFromDict(v jsonio.Value) (*Section, error) {
	r := read(v)
	s := &Section{r.required("heading"), r.text("body", "")}
	return s, *r.err
}
func SliceFromDict(v jsonio.Value, marker string) (*Slice, error) {
	r := read(v)
	s := &Slice{ID: r.required("id"), Title: r.required("title"), Lead: r.texts("lead"), FindingsNote: r.text("findings_note", ""), Size: r.text("size", ""), Flags: r.texts("flags"), TreesNote: r.text("trees_note", ""), TreesPlural: r.boolean("trees_plural"), Notes: r.texts("notes")}
	if v := r.get("depends_note"); v != nil {
		if _, null := v.(jsonio.Null); !null {
			text := r.text("depends_note", "")
			s.DependsNote = &text
		}
	}
	for _, v := range r.array("sections") {
		section, e := SectionFromDict(v)
		if e != nil {
			r.fail(e.Error())
		}
		s.Sections = append(s.Sections, *section)
	}
	// A stored boundary that is not a string, null included, fails as in
	// Python, which raises TypeError there; Go reports it as corrupt.
	if r.get("boundary") != nil {
		s.Boundary = r.text("boundary", "")
	} else {
		s.Boundary = ExtractBoundary(s.Sections, marker, nil)
	}
	return s, *r.err
}
func NoteRecordFromDict(v jsonio.Value) (*NoteRecord, error) {
	r := read(v)
	n := &NoteRecord{ID: r.required("id"), Kind: r.required("kind"), Text: r.required("text"), CreatedAt: r.required("created_at"), Attempt: r.optional("attempt", 0, 0, true), By: r.text("by", ""), VerifiedBy: r.text("verified_by", ""), VerifiedAt: r.text("verified_at", ""), StaleAfter: r.text("stale_after", ""), RetractedBy: r.text("retracted_by", ""), RetractedAt: r.text("retracted_at", ""), RetractedReason: r.text("retracted_reason", "")}
	if n.ID == "" {
		r.fail("note id must not be empty")
	}
	return n, *r.err
}
func ReadinessFromDict(v jsonio.Value) (*Readiness, error) {
	r := read(v)
	ready := &Readiness{r.text("by", ""), r.text("at", ""), r.text("note", ""), r.text("digest", "")}
	if ready.By == "" || ready.Digest == "" {
		r.fail("readiness needs by and digest")
	}
	return ready, *r.err
}
func ItemFromDict(v jsonio.Value) (*Item, error) {
	r := read(v)
	f := r.object("fields")
	i := &Item{ID: r.required("id"), Title: r.required("title"), ShortTitle: r.untyped("short_title"), Status: r.required("status"), HasSlice: r.boolean("has_slice"), DependsOn: r.texts("depends_on"), Size: f.untyped("size"), Flags: f.texts("flags"), Trees: f.texts("trees"), TreesLiteral: f.boolean("trees_literal"), Findings: f.untyped("findings"), DiscoveredFrom: f.text("discovered_from", ""), Parent: f.text("parent", ""), Cites: f.texts("cites"), Key: f.text("key", ""), PassKey: f.text("pass", ""), Wave: f.optional("wave", 1, 0, true), Group: f.text("group", ""), Reason: f.text("reason", ""), Importance: f.integer("importance", 2, false), Urgency: f.integer("urgency", 2, false), Effort: f.optional("effort", 1, 3, false), Attempts: f.integer("attempts", 0, true)}
	if i.Attempts < 0 {
		r.fail("attempts must be non-negative")
	}
	if r.get("note_records") != nil {
		for _, v := range r.array("note_records") {
			n, e := NoteRecordFromDict(v)
			if e != nil {
				r.fail(e.Error())
			}
			i.NoteRecords = append(i.NoteRecords, *n)
		}
	} else {
		for n, text := range r.texts("notes") {
			i.NoteRecords = append(i.NoteRecords, NoteRecord{ID: fmt.Sprintf("%s:legacy:%d", i.ID, n), Text: text})
		}
	}
	if v := r.get("claim"); v != nil {
		if _, null := v.(jsonio.Null); !null {
			c := child(v, r.err)
			i.ClaimOwner = c.text("owner", "")
			i.ClaimAt = c.text("at", "")
			if (i.ClaimOwner == "") != (i.ClaimAt == "") {
				r.fail("claim needs both owner and time")
			}
		}
	}
	if v := r.get("readiness"); v != nil {
		ready, e := ReadinessFromDict(v)
		if e != nil {
			r.fail(e.Error())
		}
		i.Readiness = ready
	}
	return i, *r.err
}

var catalogKinds = []string{"goal", "non_goal", "requirement", "constraint", "decision", "assumption"}

func knownKind(k string) bool {
	for _, v := range catalogKinds {
		if k == v {
			return true
		}
	}
	return false
}
func CatalogRecordFromDict(v jsonio.Value) (*CatalogRecord, error) {
	r := read(v)
	c := &CatalogRecord{r.required("id"), r.text("kind", ""), r.required("title"), r.text("body", ""), r.text("status", "active"), r.text("reason", ""), r.text("successor", "")}
	if !knownKind(c.Kind) {
		r.fail("unknown catalog kind")
	}
	if c.Status != "active" && c.Status != "retired" {
		r.fail("unknown catalog status")
	}
	return c, *r.err
}
func CatalogFromDict(v jsonio.Value) (*Catalog, error) {
	if v == nil {
		v = jsonio.Object{}
	}
	if _, ok := v.(jsonio.Null); ok {
		v = jsonio.Object{}
	}
	r := read(v)
	c := &Catalog{NextID: r.integer("next_id", 1, false), IDPrefix: r.text("id_prefix", "C"), IDWidth: r.integer("id_width", 2, false)}
	if c.IDPrefix == "" {
		r.fail("catalog id_prefix must not be empty")
	}
	for _, v := range r.array("records") {
		record, e := CatalogRecordFromDict(v)
		if e != nil {
			r.fail(e.Error())
		}
		c.Records = append(c.Records, *record)
	}
	return c, *r.err
}
func PassInfoFromDict(v jsonio.Value) (*PassInfo, error) {
	r := read(v)
	p := &PassInfo{r.required("key"), r.text("heading", ""), r.text("intro", ""), r.text("outro", "")}
	return p, *r.err
}
func IndexFromDict(v jsonio.Value) (*Index, error) {
	r := read(v)
	version := r.integer("version", inlineLayout, false)
	if *r.err != nil {
		return nil, *r.err
	}
	if version > SchemaVersion {
		return nil, &serr.SlicerError{Code: "schema_too_new", Message: fmt.Sprintf("index.json schema %d is newer than %d; Upgrade slicer", version, SchemaVersion)}
	}
	i := &Index{Version: version, IDPrefix: r.text("id_prefix", "S"), IDWidth: r.integer("id_width", 2, false), NextID: r.integer("next_id", 1, false), Preamble: r.text("preamble", ""), Epilogue: r.text("epilogue", ""), Goals: r.text("goals", ""), NonGoals: r.text("non_goals", "")}
	for _, v := range r.array("passes") {
		p, e := PassInfoFromDict(v)
		if e != nil {
			r.fail(e.Error())
		}
		i.Passes = append(i.Passes, *p)
	}
	for _, v := range r.array("items") {
		if i.Split() {
			// A split index names its item; the row is in the item's own file,
			// which the store reads (store.LoadItems).
			id, ok := v.(jsonio.String)
			if !ok {
				r.fail("items must contain ids")
				break
			}
			i.Items = append(i.Items, Item{ID: string(id)})
			continue
		}
		item, e := ItemFromDict(v)
		if e != nil {
			r.fail(e.Error())
		}
		i.Items = append(i.Items, *item)
	}
	catalog, e := CatalogFromDict(r.get("catalog"))
	if e != nil {
		r.fail(e.Error())
	}
	i.Catalog = *catalog
	return i, *r.err
}
func LogEntryFromDict(v jsonio.Value) (*LogEntry, error) {
	r := read(v)
	l := &LogEntry{r.required("when"), r.required("item"), r.required("action"), r.text("from", ""), r.text("to", ""), r.text("note", ""), r.text("by", "")}
	return l, *r.err
}
