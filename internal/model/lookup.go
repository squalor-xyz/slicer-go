package model

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
)

// The lookups and derived values of Python model.py that render, graph and
// the read commands share.

// DisplayTitle is the short title when it is a non-empty string, else the
// title.
func (i *Item) DisplayTitle() string {
	if short, ok := i.ShortTitle.(jsonio.String); ok && short != "" {
		return string(short)
	}
	return i.Title
}

// Score is the base priority: importance leads, urgency breaks ties.
func (i *Item) Score() int { return i.Importance*10 + i.Urgency }

// Quadrant is the Eisenhower quadrant, or "-" when either axis is the neutral
// 2.
func (i *Item) Quadrant() string {
	if i.Importance == 2 || i.Urgency == 2 {
		return "-"
	}
	important, urgent := i.Importance == 3, i.Urgency == 3
	switch {
	case important && urgent:
		return "do-now"
	case important:
		return "schedule"
	case urgent:
		return "delegate"
	}
	return "drop"
}

// CompareEffort orders set efforts first, lightest first, then unset ones
// (Python effort_rank); a stable sort keeps ties in place.
func CompareEffort(a, b *Item) int {
	rank := func(it *Item) [2]int {
		if it.Effort == nil {
			return [2]int{1, 0}
		}
		return [2]int{0, *it.Effort}
	}
	ra, rb := rank(a), rank(b)
	if c := cmp.Compare(ra[0], rb[0]); c != 0 {
		return c
	}
	return cmp.Compare(ra[1], rb[1])
}

// Get returns the first item with id, or nil.
func (ix *Index) Get(id string) *Item {
	for n := range ix.Items {
		if ix.Items[n].ID == id {
			return &ix.Items[n]
		}
	}
	return nil
}

// Get returns the first record with id, or nil.
func (c *Catalog) Get(id string) *CatalogRecord {
	for n := range c.Records {
		if c.Records[n].ID == id {
			return &c.Records[n]
		}
	}
	return nil
}

// OfKind lists a kind's active records in stored order, then its retired
// ones when retired is set.
func (c *Catalog) OfKind(kind string, retired bool) []CatalogRecord {
	var active, done []CatalogRecord
	for _, r := range c.Records {
		switch {
		case r.Kind != kind:
		case r.Status == "active":
			active = append(active, r)
		case r.Status == "retired":
			done = append(done, r)
		}
	}
	if !retired {
		return active
	}
	return append(active, done...)
}

// PassKeys lists the declared release targets, then the other keys items
// use, in first-use order, each key once.
func (ix *Index) PassKeys() []string {
	keys := []string{}
	for _, p := range ix.Passes {
		if !slices.Contains(keys, p.Key) {
			keys = append(keys, p.Key)
		}
	}
	for _, it := range ix.Items {
		if !slices.Contains(keys, it.PassKey) {
			keys = append(keys, it.PassKey)
		}
	}
	return keys
}

// PassInfo returns the declared release target with key, or nil.
func (ix *Index) PassInfo(key string) *PassInfo {
	for n := range ix.Passes {
		if ix.Passes[n].Key == key {
			return &ix.Passes[n]
		}
	}
	return nil
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// Text is the line `slicer log` prints for the entry.
func (l *LogEntry) Text() string {
	line := fmt.Sprintf("%s  %-5s %-8s %s -> %s  %s", l.When, l.Item, l.Action, dash(l.From), dash(l.To), l.Note)
	line = strings.TrimRightFunc(line, pytext.IsSpace)
	if l.By != "" {
		line += "  by " + l.By
	}
	return line
}

// NewestFirst returns the entries newest first by timestamp text; among equal
// timestamps the later-appended entry comes first.
func NewestFirst(entries []LogEntry) []LogEntry {
	out := slices.Clone(entries)
	slices.Reverse(out)
	slices.SortStableFunc(out, func(a, b LogEntry) int { return strings.Compare(b.When, a.When) })
	return out
}
