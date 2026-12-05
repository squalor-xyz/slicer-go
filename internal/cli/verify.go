package cli

import (
	"fmt"
	"strings"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/store"
	"github.com/squalor-xyz/slicer-go/internal/verify"
)

// `slicer verify` only reads, so it runs without the project lock.
func init() { handlers["verify"] = Handler{Run: runVerify} }

// runVerify is Python's cmd_verify. With --landed ID (and --on REF, HEAD by
// default) it prints whether the item's done state is committed on REF and
// exits 1 when it is not. Otherwise it prints the offline findings, then the
// git ones, one "LEVEL ITEM MESSAGE" line each, and exits 1 when any is an
// error.
func runVerify(ctx *Context) (int, error) {
	a := ctx.Args
	if !a.Has("landed") && a.Has("on") {
		return 0, &serr.SlicerError{Code: "usage", Message: "--on only applies to `verify --landed ID`"}
	}
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	if a.Has("landed") {
		ref := "HEAD"
		if a.Has("on") {
			ref = a.String("on")
		}
		found, err := verify.Landed(st, a.String("landed"), ref)
		if err != nil {
			return 0, err
		}
		if _, err := emit(ctx, found.ToDict(), found.Message); err != nil {
			return 0, err
		}
		if found.Landed {
			return serr.OK, nil
		}
		return serr.CheckFailed, nil
	}
	offline, err := verify.Offline(st)
	if err != nil {
		return 0, err
	}
	report := verify.AgainstGit(st)
	report.Findings = append(offline.Findings, report.Findings...)
	lines := make([]string, len(report.Findings))
	for n, f := range report.Findings {
		item := f.Item
		if item == "" {
			item = "-"
		}
		lines[n] = fmt.Sprintf("%-5s %-5s %s", f.Level, item, f.Message)
	}
	text := strings.Join(lines, "\n")
	if text == "" {
		text = fmt.Sprintf("%d items verified; nothing to report", report.Checked)
	}
	if _, err := emit(ctx, report.ToDict(), text); err != nil {
		return 0, err
	}
	if len(report.Problems()) > 0 {
		return serr.CheckFailed, nil
	}
	return serr.OK, nil
}
