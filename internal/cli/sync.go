package cli

import (
	"fmt"
	"strings"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/store"
	"github.com/squalor-xyz/slicer-go/internal/sync"
)

// `slicer sync` runs without the project lock and is not a wrapped mutation,
// as in Python: its --check is its own.
func init() { handlers["sync"] = Handler{Run: runSync} }

// runSync is Python's cmd_sync. With --check it plans every target against
// the files on disk, writes nothing, prints "stale PATH: DETAIL" for each
// stale target or "sync targets are current", and exits 1 when any target is
// stale. Without it, it writes each stale target in turn and prints "wrote
// PATH" for each or "sync targets already current". --json prints the list
// of plans, {target, path, stale, detail}.
func runSync(ctx *Context) (int, error) {
	st, err := store.Load(ctx.Args.String("root"))
	if err != nil {
		return 0, err
	}
	check := ctx.Args.Bool("check")
	var plans []sync.Plan
	if check {
		plans, err = sync.Check(st)
	} else {
		plans, err = sync.Sync(st)
	}
	if err != nil {
		return 0, err
	}
	payload := make(jsonio.Array, len(plans))
	var lines []string
	for n, p := range plans {
		payload[n] = p.ToDict()
		switch {
		case !p.Stale:
		case check:
			lines = append(lines, fmt.Sprintf("stale %s: %s", p.Path, p.Detail))
		default:
			lines = append(lines, "wrote "+p.Path)
		}
	}
	text := strings.Join(lines, "\n")
	switch {
	case text != "":
	case check:
		text = "sync targets are current"
	default:
		text = "sync targets already current"
	}
	if _, err := emit(ctx, payload, text); err != nil {
		return 0, err
	}
	if check && len(lines) > 0 {
		return serr.CheckFailed, nil
	}
	return serr.OK, nil
}
