package ops

import (
	"slices"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/config"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/outline"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/queries"
	"github.com/squalor-xyz/slicer-go/internal/refs"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// The slice-writing mutations of Python ops.py: promote, edit_section,
// edit_boundary, edit_lead, mark_ready, add_note, decide and fix_refs.

// PromoteOptions are the flags of `slicer promote`. A nil Source seeds the
// configured sections empty; SourcePath names the source in refusals. A nil
// Boundary keeps the boundary the slice gets; "" clears it.
type PromoteOptions struct {
	Force      bool
	Source     *string
	SourcePath string
	Boundary   *string
}

// sourceField is one item field an outline entry can carry, with the `set`
// flag that changes it on an existing item ("" for key, which is fixed once
// filed) and whether the entry set it.
type sourceField struct {
	name, command string
	set           func(*outline.ItemSpec) bool
}

// sourceFields are Python's _SOURCE_FIELD_DEFAULTS and _SOURCE_FIELD_COMMANDS,
// in their order: a promote source names none of them, because the item
// already has them.
var sourceFields = []sourceField{
	{"key", "", func(s *outline.ItemSpec) bool { return s.Key != "" }},
	{"short_title", "set --short-title", func(s *outline.ItemSpec) bool { return s.ShortTitle != "" }},
	{"size", "set --size", func(s *outline.ItemSpec) bool { return s.Size != "" }},
	{"trees", "set --tree", func(s *outline.ItemSpec) bool { return len(s.Trees) > 0 }},
	{"findings", "set --findings", func(s *outline.ItemSpec) bool { return s.Findings != "" }},
	{"pass_key", "set --release-target", func(s *outline.ItemSpec) bool { return s.PassKey != "" }},
	{"wave", "set --wave", func(s *outline.ItemSpec) bool { return s.Wave != nil }},
	{"group", "set --group", func(s *outline.ItemSpec) bool { return s.Group != "" }},
	{"status", "set --status", func(s *outline.ItemSpec) bool { return s.Status != "" }},
	{"depends", "set --depends-on", func(s *outline.ItemSpec) bool { return len(s.Depends) > 0 }},
	{"discovered_from", "set --discovered-from", func(s *outline.ItemSpec) bool { return s.DiscoveredFrom != "" }},
	{"parent", "set --parent", func(s *outline.ItemSpec) bool { return s.Parent != "" }},
	{"importance", "set --importance", func(s *outline.ItemSpec) bool { return s.Importance != 2 }},
	{"urgency", "set --urgency", func(s *outline.ItemSpec) bool { return s.Urgency != 2 }},
	{"effort", "set --effort", func(s *outline.ItemSpec) bool { return s.Effort != nil }},
}

// sliceFromSource parses a one-item outline into a populated slice for
// promote, as Python's _slice_from_source. The source is sections and lead
// only: its `##` title is ignored, and leading prose, more or fewer than one
// item, an item field and an item with no sections or lead are each code
// bad_promote_source or field_in_promote_source.
func sliceFromSource(source string, it *model.Item, cfg *config.Config, path string) (*model.Slice, error) {
	parsed, err := outline.Parse(source, path)
	if err != nil {
		return nil, err
	}
	if parsed.Preamble != "" {
		return nil, stateErr("bad_promote_source", "%s: leading prose is the roadmap preamble, not part of one slice; "+
			"set it with `slicer prose edit preamble`", path)
	}
	if len(parsed.Items) != 1 {
		return nil, stateErr("bad_promote_source", "%s: a promote source is one item, but found %d; "+
			"an item is a '## ' heading and its sections are '### '", path, len(parsed.Items))
	}
	spec := parsed.Items[0]
	for _, f := range sourceFields {
		if !f.set(spec) {
			continue
		}
		fix := "its key is fixed once filed"
		if f.command != "" {
			fix = "set it with `" + f.command + "`"
		}
		return nil, stateErr("field_in_promote_source", "%s: a promote source cannot set %s; the item already owns "+
			"its fields -- %s", path, pytext.Repr(f.name), fix)
	}
	if !spec.HasSlice() {
		return nil, stateErr("bad_promote_source", "%s: the source has no sections; write them as '### ' headings, "+
			"or omit --file/--stdin to seed empty ones", path)
	}
	return sliceFromSpec(spec, it, cfg)
}

// Promote is `slicer promote`: it gives an item a slice file. With no Source
// the configured sections are seeded empty; with one, a one-item outline as
// import reads it fills the sections and lead. Boundary, when given,
// replaces the boundary the slice would get. An item whose slice file exists
// is refused with code state unless Force; one marked has_slice whose file
// is missing is promoted anyway. It saves the slice, then the index, and
// records "promote".
func Promote(st *store.State, id string, o PromoteOptions) (*model.Slice, error) {
	it, err := requireItem(st.Index, id)
	if err != nil {
		return nil, err
	}
	if it.HasSlice && !o.Force && st.FindSliceFile(id) != "" {
		return nil, stateErr("state", "%s already has a slice; pass --force to overwrite it", id)
	}
	var sl *model.Slice
	if o.Source != nil {
		path := o.SourcePath
		if path == "" {
			path = "<promote>"
		}
		if sl, err = sliceFromSource(*o.Source, it, st.Config, path); err != nil {
			return nil, err
		}
	} else {
		sl = seededSlice(st, it)
	}
	if o.Boundary != nil {
		sl.Boundary = *o.Boundary
	}
	it.HasSlice = true
	if _, err := st.SaveSlice(sl); err != nil {
		return nil, err
	}
	if err := st.SaveIndex(); err != nil {
		return nil, err
	}
	return sl, Record(st, it.ID, "promote", "", "", "", "")
}

// RequireSlice returns id's slice, or refuses with code no_slice.
func RequireSlice(st *store.State, id string) (*model.Slice, error) {
	sl, ok, err := st.Slices.Get(id)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, stateErr("no_slice", "%s has no slice; run `slicer promote %s` first", id, id)
	}
	return sl, nil
}

