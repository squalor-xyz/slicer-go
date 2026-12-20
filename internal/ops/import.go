package ops

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/config"
	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/ids"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/outline"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// Applying a parsed outline, as Python ops.outline_report and apply_outline:
// a census that collects every problem and writes nothing, then an
// all-or-nothing apply of that same census.

// OutlineEntry maps one outline entry to the id it was given or reuses.
type OutlineEntry struct {
	Title, ID string
	Existing  bool
}

// OutlineCount is one key of an insertion-ordered tally.
type OutlineCount struct {
	Key string
	N   int
}

// OutlineReport is what an outline would do, or did. Entries and IDs are
// filled only when there are no problems.
type OutlineReport struct {
	Items, Created, Reused int
	Entries                []OutlineEntry
	Promoted               int
	ByStatus               []OutlineCount
	IDs                    []string
	DependsEdges           int
	OffSchemaSections      []OutlineCount
	Warnings, Problems     []string
	// Preamble is the outline's preamble, nil when it has none.
	Preamble *string

	// depends holds each new spec's resolved dependency titles or existing
	// ids, so applying saves exactly the edges the census counted; parents
	// holds each new spec's resolved parent id once ids are allocated.
	depends map[*outline.ItemSpec][]string
	parents map[*outline.ItemSpec]string
}

// OutlineOptions are import's --force, the outline's preamble (nil for
// none) and the id floor sibling worktrees set. The TUI wizard sets the other
// two: PromoteAll gives every new entry a slice, even one with no lead or
// section, and ReplacePreamble says Preamble was composed from the stored one,
// so differing from it is no problem.
type OutlineOptions struct {
	Force           bool
	Preamble        *string
	IDFloor         int
	PromoteAll      bool
	ReplacePreamble bool
}

func tally(counts []OutlineCount, key string) []OutlineCount {
	for n := range counts {
		if counts[n].Key == key {
			counts[n].N++
			return counts
		}
	}
	return append(counts, OutlineCount{Key: key, N: 1})
}

func countsValue(counts []OutlineCount) jsonio.Object {
	out := jsonio.Object{}
	for _, c := range counts {
		out = append(out, jsonio.Member{Key: c.Key, Value: jsonio.Int(c.N)})
	}
	return out
}

func stringsArray(values []string) jsonio.Array {
	out := jsonio.Array{}
	for _, v := range values {
		out = append(out, jsonio.String(v))
	}
	return out
}

// ToDict is the report's JSON, in Python's key order.
func (r *OutlineReport) ToDict() jsonio.Object {
	entries := jsonio.Array{}
	for _, e := range r.Entries {
		entries = append(entries, jsonio.Object{
			{Key: "title", Value: jsonio.String(e.Title)},
			{Key: "id", Value: jsonio.String(e.ID)},
			{Key: "existing", Value: jsonio.Bool(e.Existing)},
		})
	}
	var preamble jsonio.Value = jsonio.Null{}
	if r.Preamble != nil {
		preamble = jsonio.String(*r.Preamble)
	}
	return jsonio.Object{
		{Key: "items", Value: jsonio.Int(r.Items)},
		{Key: "created", Value: jsonio.Int(r.Created)},
		{Key: "reused", Value: jsonio.Int(r.Reused)},
		{Key: "entries", Value: entries},
		{Key: "promoted", Value: jsonio.Int(r.Promoted)},
		{Key: "by_status", Value: countsValue(r.ByStatus)},
		{Key: "ids", Value: stringsArray(r.IDs)},
		{Key: "depends_edges", Value: jsonio.Int(r.DependsEdges)},
		{Key: "off_schema_sections", Value: countsValue(r.OffSchemaSections)},
		{Key: "warnings", Value: stringsArray(r.Warnings)},
		{Key: "problems", Value: stringsArray(r.Problems)},
		{Key: "preamble", Value: preamble},
	}
}

// existingTitles maps each title, then each display title, to its item id;
// a later item wins a shared name and a display title wins over a title.
func existingTitles(ix *model.Index) map[string]string {
	titles := map[string]string{}
	for _, it := range ix.Items {
		titles[it.Title] = it.ID
	}
	for _, it := range ix.Items {
		titles[it.DisplayTitle()] = it.ID
	}
	return titles
}

