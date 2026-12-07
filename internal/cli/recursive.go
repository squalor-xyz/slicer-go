package cli

import (
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"strings"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// with returns a copy of a with dest set to value.
func (a *Args) with(dest string, value any) *Args {
	values := maps.Clone(a.values)
	values[dest] = value
	return &Args{Path: a.Path, values: values}
}

// collect runs a read and returns what it would have printed, nil when it
// printed nothing.
func collect(ctx Context, run func(*Context) (int, error)) (int, jsonio.Value, error) {
	var result jsonio.Value
	ctx.Stdout = io.Discard
	ctx.collect = func(v jsonio.Value) { result = v }
	code, err := run(&ctx)
	return code, result, err
}

// readOnlyNext refuses the flags with which next changes a project.
func readOnlyNext(a *Args) error {
	var changes []string
	for _, f := range []struct {
		flag  string
		given bool
	}{
		{"--start", a.Bool("start")}, {"--render", a.Bool("render")},
		{"--owner", a.Has("owner")}, {"--start-to", a.Has("start_to")},
	} {
		if f.given {
			changes = append(changes, f.flag)
		}
	}
	if len(changes) == 0 {
		return nil
	}
	return usageError("--recursive is read-only and cannot be combined with " + strings.Join(changes, ", ") +
		"; drop -r to change one project")
}

// runRecursive runs a read once in every project at or below the start, as
// Python's _recursive: the handler runs unchanged with its root at each
// project and its result collected. A project that fails is reported in place
// and the rest still run, and the exit status is the worst one. Nothing takes
// the project lock, because nothing is written.
func runRecursive(ctx *Context, run func(*Context) (int, error)) (int, error) {
	a := ctx.Args
	if a.Command() == "next" {
		if err := readOnlyNext(a); err != nil {
			return 0, err
		}
	}
	start, err := store.Resolve(a.String("root"))
	if err != nil {
		return 0, err
	}
	found, err := store.DiscoverAll(start)
	if err != nil {
		return 0, err
	}
	if len(found) == 0 {
		return 0, &serr.SlicerError{Code: "no_project", Message: fmt.Sprintf(
			"no %s/ found in %s or any directory below it; run `slicer init` in a project root, or drop -r",
			store.DirName, start)}
	}
	exit := serr.OK
	projects := jsonio.Array{}
	var blocks []string
	for _, f := range found {
		rel, err := filepath.Rel(start, f.Path)
		if err != nil {
			return 0, err
		}
		rel = filepath.ToSlash(rel)
		// A directory that could not be searched may hold a project: it gets
		// an entry of its own and no command runs there.
		code, result, err := 0, jsonio.Value(nil), f.Err
		if err == nil {
			sub := *ctx
			sub.Args = a.with("root", f.Path)
			code, result, err = collect(sub, run)
		}
		entry := jsonio.Object{{Key: "path", Value: jsonio.String(rel)}}
		var body string
		if err != nil {
			se := slicerError(err, a.Command())
			code, body = se.ExitCode(), "error: "+se.Message
			entry = append(entry, jsonio.Member{Key: "exit", Value: jsonio.Int(code)},
				jsonio.Member{Key: "error", Value: jsonio.Object{
					{Key: "code", Value: jsonio.String(se.Code)}, {Key: "message", Value: jsonio.String(se.Message)}}})
		} else {
			entry = append(entry, jsonio.Member{Key: "exit", Value: jsonio.Int(code)})
			if result != nil {
				entry = append(entry, jsonio.Member{Key: "result", Value: result})
			}
			text, _ := result.(jsonio.String)
			body = string(text)
		}
		exit = max(exit, code)
		projects = append(projects, entry)
		block := "== " + rel + " =="
		if body != "" {
			block += "\n" + body
		}
		blocks = append(blocks, block)
	}
	if a.Bool("json") {
		// Formatted only: each result is already shaped.
		return exit, dumpJSON(ctx, jsonio.Object{{Key: "projects", Value: projects}})
	}
	_, err = fmt.Fprintln(ctx.Stdout, strings.Join(blocks, "\n\n"))
	return exit, err
}
