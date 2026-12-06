package cli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/ai"
	"github.com/squalor-xyz/slicer-go/internal/check"
	"github.com/squalor-xyz/slicer-go/internal/config"
	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/output"
	"github.com/squalor-xyz/slicer-go/internal/prose"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/queries"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/roles"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// The ai commands that print or install the agent-facing text (Python
// cli_ai.py): the quick start, the two prompts, the relay and orchestrator
// contracts, the relay brief, the skill, the hooks and the guard. ai show,
// set and reset are in prose.go. Everything but `relay --init-roles` takes no
// lock and writes nothing; the skill and hooks installs write their files
// without the lock, as Python does.
func init() {
	handlers["ai"] = Handler{Run: runAiInstructions}
	handlers["ai/instructions"] = Handler{Run: runAiInstructions}
	handlers["ai/build-roadmap"] = Handler{Run: runAiPrompt("build-roadmap")}
	handlers["ai/getting-started"] = Handler{Run: runAiPrompt("getting-started")}
	handlers["ai/relay"] = Handler{Run: runAiRelay}
	handlers["ai/relay-roles"] = Handler{Run: runRolesShow}
	handlers["ai/relay-orchestrator"] = Handler{Run: runAiRelayOrchestrator}
	handlers["ai/relay-brief"] = Handler{Run: runAiRelayBrief}
	handlers["ai/skill"] = Handler{Run: runAiSkill}
	handlers["ai/hooks"] = Handler{Run: runAiHooks}
	handlers["ai/guard"] = Handler{Run: runAiGuard}
}

func stateFail(format string, args ...any) error {
	return &serr.SlicerError{Code: "state", Message: fmt.Sprintf(format, args...)}
}

