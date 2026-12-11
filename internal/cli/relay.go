package cli

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/queries"
	"github.com/squalor-xyz/slicer-go/internal/roles"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// The relay-roles commands (Python cli_relay.py). show and recommend only
// read: no lock, no write. The edits are wrapped as Python's _mutating and
// run under the project lock; apply --dry-run takes no lock and writes
// nothing. An edit that changes nothing writes and renders nothing.
func init() {
	handlers["relay-roles/show"] = Handler{Run: runRolesShow}
	handlers["relay-roles/recommend"] = Handler{Run: runRolesRecommend}
	handlers["relay-roles/apply"] = Handler{Run: runRolesApply, Locks: func(a *Args) bool { return !a.Bool("dry_run") },
		Mutating: true, ChangesState: func(a *Args) bool { return !a.Bool("dry_run") }}
	for name, run := range map[string]func(*Context) (int, error){
		"relay-roles/init": runRolesInit, "relay-roles/add": runRolesAdd, "relay-roles/set": runRolesSet,
		"relay-roles/remove": runRolesRemove, "relay-roles/move": runRolesMove, "relay-roles/rule-add": runRuleAdd,
		"relay-roles/rule-edit": runRuleEdit, "relay-roles/rule-remove": runRuleRemove,
	} {
		handlers[name] = Handler{Run: run, Locks: alwaysLocks, Mutating: true, ChangesState: alwaysChanges}
	}
}

// readMatrix is the matrix without loading the rest of the project, or
// code no_relay_roles.
func readMatrix(a *Args) (*roles.Matrix, error) {
	root, err := store.Discover(a.String("root"))
	if err != nil {
		return nil, err
	}
	m, err := store.ReadRoles(root)
	if err != nil {
		return nil, err
	}
	return roles.RequireMatrix(m, filepath.Join(root, store.DirName, store.RolesName))
}

func rowsValue(m *roles.Matrix) (jsonio.Array, jsonio.Array) {
	rows, rules := jsonio.Array{}, jsonio.Array{}
	for _, r := range m.Rows {
		rows = append(rows, r.ToDict())
	}
	for _, r := range m.Rules {
		rules = append(rules, r.ToDict())
	}
	return rows, rules
}

// runRolesShow prints the matrix as Markdown; --json gives the Markdown,
// the rows, the rules and the revision a change set may expect.
func runRolesShow(ctx *Context) (int, error) {
	m, err := readMatrix(ctx.Args)
	if err != nil {
		return 0, err
	}
	text := roles.RenderMarkdown(m, 1)
	rows, rules := rowsValue(m)
	payload := jsonio.Object{
		{Key: "relay_roles", Value: jsonio.String(text)},
		{Key: "rows", Value: rows},
		{Key: "rules", Value: rules},
		{Key: "revision", Value: jsonio.String(roles.Revision(m))},
	}
	return emit(ctx, payload, strings.TrimRight(text, "\n"), "rows", "rules")
}

// runRolesRecommend matches a slice against the matrix through
// roles.Resolve. It reads only: no lock, no write, nothing stored. Its JSON
// shape is the contract, so --lean only makes it compact.
func runRolesRecommend(ctx *Context) (int, error) {
	a := ctx.Args
	wellSpecified, err := ops.ParseYesNo("well-specified", a.String("well_specified"))
	if err != nil {
		return 0, err
	}
	split, err := ops.ParseYesNo("split", a.String("split"))
	if err != nil {
		return 0, err
	}
	sel, err := roles.ParseSelectors(a.Strings("select"))
	if err != nil {
		return 0, err
	}
	m, err := readMatrix(a)
	if err != nil {
		return 0, err
	}
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	item, err := queries.Require(st.Index, a.String("id"))
	if err != nil {
		return 0, err
	}
	picks, err := roles.Resolve(m, item, wellSpecified, split, optional(a, "prefer_agent"), sel)
	if err != nil {
		return 0, err
	}
	pickValues, unmatched := jsonio.Array{}, jsonio.Array{}
	var lines []string
	for _, p := range picks {
		pickValues = append(pickValues, p.ToDict())
		if p.Row == nil {
			unmatched = append(unmatched, jsonio.String(p.Role))
		}
		lines = append(lines, roles.RecommendLines(p)...)
	}
	payload := jsonio.Object{
		{Key: "id", Value: jsonio.String(item.ID)},
		{Key: "well_specified", Value: jsonio.Bool(wellSpecified)},
		{Key: "split", Value: jsonio.Bool(split)},
		{Key: "sliver", Value: jsonio.Bool(roles.IsSliver(item))},
		{Key: "roles", Value: pickValues},
		{Key: "unmatched", Value: unmatched},
	}
	if a.Bool("json") {
		encode := jsonio.Encode
		if a.Bool("lean") {
			encode = jsonio.EncodeCompact
		}
		b, err := encode(payload)
		if err != nil {
			return 0, err
		}
		_, err = ctx.Stdout.Write(b)
		return 0, err
	}
	return emit(ctx, payload, strings.Join(lines, "\n"))
}

