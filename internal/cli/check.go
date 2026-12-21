package cli

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/check"
	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// `slicer check` only reads, so it runs without the project lock.
func init() { handlers["check"] = Handler{Run: runCheck} }

// diffLimit is how many lines of each stale file's diff --diff prints.
const diffLimit = 30

// commandSpan is Python cli_common._BACKTICK_SPAN: one backticked run on a
// single line, its text captured.
var commandSpan = regexp.MustCompile("`([^`\n]+)`")

// runCheck is Python's cmd_check: the check report's finding lines, then one
// closing line and one counts line, and exit 1 when the check failed. --json
// prints the report. --item, which Python lacks, keeps only that item's
// warnings. --summary, also not in Python, replaces each warning line with one
// count line per item. --errors-only, also not in Python, drops every warning
// line and keeps the rest.
func runCheck(ctx *Context) (int, error) {
	a := ctx.Args
	if a.Has("item") && a.Bool("recursive") {
		return 0, usageError("--item cannot be combined with --recursive; drop -r to check one item")
	}
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	if a.Has("item") {
		if _, err := requireItem(st.Index, a.String("item")); err != nil {
			return 0, err
		}
	}
	report, lines, err := checkReport(st, a.Bool("diff"))
	if err != nil {
		return 0, err
	}
	if a.Has("item") {
		other := func(warning string) bool { return !warningAbout(warning, a.String("item")) }
		report.Warnings = slices.DeleteFunc(report.Warnings, other)
		lines = slices.DeleteFunc(lines, func(line string) bool {
			warning, ok := strings.CutPrefix(line, "warn: ")
			return ok && other(warning)
		})
	}
	nWarnings := len(report.Warnings)
	nErrors := len(report.StaleRender) + len(report.OrphanRender) + len(report.StaleSync) + len(report.Problems)
	summary := a.Bool("summary")
	var counts []warningCount
	if summary {
		counts = warningCounts(st, report.Warnings)
		report.Warnings = nil
		// Warn lines come last in the report, so the count lines take their place.
		lines = slices.DeleteFunc(lines, func(line string) bool { return strings.HasPrefix(line, "warn: ") })
		for _, c := range counts {
			lines = append(lines, "warn: "+c.id+": "+count(c.n, "warning", "warnings"))
		}
	}
	if a.Bool("errors_only") {
		report.Warnings = nil
		lines = slices.DeleteFunc(lines, func(line string) bool { return strings.HasPrefix(line, "warn: ") })
	}
	payload := report.ToDict()
	if summary {
		payload = append(payload, jsonio.Member{Key: "warning_counts", Value: warningCountsObject(counts)})
	}
	status := serr.OK
	if !report.OK() {
		status = serr.CheckFailed
	}
	switch {
	case report.OK() && nWarnings == 0:
		lines = append(lines, fmt.Sprintf("check passed: %d items, render and sync current", len(st.Index.Items)))
	case report.OK():
		lines = append(lines, "check passed with warnings")
	default:
		lines = append(lines, checkFailedLine(report))
	}
	lines = append(lines, fmt.Sprintf("check: %s, %s, exit %d",
		count(nErrors, "error", "errors"), count(nWarnings, "warning", "warnings"), status))
	if _, err := emit(ctx, payload, strings.Join(lines, "\n")); err != nil {
		return 0, err
	}
	if report.OK() {
		return serr.OK, nil
	}
	return serr.CheckFailed, nil
}

// warningAbout reports whether warning is about item id: it starts with the id
// and then a character that cannot continue it.
func warningAbout(warning, id string) bool {
	rest, ok := strings.CutPrefix(warning, id)
	return ok && rest != "" && strings.IndexByte(" :/", rest[0]) >= 0
}

// warningCount is how many warnings one item has, or how many name no item
// when id is "other".
type warningCount struct {
	id string
	n  int
}

// warningCounts groups warnings by the item each is about, in index order, with
// the warnings that name no item last under other. An item with no warnings has
// no entry.
func warningCounts(st *store.State, warnings []string) []warningCount {
	counts := make([]int, len(st.Index.Items))
	other := 0
	for _, w := range warnings {
		n := -1
		for i := range st.Index.Items {
			if warningAbout(w, st.Index.Items[i].ID) {
				n = i
				break
			}
		}
		if n < 0 {
			other++
		} else {
			counts[n]++
		}
	}
	var out []warningCount
	for i, c := range counts {
		if c > 0 {
			out = append(out, warningCount{st.Index.Items[i].ID, c})
		}
	}
	if other > 0 {
		out = append(out, warningCount{"other", other})
	}
	return out
}

// warningCountsObject is the warning_counts member of a summarised report.
func warningCountsObject(counts []warningCount) jsonio.Object {
	out := make(jsonio.Object, 0, len(counts))
	for _, c := range counts {
		out = append(out, jsonio.Member{Key: c.id, Value: jsonio.Int(c.n)})
	}
	return out
}

