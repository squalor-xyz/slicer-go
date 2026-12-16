package ops

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/config"
	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/ids"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/prose"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/queries"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// The text mutations of Python ops.py: edit_prose, the catalog records
// (catalog_add, catalog_edit, catalog_retire, catalog_move, catalog_cite and
// catalog_uncite), template_set and template_reset, prompt_set and
// prompt_reset, and config_set. Each saves through st, so a render-first
// mutation stages it, and logs one history line when it changes something.
//
// A template, prompt or config write that would leave the file as it is
// changes nothing, and the command then renders nothing either; such a write
// is planned first (PlanTemplateSet, PlanPromptSet, PlanConfigSet) and the
// plan applied only when it changes something.

const (
	catalogActive  = "active"
	catalogRetired = "retired"
)

// messageOf is an error's message without its code.
func messageOf(err error) string {
	var se *serr.SlicerError
	if errors.As(err, &se) {
		return se.Message
	}
	return err.Error()
}

// EditProse replaces the roadmap prose block ref names (prose.Put), saves
// the index and logs a prose line, as Python edit_prose.
func EditProse(st *store.State, ref, text string) error {
	if err := prose.Put(st.Index, ref, text); err != nil {
		return err
	}
	if err := st.SaveIndex(); err != nil {
		return err
	}
	return Record(st, ref, "prose", "", "", "edit", "")
}

// declaredPasses lists the release targets in order for a refusal, or "none".
func declaredPasses(ix *model.Index) string {
	if len(ix.Passes) == 0 {
		return "none"
	}
	keys := make([]string, len(ix.Passes))
	for n, p := range ix.Passes {
		keys[n] = p.Key
	}
	return strings.Join(keys, ", ")
}

// AddPass declares release target key, last or just after the target after
// names, as Python add_pass. A key already declared or an unknown after is
// refused with code state.
func AddPass(st *store.State, key, heading string, after *string) (*model.PassInfo, error) {
	ix := st.Index
	if ix.PassInfo(key) != nil {
		return nil, stateErr("state", "pass %s already exists", pytext.Repr(key))
	}
	at := len(ix.Passes)
	if after != nil {
		at = slices.IndexFunc(ix.Passes, func(p model.PassInfo) bool { return p.Key == *after }) + 1
		if at == 0 {
			return nil, stateErr("state", "no pass %s to insert after; declared passes: %s", pytext.Repr(*after), declaredPasses(ix))
		}
	}
	info := model.PassInfo{Key: key, Heading: heading}
	ix.Passes = slices.Insert(ix.Passes, at, info)
	if err := st.SaveIndex(); err != nil {
		return nil, err
	}
	return &info, Record(st, "pass."+key, "prose", "", key, "add-pass", "")
}

// DropPass removes release target key, as Python drop_pass. An undeclared
// key, or one an item still names, is refused with code state.
func DropPass(st *store.State, key string) error {
	ix := st.Index
	if ix.PassInfo(key) == nil {
		return stateErr("state", "no pass %s; declared passes: %s", pytext.Repr(key), declaredPasses(ix))
	}
	var members []string
	for n := range ix.Items {
		if ix.Items[n].PassKey == key {
			members = append(members, ix.Items[n].ID)
		}
	}
	if len(members) > 0 {
		shown := strings.Join(members[:min(5, len(members))], ", ")
		if len(members) > 5 {
			shown += "…"
		}
		return stateErr("state", "pass %s still has %d item(s): %s. Move them first with `slicer set <id> --release-target <other>`.",
			pytext.Repr(key), len(members), shown)
	}
	ix.Passes = slices.DeleteFunc(ix.Passes, func(p model.PassInfo) bool { return p.Key == key })
	if err := st.SaveIndex(); err != nil {
		return err
	}
	return Record(st, "pass."+key, "prose", key, "", "drop-pass", "")
}

