package queries

import (
	"cmp"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/squalor-xyz/slicer-go/internal/config"
	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/store"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
)

// The reads behind list, find, deps and show (Python queries.py, the
// find helpers of cli_queue.py and the sibling-work reads of store.py).

// SliversOf returns the items whose parent is id, in index order.
func SliversOf(ix *model.Index, id string) []*model.Item {
	out := []*model.Item{}
	for n := range ix.Items {
		if ix.Items[n].Parent == id {
			out = append(out, &ix.Items[n])
		}
	}
	return out
}

// LiveSpecGaps is SpecGaps for an open or started item, the pool next draws
// from; any other status has none.
func LiveSpecGaps(st *store.State, it *model.Item) (empty, placeholders []string, err error) {
	cfg := st.Config
	if it.Status == "" || (it.Status != cfg.OpenStatus && it.Status != cfg.StartedStatus) {
		return []string{}, []string{}, nil
	}
	return SpecGaps(st, it)
}

// ItemFilePaths returns the paths in an item's files_section as `show --json`
// reports them, before overlap_ignore. No slice, no section or a blank one
// names none.
func ItemFilePaths(st *store.State, id string) ([]string, error) {
	sl, ok, err := st.Slices.Get(id)
	if err != nil || !ok {
		return []string{}, err
	}
	section := sl.Section(st.Config.FilesSection)
	if section == nil || pytext.Strip(section.Body) == "" {
		return []string{}, nil
	}
	top, err := TopLevel(st.Root)
	if err != nil {
		return nil, err
	}
	return ItemPaths(st, id, top)
}

// Overlap is the paths two items share by their files_section.
type Overlap struct {
	A, B   string
	Shared []string
}

// ToDict returns {a, b, shared}.
func (o Overlap) ToDict() jsonio.Object {
	shared := jsonio.Array{}
	for _, p := range o.Shared {
		shared = append(shared, jsonio.String(p))
	}
	return jsonio.Object{{Key: "a", Value: jsonio.String(o.A)}, {Key: "b", Value: jsonio.String(o.B)},
		{Key: "shared", Value: shared}}
}

// PathOverlap returns the paths each pair of items shares, in argument order
// and the first item's path order, leaving out overlap_ignore paths. It needs
// files_section, and every id must be an item.
func PathOverlap(st *store.State, ids []string) ([]Overlap, error) {
	if err := RequireFilesSection(st.Config, "deps --overlap"); err != nil {
		return nil, err
	}
	for _, id := range ids {
		if _, err := Require(st.Index, id); err != nil {
			return nil, err
		}
	}
	top, err := TopLevel(st.Root)
	if err != nil {
		return nil, err
	}
	counted := map[string][]string{}
	for _, id := range ids {
		named, err := ItemPaths(st, id, top)
		if err != nil {
			return nil, err
		}
		counted[id] = CountedPaths(st.Config, named)
	}
	out := []Overlap{}
	for at, first := range ids {
		for _, second := range ids[at+1:] {
			shared := []string{}
			for _, p := range counted[first] {
				if slices.Contains(counted[second], p) {
					shared = append(shared, p)
				}
			}
			out = append(out, Overlap{first, second, shared})
		}
	}
	return out, nil
}

// Require returns the first item with id, or code no_such_item.
func Require(ix *model.Index, id string) (*model.Item, error) {
	if it := ix.Get(id); it != nil {
		return it, nil
	}
	return nil, &serr.SlicerError{Code: "no_such_item", Message: "no such item: " + id}
}

// FindFields are the fields find searches, in scope order.
var FindFields = []string{"id", "title", "short_title", "findings", "body"}

// FindHit is one item find matched: the first field that holds the needle
// and a one-line snippet around the hit.
type FindHit struct {
	Item           *model.Item
	Field, Snippet string
}

// textValue is a field Python keeps unchecked as the string it should be;
// anything but a string reads as empty.
func textValue(v jsonio.Value) string {
	s, _ := v.(jsonio.String)
	return string(s)
}