// checkReport is Python's _check_report: the check report, with the flag
// problems of the slices' own `slicer ...` examples added, and its finding
// lines without the final passed or failed line.
func checkReport(st *store.State, showDiff bool) (*check.Report, []string, error) {
	report, expected, _, err := check.Run(st)
	if err != nil {
		return nil, nil, err
	}
	// A removed flag in a slice's own `slicer ...` examples is drift too.
	flagProblems, err := sliceFlagProblems(st)
	if err != nil {
		return nil, nil, err
	}
	report.Problems = append(report.Problems, flagProblems...)
	// A subcommand the command table lacks in a slice's own Check is a warning.
	subcommandWarnings, err := sliceSubcommandWarnings(st)
	if err != nil {
		return nil, nil, err
	}
	report.Warnings = append(report.Warnings, subcommandWarnings...)
	var lines []string
	for n, rel := range report.StaleRender {
		lines = append(lines, "stale render: "+rel+": "+report.StaleRenderDetails[n].Detail())
		if showDiff {
			diff, err := render.Unified(expected, st.RenderDir(), rel, diffLimit)
			if err != nil {
				return nil, nil, err
			}
			lines = append(lines, diff)
		}
	}
	if report.StaleRenderKind() == "roadmap_only" {
		lines = append(lines, "only the roadmap render is stale, as a merge leaves it; any slicer write regenerates "+
			"it, or run slicer render")
	}
	for _, rel := range report.OrphanRender {
		lines = append(lines, "orphan render: "+rel)
	}
	for _, s := range report.StaleSync {
		lines = append(lines, "stale sync: "+s)
	}
	for _, p := range report.Problems {
		lines = append(lines, "problem: "+p)
	}
	for _, w := range report.Warnings {
		lines = append(lines, "warn: "+w)
	}
	return report, lines, nil
}