// EditSection is `slicer edit --section`: it replaces a section's body, or
// with appendMode adds body after it with a blank line between. An appended
// body loses its leading newlines, and one left empty changes and records
// nothing. A heading the slice lacks is added after its sections. It records
// "edit" with the heading. The item is not looked up: the command does
// that.
func EditSection(st *store.State, id, heading, body string, appendMode bool) (*model.Slice, error) {
	sl, err := RequireSlice(st, id)
	if err != nil {
		return nil, err
	}
	section := sl.Section(heading)
	if appendMode {
		body = strings.TrimLeft(body, "\n")
		if body == "" {
			return sl, nil
		}
		if section != nil {
			if previous := strings.TrimRight(section.Body, "\n"); previous != "" {
				body = previous + "\n\n" + body
			}
		}
	}
	if section == nil {
		sl.Sections = append(sl.Sections, model.Section{Heading: heading, Body: body})
	} else {
		section.Body = body
	}
	if _, err := st.SaveSlice(sl); err != nil {
		return nil, err
	}
	return sl, Record(st, id, "edit", "", "", heading, "")
}

// EditBoundary is `slicer edit --boundary`: it replaces the scope boundary
// paragraph, independently of the sections, and records "edit" with note
// "boundary".
func EditBoundary(st *store.State, id, body string) (*model.Slice, error) {
	if _, err := requireItem(st.Index, id); err != nil {
		return nil, err
	}
	sl, err := RequireSlice(st, id)
	if err != nil {
		return nil, err
	}
	sl.Boundary = body
	if _, err := st.SaveSlice(sl); err != nil {
		return nil, err
	}
	return sl, Record(st, id, "edit", "", "", "boundary", "")
}

// EditLead is `slicer edit --lead`: it replaces the lead paragraphs,
// independently of the sections, and records "edit" with note "lead".
func EditLead(st *store.State, id string, lead []string) (*model.Slice, error) {
	if _, err := requireItem(st.Index, id); err != nil {
		return nil, err
	}
	sl, err := RequireSlice(st, id)
	if err != nil {
		return nil, err
	}
	sl.Lead = slices.Clone(lead)
	if _, err := st.SaveSlice(sl); err != nil {
		return nil, err
	}
	return sl, Record(st, id, "edit", "", "", "lead", "")
}

// MarkReady is `slicer ready`: it records that a spec check passed, by whom,
// now, with an optional note and the digest of the slice as it is. by and
// note are stripped; a blank by is code usage and a newline in either is
// newline_in_field. An item with no slice is no_slice, and one with a spec
// gap (queries.SpecGaps, whatever its status) unspecified. Running it again
// refreshes the record. It records "ready" with the note, by by.
func MarkReady(st *store.State, id, by, note string) (*model.Item, error) {
	it, err := requireItem(st.Index, id)
	if err != nil {
		return nil, err
	}
	by, note = pytext.Strip(by), pytext.Strip(note)
	if by == "" {
		return nil, stateErr("usage", "ready needs --by NAME, the one who ran the spec check")
	}
	if strings.Contains(by, "\n") || strings.Contains(note, "\n") {
		return nil, stateErr("newline_in_field", "--by and --note must each be one line")
	}
	sl, err := RequireSlice(st, id)
	if err != nil {
		return nil, err
	}
	empty, placeholders, err := queries.SpecGaps(st, it)
	if err != nil {
		return nil, err
	}
	if missing := append(empty, placeholders...); len(missing) > 0 {
		return nil, stateErr("unspecified", "%s is unspecified: missing %s; fill them with slicer edit %s --section NAME "+
			"before recording a spec check", id, strings.Join(missing, ", "), id)
	}
	it.Readiness = &model.Readiness{By: by, At: Timestamp(), Note: note, Digest: model.SpecDigest(sl)}
	if err := st.SaveIndex(); err != nil {
		return nil, err
	}
	return it, Record(st, id, "ready", "", "", note, by)
}

