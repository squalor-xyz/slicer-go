package queries

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	idscheme "github.com/squalor-xyz/slicer-go/internal/ids"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
)

// The reads behind `remove`, `retire` and `remove --purge` (Python
// queries.py: dependents, _blockers, _reclaim_check and remove_preview). They
// write nothing, so a preview and the real removal agree.

// subjectLimit is how many recent commit subjects the reclaim check reads, as
// Python's vcs.subjects default.
const subjectLimit = 2000

// Dependents returns the items whose depends_on names id, in index order.
func Dependents(ix *model.Index, id string) []string {
	out := []string{}
	for n := range ix.Items {
		for _, d := range ix.Items[n].DependsOn {
			if d == id {
				out = append(out, ix.Items[n].ID)
				break
			}
		}
	}
	return out
}

// Blockers returns the reasons not to remove id, in the order worth reading:
// dependents, slivers, for a purge the items discovered from it, and done
// status. An id the index lacks is code no_such_item.
func Blockers(st *store.State, id string, purge bool) ([]string, error) {
	it, err := Require(st.Index, id)
	if err != nil {
		return nil, err
	}
	reasons := []string{}
	if citing := Dependents(st.Index, id); len(citing) > 0 {
		reasons = append(reasons, strings.Join(citing, ", ")+" depend(s) on it")
	}
	if kids := SliversOf(st.Index, id); len(kids) > 0 {
		names := make([]string, len(kids))
		for n, k := range kids {
			names[n] = k.ID
		}
		verb := "are slivers"
		if len(kids) == 1 {
			verb = "is a sliver"
		}
		reasons = append(reasons, strings.Join(names, ", ")+" "+verb+" of it")
	}
	if purge {
		var sources []string
		for n := range st.Index.Items {
			if st.Index.Items[n].DiscoveredFrom == id {
				sources = append(sources, st.Index.Items[n].ID)
			}
		}
		if len(sources) > 0 {
			reasons = append(reasons, strings.Join(sources, ", ")+" discovered from it")
		}
	}
	if it.Status == st.Config.DoneStatus {
		reasons = append(reasons, "it is done; removing it hides landed work")
	}
	return reasons, nil
}

// ReclaimCheck reports whether purging id frees its id, and why. The first
// rule that fails names itself: another item discovered from it, slivers, an
// id outside the project's scheme, an id that is not the most recent one, and
// a commit subject that names it. It does not depend on whether the item is
// still in the index.
func ReclaimCheck(st *store.State, id string) (bool, string) {
	ix := st.Index
	for n := range ix.Items {
		if ix.Items[n].DiscoveredFrom == id {
			return false, id + " is referenced by discovered_from"
		}
	}
	if len(SliversOf(ix, id)) > 0 {
		return false, id + " is referenced by parent"
	}
	number, ok := idscheme.ParseID(id, ix.IDPrefix)
	if !ok {
		return false, id + " is not an allocated id"
	}
	if number+1 != ix.NextID {
		return false, id + " is not the most recent id"
	}
	cited := 0
	for _, s := range vcs.Subjects(st.Root, subjectLimit) {
		if mentions(s, id) {
			cited++
		}
	}
	if cited > 0 {
		return false, fmt.Sprintf("%s is named in %d commit subject(s)", id, cited)
	}
	return true, "it was the most recent id and nothing refers to it"
}

// mentions reports whether Python's re.search(rf"\b{re.escape(id)}\b", s)
// matches: id occurs in s with a word boundary before and after it. A word
// character is Python's for str patterns: a letter, a number or '_'.
func mentions(s, id string) bool {
	if id == "" {
		return false
	}
	first, _ := utf8.DecodeRuneInString(id)
	last, _ := utf8.DecodeLastRuneInString(id)
	for from := 0; from <= len(s); {
		at := strings.Index(s[from:], id)
		if at < 0 {
			return false
		}
		at += from
		before, after := rune(-1), rune(-1)
		if at > 0 {
			before, _ = utf8.DecodeLastRuneInString(s[:at])
		}
		if end := at + len(id); end < len(s) {
			after, _ = utf8.DecodeRuneInString(s[end:])
		}
		if isWordRune(before) != isWordRune(first) && isWordRune(last) != isWordRune(after) {
			return true
		}
		_, size := utf8.DecodeRuneInString(s[at:])
		from = at + size
	}
	return false
}

func isWordRune(r rune) bool {
	return r >= 0 && (r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r))
}

// RemovePreview is what `remove --dry-run` would do, computed without writing
// anything. File is the slice file's path, valid when HasFile; IDFreed and
// Reason are set only for a purge.
type RemovePreview struct {
	ID, Mode string
	Blockers []string
	File     string
	HasFile  bool
	IDFreed  bool
	Reason   string
}

// PreviewRemoval reports the effect of a purge or a retirement of id:
// blockers, the slice file and, for a purge, the fate of the id. An id the
// index lacks is code no_such_item.
func PreviewRemoval(st *store.State, id string, purge bool) (*RemovePreview, error) {
	if _, err := Require(st.Index, id); err != nil {
		return nil, err
	}
	blockers, err := Blockers(st, id, purge)
	if err != nil {
		return nil, err
	}
	p := &RemovePreview{ID: id, Mode: "retire", Blockers: blockers}
	if file := st.FindSliceFile(id); file != "" {
		p.File, p.HasFile = file, true
	}
	if purge {
		p.Mode = "purge"
		p.IDFreed, p.Reason = ReclaimCheck(st, id)
	}
	return p, nil
}