// CatalogIDFloor is the highest catalog counter a sibling worktree whose
// catalog prefix matches this one's without case has reached, as Python
// _catalog_floor, so a new catalog id clears it.
func CatalogIDFloor(st *store.State) int {
	prefix := queries.Casefold(st.Index.Catalog.IDPrefix)
	_, indexes := SiblingIndexes(st.Root)
	floor := 0
	for _, ix := range indexes {
		if queries.Casefold(ix.Catalog.IDPrefix) == prefix {
			floor = max(floor, ix.Catalog.NextID)
		}
	}
	return floor
}

// allocateCatalog takes the next catalog id from the catalog's own counter
// (never the items'), at least floor, as Python _allocate_catalog. It
// refuses a catalog prefix equal to the item prefix without case (state),
// an id that is not usable (bad_id), an id a record already has (corrupt)
// and an id that differs from an item's or a record's only in case
// (case_collision). The counter moves only once every check passed.
func allocateCatalog(ix *model.Index, floor int) (string, error) {
	catalog := &ix.Catalog
	if queries.Casefold(catalog.IDPrefix) == queries.Casefold(ix.IDPrefix) {
		return "", stateErr("state", "catalog id prefix %s matches the item prefix %s; catalog ids would collide with item ids",
			pytext.Repr(catalog.IDPrefix), pytext.Repr(ix.IDPrefix))
	}
	number := max(catalog.NextID, floor)
	newID := ids.FormatID(catalog.IDPrefix, number, catalog.IDWidth)
	if err := ids.RequireValid(newID); err != nil {
		return "", err
	}
	if catalog.Get(newID) != nil {
		return "", stateErr("corrupt", "next_id (%d) would reuse the existing catalog id %s; the index is inconsistent -- run `slicer verify`",
			number, newID)
	}
	folded := queries.Casefold(newID)
	clash := ""
	for _, it := range ix.Items {
		if queries.Casefold(it.ID) == folded {
			clash = it.ID
			break
		}
	}
	if clash == "" {
		for _, r := range catalog.Records {
			if queries.Casefold(r.ID) == folded {
				clash = r.ID
				break
			}
		}
	}
	if clash != "" {
		return "", stateErr("case_collision", "id %s differs from %s only in case; on a case-insensitive filesystem they would be the same file",
			newID, clash)
	}
	catalog.NextID = number + 1
	return newID, nil
}

// requireRecord returns the catalog record with id, or no_such_record.
func requireRecord(ix *model.Index, id string) (*model.CatalogRecord, error) {
	if r := ix.Catalog.Get(id); r != nil {
		return r, nil
	}
	return nil, stateErr("no_such_record", "no such record: %s", id)
}

// activeRecord is requireRecord refusing a retired record, which stays as
// it was (state).
func activeRecord(ix *model.Index, id string) (*model.CatalogRecord, error) {
	r, err := requireRecord(ix, id)
	if err != nil {
		return nil, err
	}
	if r.Status != catalogActive {
		return nil, stateErr("state", "%s is retired; a retired record stays as it was", r.ID)
	}
	return r, nil
}

// CatalogAdd appends one active catalog record, as Python catalog_add: kind
// as prose.CanonicalKind reads it (usage), a title that is not blank and on
// one line, then a new id from the catalog's counter (allocateCatalog). It
// logs a catalog line with note add and the title.
func CatalogAdd(st *store.State, kind, title, body string, floor int) (*model.CatalogRecord, error) {
	stored, err := prose.CanonicalKind(kind)
	if err != nil {
		return nil, err
	}
	if err := rejectBadText([]Field{{Key: "title", Value: title}}); err != nil {
		return nil, err
	}
	id, err := allocateCatalog(st.Index, floor)
	if err != nil {
		return nil, err
	}
	catalog := &st.Index.Catalog
	catalog.Records = append(catalog.Records, model.CatalogRecord{ID: id, Kind: stored, Title: title, Body: body, Status: catalogActive})
	if err := st.SaveIndex(); err != nil {
		return nil, err
	}
	if err := Record(st, id, "catalog", "", title, "add", ""); err != nil {
		return nil, err
	}
	return &catalog.Records[len(catalog.Records)-1], nil
}