// pyJSON is json.dumps of a decoded JSON value.
func pyJSON(v jsonio.Value) string {
	switch v := v.(type) {
	case jsonio.Object:
		parts := make([]string, len(v))
		for i, m := range v {
			parts[i] = pyJSON(jsonio.String(m.Key)) + ": " + pyJSON(m.Value)
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case jsonio.Array:
		parts := make([]string, len(v))
		for i, e := range v {
			parts[i] = pyJSON(e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case jsonio.Number:
		return string(v)
	case jsonio.Bool:
		if v {
			return "true"
		}
		return "false"
	case jsonio.Null:
		return "null"
	}
	b, err := jsonio.EncodeCompact(v)
	if err != nil {
		return "null"
	}
	return strings.TrimSuffix(string(b), "\n")
}

var wholeNumber = regexp.MustCompile(`^-?[0-9]+$`)

// salvageRelayPin is the raw relay_contract of a project whose config does not
// load, best effort (Python _salvage_relay_pin). A pin that fails validation
// must not unpin the project, so where the contract is served a config that
// cannot be loaded still has its pin read straight from the JSON. A usable pin
// (a whole number from 1 to config.RelayContractMax) is returned for the usual
// comparison. A key that is there, not null and not such a number is refused
// with contract_mismatch. No key, a null, or a file that cannot be read or
// parsed is no pin.
func salvageRelayPin(project string) (*int, error) {
	raw, err := jsonio.Read(filepath.Join(project, store.DirName, store.ConfigName))
	if err != nil {
		return nil, nil
	}
	object, ok := raw.(jsonio.Object)
	if !ok {
		return nil, nil
	}
	pinned, present := lookupMember(object, "relay_contract")
	if !present {
		return nil, nil
	}
	if _, null := pinned.(jsonio.Null); null {
		return nil, nil
	}
	if number, ok := pinned.(jsonio.Number); ok && wholeNumber.MatchString(string(number)) {
		if n, err := strconv.Atoi(string(number)); err == nil && n >= 1 && n <= config.RelayContractMax {
			return &n, nil
		}
	}
	return nil, &serr.SlicerError{Code: "contract_mismatch", Message: fmt.Sprintf(
		"this project's relay_contract pin in %s/%s could not be read (%s is not a whole number from 1 to %d), so "+
			"slicer will not serve the relay contract. Fix the file by hand: "+
			"`slicer config relay_contract --unset` cannot load it either",
		store.DirName, store.ConfigName, pyJSON(pinned), config.RelayContractMax)}
}

// aiPolicy is what an ai command reads of its project: the finish step and
// report kind, the relay pin and the check command.
type aiPolicy struct {
	// project is the root, "" when none was found or it could not be read.
	project  string
	finish   string
	required string
	pinned   *int
	check    string
}

// loadAiPolicy reads the project's policy when its config and index load
// (Python _ai_project). It takes no lock and writes nothing. A miss warns on
// stderr and keeps the generic text. strict is for callers that write the text
// somewhere: a project that is found but cannot be read is an error instead.
// relay is for the commands that serve the relay contract: when the config
// does not load they still recover the pin instead of serving the generic text
// unpinned.
func loadAiPolicy(ctx *Context, strict, relay bool) (aiPolicy, error) {
	project, err := store.Discover(ctx.Args.String("root"))
	found := err == nil
	var cfg *config.Config
	if err == nil {
		cfg, err = config.Load(filepath.Join(project, store.DirName, store.ConfigName))
	}
	if err == nil {
		_, err = store.ReadIndex(project)
	}
	if err == nil {
		return aiPolicy{project: project, finish: cfg.ImplementFinish, required: cfg.HandoffRequiresNoteKind,
			pinned: cfg.RelayContract, check: cfg.CheckCommand}, nil
	}
	if strict && found {
		return aiPolicy{}, err
	}
	var pinned *int
	if relay && found {
		var salvageErr error
		if pinned, salvageErr = salvageRelayPin(project); salvageErr != nil {
			return aiPolicy{}, salvageErr
		}
	}
	if prose.PinMismatch(pinned) == "" { // else the caller refuses, and the guide is not printed
		fmt.Fprintf(ctx.Stderr, "%s; printing the generic guide\n", err.Error())
	}
	return aiPolicy{finish: "done", pinned: pinned}, nil
}

// requireRelayPin refuses to serve the relay contract to a project that pins
// another version.
func requireRelayPin(pinned *int) error {
	if message := prose.PinMismatch(pinned); message != "" {
		return &serr.SlicerError{Code: "contract_mismatch", Message: message}
	}
	return nil
}

// emitKept is emit with the keep-fields of a fixed machine contract: under
// --lean the keepEmpty fields stay even when empty, and the keepFields stay
// whole.
func emitKept(ctx *Context, payload jsonio.Object, text string, keepEmpty, keepFields []string) (int, error) {
	b, err := output.Emit(payload, text, output.Options{JSON: ctx.Args.Bool("json"), Lean: ctx.Args.Bool("lean"),
		KeepEmpty: keepEmpty, KeepFields: keepFields})
	if err != nil {
		return 0, err
	}
	_, err = ctx.Stdout.Write(b)
	return 0, err
}

// runAiInstructions prints the agent quick start; --rest prints only what the
// skill does not carry and never reads the project.
func runAiInstructions(ctx *Context) (int, error) {
	var text string
	if ctx.Args.Bool("rest") {
		text = ai.RestText()
	} else {
		policy, err := loadAiPolicy(ctx, false, false)
		if err != nil {
			return 0, err
		}
		text = ai.InstructionsText(policy.finish, policy.required)
	}
	return emit(ctx, jsonio.Object{{Key: "instructions", Value: jsonio.String(text)}}, strings.TrimRight(text, "\n"))
}

// aiPromptText is a prompt's built-in text, or the project's override when its
// config loads; a project that cannot be found or loaded falls back silently.
func aiPromptText(a *Args, name string) (string, bool, error) {
	text := prose.Prompt(name)
	if a.Bool("default") {
		return text, false, nil
	}
	root, err := store.Discover(a.String("root"))
	if err != nil {
		return text, false, nil
	}
	if _, err := config.Load(filepath.Join(root, store.DirName, store.ConfigName)); err != nil {
		return text, false, nil
	}
	override, err := store.ReadPromptExact(root, name)
	if err != nil {
		return "", false, err
	}
	if override == nil {
		return text, false, nil
	}
	return *override, true, nil
}

// runAiPrompt prints build-roadmap or getting-started byte for byte, or as
// {name, prompt, customized} under --json.
func runAiPrompt(name string) func(*Context) (int, error) {
	return func(ctx *Context) (int, error) {
		text, customized, err := aiPromptText(ctx.Args, name)
		if err != nil {
			return 0, err
		}
		return emitRaw(ctx, jsonio.Object{
			{Key: "name", Value: jsonio.String(name)},
			{Key: "prompt", Value: jsonio.String(text)},
			{Key: "customized", Value: jsonio.Bool(customized)},
		}, text)
	}
}

func nullableInt(n *int) jsonio.Value {
	if n == nil {
		return jsonio.Null{}
	}
	return jsonio.Int(*n)
}

// runAiRelay prints the slice relay with the project's finish step, report
// kind and role matrix, or writes the example matrix with --init-roles.
func runAiRelay(ctx *Context) (int, error) {
	a := ctx.Args
	if a.Bool("force") && !a.Bool("init_roles") {
		return 0, usageError("--force needs --init-roles")
	}
	if a.Bool("init_roles") {
		return initRelayRoles(ctx)
	}
	policy, err := loadAiPolicy(ctx, false, true)
	if err != nil {
		return 0, err
	}
	if err := requireRelayPin(policy.pinned); err != nil {
		return 0, err
	}
	var matrix *string
	if policy.project != "" {
		// Read first: an unreadable matrix must fail with its own error, not after the advice.
		m, err := store.ReadRoles(policy.project)
		if err != nil {
			return 0, err
		}
		if advice := check.LegacyRolesAdvice(policy.project); advice != "" {
			fmt.Fprintf(ctx.Stderr, "slicer: %s\n", advice)
		}
		if m != nil {
			// The section sits under `## Roles matrix`, so its headings start one level down.
			md := roles.RenderMarkdown(m, 2)
			matrix = &md
		}
	}
	text := ai.RelayText(policy.finish, policy.required, ai.RelayOptions{Roles: matrix, InProject: policy.project != ""})
	contract, err := ai.RelayContract(policy.finish, false, false)
	if err != nil {
		return 0, err
	}
	payload := jsonio.Object{
		{Key: "contract", Value: jsonio.String(ai.ContractLine())},
		{Key: "pinned", Value: nullableInt(policy.pinned)},
		{Key: "check_command", Value: jsonio.String(policy.check)},
		{Key: "relay", Value: jsonio.String(text)},
	}
	payload = append(payload, contract...)
	return emitKept(ctx, payload, strings.TrimRight(text, "\n"), []string{"pinned", "check_command"},
		[]string{"setup", "order", "report", "outcomes", "stop", "changes", "roles"})
}

// initRelayRoles is `ai relay --init-roles`: relay-roles init, rendered first,
// under the project lock. Its text joins the paths with no separator.
func initRelayRoles(ctx *Context) (int, error) {
	a := ctx.Args
	release, err := store.ProjectLock(a.String("root"), store.LockTimeout())
	if err != nil {
		return 0, err
	}
	defer release()
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	var written []string
	if err := ctx.MutateIn(st, ops.RenderFirst, func() error {
		var err error
		written, _, err = ops.RolesInit(st, a.Bool("force"), false)
		return err
	}); err != nil {
		return 0, err
	}
	var text strings.Builder
	for _, p := range written {
		text.WriteString("wrote " + p)
	}
	return emit(ctx, jsonio.Object{{Key: "written", Value: pathsValue(written)}}, text.String())
}

// runAiRelayOrchestrator prints the orchestrator's contract; --session is the
// variant for a session that orchestrates every slice itself.
func runAiRelayOrchestrator(ctx *Context) (int, error) {
	session := ctx.Args.Bool("session")
	policy, err := loadAiPolicy(ctx, false, true)
	if err != nil {
		return 0, err
	}
	if err := requireRelayPin(policy.pinned); err != nil {
		return 0, err
	}
	text := ai.OrchestratorText(policy.finish, policy.required, session)
	contract, err := ai.RelayContract(policy.finish, true, session)
	if err != nil {
		return 0, err
	}
	payload := jsonio.Object{
		{Key: "contract", Value: jsonio.String(ai.ContractLine())},
		{Key: "pinned", Value: nullableInt(policy.pinned)},
		{Key: "orchestrator", Value: jsonio.String(text)},
	}
	payload = append(payload, contract...)
	return emitKept(ctx, payload, strings.TrimRight(text, "\n"), []string{"pinned"},
		[]string{"order", "report", "outcomes", "stop", "changes"})
}

// runAiRelayBrief prints the project's orchestrator brief for one slice. It
// takes no lock and starts or records no run.
func runAiRelayBrief(ctx *Context) (int, error) {
	a := ctx.Args
	st, err := store.Load(a.String("root"))
	if err != nil {
		// A config that does not load still carries its pin; the load error stands otherwise.
		root, derr := store.Discover(a.String("root"))
		if derr != nil {
			return 0, err
		}
		pinned, perr := salvageRelayPin(root)
		if perr != nil {
			return 0, perr
		}
		if rerr := requireRelayPin(pinned); rerr != nil {
			return 0, rerr
		}
		return 0, err
	}
	if err := requireRelayPin(st.Config.RelayContract); err != nil {
		return 0, err
	}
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
	brief, picks, err := relayBrief(st, a.String("id"), briefArgs{
		worktree: a.String("worktree"), branch: a.String("branch"), run: a.String("run"), step: a.String("step"),
		parallel: a.Strings("parallel"), wellSpecified: wellSpecified, split: split,
		preferAgent: optional(a, "prefer_agent"), sel: sel,
	})
	if err != nil {
		return 0, err
	}
	if !a.Bool("json") {
		_, err := io.WriteString(ctx.Stdout, brief)
		return 0, err
	}
	pickValues := jsonio.Array{}
	for _, p := range picks {
		pickValues = append(pickValues, p.ToDict())
	}
	payload := jsonio.Object{
		{Key: "brief", Value: jsonio.String(brief)},
		{Key: "roles", Value: pickValues},
		{Key: "contract", Value: jsonio.String(ai.ContractLine())},
		{Key: "check_command", Value: jsonio.String(st.Config.CheckCommand)},
	}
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

type briefArgs struct {
	worktree, branch, run, step string
	parallel                    []string
	wellSpecified, split        bool
	preferAgent                 *string
	sel                         []roles.Selection
}

// relayBrief fills the project's orchestrator brief without starting or
// recording a run (Python ops.relay_brief).
func relayBrief(st *store.State, id string, o briefArgs) (string, []roles.Pick, error) {
	item, err := queries.Require(st.Index, id)
	if err != nil {
		return "", nil, err
	}
	if _, err := ops.RequireSlice(st, item.ID); err != nil {
		return "", nil, err
	}
	empty, placeholders, err := queries.SpecGaps(st, item)
	if err != nil {
		return "", nil, err
	}
	missing := slices.Clone(empty)
	for _, heading := range placeholders {
		if !slices.Contains(empty, heading) {
			missing = append(missing, heading)
		}
	}
	if len(missing) > 0 {
		return "", nil, &serr.SlicerError{Code: "unspecified", Message: fmt.Sprintf(
			"%s is unspecified: missing %s; promote or edit the slice first", item.ID, strings.Join(missing, ", "))}
	}
	stored, err := store.ReadRoles(st.Root)
	if err != nil {
		return "", nil, err
	}
	matrix, err := roles.RequireMatrix(stored, filepath.Join(st.Root, store.DirName, store.RolesName))
	if err != nil {
		return "", nil, err
	}
	picks, err := roles.Resolve(matrix, item, o.wellSpecified, o.split, o.preferAgent, o.sel)
	if err != nil {
		return "", nil, err
	}
	var roleLines []string
	for _, pick := range picks {
		row := pick.Row
		switch {
		case row == nil && pick.Role == "architect":
			roleLines = append(roleLines, "- no architect")
		case row == nil:
			roleLines = append(roleLines, "- "+pick.Role+": no matching row")
		default:
			roleLines = append(roleLines, "- "+pick.Role+": "+row.ID+" | "+row.Agent+" | "+row.Vendor+" | "+row.Model+" | "+row.Reasoning)
		}
	}
	var others []string
	for _, otherID := range o.parallel {
		other, err := queries.Require(st.Index, otherID)
		if err != nil {
			return "", nil, err
		}
		if other.ID != item.ID && !slices.Contains(others, other.ID) {
			others = append(others, other.ID)
		}
	}
	finishOverride := ""
	if st.Config.ImplementFinish == "handoff" {
		kindFlag := ""
		if kind := st.Config.HandoffRequiresNoteKind; kind != "" {
			kindFlag = " --kind " + pytext.ShlexQuote(kind)
		}
		finishOverride = "## Finish override\n\n" +
			"Before work, run `slicer start " + item.ID + " --render --strict`.\n" +
			"After VERDICT: PASS, run `slicer note " + item.ID + kindFlag + " --text \"Ready for review: ...\" --render`, " +
			"then `slicer handoff " + item.ID + " --render --check`.\n" +
			"Never run done in the worktree."
	}
	size := "unset"
	if s, ok := item.Size.(jsonio.String); ok && s != "" {
		size = string(s)
	}
	effort := "unset"
	if item.Effort != nil {
		effort = strconv.Itoa(*item.Effort)
	}
	parallel := "none"
	if len(others) > 0 {
		parallel = strings.Join(others, ", ")
	}
	context := map[string]string{
		"id": item.ID, "title": item.Title, "size": size, "effort": effort,
		"worktree": o.worktree, "branch": o.branch, "run": o.run, "step": o.step,
		"roles": strings.Join(roleLines, "\n"), "finish_override": finishOverride,
		"commit_title": item.ID + ": " + item.Title, "parallel": "Parallel slices: " + parallel,
		"contract": ai.ContractLine(),
	}
	template, err := st.TemplateExact("relay-brief.md")
	if err != nil {
		return "", nil, err
	}
	brief, err := render.Expand(render.Effective("relay-brief.md", template), context)
	if err != nil {
		return "", nil, err
	}
	return brief, picks, nil
}

// resolvePath makes path absolute and follows the symlinks of its existing
// part, as Python's Path.resolve() does.
func resolvePath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	rest := ""
	for dir := abs; ; dir = filepath.Dir(dir) {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(real, rest)
		}
		if filepath.Dir(dir) == dir {
			return abs
		}
		rest = filepath.Join(filepath.Base(dir), rest)
	}
}

// skillInstallPaths are where a project's agent skill is installed. Codex
// reads .agents/skills/, so there is no .codex copy; nothing goes in the home
// directory.
var skillInstallPaths = []string{
	".claude/skills/slicer/SKILL.md",
	".agents/skills/slicer/SKILL.md",
	".grok/skills/slicer/SKILL.md",
}

// runAiSkill prints the agent skill. With --output, --install or both it
// writes the same bytes the command prints instead: --output to the given path,
// --install to the project's skill copies.
func runAiSkill(ctx *Context) (int, error) {
	a := ctx.Args
	writing := a.Has("output") || a.Bool("install")
	if a.Bool("force") && !writing {
		return 0, usageError("--force needs --output or --install")
	}
	root := resolvePath(orDot(a.String("root")))
	project := ""
	if a.Bool("install") { // --install needs a project
		var err error
		if project, err = store.Discover(root); err != nil {
			return 0, err
		}
	}
	policy, err := loadAiPolicy(ctx, writing, false)
	if err != nil {
		return 0, err
	}
	text := ai.SkillText(policy.finish, policy.required)
	if !writing {
		return emit(ctx, jsonio.Object{{Key: "skill", Value: jsonio.String(text)}}, strings.TrimRight(text, "\n"))
	}
	var targets []string
	if a.Has("output") {
		out := a.String("output")
		if !filepath.IsAbs(out) {
			out = filepath.Join(root, out)
		}
		targets = append(targets, out)
	}
	if project != "" {
		for _, rel := range skillInstallPaths {
			targets = append(targets, filepath.Join(project, filepath.FromSlash(rel)))
		}
	}
	// Same bytes the command prints, so a redirected copy and an installed one agree.
	written, err := writeSkill(targets, strings.TrimRight(text, "\n")+"\n", a.Bool("force"))
	if err != nil {
		return 0, err
	}
	lines := make([]string, len(written))
	for i, p := range written {
		lines[i] = "wrote " + p
	}
	return emit(ctx, jsonio.Object{
		{Key: "skill", Value: jsonio.String(text)},
		{Key: "written", Value: pathsValue(written)},
	}, strings.Join(lines, "\n"))
}

func orDot(s string) string {
	if s == "" {
		return "."
	}
	return s
}

// writeSkill writes content to every target, or to none when any one is
// refused.
func writeSkill(targets []string, content string, force bool) ([]string, error) {
	wanted := []byte(content)
	var unique []string
	for _, t := range targets {
		if p := resolvePath(t); !slices.Contains(unique, p) {
			unique = append(unique, p)
		}
	}
	var blocked []string
	for _, path := range unique {
		if info, err := os.Stat(path); err == nil {
			if info.IsDir() {
				return nil, stateFail("%s is a directory; nothing was written", path)
			}
			if !force {
				if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, wanted) {
					blocked = append(blocked, path)
				}
			}
		}
	}
	if len(blocked) > 0 {
		return nil, stateFail("different text already exists at %s; pass --force to replace it. Nothing was written.",
			strings.Join(blocked, ", "))
	}
	for _, path := range unique {
		if err := jsonio.WriteAtomic(path, wanted); err != nil {
			return nil, &serr.SlicerError{Code: "io", Message: path + ": " + err.Error()}
		}
	}
	return unique, nil
}

// runAiHooks prints the project-local Claude Code hooks snippet, or with
// --install merges it into .claude/settings.json: no lock, a symlink or
// non-file settings path refused, and a settings file that is not a JSON
// object refused, each before anything is written.
func runAiHooks(ctx *Context) (int, error) {
	a := ctx.Args
	if a.Bool("force") && !a.Bool("install") {
		return 0, usageError("--force needs --install")
	}
	snippet := ai.HooksSettings()
	if !a.Bool("install") {
		b, err := jsonio.Encode(snippet)
		if err != nil {
			return 0, err
		}
		return emit(ctx, jsonio.Object{{Key: "settings", Value: snippet}}, strings.TrimRight(string(b), "\n"))
	}
	project, err := store.Discover(a.String("root"))
	if err != nil {
		return 0, err
	}
	target := filepath.Join(project, ".claude", "settings.json")
	for _, p := range []string{filepath.Dir(target), target} {
		if info, err := os.Lstat(p); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return 0, stateFail("%s: refusing a symlink settings path; nothing was written", target)
		}
	}
	existing := jsonio.Value(jsonio.Object{})
	if info, err := os.Stat(target); err == nil {
		if !info.Mode().IsRegular() {
			return 0, stateFail("%s: not a regular file; nothing was written", target)
		}
		if existing, err = jsonio.Read(target); err != nil {
			return 0, stateFail("%s: %s; nothing was written", target, err.Error())
		}
	}
	settings, ok := existing.(jsonio.Object)
	if hooks, present := lookupMember(settings, "hooks"); !ok || (present && !isObject(hooks)) {
		return 0, stateFail("%s: settings and hooks must be JSON objects; nothing was written", target)
	}
	merge, herr := ai.MergeHooks(settings, a.Bool("force"))
	if herr != nil {
		return 0, stateFail("%s: %s; nothing was written", target, herr.Error())
	}
	if len(merge.Conflicts) > 0 && !a.Bool("force") {
		return 0, stateFail("different slicer hooks already exist at %s (%s); pass --force to remove the other slicer handlers. "+
			"Nothing was written.", target, strings.Join(merge.Conflicts, ", "))
	}
	written := []string{}
	if merge.Changed {
		if err := jsonio.WriteJSON(target, merge.Settings); err != nil {
			return 0, err
		}
		written = append(written, target)
	}
	text := "already installed at " + target
	if len(written) > 0 {
		text = "wrote " + target
	}
	return emit(ctx, jsonio.Object{
		{Key: "settings", Value: snippet},
		{Key: "written", Value: pathsValue(written)},
	}, text)
}

