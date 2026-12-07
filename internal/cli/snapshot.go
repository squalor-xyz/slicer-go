package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/squalor-xyz/slicer-go/internal/ai"
	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/snapshot"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// defaultParts is what snapshot holds without --parts.
const defaultParts = "items,goals,runs,status,health"

func init() { handlers["snapshot"] = Handler{Run: runSnapshot} }

// warnCodeLocation says on w when the running binary was built from another
// commit of the repository of the project start is in. A start in no project
// is not checked.
func warnCodeLocation(w io.Writer, start string) {
	root, err := store.Discover(start)
	if err != nil {
		return
	}
	if message := codeLocationWarning(root); message != "" {
		fmt.Fprintf(w, "slicer: %s\n", message)
	}
}

// partsProblem is what is wrong with the --parts value given, or "".
func partsProblem(given string, parts []string) string {
	if slices.Contains(parts, "") {
		return "empty snapshot part name in --parts " + pytext.Repr(given)
	}
	var unknown, repeated []string
	for i, name := range parts {
		if !slices.Contains(snapshot.Parts, name) {
			unknown = append(unknown, name)
		}
		if slices.Contains(parts[:i], name) && !slices.Contains(repeated, name) {
			repeated = append(repeated, name)
		}
	}
	switch {
	case unknown != nil:
		return "unknown snapshot part(s) " + strings.Join(unknown, ",")
	case repeated != nil:
		return "repeated snapshot part(s) " + strings.Join(repeated, ",")
	}
	return ""
}

// heldSince reads the reply --since names, or stdin for "-". The error is the
// message after "--since SOURCE: ".
func heldSince(ctx *Context) (map[string]snapshot.Held, error) {
	path := ctx.Args.String("since")
	source := path
	var data []byte
	var err error
	if path == "-" {
		source = "stdin"
		data, err = io.ReadAll(ctx.Stdin)
	} else {
		data, err = os.ReadFile(path)
	}
	var reply jsonio.Value
	if err == nil {
		reply, err = jsonio.Decode(data)
	}
	if err != nil {
		return nil, fmt.Errorf("--since %s: cannot read a snapshot reply: %w", source, err)
	}
	held, ok := snapshot.HeldBy(reply)
	if !ok {
		return nil, fmt.Errorf("--since %s: not a snapshot reply: no `projects` list", source)
	}
	return held, nil
}

// runSnapshot is Python cmd_snapshot: one entry for each project of each root,
// in argument order, and under -r every project at or below each root. A
// project that fails is an error entry and the rest still build. Nothing takes
// the project lock, because nothing is written.
func runSnapshot(ctx *Context) (int, error) {
	a := ctx.Args
	var roots []string
	if root := a.String("root"); root != "" {
		roots = append(roots, root)
	}
	if roots = append(roots, a.Strings("snapshot_roots")...); len(roots) == 0 {
		roots = []string{""}
	}
	// Once for each root given, as Python's main: not per part or per project
	// -r finds.
	for _, root := range roots {
		warnCodeLocation(ctx.Stderr, root)
	}
	if !a.Bool("json") {
		return 0, usageError("snapshot requires --json")
	}
	given := defaultParts
	if a.Has("parts") {
		given = a.String("parts")
	}
	parts := strings.Split(given, ",")
	// These refusals have no error envelope, as Python's.
	refuse := func(message string) (int, error) {
		fmt.Fprintf(ctx.Stderr, "slicer: usage: %s\n", message)
		return serr.Usage, nil
	}
	if problem := partsProblem(given, parts); problem != "" {
		return refuse(problem + "; choose " + strings.Join(snapshot.Parts, ","))
	}
	var held map[string]snapshot.Held
	if a.Has("since") {
		var err error
		if held, err = heldSince(ctx); err != nil {
			return refuse(err.Error())
		}
	}
	exit := serr.OK
	projects := jsonio.Array{}
	for _, root := range roots {
		start, err := store.Resolve(root)
		if err != nil {
			return 0, err
		}
		slots := []store.Found{{Path: start}}
		if a.Bool("recursive") {
			if slots, err = store.DiscoverAll(start); err != nil {
				return 0, err
			}
			if len(slots) == 0 {
				slots = []store.Found{{Path: start,
					Err: &serr.SlicerError{Code: "no_project", Message: "no project at or below " + start}}}
			}
		}
		for _, slot := range slots {
			entry, err := snapshotProject(ctx, slot, parts, held)
			if err != nil {
				se := slicerError(err, "snapshot")
				exit = max(exit, se.ExitCode())
				entry = jsonio.Object{
					{Key: "root", Value: jsonio.String(slot.Path)},
					{Key: "revision", Value: jsonio.Null{}},
					{Key: "parts", Value: jsonio.Object{}},
					{Key: "error", Value: jsonio.Object{{Key: "code", Value: jsonio.String(se.Code)},
						{Key: "message", Value: jsonio.String(se.Message)},
						{Key: "command", Value: jsonio.String("snapshot")}}},
				}
			}
			projects = append(projects, entry)
		}
	}
	return exit, dumpJSON(ctx, jsonio.Object{
		{Key: "snapshot", Value: jsonio.Int(snapshot.Schema)},
		{Key: "slicer", Value: jsonio.String(Version)},
		{Key: "contract", Value: jsonio.Int(ai.ContractVersion())},
		{Key: "projects", Value: projects},
	})
}

// snapshotProject builds the entry of the project slot is in.
func snapshotProject(ctx *Context, slot store.Found, parts []string, held map[string]snapshot.Held) (jsonio.Object, error) {
	if slot.Err != nil {
		return nil, slot.Err
	}
	info, err := os.Stat(slot.Path)
	if errors.Is(err, fs.ErrPermission) {
		return nil, err
	}
	if err != nil || !info.IsDir() {
		return nil, &serr.SlicerError{Code: "no_project", Message: "no project directory: " + slot.Path}
	}
	project, err := store.Discover(slot.Path)
	if err != nil {
		return nil, err
	}
	// Not loaded before a part needs it, and then only once.
	state := sync.OnceValues(func() (*store.State, error) { return store.Load(project) })
	return snapshot.Build(project, snapshot.Sources{Version: Version, State: state,
		Read: projectReader(ctx, project, state)}, parts, held[project])
}

// projectReader gives what `slicer ARGV... --json` prints for project, without
// printing it. Every command but relay-run's, which needs none, reads the one
// state.
func projectReader(ctx *Context, project string, state func() (*store.State, error)) func(...string) (jsonio.Value, error) {
	return func(argv ...string) (jsonio.Value, error) {
		a, err := parse(Root(), append(slices.Clone(argv), "--json"), usageWidth())
		if err != nil {
			return nil, err
		}
		sub := *ctx
		sub.Args = a.with("root", project)
		if argv[0] != "relay-run" {
			if sub.loaded, err = state(); err != nil {
				return nil, err
			}
		}
		_, result, err := collect(sub, handlers[strings.Join(a.Path, "/")].Run)
		return result, err
	}
}