// CatalogEdit replaces an active record's title, body or both, as Python
// catalog_edit; nil leaves a field. A field given its own text does not
// count as changed, and with no change nothing is saved or logged.
// Otherwise it logs a catalog line with note edit and the changed fields.
func CatalogEdit(st *store.State, id string, title, body *string) (*model.CatalogRecord, error) {
	r, err := activeRecord(st.Index, id)
	if err != nil || (title == nil && body == nil) {
		return r, err
	}
	if title != nil {
		if err := rejectBadText([]Field{{Key: "title", Value: *title}}); err != nil {
			return nil, err
		}
	}
	var changed []string
	if title != nil && *title != r.Title {
		r.Title = *title
		changed = append(changed, "title")
	}
	if body != nil && *body != r.Body {
		r.Body = *body
		changed = append(changed, "body")
	}
	if len(changed) == 0 {
		return r, nil
	}
	if err := st.SaveIndex(); err != nil {
		return nil, err
	}
	return r, Record(st, r.ID, "catalog", "", strings.Join(changed, ","), "edit", "")
}

// successorWouldCycle reports whether giving id the successor would close
// a cycle: following successors from successor reaches id.
func successorWouldCycle(records []model.CatalogRecord, id, successor string) bool {
	next := map[string]string{}
	for _, r := range records {
		next[r.ID] = r.Successor
	}
	seen := map[string]bool{}
	for at := successor; at != ""; at = next[at] {
		if at == id {
			return true
		}
		if seen[at] {
			return false
		}
		seen[at] = true
	}
	return false
}

// CatalogRetire retires an active record in place, as Python
// catalog_retire: the reason, stripped, must not be blank (usage) or hold a
// newline (newline_in_field); a successor, stripped, must be a record
// (no_such_record) of the same kind that does not lead back to this one
// (state). It logs a catalog line from active to retired.
func CatalogRetire(st *store.State, id, reason, successor string) (*model.CatalogRecord, error) {
	r, err := activeRecord(st.Index, id)
	if err != nil {
		return nil, err
	}
	if pytext.Strip(reason) == "" {
		return nil, stateErr("usage", "a retire reason cannot be blank")
	}
	if strings.Contains(reason, "\n") {
		return nil, stateErr("newline_in_field", "reason cannot contain a newline")
	}
	successor = pytext.Strip(successor)
	if successor != "" {
		other, err := requireRecord(st.Index, successor)
		if err != nil {
			return nil, err
		}
		if other.Kind != r.Kind {
			return nil, stateErr("state", "%s is a %s; a successor has to be a %s", other.ID, other.Kind, r.Kind)
		}
		if successorWouldCycle(st.Index.Catalog.Records, r.ID, successor) {
			return nil, stateErr("state", "successor %s would cycle back to %s", successor, r.ID)
		}
	}
	r.Status, r.Reason, r.Successor = catalogRetired, pytext.Strip(reason), successor
	if err := st.SaveIndex(); err != nil {
		return nil, err
	}
	return r, Record(st, r.ID, "catalog", catalogActive, catalogRetired, "retire", "")
}

// CatalogMove moves a record before or after another of the same kind, as
// Python catalog_move; records of other kinds keep their places. Exactly one
// of before and after is given (usage), both records exist
// (no_such_record), they differ (usage) and share a kind (state). A move
// that leaves the order as it is saves nothing; otherwise it logs a catalog
// line from the record's old to its new place among its kind, counted
// from 1.
func CatalogMove(st *store.State, id string, before, after *string) (*model.CatalogRecord, error) {
	if (before == nil) == (after == nil) {
		return nil, stateErr("usage", "choose exactly one of --before or --after")
	}
	catalog := &st.Index.Catalog
	r, err := requireRecord(st.Index, id)
	if err != nil {
		return nil, err
	}
	anchorID := after
	if before != nil {
		anchorID = before
	}
	anchor, err := requireRecord(st.Index, *anchorID)
	if err != nil {
		return nil, err
	}
	if r.ID == anchor.ID {
		return nil, stateErr("usage", "a record cannot be moved relative to itself")
	}
	if r.Kind != anchor.Kind {
		return nil, stateErr("state", "%s is a %s and %s is a %s; move stays inside one kind", r.ID, r.Kind, anchor.ID, anchor.Kind)
	}
	place := func(records []model.CatalogRecord) int {
		n := 0
		for _, other := range records {
			if other.Kind == r.Kind {
				n++
				if other.ID == r.ID {
					return n
				}
			}
		}
		return n
	}
	oldAt := place(catalog.Records)
	moving := *r
	var rest []model.CatalogRecord
	for _, other := range catalog.Records {
		if other.ID != moving.ID {
			rest = append(rest, other)
		}
	}
	at := slices.IndexFunc(rest, func(other model.CatalogRecord) bool { return other.ID == anchor.ID })
	if after != nil {
		at++
	}
	rest = slices.Insert(rest, at, moving)
	newAt := place(rest)
	same := slices.EqualFunc(rest, catalog.Records, func(a, b model.CatalogRecord) bool { return a.ID == b.ID })
	if !same {
		catalog.Records = rest
		if err := st.SaveIndex(); err != nil {
			return nil, err
		}
		if err := Record(st, moving.ID, "catalog", strconv.Itoa(oldAt), strconv.Itoa(newAt), "move", ""); err != nil {
			return nil, err
		}
	}
	return catalog.Get(moving.ID), nil
}

