package cli

import "github.com/squalor-xyz/slicer-go/internal/tui"

func init() {
	handlers["tui"] = Handler{Run: runTui}
	handlers["ui"] = Handler{Run: runTui}
}

// runTui is Python cli_report.cmd_tui. The command takes no project lock: the
// TUI takes it for each write.
func runTui(ctx *Context) (int, error) {
	return 0, tui.Run(ctx.Args.String("root"))
}
