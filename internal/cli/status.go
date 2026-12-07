package cli

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/queries"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// `slicer status` reads without the project lock and writes nothing.
func init() {
	handlers["status"] = Handler{Run: runStatus}
}

// runStatus is Python cli_queue.cmd_status: what is next, how far along the
// roadmap is, what is blocked or skipped, and what only a sibling worktree
// has.
func runStatus(ctx *Context) (int, error) {
	a := ctx.Args
	if a.Bool("recursive") {
		return 0, notImplemented("`slicer status -r`")
	}
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	elsewhere, onlySibling := queries.SiblingWork(st)
	res, err := queries.NextItem(st, 0, queries.Options{Elsewhere: elsewhere})
	if err != nil {
		return 0, err
	}
	var next jsonio.Value = jsonio.Null{}
	nextLine := "nothing unmarked"
	if it := res.Item; it != nil {
		next = append(it.ToDict(), jsonio.Member{Key: "path", Value: pathValue(st.FindSliceFile(it.ID))})
		nextLine = it.ID + "  " + it.DisplayTitle()
	}
	counts := takeCensus(st)
	payload := jsonio.Object{{Key: "next", Value: next}, {Key: "census", Value: counts.toDict()},
		{Key: "blocked", Value: blockedValue(res.Blocked)}}
	progress := fmt.Sprintf("Progress  %d items (%d%% done)", counts.total, counts.percent)
	if tally := statusTally(st, counts.byStatus); tally != "" {
		progress += " · " + tally
	}
	lines := appendBlocked([]string{"Next      " + nextLine, progress}, res.Blocked)
	noteSkips(&payload, &lines, res.Skips, nil)
	if len(onlySibling) > 0 {
		rows := jsonio.Array{}
		for _, r := range onlySibling {
			rows = append(rows, r.ToDict())
		}
		payload = append(payload, jsonio.Member{Key: "only_in_sibling", Value: rows})
		lines = append(lines, siblingOnlyLines(onlySibling)...)
	}
	return emit(ctx, payload, strings.Join(lines, "\n"))
}

// census is the item counts of Python cli_common._census, which `status` and
// `stats` share.
type census struct {
	total, done, percent                      int
	byStatus, bySize, byTree, byReleaseTarget []ops.OutlineCount
	// byTreeStatus holds each tree's statuses in the order the items name them.
	byTreeStatus map[string][]ops.OutlineCount
}

func takeCensus(st *store.State) census {
	items := st.Index.Items
	c := census{
		total:           len(items),
		byStatus:        countItems(items, func(it *model.Item) []string { return []string{it.Status} }),
		bySize:          countItems(items, func(it *model.Item) []string { return []string{sizeKey(it.Size)} }),
		byTree:          countItems(items, func(it *model.Item) []string { return it.Trees }),
		byReleaseTarget: countItems(items, func(it *model.Item) []string { return []string{it.PassKey} }),
		byTreeStatus:    map[string][]ops.OutlineCount{},
	}
	for _, it := range items {
		if it.Status == st.Config.DoneStatus {
			c.done++
		}
		for _, tree := range it.Trees {
			if tree != "" {
				c.byTreeStatus[tree] = addCount(c.byTreeStatus[tree], it.Status)
			}
		}
	}
	if c.total > 0 {
		// Python's round() sends a half to the even number.
		c.percent = int(math.RoundToEven(float64(c.done*100) / float64(c.total)))
	}
	return c
}

// toDict is the census JSON in Python's key order; by_pass repeats
// by_release_target.
func (c census) toDict() jsonio.Object {
	rows := jsonio.Object{}
	for _, tree := range slices.Sorted(maps.Keys(c.byTreeStatus)) {
		rows = append(rows, jsonio.Member{Key: tree, Value: countsObject(c.byTreeStatus[tree])})
	}
	return jsonio.Object{
		{Key: "total", Value: jsonio.Int(c.total)},
		{Key: "completion", Value: jsonio.Object{{Key: "done", Value: jsonio.Int(c.done)},
			{Key: "total", Value: jsonio.Int(c.total)}, {Key: "percent", Value: jsonio.Int(c.percent)}}},
		{Key: "by_status", Value: countsObject(c.byStatus)},
		{Key: "by_size", Value: countsObject(c.bySize)},
		{Key: "by_tree", Value: countsObject(c.byTree)},
		{Key: "by_release_target", Value: countsObject(c.byReleaseTarget)},
		{Key: "by_pass", Value: countsObject(c.byReleaseTarget)},
		{Key: "by_tree_status", Value: rows},
	}
}

// sizeKey is the stored size as Python's str() counts it: null is "None".
func sizeKey(v jsonio.Value) string {
	if _, null := v.(jsonio.Null); null {
		return "None"
	}
	return valueText(v)
}

func addCount(counts []ops.OutlineCount, key string) []ops.OutlineCount {
	for n := range counts {
		if counts[n].Key == key {
			counts[n].N++
			return counts
		}
	}
	return append(counts, ops.OutlineCount{Key: key, N: 1})
}

// countItems is Python model.counts: each non-empty value's count, the most
// frequent first and then by value.
func countItems(items []model.Item, values func(*model.Item) []string) []ops.OutlineCount {
	out := []ops.OutlineCount{}
	for n := range items {
		for _, v := range values(&items[n]) {
			if v != "" {
				out = addCount(out, v)
			}
		}
	}
	slices.SortFunc(out, func(a, b ops.OutlineCount) int {
		return cmp.Or(cmp.Compare(b.N, a.N), cmp.Compare(a.Key, b.Key))
	})
	return out
}

func countsObject(counts []ops.OutlineCount) jsonio.Object {
	out := jsonio.Object{}
	for _, c := range counts {
		out = append(out, jsonio.Member{Key: c.Key, Value: jsonio.Int(c.N)})
	}
	return out
}
