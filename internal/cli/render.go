package cli

import (
	"fmt"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/output"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// `slicer render` writes without the project lock, as in Python.
func init() { handlers["render"] = Handler{Run: runRender} }

// runRender regenerates .slicer/render/: it plans, compares and writes only
// the files that changed, deleting orphans. The write is not atomic.
func runRender(ctx *Context) (int, error) {
	st, err := store.Load(ctx.Args.String("root"))
	if err != nil {
		return 0, err
	}
	expected, err := render.Plan(st)
	if err != nil {
		return 0, err
	}
	diff, err := render.Compare(expected, st.RenderDir())
	if err != nil {
		return 0, err
	}
	touched, err := render.Write(expected, st.RenderDir(), diff)
	if err != nil {
		return 0, err
	}
	written := jsonio.Array{}
	for _, rel := range touched {
		written = append(written, jsonio.String(rel))
	}
	text := "render already current"
	if len(touched) > 0 {
		text = fmt.Sprintf("rendered %d file(s)", len(touched))
	}
	b, err := output.Emit(jsonio.Object{{Key: "written", Value: written}}, text,
		output.Options{JSON: ctx.Args.Bool("json"), Lean: ctx.Args.Bool("lean")})
	if err != nil {
		return 0, err
	}
	_, err = ctx.Stdout.Write(b)
	return 0, err
}
