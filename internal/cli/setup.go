package cli

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/merge"
	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/output"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
)

// `slicer init` takes no project lock, as in Python: there may be no
// project yet. Python's _changes_state still counts it, so a git merge in
// progress refuses it; it never heals. setup-git and the merge drivers do not
// change state in that sense: setup-git --attributes has ops.RefreshAttributes
// take the lock and then look for a merge, and git runs the drivers in the
// middle of one, on temporary files, with no project needed.
func init() {
	handlers["init"] = Handler{Run: runInit, ChangesState: alwaysChanges}
	handlers["setup-git"] = Handler{Run: runSetupGit}
	handlers["merge-index"] = Handler{Run: runMergeIndex}
	handlers["merge-slice"] = Handler{Run: runMergeSlice}
	handlers["merge-item"] = Handler{Run: runMergeItem}
	handlers["merge-relay-roles"] = Handler{Run: runMergeRelayRoles}
}

// postMergeInstall puts postMergeHook in place.
const postMergeInstall = `slicer setup-git --hook > "$(git rev-parse --git-path hooks/post-merge)" && chmod +x "$(git rev-parse --git-path hooks/post-merge)"`

// postMergeHook is the script setup-git --hook prints, byte for byte Python's.
const postMergeHook = `#!/bin/sh
# Install (replaces an existing hook; integrate it by hand if needed): ` + postMergeInstall + `
# Git does not run post-merge after a conflicted merge; run slicer render by hand.
report=$(slicer check --json)
status=$?
if [ "$status" -eq 0 ]; then
  exit 0
fi
if [ "$status" -eq 127 ]; then
  printf '%s\n' 'slicer: slicer was not found on PATH; install it or add it to PATH, then run slicer check.' >&2
  exit 0
fi
case "$status:$report" in
  1:*'
  "stale_render_kind": "roadmap_only",
'*)
    if slicer render; then
      printf '%s\n' 'slicer: regenerated roadmap render; review and commit the rewritten files.'
    else
      printf '%s\n' 'slicer: render failed; run slicer check and repair it.' >&2
    fi
    ;;
  *)
    printf '%s\n' 'slicer: merge check needs attention; run slicer check.' >&2
    ;;
esac
exit 0
`

// runSetupGit prints the per-clone `git config` commands, or under --hook the
// post-merge hook script ({"hook", "install"} in JSON). --attributes first
// refreshes the project's .gitattributes and .gitignore: the text form says on
// stderr what it wrote, and JSON carries the commands and the path.
func runSetupGit(ctx *Context) (int, error) {
	a := ctx.Args
	commands := renderDriverCommands()
	array := jsonio.Array{}
	for _, c := range commands {
		array = append(array, jsonio.String(c))
	}
	var payload jsonio.Value = array
	text := strings.Join(commands, "\n")
	switch {
	case a.Bool("hook"):
		payload = jsonio.Object{
			{Key: "hook", Value: jsonio.String(postMergeHook)},
			{Key: "install", Value: jsonio.String(postMergeInstall)},
		}
		text = strings.TrimSuffix(postMergeHook, "\n")
	case a.Bool("attributes"):
		res, err := ops.RefreshAttributes(a.String("root"), requireNoMerge)
		if err != nil {
			return 0, err
		}
		payload = jsonio.Object{
			{Key: "commands", Value: array},
			{Key: "attributes", Value: jsonio.Object{
				{Key: "path", Value: jsonio.String(res.Attributes)},
				{Key: "changed", Value: jsonio.Bool(res.Changed)},
			}},
		}
		if !a.Bool("json") {
			state := "unchanged"
			if res.Changed {
				state = "wrote"
			}
			fmt.Fprintf(ctx.Stderr, "%s %s\n", state, res.Attributes)
			if len(res.Added) > 0 {
				fmt.Fprintf(ctx.Stderr, "added %s to %s\n", strings.Join(res.Added, ", "), res.Gitignore)
			}
		}
	}
	b, err := output.Emit(payload, text, output.Options{JSON: a.Bool("json"), Lean: a.Bool("lean")})
	if err != nil {
		return 0, err
	}
	_, err = ctx.Stdout.Write(b)
	return 0, err
}