func pathsValue(paths []string) jsonio.Array {
	out := jsonio.Array{}
	for _, p := range paths {
		out = append(out, jsonio.String(p))
	}
	return out
}

// runRolesInit writes the example matrix (ops.RolesInit) and prints each
// path written and removed.
func runRolesInit(ctx *Context) (int, error) {
	a := ctx.Args
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	var written, removed []string
	if err := ctx.Mutate(st, func() error {
		var err error
		written, removed, err = ops.RolesInit(st, a.Bool("force"), a.Bool("replace_legacy"))
		return err
	}); err != nil {
		return 0, err
	}
	payload := jsonio.Object{{Key: "written", Value: pathsValue(written)}}
	if len(removed) > 0 {
		payload = append(payload, jsonio.Member{Key: "removed", Value: pathsValue(removed)})
	}
	var lines []string
	for _, p := range written {
		lines = append(lines, "wrote "+p)
	}
	for _, p := range removed {
		lines = append(lines, "removed "+p)
	}
	return emit(ctx, payload, strings.Join(lines, "\n"), "written")
}

// csv reads a comma-separated flag: nil when not given, empty for "any",
// otherwise the nonblank parts stripped.
func csv(a *Args, dest string) *[]string {
	if !a.Has(dest) {
		return nil
	}
	value := a.String(dest)
	out := []string{}
	if queries.Casefold(pytext.Strip(value)) == "any" {
		return &out
	}
	for _, part := range strings.Split(value, ",") {
		if p := pytext.Strip(part); p != "" {
			out = append(out, p)
		}
	}
	return &out
}

func csvScores(a *Args, dest string) *[]roles.Score {
	parts := csv(a, dest)
	if parts == nil {
		return nil
	}
	out := []roles.Score{}
	for _, p := range *parts {
		out = append(out, roles.ScoreText(p))
	}
	return &out
}

// rowFields are the row flags of add and set; a flag not given is nil.
func rowFields(a *Args) roles.Fields {
	return roles.Fields{
		Size: csv(a, "size"), Effort: csvScores(a, "effort"), Importance: csvScores(a, "importance"),
		Urgency: csvScores(a, "urgency"), WellSpecified: optional(a, "well_specified"),
		Split: optional(a, "split"), Sliver: optional(a, "sliver"), Agent: optional(a, "agent"),
		Vendor: optional(a, "vendor"), Model: optional(a, "model"), Reasoning: optional(a, "reasoning"),
		Note: optional(a, "note"),
	}
}

// rowLine is a row on one line, as the edit commands print it.
func rowLine(r *roles.Row) string {
	return r.ID + "  " + r.Role + "  " + r.When.Describe() + "  " + r.Agent + "  " + r.Model + "  " + r.Reasoning
}

// roleEdit plans an edit with plan, applies it through Mutate when it
// changes something, and prints the row or rule with text (or unchanged).
func roleEdit(ctx *Context, planEdit func(*store.State) (*ops.RoleChange, error), text func(*ops.RoleChange) string) (int, error) {
	st, err := store.Load(ctx.Args.String("root"))
	if err != nil {
		return 0, err
	}
	change, err := planEdit(st)
	if err != nil {
		return 0, err
	}
	if change.Changed {
		if err := ctx.Mutate(st, func() error { return change.Apply(st) }); err != nil {
			return 0, err
		}
	}
	var payload jsonio.Object
	if change.Row != nil {
		payload = change.Row.ToDict()
	} else {
		payload = change.Rule.ToDict()
	}
	line := change.ID + " unchanged"
	if change.Changed {
		line = text(change)
	}
	return emit(ctx, payload, line)
}

func runRolesAdd(ctx *Context) (int, error) {
	a := ctx.Args
	return roleEdit(ctx, func(st *store.State) (*ops.RoleChange, error) {
		return ops.PlanRoleAdd(st, a.String("role"), rowFields(a))
	}, func(c *ops.RoleChange) string { return "added " + rowLine(c.Row) })
}

func runRolesSet(ctx *Context) (int, error) {
	a := ctx.Args
	return roleEdit(ctx, func(st *store.State) (*ops.RoleChange, error) {
		return ops.PlanRoleSet(st, a.String("id"), optional(a, "role"), rowFields(a))
	}, func(c *ops.RoleChange) string { return "set " + rowLine(c.Row) })
}

func runRolesRemove(ctx *Context) (int, error) {
	a := ctx.Args
	return roleEdit(ctx, func(st *store.State) (*ops.RoleChange, error) {
		return ops.PlanRoleRemove(st, a.String("id"))
	}, func(c *ops.RoleChange) string { return "removed " + c.Row.ID + "  " + c.Row.Role })
}