// existingItemNamed is the existing item a depends: or parent: value names:
// a title first, then an id.
func existingItemNamed(ix *model.Index, value string) *model.Item {
	if id, ok := existingTitles(ix)[value]; ok {
		return ix.Get(id)
	}
	return ix.Get(value)
}

// outlineParentProblems says what is wrong with a spec's parent:, resolved
// as depends: is: a known title wins, whether an entry of the outline or an
// existing item, else the value must be an existing id; the target must not
// itself be a sliver.
func outlineParentProblems(spec *outline.ItemSpec, specs []*outline.ItemSpec,
	reused map[*outline.ItemSpec]*model.Item, ix *model.Index) []string {
	value := spec.Parent
	if value == "" {
		return nil
	}
	nested := func(grandparent string) []string {
		return []string{fmt.Sprintf("%s: parent %s is itself a sliver of %s; "+
			"a sliver cannot have slivers, so name the parent of that sliver instead",
			pytext.Repr(spec.Title), pytext.Repr(value), grandparent)}
	}
	for _, match := range specs {
		if match.Title != value {
			continue
		}
		if match == spec {
			return []string{pytext.Repr(spec.Title) + ": parent cannot be the entry itself; name the slice it is a sliver of"}
		}
		grandparent := match.Parent
		if existing := reused[match]; existing != nil {
			grandparent = existing.Parent
		}
		if grandparent != "" {
			return nested(grandparent)
		}
		return nil
	}
	target := existingItemNamed(ix, value)
	if target == nil {
		return []string{fmt.Sprintf("%s: parent %s is neither a title in this outline or the roadmap nor an existing item ID",
			pytext.Repr(spec.Title), pytext.Repr(value))}
	}
	if target.Parent != "" {
		return nested(target.Parent)
	}
	return nil
}

// resolveOutlineDepends turns raw depends: values into titles or existing
// ids, plus the references that match nothing. A whole value that is a known
// title wins, so a title may hold commas; any other value is split on
// commas. Order is declared order; nothing is deduplicated.
func resolveOutlineDepends(raw []string, known map[string]bool, ix *model.Index) (resolved, unknown []string) {
	resolved = []string{}
	for _, value := range raw {
		value = pytext.Strip(value)
		pieces := []string{value}
		if !known[value] {
			pieces = outline.SplitList(value)
		}
		for _, piece := range pieces {
			if known[piece] || existingItemNamed(ix, piece) != nil {
				resolved = append(resolved, piece)
			} else {
				unknown = append(unknown, piece)
			}
		}
	}
	return resolved, unknown
}