// noteActor checks the name a note is written by: nonblank, one line and
// without the reserved "human:" prefix (code usage). It returns it stripped.
func noteActor(value string) (string, error) {
	value = pytext.Strip(value)
	if value == "" || strings.HasPrefix(value, "human:") || strings.ContainsAny(value, "\n\r") {
		return "", stateErr("usage", "note actor must be a nonempty, one-line name without the reserved human: prefix")
	}
	return value, nil
}

// noteExpiry normalizes --stale-after to UTC, as Python's isoformat with
// "+00:00" written "Z"; "" is no expiry. A timestamp without a time zone, or
// one that is not ISO 8601, is code usage.
func noteExpiry(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	instant, ok := pytext.FromISOFormat(value)
	if !ok {
		return "", stateErr("usage", "--stale-after must be a timezone-aware ISO8601 timestamp")
	}
	layout := "2006-01-02T15:04:05"
	if instant.Nanosecond() != 0 {
		layout += ".000000"
	}
	return instant.Format(layout) + "Z", nil
}

// appendNote adds a note dated now, for the item's current attempt.
func appendNote(it *model.Item, text, kind, by, staleAfter string) error {
	id, err := uuid4()
	if err != nil {
		return err
	}
	at := Timestamp()
	attempt := it.Attempts
	it.NoteRecords = append(it.NoteRecords, model.NoteRecord{ID: id, Kind: kind, Text: "**" + at[:10] + "** — " + text,
		CreatedAt: at, Attempt: &attempt, By: by, StaleAfter: staleAfter})
	return nil
}

// historyNote is the first line of a note's text, at most 60 characters, as
// a history line keeps it.
func historyNote(text string) string {
	lines := splitLines(text)
	if len(lines) == 0 {
		return ""
	}
	runes := []rune(lines[0])
	return string(runes[:min(len(runes), 60)])
}

// AddNote is `slicer note`: it appends a dated note to the item, which needs
// no slice. The text is stripped and must not be blank; a kind, when given,
// must not be blank and must be one of note_kinds when the project lists
// any. The note is by the actor (owner, then the claim actor precedence) and
// may carry a --stale-after expiry. Every refusal is code usage. It records
// "note" with the text's first line, by the actor.
func AddNote(st *store.State, id, text string, kind *string, owner, staleAfter string) (*model.Item, error) {
	it, err := requireItem(st.Index, id)
	if err != nil {
		return nil, err
	}
	text = pytext.Strip(text)
	if text == "" {
		return nil, stateErr("usage", "a note cannot be blank")
	}
	k := ""
	if kind != nil {
		if pytext.Strip(*kind) == "" {
			return nil, stateErr("usage", "a note kind cannot be blank")
		}
		if kinds := st.Config.NoteKinds; len(kinds) > 0 && !slices.Contains(kinds, *kind) {
			return nil, stateErr("usage", "unknown note kind %s; choose from %s", pytext.Repr(*kind), pytext.ReprList(kinds))
		}
		k = *kind
	}
	actor, err := Actor(st, owner)
	if err != nil {
		return nil, err
	}
	by, err := noteActor(actor)
	if err != nil {
		return nil, err
	}
	expiry, err := noteExpiry(staleAfter)
	if err != nil {
		return nil, err
	}
	if err := appendNote(it, text, k, by, expiry); err != nil {
		return nil, err
	}
	if err := st.SaveIndex(); err != nil {
		return nil, err
	}
	return it, Record(st, id, "note", "", "", historyNote(text), by)
}