// fieldText is the searchable text of one field. body is the slice prose:
// boundary, lead, then every section heading and body.
func fieldText(st *store.State, it *model.Item, field string) (string, error) {
	switch field {
	case "id":
		return it.ID, nil
	case "title":
		return it.Title, nil
	case "short_title":
		return textValue(it.ShortTitle), nil
	case "findings":
		return textValue(it.Findings), nil
	}
	sl, ok, err := st.Slices.Get(it.ID)
	if err != nil || !ok {
		return "", err
	}
	parts := append([]string{sl.Boundary}, sl.Lead...)
	for _, s := range sl.Sections {
		parts = append(parts, s.Heading, s.Body)
	}
	return strings.Join(parts, "\n"), nil
}

// Casefold approximates Python's str.casefold: each code point lowered after
// uppercasing, and the sharp s expanded to "ss".
func Casefold(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == 'ß' || r == 'ẞ' {
			b.WriteString("ss")
			continue
		}
		b.WriteRune(unicode.ToLower(unicode.ToUpper(r)))
	}
	return b.String()
}

// Snippet is a one-line window of pad code points around a hit at idx of
// length code points, whitespace collapsed, with "…" where it was cut.
func Snippet(text string, idx, length, pad int) string {
	runes := []rune(text)
	start, end := max(0, idx-pad), min(len(runes), idx+length+pad)
	frag := ""
	if start < end {
		frag = strings.Join(pytext.Fields(string(runes[start:end])), " ")
	}
	if start > 0 {
		frag = "…" + frag
	}
	if end < len(runes) {
		frag += "…"
	}
	return frag
}

// Find returns, in index order, each item with a field in scope that holds
// the casefolded needle.
func Find(st *store.State, fields []string, needle string) ([]FindHit, error) {
	needle = Casefold(needle)
	hits := []FindHit{}
	for n := range st.Index.Items {
		it := &st.Index.Items[n]
		for _, field := range fields {
			text, err := fieldText(st, it, field)
			if err != nil {
				return nil, err
			}
			folded := Casefold(text)
			at := strings.Index(folded, needle)
			if at < 0 {
				continue
			}
			// Python finds in the casefolded text and cuts the original at that
			// code-point index.
			idx := utf8.RuneCountInString(folded[:at])
			hits = append(hits, FindHit{it, field, Snippet(text, idx, utf8.RuneCountInString(needle), 25)})
			break
		}
	}
	return hits, nil
}

// TitleExact returns the items whose stored title equals title exactly.
func TitleExact(ix *model.Index, title string) []FindHit {
	hits := []FindHit{}
	for n := range ix.Items {
		if ix.Items[n].Title == title {
			hits = append(hits, FindHit{&ix.Items[n], "title", title})
		}
	}
	return hits
}

// DisplayedStatus shows a sibling's handoff on an open row as the review
// status, without changing the stored status.
func DisplayedStatus(cfg *config.Config, it *model.Item, siblings []Sibling) string {
	if it.Status == cfg.OpenStatus && cfg.ReviewStatus != "" {
		for _, s := range siblings {
			if s.Status == cfg.ReviewStatus {
				return cfg.ReviewStatus
			}
		}
	}
	return it.Status
}

// ClaimCell is the CLAIM column: the owner when claimed (hidden once done),
// `*` when in progress without one, `wt:NAME` (`wt:NAME+N`) for sibling
// work, otherwise `-`.
func ClaimCell(cfg *config.Config, it *model.Item, siblings []Sibling) string {
	switch {
	case it.Status != cfg.DoneStatus && it.ClaimOwner != "":
		return it.ClaimOwner
	case cfg.InWork()[it.Status]:
		return "*"
	case len(siblings) > 1:
		return "wt:" + siblings[0].Worktree + "+" + strconv.Itoa(len(siblings)-1)
	case len(siblings) == 1:
		return "wt:" + siblings[0].Worktree
	}
	return "-"
}

// SiblingOnly is an open, unclaimed item a sibling worktree has and this
// checkout does not.
type SiblingOnly struct{ ID, Title, Worktree, Status string }

