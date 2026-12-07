package cli

import (
	"fmt"
	"strings"
	"unicode/utf8"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/queries"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

func init() {
	handlers["plan-parallel"] = Handler{Run: runPlanParallel}
}

// runPlanParallel is Python cli_queue.cmd_plan_parallel: the parallel sets
// between the work in flight and what they leave out. With no set it exits 2.
func runPlanParallel(ctx *Context) (int, error) {
	a := ctx.Args
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	width, ok := a.Int("width")
	if !ok {
		width = 4
	}
	elsewhere, _ := queries.SiblingWork(st)
	o := queries.Options{Elsewhere: elsewhere, Flags: a.Strings("flag"), NoFlags: a.Strings("no_flag")}
	if a.Has("tree") {
		tree := a.String("tree")
		o.Tree = &tree
	}
	if a.Has("size") {
		size := a.String("size")
		o.Size = &size
	}
	if n, ok := a.Int("max_attempts"); ok {
		o.MaxAttempts = &n
	}
	plan, err := queries.PlanParallel(st, width, o)
	if err != nil {
		return 0, err
	}
	warning, err := queries.FilesSectionWarning(st)
	if err != nil {
		return 0, err
	}
	if warning != "" {
		fmt.Fprintf(ctx.Stderr, "slicer: warning: %s\n", warning)
	}

	var lines []string
	// block adds a heading and its rows, aligned within the block, and returns
	// the rows' JSON. Rows without reasons have no reason key.
	block := func(heading string, rows []queries.Placed, reasons bool) jsonio.Array {
		out := jsonio.Array{}
		idWidth, titleWidth := 0, 0
		for _, r := range rows {
			idWidth = max(idWidth, utf8.RuneCountInString(r.Item.ID))
			titleWidth = max(titleWidth, utf8.RuneCountInString(r.Item.DisplayTitle()))
		}
		if len(rows) > 0 {
			lines = append(lines, heading)
		}
		for _, r := range rows {
			row := jsonio.Object{{Key: "id", Value: jsonio.String(r.Item.ID)}, {Key: "title", Value: jsonio.String(r.Item.Title)}}
			if reasons {
				row = append(row, jsonio.Member{Key: "reason", Value: jsonio.String(r.Reason)})
			}
			out = append(out, row)
			line := "  " + ljust(r.Item.ID, idWidth) + "  " + ljust(r.Item.DisplayTitle(), titleWidth) + "  " + r.Reason
			lines = append(lines, strings.TrimRightFunc(line, pytext.IsSpace))
		}
		return out
	}
	flying := make([]queries.Placed, len(plan.InFlight))
	for n, it := range plan.InFlight {
		flying[n] = queries.Placed{Item: it}
	}
	inFlight := block("in flight", flying, false)
	waves := jsonio.Array{}
	for n, set := range plan.Waves {
		items := block(fmt.Sprintf("wave %d", n+1), set, true)
		waves = append(waves, jsonio.Object{{Key: "wave", Value: jsonio.Int(n + 1)}, {Key: "items", Value: items}})
	}
	unplaced := block("unplaced", plan.Unplaced, true)
	if len(plan.Blocked) > 0 {
		lines = appendBlocked(lines, plan.Blocked)
	}
	payload := jsonio.Object{{Key: "width", Value: jsonio.Int(plan.Width)}, {Key: "waves", Value: waves},
		{Key: "in_flight", Value: inFlight}, {Key: "unplaced", Value: unplaced},
		{Key: "blocked", Value: blockedValue(plan.Blocked)}}
	if len(plan.WaveConflicts) > 0 {
		rows := jsonio.Array{}
		for _, c := range plan.WaveConflicts {
			rows = append(rows, c.ToDict())
			lines = append(lines, fmt.Sprintf("wave conflict: %s (wave %d) depends on %s (wave %d)",
				c.ID, c.Wave, c.DependsOn, c.DependsWave))
		}
		payload = append(payload, jsonio.Member{Key: "wave_conflicts", Value: rows})
	}
	noteSkips(&payload, &lines, plan.Skips, nil)
	text := strings.Join(lines, "\n")
	if len(lines) == 0 {
		text = "nothing to plan"
	}
	if _, err := emit(ctx, payload, text, "waves", "in_flight", "unplaced", "blocked"); err != nil {
		return 0, err
	}
	if len(plan.Waves) == 0 {
		return serr.Usage, nil
	}
	return 0, nil
}