// citeTarget returns the item and checks that every id is a catalog
// record, before anything changes: no_such_item, then no_such_record.
func citeTarget(st *store.State, itemID string, recordIDs []string) (*model.Item, error) {
	it, err := queries.Require(st.Index, itemID)
	if err != nil {
		return nil, err
	}
	for _, id := range recordIDs {
		if _, err := requireRecord(st.Index, id); err != nil {
			return nil, err
		}
	}
	return it, nil
}

// CitesToAdd returns the record ids `catalog cite` would append to the
// item: those it does not cite yet, each once, in the order given. It
// changes nothing; an unknown item or record is refused as CatalogCite
// refuses it.
func CitesToAdd(st *store.State, itemID string, recordIDs []string) ([]string, error) {
	it, err := citeTarget(st, itemID, recordIDs)
	if err != nil {
		return nil, err
	}
	var added []string
	for _, id := range recordIDs {
		if !slices.Contains(it.Cites, id) && !slices.Contains(added, id) {
			added = append(added, id)
		}
	}
	return added, nil
}

// CatalogCite appends the record ids CitesToAdd names to the item's cites,
// as Python catalog_cite, and logs a cite line naming them. With none to
// add it saves nothing.
func CatalogCite(st *store.State, itemID string, recordIDs []string) (*model.Item, error) {
	added, err := CitesToAdd(st, itemID, recordIDs)
	if err != nil {
		return nil, err
	}
	it := st.Index.Get(itemID)
	if len(added) == 0 {
		return it, nil
	}
	it.Cites = append(it.Cites, added...)
	if err := st.SaveIndex(); err != nil {
		return nil, err
	}
	return it, Record(st, it.ID, "cite", "", strings.Join(added, ","), "", "")
}

// CatalogUncite drops record ids from the item's cites, as Python
// catalog_uncite: an unknown record is no_such_record and one the item does
// not cite is state, before anything changes. It logs an uncite line naming
// the ids as given.
func CatalogUncite(st *store.State, itemID string, recordIDs []string) (*model.Item, error) {
	it, err := citeTarget(st, itemID, recordIDs)
	if err != nil {
		return nil, err
	}
	for _, id := range recordIDs {
		if !slices.Contains(it.Cites, id) {
			return nil, stateErr("state", "%s does not cite %s", it.ID, id)
		}
	}
	kept := []string{}
	for _, id := range it.Cites {
		if !slices.Contains(recordIDs, id) {
			kept = append(kept, id)
		}
	}
	it.Cites = kept
	if err := st.SaveIndex(); err != nil {
		return nil, err
	}
	return it, Record(st, it.ID, "uncite", strings.Join(recordIDs, ","), "", "", "")
}

// TemplateChange is a planned template write: Changed when the file's text
// differs from the new text, Customized when the new text differs from the
// built-in one.
type TemplateChange struct {
	Name                string
	Changed, Customized bool
	text, from          string
}

