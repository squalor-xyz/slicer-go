package cli

import (
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/output"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
)

// `slicer init` takes no project lock, as in Python: there may be no
// project yet. Python's _changes_state still counts it, so a git merge in
// progress refuses it; it never heals.
func init() { handlers["init"] = Handler{Run: runInit, ChangesState: alwaysChanges} }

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
		`git config merge.slicer-index.driver "slicer merge-index %O %A %B"`,
		`git config merge.slicer-relay-roles.name "keep both sides' relay roles rows and rules with fresh ids"`,
		`git config merge.slicer-relay-roles.driver "slicer merge-relay-roles %O %A %B"`,
		`git config merge.slicer-slice.name "merge slice sections by heading and notes by text"`,
		`git config merge.slicer-slice.driver "slicer merge-slice %O %A %B"`,
	}
}

// renderDriverSetup is init's hint, as Python's _render_driver_setup: why
// the drivers exist, then the commands indented by two spaces.
func renderDriverSetup() string {
	commands := renderDriverCommands()
	for i, c := range commands {
		commands[i] = "  " + c
	}
	return "render/, index.json, relay-roles.json and the slice files are pointed at merge " +
		"drivers so parallel branches don't leave conflict markers in render/, on the next_id " +
		"counter, on relay-roles ids that both branches issued, or between edits to " +
		"different sections of one slice.\n" +
		"Enable them once in this clone:\n" + strings.Join(commands, "\n")
}