func runRolesMove(ctx *Context) (int, error) {
	a := ctx.Args
	return roleEdit(ctx, func(st *store.State) (*ops.RoleChange, error) {
		return ops.PlanRoleMove(st, a.String("id"), optional(a, "before"), a.Bool("last"))
	}, func(c *ops.RoleChange) string { return "moved " + c.ID })
}

func runRuleAdd(ctx *Context) (int, error) {
	a := ctx.Args
	return roleEdit(ctx, func(st *store.State) (*ops.RoleChange, error) {
		return ops.PlanRuleAdd(st, a.String("text"))
	}, func(c *ops.RoleChange) string { return "added " + c.Rule.ID + "  " + c.Rule.Text })
}

// ruleEditText is the rule text of rule-edit: the TEXT argument, or the
// content of --file with trailing newlines stripped. Exactly one must be
// given; every refusal comes before the project loads.
func ruleEditText(ctx *Context) (string, error) {
	a := ctx.Args
	if a.Has("text") == (a.String("file") != "") {
		return "", usageError("give the rule text with exactly one of TEXT or --file FILE")
	}
	if a.Has("text") {
		return a.String("text"), nil
	}
	text, err := readUserFile(a.String("file"))
	if err != nil {
		return "", err
	}
	return strings.TrimRight(text, "\n"), nil
}

func runRuleEdit(ctx *Context) (int, error) {
	a := ctx.Args
	text, err := ruleEditText(ctx)
	if err != nil {
		return 0, err
	}
	return roleEdit(ctx, func(st *store.State) (*ops.RoleChange, error) {
		return ops.PlanRuleEdit(st, a.String("id"), text)
	}, func(c *ops.RoleChange) string { return "edited " + c.ID })
}

func runRuleRemove(ctx *Context) (int, error) {
	a := ctx.Args
	return roleEdit(ctx, func(st *store.State) (*ops.RoleChange, error) {
		return ops.PlanRuleRemove(st, a.String("id"))
	}, func(c *ops.RoleChange) string { return "removed " + c.ID })
}

// changeSetText is the change set from exactly one of --file (relative to
// --root) and --stdin.
func changeSetText(ctx *Context) (string, error) {
	a := ctx.Args
	if a.Has("file") && a.Bool("stdin") {
		return "", usageError("choose only one of --file or --stdin")
	}
	if a.Bool("stdin") {
		data, err := io.ReadAll(ctx.Stdin)
		if err != nil {
			return "", err
		}
		return jsonio.UniversalNewlines(string(data)), nil
	}
	if !a.Has("file") {
		return "", usageError("give the change set with --file or --stdin")
	}
	path := a.String("file")
	if !filepath.IsAbs(path) {
		base := a.String("root")
		if base == "" {
			base = "."
		}
		abs, err := filepath.Abs(base)
		if err != nil {
			return "", err
		}
		path = filepath.Join(abs, path)
	}
	return readUserFile(path)
}

// stepWords are the verbs apply prints for a changed step.
var stepWords = map[string]string{
	"add": "added", "remove": "removed", "move": "moved", "set": "set",
	"rule-add": "added", "rule-remove": "removed", "rule-edit": "edited", "rule-move": "moved",
}

// runRolesApply checks a change set against a copy of the matrix, then
// saves it once (ops.PlanRolesApply). --dry-run prints the same result and
// writes nothing.
func runRolesApply(ctx *Context) (int, error) {
	a := ctx.Args
	text, err := changeSetText(ctx)
	if err != nil {
		return 0, err
	}
	cs, err := roles.ParseChangeSet(text)
	if err != nil {
		return 0, err
	}
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	dryRun := a.Bool("dry_run")
	result, err := ops.PlanRolesApply(st, cs, dryRun)
	if err != nil {
		return 0, err
	}
	if !dryRun && result.Changed {
		if err := ctx.Mutate(st, func() error { return result.Apply(st) }); err != nil {
			return 0, err
		}
	}
	var lines []string
	if cs.Replace != nil {
		noun := "steps"
		if len(result.Steps) == 1 {
			noun = "step"
		}
		lines = append(lines, fmt.Sprintf("replace: %d %s", len(result.Steps), noun))
	}
	for _, s := range result.Steps {
		if s.Changed {
			lines = append(lines, stepWords[s.Op]+" "+s.ID)
		} else {
			lines = append(lines, s.ID+" unchanged")
		}
	}
	if dryRun {
		lines = append(lines, "dry run: nothing was written")
	}
	if result.Changed {
		lines = append(lines, "revision "+result.Revision)
	} else {
		lines = append(lines, "revision "+result.Revision+" (unchanged)")
	}
	return emit(ctx, result.ToDict(), strings.Join(lines, "\n"), "steps", "rows", "rules")
}