// templateKind is how a template reads in history: missing, default or
// custom.
func templateKind(text *string, name string) string {
	switch {
	case text == nil:
		return "missing"
	case *text == render.Default(name):
		return "default"
	}
	return "custom"
}

// PlanTemplateSet plans replacing the project's template name with text, as
// Python template_set does before it writes: an unknown name is
// unknown_template and text that does not render (render.ValidateTemplate)
// is bad_template. It writes nothing.
func PlanTemplateSet(st *store.State, name, text string) (*TemplateChange, error) {
	if err := render.Require(name); err != nil {
		return nil, err
	}
	if err := render.ValidateTemplate(name, text, st.Config, st.Index); err != nil {
		return nil, stateErr("bad_template", "%s: %s; nothing was written", name, messageOf(err))
	}
	before, err := st.TemplateExact(name)
	if err != nil {
		return nil, err
	}
	return &TemplateChange{Name: name, Changed: before == nil || *before != text,
		Customized: text != render.Default(name), text: text, from: templateKind(before, name)}, nil
}

// PlanTemplateReset plans restoring the built-in text of template name,
// recreating a missing file.
func PlanTemplateReset(st *store.State, name string) (*TemplateChange, error) {
	if err := render.Require(name); err != nil {
		return nil, err
	}
	return PlanTemplateSet(st, name, render.Default(name))
}

// Apply writes a changed template and logs a template line named
// template.NAME from the old kind to the new one; an unchanged plan does
// nothing.
func (c *TemplateChange) Apply(st *store.State) error {
	if !c.Changed {
		return nil
	}
	if err := st.SaveTemplate(c.Name, c.text); err != nil {
		return err
	}
	return Record(st, "template."+c.Name, "template", c.from, templateKind(&c.text, c.Name), "", "")
}

// PromptChange is a planned prompt override write: Changed when the
// override changes, Customized when the project keeps an override after it.
type PromptChange struct {
	Name                string
	Changed, Customized bool
	text                *string // nil deletes the override
	from, to            string
}

// RequirePrompt refuses a name that is not one of prose.PromptNames, with
// code unknown_prompt.
func RequirePrompt(name string) error {
	if slices.Contains(prose.PromptNames, name) {
		return nil
	}
	return stateErr("unknown_prompt", "unknown prompt %s; choose %s", pytext.Repr(name), strings.Join(prose.PromptNames, ", "))
}

// PlanPromptSet plans the project's override of prompt name, as Python
// prompt_set: blank text is bad_prompt, the built-in text plans a reset,
// so the built-in is never pinned on disk, and the override's own text
// changes nothing. It writes nothing.
func PlanPromptSet(st *store.State, name, text string) (*PromptChange, error) {
	if err := RequirePrompt(name); err != nil {
		return nil, err
	}
	if pytext.Strip(text) == "" {
		return nil, stateErr("bad_prompt", "%s: prompt text must not be blank; use `slicer ai reset %s` "+
			"to restore the built-in; nothing was written", name, name)
	}
	if text == prose.Prompt(name) {
		return PlanPromptReset(st, name)
	}
	before, err := st.PromptExact(name)
	if err != nil {
		return nil, err
	}
	if before != nil && *before == text {
		return &PromptChange{Name: name, Customized: true}, nil
	}
	from := "custom"
	if before == nil {
		from = "default"
	}
	return &PromptChange{Name: name, Changed: true, Customized: true, text: &text, from: from, to: "custom"}, nil
}

// PlanPromptReset plans deleting the project's override of prompt name; with
// none it changes nothing.
func PlanPromptReset(st *store.State, name string) (*PromptChange, error) {
	if err := RequirePrompt(name); err != nil {
		return nil, err
	}
	before, err := st.PromptExact(name)
	if err != nil {
		return nil, err
	}
	if before == nil {
		return &PromptChange{Name: name}, nil
	}
	return &PromptChange{Name: name, Changed: true, from: "custom", to: "default"}, nil
}