// driverFiles are the %O %A %B a merge driver is run with.
func driverFiles(a *Args) (base, ours, theirs string) {
	return a.String("base"), a.String("ours"), a.String("theirs")
}

// indexDir is the directory merge-index finds its project from. Git runs the
// driver at the top of the checkout and passes the index's path as %P, so the
// project is two directories up from that path: "sub/.slicer/index.json" names
// "sub". --root wins; with neither, the working directory is used.
func indexDir(a *Args) string {
	if root := a.String("root"); root != "" {
		return root
	}
	path := a.String("path")
	if path == "" {
		return ""
	}
	return filepath.Dir(filepath.Dir(filepath.FromSlash(path)))
}

// driverStatus ends a merge driver that failed. An input that is not UTF-8
// exits 1, which git reads as a conflict, as Python's uncaught decode error
// does; every other failure keeps its own status.
func driverStatus(ctx *Context, err error) (int, error) {
	var notText *merge.NotTextError
	if errors.As(err, &notText) {
		fmt.Fprintf(ctx.Stderr, "slicer: %s\n", notText)
		return serr.CheckFailed, nil
	}
	return serr.OK, err
}

// runMergeIndex exits 1 when it left anything for a person to settle, after
// one line on stderr for each reason.
func runMergeIndex(ctx *Context) (int, error) {
	base, ours, theirs := driverFiles(ctx.Args)
	res, err := merge.IndexIn(indexDir(ctx.Args), base, ours, theirs)
	if err != nil {
		return driverStatus(ctx, err)
	}
	var reasons []string
	if res.Unreadable {
		reasons = append(reasons, "an input is not a readable index; merging it as text and never as clean")
	}
	reasons = append(reasons, res.Problems...)
	for _, path := range res.Conflicts {
		reasons = append(reasons, "conflict at "+path)
	}
	for _, reason := range reasons {
		fmt.Fprintf(ctx.Stderr, "slicer merge-index: %s\n", reason)
	}
	if len(reasons) > 0 {
		return serr.CheckFailed, nil
	}
	return serr.OK, nil
}

func runMergeSlice(ctx *Context) (int, error) {
	return driverStatus(ctx, merge.Slice(driverFiles(ctx.Args)))
}

// runMergeItem exits 1 when a field of the row both sides changed differently
// is left as conflict markers, after one line on stderr for each field.
func runMergeItem(ctx *Context) (int, error) {
	conflicts, err := merge.Item(driverFiles(ctx.Args))
	if err != nil {
		return driverStatus(ctx, err)
	}
	for _, path := range conflicts {
		fmt.Fprintf(ctx.Stderr, "slicer merge-item: conflict at %s\n", path)
	}
	if len(conflicts) > 0 {
		return serr.CheckFailed, nil
	}
	return serr.OK, nil
}

// runMergeRelayRoles says on stderr which of theirs' rows and rules it gave a
// new id.
func runMergeRelayRoles(ctx *Context) (int, error) {
	reissued, err := merge.Roles(driverFiles(ctx.Args))
	if err != nil {
		return driverStatus(ctx, err)
	}
	for _, r := range reissued {
		fmt.Fprintf(ctx.Stderr, "slicer merge-relay-roles: %s %s was issued on both sides; the one merged in is now %s\n", r.Kind, r.Old, r.New)
	}
	return serr.OK, nil
}