// ToDict returns {id, title, worktree, status}.
func (s SiblingOnly) ToDict() jsonio.Object {
	return jsonio.Object{{Key: "id", Value: jsonio.String(s.ID)}, {Key: "title", Value: jsonio.String(s.Title)},
		{Key: "worktree", Value: jsonio.String(s.Worktree)}, {Key: "status", Value: jsonio.String(s.Status)}}
}

// SiblingWork reads the sibling worktrees once (Python store.sibling_work):
// for each item, the sibling rows this checkout should see, and the open
// sibling items this checkout lacks, by worktree path then id. It reads
// nothing when the root is not the top of a git worktree, and skips a
// sibling whose index or config does not load.
func SiblingWork(st *store.State) (map[string][]Sibling, []SiblingOnly) {
	found := map[string][]Sibling{}
	unseen := []SiblingOnly{}
	if !vcs.AtWorktreeRoot(st.Root) {
		return found, unseen
	}
	// The last copy of a duplicate id wins, as in Python's dict comprehension.
	local := map[string]*model.Item{}
	for n := range st.Index.Items {
		local[st.Index.Items[n].ID] = &st.Index.Items[n]
	}
	for _, sibling := range vcs.SiblingWorktrees(st.Root) {
		ix, err := store.ReadIndex(sibling)
		if err != nil {
			continue
		}
		cfg, err := config.Load(filepath.Join(sibling, store.DirName, store.ConfigName))
		if err != nil {
			continue
		}
		name := filepath.Base(sibling)
		var fresh []*model.Item
		for n := range ix.Items {
			it := &ix.Items[n]
			if local[it.ID] == nil && it.Status == cfg.OpenStatus && it.ClaimOwner == "" && !cfg.InWork()[it.Status] {
				fresh = append(fresh, it)
			}
			if !siblingCounts(cfg, it, local[it.ID], st.Config.DoneStatus) {
				continue
			}
			found[it.ID] = append(found[it.ID], Sibling{Worktree: name, Owner: it.ClaimOwner, Status: it.Status})
		}
		slices.SortStableFunc(fresh, func(a, b *model.Item) int { return compareIDOrder(idOrder(a.ID), idOrder(b.ID)) })
		for _, it := range fresh {
			unseen = append(unseen, SiblingOnly{it.ID, it.Title, name, it.Status})
		}
	}
	return found, unseen
}

// siblingCounts is whether one sibling row is work this checkout should see:
// claimed and in-work rows always; review and done only when this
// checkout's copy has another status and is not done.
func siblingCounts(cfg *config.Config, it, local *model.Item, localDone string) bool {
	if it.ClaimOwner != "" || cfg.InWork()[it.Status] {
		return true
	}
	if local == nil || local.Status == localDone || local.Status == it.Status {
		return false
	}
	if it.Status == cfg.DoneStatus {
		return true
	}
	return cfg.ReviewStatus != "" && it.Status == cfg.ReviewStatus
}

var digitRun = regexp.MustCompile(`[0-9]+`)

type idPart struct {
	digits bool
	n      int
	text   string
}

// idOrder is Python store._id_order: digit runs compare as numbers, so s9
// sorts before s10, and other runs compare casefolded.
func idOrder(id string) []idPart {
	var parts []idPart
	last := 0
	add := func(s string, digits bool) {
		if s == "" {
			return
		}
		if digits {
			n, err := strconv.Atoi(s)
			if err == nil {
				parts = append(parts, idPart{digits: true, n: n})
				return
			}
		}
		parts = append(parts, idPart{text: Casefold(s)})
	}
	for _, m := range digitRun.FindAllStringIndex(id, -1) {
		add(id[last:m[0]], false)
		add(id[m[0]:m[1]], true)
		last = m[1]
	}
	add(id[last:], false)
	return parts
}

func compareIDOrder(a, b []idPart) int {
	for n := range min(len(a), len(b)) {
		x, y := a[n], b[n]
		if x.digits != y.digits {
			if x.digits {
				return 1
			}
			return -1
		}
		if c := cmp.Compare(x.n, y.n); c != 0 {
			return c
		}
		if c := strings.Compare(x.text, y.text); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(a), len(b))
}
