package ai

import (
	"errors"
	"strconv"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
)

// finishStep is the closing note and finish step as the contract words them,
// for the order's step 3 (Python _relay_finish_step).
func finishStep(finish string) string {
	if finish == "handoff" {
		return "`slicer note ID --text \"Describe the verified outcome\" --render`\n" +
			"  and then the finish step, `slicer handoff ID --render --check`."
	}
	return "the finish step,\n" +
		"  `slicer done ID --note \"Describe the verified outcome\" --render --check`."
}

// stepsText renders numbered steps with their wraps kept (Python
// _relay_steps_text).
func stepsText(items []step) string {
	lines := make([]string, len(items))
	for i, s := range items {
		lines[i] = strconv.Itoa(s.N) + ". " + s.Text
	}
	return strings.Join(lines, "\n")
}

// withFinish fills the {finish_step} slot of a step's text.
func withFinish(text, finish string) string {
	return strings.ReplaceAll(text, "{finish_step}", finishStep(finish))
}

// sharedSections are the gate, briefs, stop rules and conformance, identical
// in both relay contracts (Python relay_shared_sections).
func sharedSections(requiredNoteKind string) string {
	stop := pairs("RELAY_STOP")
	var all []string
	for _, s := range stop[:len(stop)-1] {
		all = append(all, s[1])
	}
	out := text("RELAY_GATE") + text("RELAY_BRIEF") + text("TRACKING_RULE") + "\n\n" +
		fill("Reviewers get the direction sources: `slicer goals --json --lean` and the queue, "+
			"`slicer list --json --lean`.", 88) + "\n\n" +
		"## Stop\n\n" +
		fill("Stop when "+strings.Join(all, ", ")+", or "+stop[len(stop)-1][1]+".", 88) +
		"\n\n" +
		text("RELAY_FALLBACK") + "\n\n"
	if requiredNoteKind != "" {
		out += fill(HandoffPolicyText(requiredNoteKind), 88) + "\n\n"
	}
	return out + text("RELAY_CONFORMANCE_SECTION")
}

// RelayOptions say what project the relay text is for.
type RelayOptions struct {
	// Roles is the project's role matrix as Markdown, nil when it has none.
	Roles *string
	// InProject is set for a project that was found. With no Roles it means
	// the project has no matrix yet. Both are unset for the generic text.
	InProject bool
}

// RelayText is the slice relay. The handoff finish closes with handoff and
// does not name done (Python relay_text).
func RelayText(finish, requiredNoteKind string, opts RelayOptions) string {
	matrix := ""
	switch {
	case opts.Roles != nil:
		matrix = text("ROLES_PROPOSE") + "## Roles matrix\n\n" + strings.TrimRight(*opts.Roles, "\n") + "\n\n"
	case opts.InProject:
		matrix = text("ROLES_MISSING")
	}
	closing := "Close the slice with\n" +
		"`slicer done ID --note \"Describe the verified outcome\" --render --check`.\n"
	if finish == "handoff" {
		closing = "Close the slice with `slicer handoff ID --render --check`.\n"
	}
	return "Contract: " + ContractLine() + "\n\n" +
		text("RELAY_HEAD") + matrix + text("RELAY_ORDER") + text("RELAY_LAND_SECTION") + text("RELAY_SLIVERS") +
		sharedSections(requiredNoteKind) +
		"## Close\n\n" +
		closing
}

type reportLine struct{ Key, Template string }

// reportLines are the run report's line templates with the contract marker and
// the outcomes filled in.
func reportLines() []reportLine {
	contract, outcomes := ContractLine(), strings.Join(strs("OUTCOMES"), "|")
	var out []reportLine
	for _, p := range pairs("RELAY_REPORT_LINES") {
		out = append(out, reportLine{p[0], strings.NewReplacer("{contract}", contract, "{outcomes}", outcomes).Replace(p[1])})
	}
	return out
}

// OrchestratorText is the orchestrator's contract, which `slicer ai
// relay-orchestrator` prints. It follows the project's finish step and report
// kind the way RelayText does and opens with the same marker line. session
// gives the variant for a session that orchestrates every slice itself
// (Python orchestrator_text).
func OrchestratorText(finish, requiredNoteKind string, session bool) string {
	step := finishStep(finish)
	// The handoff note is too long to follow "They are " on a line of 88 columns, so it wraps.
	lead := " "
	if finish == "handoff" {
		lead = "\n  "
	}
	tracking := "- Tracking order: the closing note and the finish step run only after\n" +
		"  `VERDICT: PASS`. They are" + lead + step + "\n" +
		"  Every implementer brief says so; before review the implementer runs neither.\n"
	slots, stepList := parts("ONE_SLICE_PARTS"), steps("ORCHESTRATOR_STEPS")
	if session {
		slots, stepList = parts("SESSION_PARTS"), steps("SESSION_STEPS")
	}
	var report []string
	for _, line := range reportLines() {
		report = append(report, line.Template)
	}
	var args []string
	for _, key := range []string{"opening", "worktree", "record", "answers", "questions", "waiting", "commit", "stop_return", "order_intro"} {
		args = append(args, "{"+key+"}", slots[key])
	}
	args = append(args,
		"{tracking}", tracking,
		"{order}", withFinish(stepsText(stepList), finish),
		"{max_lines}", strconv.Itoa(number("RELAY_REPORT_MAX_LINES")),
		"{report}", strings.Join(report, "\n"),
		"{question_rule}", wrapFill(text("QUESTION_VALUE_RULE"), 88),
		"{tool_feedback_rule}", fill("Each tool feedback entry is one line and counts toward the line limit. Number the "+
			"entries from 1, start each with the role it came from, and carry at most "+
			strconv.Itoa(number("RELAY_TOOL_FEEDBACK_MAX"))+" in all: drop the rest. Use no `|` in any value but "+
			"`evidence`. `evidence` is the last field and takes the rest of the line. With no "+
			"entry, the line is `tool feedback: none`.", 88),
		"{shared_sections}", sharedSections(requiredNoteKind),
	)
	return "Contract: " + ContractLine() + "\n\n" + strings.NewReplacer(args...).Replace(text("ORCHESTRATOR_RULES"))
}

