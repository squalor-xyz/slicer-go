package model

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
)

// SchemaVersion is the index schema this build writes. From splitLayout on, the
// index names its items by id, in order, and each item is stored in its own
// file under items/; before it the items are inline.
const SchemaVersion = 12

// splitLayout is the first schema whose index holds item ids, not item rows.
const splitLayout = 12

// inlineLayout is the schema of an index whose items are inline. An index with
// no version predates the split layout, which is always written with one, so
// it is read as this schema.
const inlineLayout = 11

type Section struct{ Heading, Body string }
type Slice struct {
	ID, Title          string
	Lead               []string
	DependsNote        *string
	FindingsNote, Size string
	Flags              []string
	TreesNote          string
	TreesPlural        bool
	Boundary           string
	Sections           []Section
	Notes              []string
}
type NoteRecord struct {
	ID, Kind, Text, CreatedAt                 string
	Attempt                                   *int
	By, VerifiedBy, VerifiedAt, StaleAfter    string
	RetractedBy, RetractedAt, RetractedReason string
}
type Readiness struct{ By, At, Note, Digest string }

// Item is one index entry. ShortTitle, Size and Findings hold whatever JSON
// value the index stores, as Python's Item.from_dict keeps it unchecked; nil
// means the default "".
type Item struct {
	ID, Title              string
	ShortTitle             jsonio.Value
	Status                 string
	HasSlice               bool
	DependsOn              []string
	NoteRecords            []NoteRecord
	ClaimOwner, ClaimAt    string
	Readiness              *Readiness
	Size                   jsonio.Value
	Flags, Trees           []string
	TreesLiteral           bool
	Findings               jsonio.Value
	DiscoveredFrom, Parent string
	Cites                  []string
	Key, PassKey           string
	Wave                   *int
	Group, Reason          string
	Importance, Urgency    int
	Effort                 *int
	Attempts               int
}
type CatalogRecord struct{ ID, Kind, Title, Body, Status, Reason, Successor string }
type Catalog struct {
	NextID   int
	IDPrefix string
	IDWidth  int
	Records  []CatalogRecord
}
type PassInfo struct{ Key, Heading, Intro, Outro string }
type Index struct {
	Version                   int
	IDPrefix                  string
	IDWidth, NextID           int
	Preamble                  string
	Passes                    []PassInfo
	Items                     []Item
	Epilogue, Goals, NonGoals string
	Catalog                   Catalog
}
type LogEntry struct{ When, Item, Action, From, To, Note, By string }

func member(k string, v jsonio.Value) jsonio.Member { return jsonio.Member{Key: k, Value: v} }
func str(s string) jsonio.String                    { return jsonio.String(s) }
func stringsValue(ss []string) jsonio.Array {
	a := jsonio.Array{}
	for _, s := range ss {
		a = append(a, str(s))
	}
	return a
}
func optionalString(s *string) jsonio.Value {
	if s == nil {
		return jsonio.Null{}
	}
	return str(*s)
}

// untyped writes a value Python keeps unchecked; nil is the default "".
func untyped(v jsonio.Value) jsonio.Value {
	if v == nil {
		return str("")
	}
	return v
}
func optionalInt(n *int) jsonio.Value {
	if n == nil {
		return jsonio.Null{}
	}
	return jsonio.Int(*n)
}

func (s *Section) ToDict() jsonio.Object {
	return jsonio.Object{member("heading", str(s.Heading)), member("body", str(s.Body))}
}
func (s *Slice) ToDict() jsonio.Object {
	sections := jsonio.Array{}
	for _, section := range s.Sections {
		sections = append(sections, section.ToDict())
	}
	return jsonio.Object{member("id", str(s.ID)), member("title", str(s.Title)), member("lead", stringsValue(s.Lead)), member("depends_note", optionalString(s.DependsNote)), member("findings_note", str(s.FindingsNote)), member("size", str(s.Size)), member("flags", stringsValue(s.Flags)), member("trees_note", str(s.TreesNote)), member("trees_plural", jsonio.Bool(s.TreesPlural)), member("boundary", str(s.Boundary)), member("sections", sections), member("notes", stringsValue(s.Notes))}
}
func (s *Slice) Section(h string) *Section {
	for n := range s.Sections {
		if s.Sections[n].Heading == h {
			return &s.Sections[n]
		}
	}
	return nil
}