func isObject(v jsonio.Value) bool { _, ok := v.(jsonio.Object); return ok }

// runAiGuard judges a Claude Code PreToolUse payload from stdin. A call to
// read or change the tracking files is denied with the reason; everything
// else, and anything it cannot judge, is allowed silently. It never fails: a
// guard that errored would block the agent.
func runAiGuard(ctx *Context) (int, error) {
	data, err := io.ReadAll(ctx.Stdin)
	if err != nil {
		return 0, nil
	}
	value, err := jsonio.Decode(data)
	if err != nil {
		return 0, nil
	}
	payload, ok := value.(jsonio.Object)
	if !ok {
		return 0, nil
	}
	start, ok := guardStart(payload, ctx.Args.String("root"))
	if !ok {
		return 0, nil
	}
	reason := ai.GuardDecision(payload, start)
	if reason == "" {
		return 0, nil
	}
	b, err := jsonio.Encode(jsonio.Object{{Key: "hookSpecificOutput", Value: jsonio.Object{
		{Key: "hookEventName", Value: jsonio.String("PreToolUse")},
		{Key: "permissionDecision", Value: jsonio.String("deny")},
		{Key: "permissionDecisionReason", Value: jsonio.String(reason)},
	}}})
	if err != nil {
		return 0, nil
	}
	_, err = ctx.Stdout.Write(b)
	return 0, err
}

// guardStart is the directory a relative target is judged from: the payload's
// cwd, else CLAUDE_PROJECT_DIR, else --root, else the working directory (Python
// `payload.get("cwd") or environ or args.root or "."`). A truthy cwd that is not
// text means the payload cannot be judged.
func guardStart(payload jsonio.Object, root string) (string, bool) {
	if cwd, _ := lookupMember(payload, "cwd"); truthy(cwd) {
		s, ok := cwd.(jsonio.String)
		return string(s), ok
	}
	if dir := os.Getenv("CLAUDE_PROJECT_DIR"); dir != "" {
		return dir, true
	}
	return orDot(root), true
}

// truthy is Python's bool() of a decoded JSON value.
func truthy(v jsonio.Value) bool {
	switch v := v.(type) {
	case nil, jsonio.Null:
		return false
	case jsonio.String:
		return v != ""
	case jsonio.Bool:
		return bool(v)
	case jsonio.Array:
		return len(v) > 0
	case jsonio.Object:
		return len(v) > 0
	case jsonio.Int:
		return v != 0
	case jsonio.Float:
		return v != 0
	case jsonio.Number:
		f, err := strconv.ParseFloat(string(v), 64)
		return err != nil || f != 0
	}
	return true
}