func count(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// checkFailedLine is the closing line of a failed check: each failing check
// with its count, then only the steps that clear them, so a reader of the last
// line alone knows what to run.
func checkFailedLine(r *check.Report) string {
	var parts []string
	for _, c := range []struct {
		n         int
		one, many string
	}{
		{len(r.StaleRender), "stale render", "stale renders"},
		{len(r.OrphanRender), "orphan render", "orphan renders"},
		{len(r.StaleSync), "stale sync", "stale syncs"},
		{len(r.Problems), "problem", "problems"},
	} {
		if c.n > 0 {
			parts = append(parts, count(c.n, c.one, c.many))
		}
	}
	var commands []string
	if len(r.StaleRender) > 0 || len(r.OrphanRender) > 0 {
		commands = append(commands, "`slicer render`")
	}
	if len(r.StaleSync) > 0 {
		commands = append(commands, "`slicer sync`")
	}
	var steps []string
	if len(commands) > 0 {
		steps = append(steps, "run "+strings.Join(commands, " and "))
	}
	if len(r.Problems) > 0 {
		steps = append(steps, "fix each problem line above")
	}
	steps = append(steps, "then re-run")
	return "check failed: " + strings.Join(parts, ", ") + "; " + strings.Join(steps, ", ")
}

// postCheck is Python's _post_check: it runs check against the landed state.
// Silence means it passed; a failure prints the report lines and a closing
// line naming the command that landed, on stderr, and exits 1.
func postCheck(ctx *Context, verb string) (int, error) {
	st, err := store.Load(ctx.Args.String("root"))
	if err != nil {
		return 0, err
	}
	report, lines, err := checkReport(st, false)
	if err != nil {
		return 0, err
	}
	if report.OK() {
		return serr.OK, nil
	}
	for _, line := range lines {
		fmt.Fprintln(ctx.Stderr, line)
	}
	fmt.Fprintf(ctx.Stderr, "slicer: %s landed, but check failed; run `slicer check` for the report\n", verb)
	return serr.CheckFailed, nil
}

// sliceFlagProblems is Python's _slice_flag_problems: `slicer ...` examples in
// live slices whose flags the parser rejects. A span that chains commands is
// cut at the first shell operator (&&, ||, ;, |); each command that starts
// with slicer is checked on its own. A removed or renamed flag can sit in a
// slice's Failing tests until an agent copies it into a real command; check
// catches it first. Done and retired slices are skipped; they keep their
// history, old flag names and all. Only backtick commands are parsed; a flag
// merely mentioned in prose is left alone, and the command is never executed.
// Fenced blocks are literal text to write, such as the lines a slice adds for
// a flag it introduces, so they are skipped.
func sliceFlagProblems(st *store.State) ([]string, error) {
	skip := map[string]bool{st.Config.DoneStatus: true}
	if st.Config.RetiredStatus != "" {
		skip[st.Config.RetiredStatus] = true
	}
	root := Root()
	var problems []string
	for n := range st.Index.Items {
		item := &st.Index.Items[n]
		if skip[item.Status] {
			continue
		}
		sl, ok, err := st.Slices.Get(item.ID)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		for _, section := range sl.Sections {
			for _, m := range commandSpan.FindAllStringSubmatch(outsideFences(section.Body), -1) {
				command := strings.TrimSpace(m[1])
				if !strings.HasPrefix(command, "slicer ") {
					continue
				}
				commands, err := check.ShellCommands(command)
				if err != nil {
					continue // unbalanced quotes: not a flag problem
				}
				for _, tokens := range commands {
					if tokens[0] != "slicer" {
						continue
					}
					for _, flag := range unknownFlags(root, tokens[1:]) {
						problems = append(problems, item.ID+" / "+section.Heading+": unknown flag "+flag+" in `"+command+"`")
					}
				}
			}
		}
	}
	return problems, nil
}

// envAssignment matches a leading NAME=value word of a shell command.
var envAssignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// subcommandWord is a word a subcommand warning may name: a letter or digit,
// then letters, digits, - and _. A placeholder, variable or redirection is not.
var subcommandWord = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// fdNumber is a word of digits only: the 2 of 2>&1 is a file descriptor that
// ShellCommands leaves as a word, not a subcommand name.
var fdNumber = regexp.MustCompile(`^[0-9]+$`)

// sliceSubcommandWarnings is the warnings for `slicer ...` commands in live
// slices' Check that name a subcommand the command table lacks. The lines run
// now are read by check.CommandsNow, and each command whose next word after any
// NAME=value words is exactly slicer is parsed against the command table; nothing
// is executed. Done and retired slices, items with no slice or no Check, and an
// unbalanced command are skipped. Each item, parent command and unknown name is
// reported once.
func sliceSubcommandWarnings(st *store.State) ([]string, error) {
	skip := map[string]bool{st.Config.DoneStatus: true}
	if st.Config.RetiredStatus != "" {
		skip[st.Config.RetiredStatus] = true
	}
	root := Root()
	var warnings []string
	for n := range st.Index.Items {
		item := &st.Index.Items[n]
		if skip[item.Status] {
			continue
		}
		sl, ok, err := st.Slices.Get(item.ID)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		section := sl.Section("Check")
		if section == nil {
			continue
		}
		seen := map[string]bool{}
		for _, command := range check.CommandsNow(section.Body) {
			commands, err := check.ShellCommands(command)
			if err != nil {
				continue // unbalanced quotes: not a command to read
			}
			for _, words := range commands {
				at := 0
				for at < len(words) && envAssignment.MatchString(words[at]) {
					at++
				}
				if at == len(words) || words[at] != "slicer" {
					continue
				}
				ps := &state{args: &Args{values: map[string]any{}}, width: usageWidth()}
				_, parseErr := ps.parseKnown(root, "slicer", words[at+1:])
				ue, isUsage := parseErr.(*UsageError)
				if !isUsage || ue.BadSubcommand == "" || !subcommandWord.MatchString(ue.BadSubcommand) || fdNumber.MatchString(ue.BadSubcommand) {
					continue
				}
				parent := strings.Join(append([]string{"slicer"}, ue.Path...), " ")
				shown := parent + " " + ue.BadSubcommand
				if seen[shown] {
					continue
				}
				seen[shown] = true
				tail := "slicer --help lists the commands"
				if len(ue.Path) > 0 {
					tail = parent + " takes " + strings.Join(ue.Choices, ", ")
				}
				warnings = append(warnings, item.ID+" / Check: "+shown+" is not a slicer command (in `"+command+"`); "+tail)
			}
		}
	}
	return warnings, nil
}

// outsideFences is body with every line of a fenced code block blanked, fence
// lines included. Lines are blanked rather than dropped so line numbers stay
// put.
func outsideFences(body string) string {
	lines := check.FenceLines(body)
	out := make([]string, len(lines))
	for n, l := range lines {
		if l.Kind == "text" {
			out[n] = l.Text
		}
	}
	return strings.Join(out, "\n")
}

// unknownFlags returns the flag-looking tokens the real parser does not
// recognise in tokens: argparse's parse_known_args returns unrecognised options
// rather than erroring on them. A command that fails for another reason (a
// missing positional, an unknown subcommand, -h) is not a flag problem.
func unknownFlags(root *Command, tokens []string) []string {
	st := &state{args: &Args{values: map[string]any{}}, width: usageWidth()}
	extras, err := st.parseKnown(root, "slicer", tokens)
	if err != nil || st.args.exit != 0 {
		return nil
	}
	var out []string
	for _, tok := range extras {
		if strings.HasPrefix(tok, "-") && tok != "-" {
			out = append(out, tok)
		}
	}
	return out
}