// ExtractBoundary removes only the first marker paragraph, searching lead first.
// SliceFromDict deliberately scans only sections, matching Python's legacy lift.
func ExtractBoundary(sections []Section, marker string, lead *[]string) string {
	if marker == "" {
		return ""
	}
	if lead != nil {
		for n, p := range *lead {
			if strings.HasPrefix(p, marker) {
				*lead = append((*lead)[:n], (*lead)[n+1:]...)
				return p
			}
		}
	}
	for n := range sections {
		ps := strings.Split(sections[n].Body, "\n\n")
		for at, p := range ps {
			if strings.HasPrefix(p, marker) {
				sections[n].Body = strings.Join(append(ps[:at], ps[at+1:]...), "\n\n")
				return p
			}
		}
	}
	return ""
}

func (n *NoteRecord) Trust() string {
	if n.VerifiedBy == "" {
		return "unverified"
	}
	if strings.HasPrefix(n.VerifiedBy, "human:") {
		return "human-reviewed"
	}
	return "machine-confirmed"
}
func (n *NoteRecord) Retracted() bool { return n.RetractedAt != "" }
func (n *NoteRecord) Display() string {
	label := ""
	if n.Retracted() {
		label = "[retracted] "
	}
	if n.Kind != "" {
		label += "[" + n.Kind + "] "
	}
	if label == "" {
		return n.Text
	}
	before, after, ok := strings.Cut(n.Text, " — ")
	if ok {
		return before + " — " + label + after
	}
	return label + n.Text
}
func (n *NoteRecord) Rendered() string {
	metadata := []string{}
	for _, p := range [][2]string{{"by", n.By}, {"verified_by", n.VerifiedBy}, {"verified_at", n.VerifiedAt}, {"stale_after", n.StaleAfter}, {"retracted_by", n.RetractedBy}, {"retracted_at", n.RetractedAt}, {"retracted_reason", n.RetractedReason}} {
		if p[1] != "" {
			metadata = append(metadata, p[0]+": "+p[1])
		}
	}
	if len(metadata) == 0 {
		return n.Display()
	}
	return n.Display() + "\n\ntrust: " + n.Trust() + "; " + strings.Join(metadata, "; ")
}
func (n *NoteRecord) PersistedDict() jsonio.Object {
	return jsonio.Object{member("id", str(n.ID)), member("kind", str(n.Kind)), member("text", str(n.Text)), member("created_at", str(n.CreatedAt)), member("attempt", optionalInt(n.Attempt)), member("by", str(n.By)), member("verified_by", str(n.VerifiedBy)), member("verified_at", str(n.VerifiedAt)), member("stale_after", str(n.StaleAfter)), member("retracted_by", str(n.RetractedBy)), member("retracted_at", str(n.RetractedAt)), member("retracted_reason", str(n.RetractedReason))}
}
func (n *NoteRecord) ToDict() jsonio.Object {
	return append(n.PersistedDict(), member("trust", str(n.Trust())))
}
func (r *Readiness) ToDict() jsonio.Object {
	return jsonio.Object{member("by", str(r.By)), member("at", str(r.At)), member("note", str(r.Note)), member("digest", str(r.Digest))}
}
func (i *Item) Notes() []string {
	out := []string{}
	for _, n := range i.NoteRecords {
		out = append(out, n.Display())
	}
	return out
}
func (i *Item) RenderedNotes() []string {
	out := []string{}
	for _, n := range i.NoteRecords {
		out = append(out, n.Rendered())
	}
	return out
}
func (i *Item) dict(public bool) jsonio.Object {
	out := jsonio.Object{member("id", str(i.ID)), member("title", str(i.Title)), member("short_title", untyped(i.ShortTitle)), member("status", str(i.Status)), member("has_slice", jsonio.Bool(i.HasSlice)), member("depends_on", stringsValue(i.DependsOn))}
	if public {
		out = append(out, member("notes", stringsValue(i.Notes())))
	}
	notes := jsonio.Array{}
	for _, n := range i.NoteRecords {
		if public {
			notes = append(notes, n.ToDict())
		} else {
			notes = append(notes, n.PersistedDict())
		}
	}
	out = append(out, member("note_records", notes))
	var claim jsonio.Value = jsonio.Null{}
	if i.ClaimOwner != "" {
		claim = jsonio.Object{member("owner", str(i.ClaimOwner)), member("at", str(i.ClaimAt))}
	}
	out = append(out, member("claim", claim))
	if i.Readiness != nil {
		out = append(out, member("readiness", i.Readiness.ToDict()))
	}
	fields := jsonio.Object{member("size", untyped(i.Size)), member("flags", stringsValue(i.Flags)), member("trees", stringsValue(i.Trees)), member("trees_literal", jsonio.Bool(i.TreesLiteral)), member("findings", untyped(i.Findings)), member("discovered_from", str(i.DiscoveredFrom)), member("parent", str(i.Parent)), member("cites", stringsValue(i.Cites)), member("key", str(i.Key)), member("pass", str(i.PassKey))}
	if public {
		fields = append(fields, member("release_target", str(i.PassKey)))
	}
	if public || i.Wave != nil {
		fields = append(fields, member("wave", optionalInt(i.Wave)))
	}
	fields = append(fields, member("group", str(i.Group)), member("reason", str(i.Reason)), member("importance", jsonio.Int(i.Importance)), member("urgency", jsonio.Int(i.Urgency)), member("effort", optionalInt(i.Effort)), member("attempts", jsonio.Int(i.Attempts)))
	return append(out, member("fields", fields))
}
func (i *Item) ToDict() jsonio.Object        { return i.dict(true) }
func (i *Item) PersistedDict() jsonio.Object { return i.dict(false) }
func (c *CatalogRecord) ToDict() jsonio.Object {
	return jsonio.Object{member("id", str(c.ID)), member("kind", str(c.Kind)), member("title", str(c.Title)), member("body", str(c.Body)), member("status", str(c.Status)), member("reason", str(c.Reason)), member("successor", str(c.Successor))}
}
func (c *Catalog) ToDict() jsonio.Object {
	records := jsonio.Array{}
	for _, r := range c.Records {
		records = append(records, r.ToDict())
	}
	return jsonio.Object{member("next_id", jsonio.Int(c.NextID)), member("id_prefix", str(c.IDPrefix)), member("id_width", jsonio.Int(c.IDWidth)), member("records", records)}
}
func (p *PassInfo) ToDict() jsonio.Object {
	return jsonio.Object{member("key", str(p.Key)), member("heading", str(p.Heading)), member("intro", str(p.Intro)), member("outro", str(p.Outro))}
}

