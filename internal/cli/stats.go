package cli

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

func init() { handlers["stats"] = Handler{Run: runStats} }

// countsText joins each value and its count with " · ".
func countsText(counts []ops.OutlineCount) string {
	parts := make([]string, len(counts))
	for i, c := range counts {
		parts[i] = fmt.Sprintf("%s %d", c.Key, c.N)
	}
	return strings.Join(parts, " · ")
}

// runStats is Python cmd_stats: the census `status` shares, with the counts by
// status, size, tree and release target, and each tree's statuses.
func runStats(ctx *Context) (int, error) {
	if ctx.Args.Bool("recursive") {
		return 0, notImplemented("`slicer stats -r`")
	}
	st, err := store.Load(ctx.Args.String("root"))
	if err != nil {
		return 0, err
	}
	c := takeCensus(st)

	lines := []string{fmt.Sprintf("%d items · %d done (%d%%)", c.total, c.done, c.percent)}
	for _, g := range []struct{ name, body string }{
		{"status", statusTally(st, c.byStatus)},
		{"size", countsText(c.bySize)},
		{"tree", countsText(c.byTree)},
		{"target", countsText(c.byReleaseTarget)},
	} {
		if g.body != "" {
			lines = append(lines, ljust(g.name, 10)+" "+g.body)
		}
	}
	if len(c.byTreeStatus) > 0 {
		lines = append(lines, "progress by tree")
		for _, tree := range slices.Sorted(maps.Keys(c.byTreeStatus)) {
			lines = append(lines, "  "+ljust(tree, 10)+" "+statusTally(st, c.byTreeStatus[tree]))
		}
	}
	return emit(ctx, c.toDict(), strings.Join(lines, "\n"))
}