// Apply writes or deletes the override and logs a prompt line named
// prompt.NAME; an unchanged plan does nothing.
func (c *PromptChange) Apply(st *store.State) error {
	if !c.Changed {
		return nil
	}
	var err error
	if c.text == nil {
		err = st.DeletePrompt(c.Name)
	} else {
		err = st.SavePrompt(c.Name, *c.text)
	}
	if err != nil {
		return err
	}
	return Record(st, "prompt."+c.Name, "prompt", c.from, c.to, "", "")
}

// ConfigChange is a planned config write: the effective value of the key
// before and after (nil where the effective config has none), and whether
// config.json changes.
type ConfigChange struct {
	Key             string
	Previous, Value jsonio.Value
	Changed         bool
	raw             jsonio.Object
	cfg             *config.Config
}

// configAt returns the value at the dotted key's parts in an effective
// config, or nil where there is none or it is null.
func configAt(v jsonio.Value, parts []string) jsonio.Value {
	for _, part := range parts {
		obj, ok := v.(jsonio.Object)
		if !ok {
			return nil
		}
		var found bool
		v, found = nil, false
		for _, m := range obj {
			if m.Key == part {
				v, found = m.Value, true
				break
			}
		}
		if !found {
			return nil
		}
	}
	if _, null := v.(jsonio.Null); null {
		return nil
	}
	return v
}

// configValueText is a value as a config history line writes it: (unset)
// for none, a string as it is, anything else as compact JSON.
func configValueText(v jsonio.Value) string {
	switch v := v.(type) {
	case nil:
		return "(unset)"
	case jsonio.String:
		return string(v)
	}
	b, err := jsonio.EncodeCompact(v)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(string(b), "\n")
}

// sameJSON reports whether two values encode the same.
func sameJSON(a, b jsonio.Value) bool {
	x, errA := jsonio.EncodeCompact(a)
	y, errB := jsonio.EncodeCompact(b)
	return errA == nil && errB == nil && string(x) == string(y)
}

// PlanConfigSet plans `slicer config KEY VALUE`, or KEY --unset when value
// is nil, as Python config_set does before it writes: config.Set or
// config.Unset patches only that key of config.json as stored, the result
// must load, and a write that would change the effective id prefix is
// usage, or the id width once the index has items, state. It writes
// nothing.
func PlanConfigSet(st *store.State, key string, value *string) (*ConfigChange, error) {
	before, err := st.ConfigRaw()
	if err != nil {
		return nil, err
	}
	var patched jsonio.Object
	if value == nil {
		patched, err = config.Unset(before, key)
	} else {
		patched, err = config.Set(before, key, *value)
	}
	if err != nil {
		return nil, err
	}
	cfg, err := config.FromDict(patched)
	if err != nil {
		return nil, stateErr("bad_config_value", "%s: the config would no longer be valid: %s", key, messageOf(err))
	}
	if cfg.IDPrefix != st.Config.IDPrefix {
		return nil, stateErr("usage", "this write would change id.prefix; set it with `slicer id-prefix`, which also "+
			"updates the index and refuses anything but a change of case")
	}
	if cfg.IDWidth != st.Config.IDWidth && len(st.Index.Items) > 0 {
		return nil, stateErr("state", "this write would change id.width, but the index already has items and owns the id "+
			"scheme; ids are never reused or renumbered. Set the width before the first item, or start a new queue")
	}
	parts := strings.Split(key, ".")
	previous, current := configAt(st.Config.ToDict(), parts), configAt(cfg.ToDict(), parts)
	if key == "commit_render" {
		previous, current = jsonio.Bool(st.Config.CommitRender), jsonio.Bool(cfg.CommitRender)
	}
	return &ConfigChange{Key: key, Previous: previous, Value: current,
		Changed: !sameJSON(patched, before), raw: patched, cfg: cfg}, nil
}

// Apply writes the patched config.json, makes it st's config so a render
// that follows uses it, and logs a config line named config.KEY from the
// old to the new effective value; an unchanged plan does nothing.
func (c *ConfigChange) Apply(st *store.State) error {
	if !c.Changed {
		return nil
	}
	if err := st.SaveConfigRaw(c.raw); err != nil {
		return err
	}
	st.Config = c.cfg
	return Record(st, "config."+c.Key, "config", configValueText(c.Previous), configValueText(c.Value), "", "")
}
