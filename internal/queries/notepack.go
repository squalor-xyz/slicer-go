package queries

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
)

// trustLevels are the note trust levels, lowest first (Python vocab.TRUST).
var trustLevels = []string{"unverified", "machine-confirmed", "human-reviewed"}

// PackOptions is what one note selection asks for. Now is the time
// stale_after is judged against, the same for every item of a call. Nil Kinds
// keeps every kind, "" is the kind of an untyped note, and a nil Budget is
// unlimited.
type PackOptions struct {
	Now      time.Time
	Kinds    []string
	MinTrust string
	Budget   *int
}

// NotePack is one selection, in rank order: the selected records, the
// selected slice notes, the text of both together, and the manifest saying
// what was taken and why the rest was not.
type NotePack struct {
	Records    []model.NoteRecord
	SliceNotes []string
	Texts      []string
	Manifest   jsonio.Object
}

type packCandidate struct {
	id, kind, text, staleAfter string
	trust                      int
	created                    time.Time
	dated                      bool
	record                     *model.NoteRecord // nil for a slice note
}

// SelectNotes picks the whole notes of one item that fit the options (Python
// note_pack.select). The slice's own notes follow the records as
// slice-legacy-N, unverified and with no kind or date. A note is left out as
// retracted, kind, expired (stale_after at or before Now), trust or budget,
// the first that applies. The rest rank by trust, then dated before undated,
// then newest first, ties in stored order; each is taken when its text, and
// one separator after the first, still fits the budget in characters. It
// changes neither records nor sliceNotes. A stale_after that is not a time
// with a zone is code corrupt.
func SelectNotes(records []model.NoteRecord, sliceNotes []string, o PackOptions) (NotePack, error) {
	minTrust := slices.Index(trustLevels, o.MinTrust)
	if minTrust < 0 {
		return NotePack{}, usage("unknown minimum trust %s; choose %s", pytext.Repr(o.MinTrust), strings.Join(trustLevels, ", "))
	}
	if o.Budget != nil && *o.Budget < 0 {
		return NotePack{}, usage("--notes-budget must be a nonnegative integer")
	}
	var candidates []packCandidate
	for n := range records {
		r := &records[n]
		c := packCandidate{id: r.ID, kind: r.Kind, text: r.Display(), staleAfter: r.StaleAfter,
			trust: slices.Index(trustLevels, r.Trust()), record: r}
		c.created, c.dated = pytext.FromISOFormat(r.CreatedAt)
		candidates = append(candidates, c)
	}
	for n, text := range sliceNotes {
		candidates = append(candidates, packCandidate{id: fmt.Sprintf("slice-legacy-%d", n+1), text: text})
	}
	reasons := map[string]string{}
	var eligible []packCandidate
	for _, c := range candidates {
		if c.record != nil && c.record.Retracted() {
			reasons[c.id] = "retracted"
			continue
		}
		if o.Kinds != nil && !slices.Contains(o.Kinds, c.kind) {
			reasons[c.id] = "kind"
			continue
		}
		expired := false
		if c.staleAfter != "" {
			expiry, ok := pytext.FromISOFormat(c.staleAfter)
			if !ok {
				return NotePack{}, &serr.SlicerError{Code: "corrupt",
					Message: "note " + c.id + " has invalid stale_after; repair its timestamp"}
			}
			expired = !expiry.After(o.Now)
		}
		switch {
		case expired:
			reasons[c.id] = "expired"
		case c.trust < minTrust:
			reasons[c.id] = "trust"
		default:
			eligible = append(eligible, c)
		}
	}
	slices.SortStableFunc(eligible, func(a, b packCandidate) int {
		dated := func(c packCandidate) int {
			if c.dated {
				return 1
			}
			return 0
		}
		return cmp.Or(cmp.Compare(b.trust, a.trust), cmp.Compare(dated(b), dated(a)), b.created.Compare(a.created))
	})
	var pack NotePack
	selected := jsonio.Array{}
	characters := 0
	for _, c := range eligible {
		cost := utf8.RuneCountInString(c.text)
		if len(selected) > 0 {
			cost++
		}
		if o.Budget != nil && characters+cost > *o.Budget {
			reasons[c.id] = "budget"
			continue
		}
		characters += cost
		selected = append(selected, jsonio.String(c.id))
		pack.Texts = append(pack.Texts, c.text)
		if c.record != nil {
			pack.Records = append(pack.Records, *c.record)
		} else {
			pack.SliceNotes = append(pack.SliceNotes, c.text)
		}
	}
	omitted := jsonio.Array{}
	for _, c := range candidates {
		if reason, ok := reasons[c.id]; ok {
			omitted = append(omitted, jsonio.Object{{Key: "id", Value: jsonio.String(c.id)},
				{Key: "reason", Value: jsonio.String(reason)}})
		}
	}
	var budget jsonio.Value = jsonio.Null{}
	if o.Budget != nil {
		budget = jsonio.Int(*o.Budget)
	}
	pack.Manifest = jsonio.Object{
		{Key: "selected_ids", Value: selected},
		{Key: "omitted", Value: omitted},
		{Key: "characters", Value: jsonio.Int(characters)},
		{Key: "budget", Value: budget},
		{Key: "min_trust", Value: jsonio.String(o.MinTrust)},
	}
	return pack, nil
}