// Decide is `slicer decide`: it keeps an owner's answer as a "decision"
// note and removes every configured hold flag, on the item and on its slice
// when it has one. An item with no hold flag, and a blank answer, are code
// usage. It records "decide" with the answer's first line, by the actor.
func Decide(st *store.State, id, text string) (*model.Item, error) {
	it, err := requireItem(st.Index, id)
	if err != nil {
		return nil, err
	}
	cfg := st.Config
	if len(queries.HeldFlags(cfg, it)) == 0 {
		return nil, stateErr("usage", "%s has no hold flag; configured hold_flags: %s", id, pytext.ReprList(cfg.HoldFlags))
	}
	text = pytext.Strip(text)
	if text == "" {
		return nil, stateErr("usage", "an owner answer cannot be blank")
	}
	actor, err := Actor(st, "")
	if err != nil {
		return nil, err
	}
	by, err := noteActor(actor)
	if err != nil {
		return nil, err
	}
	if err := appendNote(it, text, "decision", by, ""); err != nil {
		return nil, err
	}
	kept := []string{}
	for _, f := range it.Flags {
		if !slices.Contains(cfg.HoldFlags, f) {
			kept = append(kept, f)
		}
	}
	it.Flags = kept
	sl, ok, err := st.Slices.Get(id)
	if err != nil {
		return nil, err
	}
	if ok {
		sl.Flags = slices.Clone(it.Flags)
		if _, err := st.SaveSlice(sl); err != nil {
			return nil, err
		}
	}
	if err := st.SaveIndex(); err != nil {
		return nil, err
	}
	return it, Record(st, id, "decide", "", "", historyNote(text), by)
}

// fixGroup is the moved references of one rewritable place.
type fixGroup struct {
	kind  string
	index int
	refs  []*refs.Located
}

// fixGroups returns, for each item with moved references, its slice and the
// moved references of each rewritable place, in the order the places were
// first seen. An item with no slice has none. A section that repeats an
// earlier heading is left out: an edit finds a section by heading and would
// rewrite the first.
func fixGroups(st *store.State, located []*refs.Located) ([]string, map[string][]fixGroup, map[string]*model.Slice, error) {
	var order []string
	groups := map[string][]fixGroup{}
	bodies := map[string]*model.Slice{}
	for _, loc := range located {
		if slices.Contains(order, loc.Item) {
			continue
		}
		order = append(order, loc.Item)
		sl, ok, err := st.Slices.Get(loc.Item)
		if err != nil {
			return nil, nil, nil, err
		}
		if !ok {
			continue
		}
		bodies[loc.Item] = sl
		var mine []fixGroup
		for _, l := range located {
			if l.Item != loc.Item || l.Finding.Status != refs.Moved || !l.Place.Rewritable() {
				continue
			}
			if l.Place.Kind == refs.PlaceSection {
				if heading := sl.Sections[l.Place.Index].Heading; sl.Section(heading) != &sl.Sections[l.Place.Index] {
					continue
				}
			}
			at := slices.IndexFunc(mine, func(g fixGroup) bool { return g.kind == l.Place.Kind && g.index == l.Place.Index })
			if at < 0 {
				mine = append(mine, fixGroup{kind: l.Place.Kind, index: l.Place.Index})
				at = len(mine) - 1
			}
			mine[at].refs = append(mine[at].refs, l)
		}
		groups[loc.Item] = mine
	}
	return order, groups, bodies, nil
}

// Fixable returns how many references FixRefs would rewrite, writing
// nothing.
func Fixable(st *store.State, located []*refs.Located) (int, error) {
	order, groups, _, err := fixGroups(st, located)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range order {
		for _, g := range groups[id] {
			n += len(g.refs)
		}
	}
	return n, nil
}

// FixRefs is `slicer refs --fix`: it rewrites the moved references in
// located and marks them Fixed, changing only their numbers. The boundary
// and each section are saved through EditBoundary and EditSection as they
// are reached, and the lead through EditLead once its paragraphs are all
// rewritten, so each logs the "edit" history entry an ordinary edit does.
// Notes are never rewritten, nor is a section that repeats an earlier
// heading. It returns how many references it fixed.
func FixRefs(st *store.State, located []*refs.Located) (int, error) {
	order, groups, bodies, err := fixGroups(st, located)
	if err != nil {
		return 0, err
	}
	fixed := 0
	for _, id := range order {
		sl := bodies[id]
		if sl == nil {
			continue
		}
		lead := slices.Clone(sl.Lead)
		leadMoved := false
		var done []*refs.Located
		for _, g := range groups[id] {
			switch g.kind {
			case refs.PlaceLead:
				lead[g.index] = refs.Rewrite(lead[g.index], g.refs)
				leadMoved = true
			case refs.PlaceBoundary:
				if _, err := EditBoundary(st, id, refs.Rewrite(sl.Boundary, g.refs)); err != nil {
					return fixed, err
				}
			default:
				section := sl.Sections[g.index]
				if _, err := EditSection(st, id, section.Heading, refs.Rewrite(section.Body, g.refs), false); err != nil {
					return fixed, err
				}
			}
			done = append(done, g.refs...)
		}
		if leadMoved {
			if _, err := EditLead(st, id, lead); err != nil {
				return fixed, err
			}
		}
		for _, loc := range done {
			loc.Fixed = true
		}
		fixed += len(done)
	}
	return fixed, nil
}