// ReportOutline is what specs would do to st and everything wrong with them,
// as Python outline_report. It writes nothing and leaves st unchanged; an id
// allocation failure comes back as the error. In a linked worktree each new
// entry's id is the placeholder PREFIX_?????? until ApplyOutline draws it.
// ApplyOutline runs it first, so a dry run and an import show the same census.
func ReportOutline(st *store.State, specs []*outline.ItemSpec, o OutlineOptions) (*OutlineReport, error) {
	cfg, ix := st.Config, st.Index
	r := &OutlineReport{Items: len(specs), Entries: []OutlineEntry{}, IDs: []string{}, Warnings: []string{},
		Problems: []string{}, depends: map[*outline.ItemSpec][]string{}, parents: map[*outline.ItemSpec]string{}}
	reused := map[*outline.ItemSpec]*model.Item{}
	var newSpecs []*outline.ItemSpec
	for _, spec := range specs {
		reused[spec] = KeyedItem(st, spec.Key)
		if reused[spec] == nil {
			newSpecs = append(newSpecs, spec)
		}
	}
	r.Created = len(newSpecs)
	r.Reused = len(specs) - r.Created
	for _, spec := range newSpecs {
		if o.PromoteAll || spec.HasSlice() {
			r.Promoted++
		}
	}
	known := map[string]bool{}
	for _, spec := range specs {
		known[spec.Title] = true
	}
	for _, it := range ix.Items {
		known[it.Title] = true
		known[it.DisplayTitle()] = true
	}
	unknownDeps := map[*outline.ItemSpec][]string{}
	for _, spec := range newSpecs {
		r.depends[spec], unknownDeps[spec] = resolveOutlineDepends(spec.Depends, known, ix)
	}
	for _, spec := range specs {
		if it := reused[spec]; it != nil {
			r.ByStatus = tally(r.ByStatus, it.Status)
			continue
		}
		r.ByStatus = tally(r.ByStatus, statusOr(spec.Status, cfg))
		r.DependsEdges += len(r.depends[spec])
		for _, section := range spec.Sections {
			if !slices.Contains(cfg.Sections, section.Heading) {
				r.OffSchemaSections = tally(r.OffSchemaSections, section.Heading)
			}
		}
	}

	problems := []string{}
	keys := map[string]bool{}
	for _, spec := range specs {
		if spec.Key == "" {
			continue
		}
		if keys[spec.Key] {
			problems = append(problems, fmt.Sprintf("key %s appears twice in the outline", pytext.Repr(spec.Key)))
		}
		keys[spec.Key] = true
	}
	seen := map[string]bool{}
	for _, spec := range specs {
		if seen[spec.Title] {
			problems = append(problems, pytext.Repr(spec.Title)+" appears twice in the outline")
		}
		seen[spec.Title] = true
	}
	if !o.Force {
		existing := map[string]string{}
		for _, it := range ix.Items {
			existing[it.DisplayTitle()] = it.ID
		}
		for _, it := range ix.Items {
			existing[it.Title] = it.ID
		}
		named := map[string]bool{}
		for _, spec := range newSpecs {
			if named[spec.Title] {
				continue
			}
			named[spec.Title] = true
			if id, ok := existing[spec.Title]; ok {
				problems = append(problems, fmt.Sprintf("%s already exists as %s; pass --force to add it anyway",
					pytext.Repr(spec.Title), id))
			}
		}
	}

	for _, spec := range newSpecs {
		title := pytext.Repr(spec.Title)
		if err := checkSpecText(spec); err != nil {
			problems = append(problems, title+": "+err.Error())
		}
		if spec.Status != "" && !knownStatus(st, spec.Status) {
			problems = append(problems, title+": "+unknownStatus(st, spec.Status).Error())
		}
		if spec.DiscoveredFrom != "" && ix.Get(spec.DiscoveredFrom) == nil {
			problems = append(problems, fmt.Sprintf("%s: discovered_from unknown id %s; use an existing item ID",
				title, pytext.Repr(spec.DiscoveredFrom)))
		}
		problems = append(problems, outlineParentProblems(spec, specs, reused, ix)...)
		for _, dep := range unknownDeps[spec] {
			problems = append(problems, fmt.Sprintf("%s: depends on %s, which is neither a title in the outline "+
				"or roadmap nor an existing item ID", title, pytext.Repr(dep)))
		}
		if heading := boundaryInBoth(spec.Lead, spec.Sections, cfg.Boundary); heading != "" {
			problems = append(problems, fmt.Sprintf("%s: boundary paragraph in the lead and in section %s",
				title, pytext.Repr(heading)))
		}
	}
	var unscored []string
	for _, spec := range newSpecs {
		status := statusOr(spec.Status, cfg)
		if (status == cfg.OpenStatus || status == cfg.StartedStatus) &&
			spec.Importance == 2 && spec.Urgency == 2 && spec.Effort == nil {
			unscored = append(unscored, pytext.Repr(spec.Title))
		}
	}
	if len(unscored) > 0 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("%d item(s) unscored (importance 2, urgency 2, no effort), "+
			"so they rank on nothing; add importance:, urgency: and effort: keys: %s", len(unscored), strings.Join(unscored, ", ")))
	}
	if r.Created > 0 && o.Preamble != nil && ix.Preamble != "" && ix.Preamble != *o.Preamble && !o.Force && !o.ReplacePreamble {
		problems = append(problems, "preamble differs from the one already stored; pass --force to replace it")
	}
	r.Preamble = o.Preamble
	r.Problems = problems
	if len(problems) > 0 {
		return r, nil
	}
	// The ids an apply would hand out, against a copy of the counter. In a
	// linked worktree a new entry gets a placeholder instead: ApplyOutline draws
	// the provisional id, and no counter is used here.
	provisional := provisionalIDs(st)
	draft := *ix
	for _, spec := range specs {
		id := ""
		if it := reused[spec]; it != nil {
			id = it.ID
		} else if provisional {
			id = ix.IDPrefix + "_??????"
		} else {
			var err error
			if id, err = ids.Allocate(&draft, nil, o.IDFloor); err != nil {
				return nil, err
			}
		}
		r.IDs = append(r.IDs, id)
		r.Entries = append(r.Entries, OutlineEntry{Title: spec.Title, ID: id, Existing: reused[spec] != nil})
	}
	r.parents = outlineParents(ix, specs, r.IDs)
	return r, nil
}