// runInit makes --root, or the working directory, a project through
// ops.Init and prints "initialised DIR", "next id ID" when --id was given,
// then under --relay-roles "wrote PATH" or, for an existing matrix, "kept
// PATH: ...", and otherwise a hint while no relay-roles.json exists; --json
// prints the root and the .slicer directory, and relay_roles (the matrix
// path) under --relay-roles.
func runInit(ctx *Context) (int, error) {
	a := ctx.Args
	opts := ops.InitOptions{Force: a.Bool("force"), RelayRoles: a.Bool("relay_roles")}
	if a.Has("id_prefix") {
		prefix := a.String("id_prefix")
		opts.IDPrefix = &prefix
	}
	if width, ok := a.Int("id_width"); ok {
		opts.IDWidth = &width
	}
	if a.Has("id") {
		id := a.String("id")
		opts.StartID = &id
	}
	res, err := ops.Init(a.String("root"), opts)
	if err != nil {
		return 0, err
	}
	lines := []string{"initialised " + res.Dir}
	if opts.StartID != nil {
		lines = append(lines, "next id "+res.StartID)
	}
	payload := jsonio.Object{
		{Key: "root", Value: jsonio.String(res.Root)},
		{Key: "dir", Value: jsonio.String(res.Dir)},
	}
	switch {
	case opts.RelayRoles:
		payload = append(payload, jsonio.Member{Key: "relay_roles", Value: jsonio.String(res.RelayRolesPath)})
		if res.RelayRolesWritten {
			lines = append(lines, "wrote "+res.RelayRolesPath)
		} else {
			lines = append(lines, "kept "+res.RelayRolesPath+": it already exists, and init never replaces it; "+
				"`slicer relay-roles init --force` replaces it")
		}
	case !res.RelayRoles:
		// Only while no matrix exists: the hint names relay-roles init, which
		// refuses otherwise.
		lines = append(lines, "relay roles: no matrix written; run `slicer relay-roles init` to write the example one")
	}
	// The merge-driver setup is human output only, and only in a Git work tree.
	if vcs.IsRepo(res.Root) {
		lines = append(lines, "", renderDriverSetup())
	}
	b, err := output.Emit(payload, strings.Join(lines, "\n"), output.Options{JSON: a.Bool("json"), Lean: a.Bool("lean")})
	if err != nil {
		return 0, err
	}
	_, err = ctx.Stdout.Write(b)
	return 0, err
}

// renderDriverCommands are the per-clone `git config` commands that turn on
// the merge drivers .gitattributes names, as Python's
// _render_driver_commands. The VCS allowlist cannot run them, so init prints
// them for a person to run once in each clone.
func renderDriverCommands() []string {
	return []string{
		`git config merge.slicer-generated.name "keep the current branch's generated files"`,
		`git config merge.slicer-generated.driver true`,
		`git config merge.slicer-index.name "keep the larger next_id when merging the index"`,
		`git config merge.slicer-index.driver "slicer merge-index %O %A %B %P"`,
		`git config merge.slicer-relay-roles.name "keep both sides' relay roles rows and rules with fresh ids"`,
		`git config merge.slicer-relay-roles.driver "slicer merge-relay-roles %O %A %B"`,
		`git config merge.slicer-slice.name "merge slice sections by heading and notes by text"`,
		`git config merge.slicer-slice.driver "slicer merge-slice %O %A %B"`,
		`git config merge.slicer-items.name "merge item rows by field and note id"`,
		`git config merge.slicer-items.driver "slicer merge-item %O %A %B"`,
	}
}

// renderDriverSetup is init's hint, as Python's _render_driver_setup: why
// the drivers exist, then the commands indented by two spaces.
func renderDriverSetup() string {
	commands := renderDriverCommands()
	for i, c := range commands {
		commands[i] = "  " + c
	}
	return "render/, index.json, relay-roles.json, the slice files and the item files are pointed at merge " +
		"drivers so parallel branches don't leave conflict markers in render/, on the next_id " +
		"counter, on relay-roles ids that both branches issued, or between edits to " +
		"different sections of one slice or to one item.\n" +
		"Enable them once in this clone:\n" + strings.Join(commands, "\n")
}
