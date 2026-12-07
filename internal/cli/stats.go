package cli

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/config"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

func init() { handlers["stats"] = Handler{Run: runStats} }

// tally is one key's item count. A slice of them keeps the order Python's
// dicts print in.
type tally struct {
	key string
	n   int
}

func addTally(counts []tally, key string) []tally {
	for i := range counts {
		if counts[i].key == key {
			counts[i].n++
			return counts
		}
	}
	return append(counts, tally{key, 1})
}

// countItems is Python model.counts: every non-empty value of every item,
// the most frequent first and ties by name.
func countItems(items []model.Item, values func(*model.Item) []string) []tally {
	var out []tally
	for i := range items {
		for _, v := range values(&items[i]) {
			if v != "" {
				out = addTally(out, v)
			}
		}
	}
	slices.SortFunc(out, func(a, b tally) int {
		return cmp.Or(cmp.Compare(b.n, a.n), strings.Compare(a.key, b.key))
	})
	return out
}

// treeTally is the status counts of one tree.
type treeTally struct {
	tree     string
	statuses []tally
}

// treeStatuses is Python model.cross_counts of trees by status: trees by
// name, each one's statuses in the order the items first show them.
func treeStatuses(items []model.Item) []treeTally {
	rows := map[string][]tally{}
	for _, it := range items {
		for _, tree := range it.Trees {
			if tree != "" {
				rows[tree] = addTally(rows[tree], it.Status)
			}
		}
	}
	out := make([]treeTally, 0, len(rows))
	for tree, statuses := range rows {
		out = append(out, treeTally{tree, statuses})
	}
	slices.SortFunc(out, func(a, b treeTally) int { return strings.Compare(a.tree, b.tree) })
	return out
}

// census is Python cli_common._census, which `stats` and `status` share.
type census struct {
	total, done, percent           int
	status, size, tree, passTarget []tally
	byTreeStatus                   []treeTally
}

// takeCensus counts only done_status as done: a retired item is in the total
// alone. The percent rounds half to even, as Python's round does.
func takeCensus(cfg *config.Config, items []model.Item) census {
	c := census{
		total:        len(items),
		status:       countItems(items, func(it *model.Item) []string { return []string{it.Status} }),
		size:         countItems(items, func(it *model.Item) []string { return []string{valueText(it.Size)} }),
		tree:         countItems(items, func(it *model.Item) []string { return it.Trees }),
		passTarget:   countItems(items, func(it *model.Item) []string { return []string{it.PassKey} }),
		byTreeStatus: treeStatuses(items),
	}
	for _, it := range items {
		if it.Status == cfg.DoneStatus {
			c.done++
		}
	}
	if c.total > 0 {
		c.percent = int(math.RoundToEven(float64(c.done*100) / float64(c.total)))
	}
	return c
}

func tallyObject(counts []tally) jsonio.Object {
	out := jsonio.Object{}
	for _, t := range counts {
		out = append(out, jsonio.Member{Key: t.key, Value: jsonio.Int(t.n)})
	}
	return out
}

// payload is the census as `--json` prints it. by_pass is the old name of
// by_release_target.
func (c census) payload() jsonio.Object {
	trees := jsonio.Object{}
	for _, row := range c.byTreeStatus {
		trees = append(trees, jsonio.Member{Key: row.tree, Value: tallyObject(row.statuses)})
	}
	return jsonio.Object{
		{Key: "total", Value: jsonio.Int(c.total)},
		{Key: "completion", Value: jsonio.Object{
			{Key: "done", Value: jsonio.Int(c.done)},
			{Key: "total", Value: jsonio.Int(c.total)},
			{Key: "percent", Value: jsonio.Int(c.percent)},
		}},
		{Key: "by_status", Value: tallyObject(c.status)},
		{Key: "by_size", Value: tallyObject(c.size)},
		{Key: "by_tree", Value: tallyObject(c.tree)},
		{Key: "by_release_target", Value: tallyObject(c.passTarget)},
		{Key: "by_pass", Value: tallyObject(c.passTarget)},
		{Key: "by_tree_status", Value: trees},
	}
}

// tallyText joins "name count" pairs, naming each key with name.
func tallyText(counts []tally, name func(string) string) string {
	parts := make([]string, len(counts))
	for i, t := range counts {
		parts[i] = fmt.Sprintf("%s %d", name(t.key), t.n)
	}
	return strings.Join(parts, " · ")
}

// runStats is Python cmd_stats: the item counts by status, size, tree and
// release target, and each tree's statuses.
func runStats(ctx *Context) (int, error) {
	if ctx.Args.Bool("recursive") {
		return 0, notImplemented("`slicer stats -r`")
	}
	st, err := store.Load(ctx.Args.String("root"))
	if err != nil {
		return 0, err
	}
	c := takeCensus(st.Config, st.Index.Items)
	key := func(k string) string { return k }

	lines := []string{fmt.Sprintf("%d items · %d done (%d%%)", c.total, c.done, c.percent)}
	for _, g := range []struct {
		name   string
		counts []tally
		label  func(string) string
	}{
		{"status", c.status, st.Config.StatusLabel},
		{"size", c.size, key},
		{"tree", c.tree, key},
		{"target", c.passTarget, key},
	} {
		if len(g.counts) > 0 {
			lines = append(lines, ljust(g.name, 10)+" "+tallyText(g.counts, g.label))
		}
	}
	if len(c.byTreeStatus) > 0 {
		lines = append(lines, "progress by tree")
		for _, row := range c.byTreeStatus {
			lines = append(lines, "  "+ljust(row.tree, 10)+" "+tallyText(row.statuses, st.Config.StatusLabel))
		}
	}
	return emit(ctx, c.payload(), strings.Join(lines, "\n"))
}