// outlineParents maps each spec with a parent: to the id it names. A value
// that is a title in specs, or of the roadmap, names the id idOf gives that
// spec (lookupOr); any other value is taken as the id itself.
func outlineParents(ix *model.Index, specs []*outline.ItemSpec, idOf []string) map[*outline.ItemSpec]string {
	byTitle := existingTitles(ix)
	for n, spec := range specs {
		byTitle[spec.Title] = idOf[n]
	}
	parents := map[*outline.ItemSpec]string{}
	for _, spec := range specs {
		if spec.Parent != "" {
			parents[spec] = lookupOr(byTitle, spec.Parent)
		}
	}
	return parents
}

// checkSpecText is Python's _reject_bad_text and _valid_score over a new
// entry's fields: the first refusal, or nil.
func checkSpecText(spec *outline.ItemSpec) error {
	if err := rejectBadText([]Field{{"title", spec.Title}, {"short_title", spec.ShortTitle}, {"size", spec.Size},
		{"findings", spec.Findings}, {"pass_key", spec.PassKey}, {"group", spec.Group}, {"trees", spec.Trees}}); err != nil {
		return err
	}
	if _, err := validScore("importance", spec.Importance); err != nil {
		return err
	}
	_, err := validScore("urgency", spec.Urgency)
	return err
}

func statusOr(status string, cfg *config.Config) string {
	if status == "" {
		return cfg.OpenStatus
	}
	return status
}

func lookupOr(m map[string]string, key string) string {
	if v, ok := m[key]; ok {
		return v
	}
	return key
}

// ApplyOutline appends every new entry of a parsed outline, or writes
// nothing, as Python apply_outline. A report with problems, or with no new
// entry (every one reused by key), comes back with nothing written. Slice
// files are written first and the index last; a failure there removes the
// slice files this call created and leaves st's index as it was. History
// follows the index commit, so a history failure is code io saying the items
// were saved: the batch must not be retried.
func ApplyOutline(st *store.State, specs []*outline.ItemSpec, o OutlineOptions) (*OutlineReport, error) {
	report, err := ReportOutline(st, specs, o)
	if err != nil || len(report.Problems) > 0 || report.Created == 0 {
		return report, err
	}
	cfg, original := st.Config, st.Index
	draft := *original
	draft.Items = slices.Clone(original.Items)
	if o.Preamble != nil {
		draft.Preamble = *o.Preamble
	}
	// Titles resolve to ids once every entry has one, so allocate first.
	byTitle := existingTitles(&draft)
	if provisionalIDs(st) {
		// Draw a provisional id for each new entry, replacing the census
		// placeholders, so no placeholder reaches an item, a slice or history.
		var drawn []string
		for n := range specs {
			if report.Entries[n].Existing {
				continue
			}
			id, err := ids.Provisional(&draft, drawn, rand.Reader)
			if err != nil {
				return nil, err
			}
			drawn = append(drawn, id)
			report.IDs[n] = id
			report.Entries[n].ID = id
		}
		report.parents = outlineParents(original, specs, report.IDs)
	} else {
		for n := 0; n < report.Created; n++ {
			if _, err := ids.Allocate(&draft, nil, o.IDFloor); err != nil {
				return nil, err
			}
		}
	}
	for n, spec := range specs {
		byTitle[spec.Title] = report.IDs[n]
	}

	var pending []*model.Slice
	for n, spec := range specs {
		newID := report.IDs[n]
		if draft.Get(newID) != nil {
			continue
		}
		depends := []string{}
		for _, d := range report.depends[spec] {
			depends = append(depends, lookupOr(byTitle, d))
		}
		shortTitle := spec.ShortTitle
		if shortTitle == "" {
			shortTitle = spec.Title
		}
		// The release target is never inherited from the previous item: an
		// outline says where its own entries belong.
		it := model.Item{
			ID: newID, Key: spec.Key, Title: spec.Title, ShortTitle: jsonio.String(shortTitle),
			Status: statusOr(spec.Status, cfg), HasSlice: o.PromoteAll || spec.HasSlice(), Size: jsonio.String(spec.Size),
			Trees: append([]string{}, spec.Trees...), Findings: jsonio.String(spec.Findings),
			DiscoveredFrom: spec.DiscoveredFrom, Parent: report.parents[spec], PassKey: spec.PassKey,
			Wave: copyInt(spec.Wave), Group: spec.Group, DependsOn: depends, Importance: spec.Importance,
			Urgency: spec.Urgency, Effort: copyInt(spec.Effort), Flags: []string{}, Cites: []string{},
		}
		draft.Items = append(draft.Items, it)
		if it.HasSlice {
			sl, err := sliceFromSpec(spec, &it, cfg)
			if err != nil {
				return nil, err
			}
			pending = append(pending, sl)
		}
	}

	// Slice files first and the index last, so a crash never leaves the
	// index naming a slice that is not there. The slice folder follows the
	// draft's statuses, so the draft is the state's index while saving.
	st.Index = &draft
	var created []string
	fail := func(err error) (*OutlineReport, error) {
		st.Index = original
		for _, path := range created {
			os.Remove(path)
		}
		return nil, err
	}
	for _, sl := range pending {
		path, err := st.SlicePath(sl.ID)
		if err != nil {
			return fail(err)
		}
		_, statErr := os.Stat(path)
		existed := !errors.Is(statErr, fs.ErrNotExist)
		if _, err := st.SaveSlice(sl); err != nil {
			return fail(err)
		}
		if _, err := os.Stat(path); !existed && err == nil {
			created = append(created, path)
		}
	}
	if err := st.SaveIndex(); err != nil {
		return fail(err)
	}
	for n, spec := range specs {
		if report.Entries[n].Existing {
			continue
		}
		if err := Record(st, report.IDs[n], "add", "", statusOr(spec.Status, cfg), spec.Title, ""); err != nil {
			return report, &serr.SlicerError{Code: "io", Message: "items saved, but history could not be written: " + err.Error()}
		}
	}
	return report, nil
}