// Split reports whether the index is in the split layout: its items are named
// by id here, and their rows are in items/ID.json.
func (i *Index) Split() bool { return i.Version >= splitLayout }

// ToDict is the index.json object: the header, and the items as ids when the
// index is split, or as rows when it is not. It never holds an item's row
// unless the index is inline.
func (i *Index) ToDict() jsonio.Object {
	passes := jsonio.Array{}
	for _, p := range i.Passes {
		passes = append(passes, p.ToDict())
	}
	items := jsonio.Array{}
	for _, it := range i.Items {
		if i.Split() {
			items = append(items, str(it.ID))
		} else {
			items = append(items, it.PersistedDict())
		}
	}
	return jsonio.Object{member("version", jsonio.Int(i.Version)), member("id_prefix", str(i.IDPrefix)), member("id_width", jsonio.Int(i.IDWidth)), member("next_id", jsonio.Int(i.NextID)), member("preamble", str(i.Preamble)), member("passes", passes), member("items", items), member("epilogue", str(i.Epilogue)), member("goals", str(i.Goals)), member("non_goals", str(i.NonGoals)), member("catalog", i.Catalog.ToDict())}
}
func (l *LogEntry) ToDict() jsonio.Object {
	o := jsonio.Object{member("when", str(l.When)), member("item", str(l.Item)), member("action", str(l.Action)), member("from", str(l.From)), member("to", str(l.To)), member("note", str(l.Note))}
	if l.By != "" {
		o = append(o, member("by", str(l.By)))
	}
	return o
}

func SpecDigest(s *Slice) string {
	sections := jsonio.Array{}
	for _, section := range s.Sections {
		sections = append(sections, jsonio.Array{str(section.Heading), str(section.Body)})
	}
	b, err := jsonio.EncodeCompact(jsonio.Array{str(s.Title), stringsValue(s.Lead), str(s.Boundary), sections})
	if err != nil {
		panic(err)
	} // All values above are strings or arrays.
	return fmt.Sprintf("sha256:%x", sha256.Sum256(b[:len(b)-1]))
}
func ReadinessOf(i *Item, s *Slice) any {
	if i.Readiness == nil {
		return false
	}
	if s != nil && i.Readiness.Digest == SpecDigest(s) {
		return true
	}
	return "stale"
}
func ReadinessReason(i *Item, s *Slice) string {
	if i.Readiness == nil {
		if i.HasSlice {
			return "not_checked"
		}
		return "no_slice"
	}
	if s == nil {
		return "slice_missing"
	}
	if i.Readiness.Digest == SpecDigest(s) {
		return "checked"
	}
	return "spec_changed"
}