// flat joins the words of text with single spaces, as the contract's JSON
// carries its wrapped prose.
func flat(text string) string { return strings.Join(pytext.Fields(text), " ") }

func jsonStrings(items []string) jsonio.Array {
	out := jsonio.Array{}
	for _, s := range items {
		out = append(out, jsonio.String(s))
	}
	return out
}

// RelayContract is the same contract data as the prose, with single-line JSON
// text, in Python's key order (relay_contract). session is the session
// variant of the orchestrator's contract, so it needs orchestrator; its
// session key comes last.
func RelayContract(finish string, orchestrator, session bool) (jsonio.Object, error) {
	if session && !orchestrator {
		return nil, errors.New("session is the orchestrator's variant: pass orchestrator with it")
	}
	var payload jsonio.Object
	add := func(key string, v jsonio.Value) { payload = append(payload, jsonio.Member{Key: key, Value: v}) }
	keyed := func(items [][2]string, keyName string) jsonio.Array {
		out := jsonio.Array{}
		for _, p := range items {
			out = append(out, jsonio.Object{
				{Key: keyName, Value: jsonio.String(p[0])},
				{Key: "text", Value: jsonio.String(flat(p[1]))},
			})
		}
		return out
	}
	numbered := func(items []step) jsonio.Array {
		out := jsonio.Array{}
		for _, s := range items {
			out = append(out, jsonio.Object{
				{Key: "step", Value: jsonio.Int(s.N)},
				{Key: "text", Value: jsonio.String(flat(withFinish(s.Text, finish)))},
			})
		}
		return out
	}
	if !orchestrator {
		setup := jsonio.Array{}
		for _, p := range pairs("RELAY_SETUP") {
			entry := jsonio.Object{
				{Key: "key", Value: jsonio.String(p[0])},
				{Key: "text", Value: jsonio.String(flat(p[1]))},
			}
			if p[0] == "end_point" {
				entry = append(entry, jsonio.Member{Key: "options", Value: jsonStrings(strs("RELAY_END_OPTIONS"))})
			}
			setup = append(setup, entry)
		}
		add("setup", setup)
	}
	order := steps("RELAY_STEPS")
	if session {
		order = steps("SESSION_STEPS")
	} else if orchestrator {
		order = steps("ORCHESTRATOR_STEPS")
	}
	add("order", numbered(order))
	if !orchestrator {
		land := jsonio.Array{}
		for _, s := range steps("RELAY_LAND") {
			land = append(land, jsonio.Object{
				{Key: "step", Value: jsonio.Int(s.N)},
				{Key: "text", Value: jsonio.String(flat(s.Text))},
			})
		}
		add("land", land)
	}
	lines := jsonio.Array{}
	for _, line := range reportLines() {
		lines = append(lines, jsonio.Object{
			{Key: "key", Value: jsonio.String(line.Key)},
			{Key: "template", Value: jsonio.String(line.Template)},
		})
	}
	add("report", jsonio.Object{
		{Key: "max_lines", Value: jsonio.Int(number("RELAY_REPORT_MAX_LINES"))},
		{Key: "lines", Value: lines},
	})
	add("outcomes", jsonStrings(strs("OUTCOMES")))
	stop := jsonio.Array{}
	for _, p := range pairs("RELAY_STOP") {
		stop = append(stop, jsonio.Object{
			{Key: "key", Value: jsonio.String(p[0])},
			{Key: "text", Value: jsonio.String(p[1])},
		})
	}
	add("stop", stop)
	changes := jsonio.Array{}
	for _, s := range steps("RELAY_CHANGES") {
		changes = append(changes, jsonio.Object{
			{Key: "version", Value: jsonio.Int(s.N)},
			{Key: "text", Value: jsonio.String(s.Text)},
		})
	}
	add("changes", changes)
	// New keys go after `changes`, so every earlier key keeps its position.
	if !orchestrator {
		roles := jsonio.Array{}
		for _, r := range relayRoles() {
			var ledger jsonio.Value = jsonio.Null{}
			if r.Ledger != nil {
				ledger = jsonio.String(*r.Ledger)
			}
			roles = append(roles, jsonio.Object{
				{Key: "role", Value: jsonio.String(r.Key)},
				{Key: "text", Value: jsonio.String(flat(r.Text))},
				{Key: "ledger_role", Value: ledger},
			})
		}
		add("roles", roles)
	}
	add("gate", jsonio.Object{
		{Key: "criteria", Value: jsonStrings(strs("RELAY_GATE_CRITERIA"))},
		{Key: "verdicts", Value: jsonStrings(strs("RELAY_GATE_VERDICTS"))},
	})
	add("finding_kinds", keyed(pairs("RELAY_FINDING_KINDS"), "kind"))
	add("conformance", keyed(pairs("RELAY_CONFORMANCE"), "key"))
	add("tool_feedback", jsonio.Object{
		{Key: "max_entries", Value: jsonio.Int(number("RELAY_TOOL_FEEDBACK_MAX"))},
		{Key: "kinds", Value: jsonStrings(strs("RELAY_TOOL_FEEDBACK_KINDS"))},
		{Key: "fields", Value: jsonStrings(strs("RELAY_TOOL_FEEDBACK_FIELDS"))},
	})
	if session {
		add("session", jsonio.Bool(true))
	}
	return payload, nil
}