// boundaryInBoth is the heading of a section that carries a boundary
// paragraph when the lead carries one too, else "".
func boundaryInBoth(lead []string, sections []outline.Section, marker string) string {
	if marker == "" || !slices.ContainsFunc(lead, func(p string) bool { return strings.HasPrefix(p, marker) }) {
		return ""
	}
	for _, section := range sections {
		for _, paragraph := range strings.Split(section.Body, "\n\n") {
			if strings.HasPrefix(paragraph, marker) {
				return section.Heading
			}
		}
	}
	return ""
}

// sliceFromSpec builds an entry's slice: the configured headings in config
// order, then the outline's other headings, bodies filled from the outline;
// the boundary is lifted from the lead, else a section, else the bare marker.
func sliceFromSpec(spec *outline.ItemSpec, it *model.Item, cfg *config.Config) (*model.Slice, error) {
	supplied := map[string]string{}
	for _, s := range spec.Sections {
		supplied[s.Heading] = s.Body
	}
	order := slices.Clone(cfg.Sections)
	for _, s := range spec.Sections {
		if !slices.Contains(cfg.Sections, s.Heading) {
			order = append(order, s.Heading)
		}
	}
	sections := make([]model.Section, 0, len(order))
	asOutline := make([]outline.Section, 0, len(order))
	for _, h := range order {
		sections = append(sections, model.Section{Heading: h, Body: supplied[h]})
		asOutline = append(asOutline, outline.Section{Heading: h, Body: supplied[h]})
	}
	if heading := boundaryInBoth(spec.Lead, asOutline, cfg.Boundary); heading != "" {
		return nil, &serr.SlicerError{Code: "bad_promote_source",
			Message: fmt.Sprintf("%s: boundary paragraph in the lead and in section %s", it.ID, pytext.Repr(heading))}
	}
	lead := append([]string{}, spec.Lead...)
	boundary := model.ExtractBoundary(sections, cfg.Boundary, &lead)
	if boundary == "" {
		boundary = cfg.Boundary
	}
	return &model.Slice{
		ID: it.ID, Title: it.Title, Lead: lead, FindingsNote: valueText(it.Findings), Size: valueText(it.Size),
		Flags: slices.Clone(it.Flags), TreesNote: strings.Join(it.Trees, ", "), TreesPlural: len(it.Trees) > 1,
		Sections: sections, Boundary: boundary, Notes: []string{},
	}, nil
}
