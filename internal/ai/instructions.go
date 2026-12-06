package ai

import (
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/pytext"
)

// LoopText is the implement loop. The handoff finish replaces step 4 and drops
// the done command (Python loop_text).
func LoopText(finish string) string {
	loop := text("LOOP")
	if finish == "handoff" {
		return loop[:strings.LastIndex(loop, "4. ")] + text("HANDOFF_STEP")
	}
	return loop
}

// HandoffPolicyText names the report kind a project requires before handoff,
// or is empty for no kind (Python handoff_policy_text).
func HandoffPolicyText(kind string) string {
	if kind == "" {
		return ""
	}
	return "This project sets handoff_requires_note_kind to " + pytext.Repr(kind) + ". Before handoff, run " +
		"`slicer note ID --kind " + pytext.ShlexQuote(kind) + " --text \"Describe the verified outcome\" --render`. " +
		"The note must be nonempty and belong to the current implementation attempt. " +
		"Release and resume keep its association; reject then restart needs a new report. " +
		"Changing attempts manually changes which reports belong to the current attempt.\n\n"
}

// RestText is what the full guide says beyond the agent skill (Python
// rest_text).
func RestText() string {
	body := text("REST_LEAD") + "\n\n" + text("INTRO") + text("PLAN") + text("IMPLEMENT_HEADING") +
		text("IMPLEMENT_MORE") + text("HANDOFF_SECTION") + text("BETWEEN_SLICES") + text("STATE") + text("FEEDBACK")
	return strings.TrimRight(body, "\n") + "\n"
}

// InstructionsText is the agent quick start. The handoff finish uses that loop
// and the handoff closer; a required note kind adds its policy before the
// implement section (Python instructions_text).
func InstructionsText(finish, requiredNoteKind string) string {
	out := text("INSTRUCTIONS")
	if finish == "handoff" {
		out = strings.Replace(out, text("LOOP"), LoopText("handoff"), 1)
		out = strings.Replace(out, text("DONE_CLOSER"), text("HANDOFF_CLOSER"), 1)
		out = strings.Replace(out, text("HANDOFF_APPLIES"), text("HANDOFF_APPLIES")+" "+text("HANDOFF_REVIEW_SENTENCE"), 1)
	}
	if requiredNoteKind != "" {
		out = strings.Replace(out, text("IMPLEMENT_HEADING"), HandoffPolicyText(requiredNoteKind)+text("IMPLEMENT_HEADING"), 1)
	}
	return out
}

// SkillText is the SKILL.md that Claude Code, Codex and Grok load. finish and
// requiredNoteKind are the project's, or "done" and "" for the generic text
// (Python skill_text).
func SkillText(finish, requiredNoteKind string) string {
	closer := text("DONE_CLOSER")
	if finish == "handoff" {
		closer = text("HANDOFF_CLOSER")
	}
	return "---\n" +
		"name: slicer\n" +
		"description: " + text("SKILL_DESCRIPTION") + "\n" +
		"---\n" +
		"\n" +
		text("TRACKING_RULE") + "\n" +
		"\n" +
		text("SKILL_JOBS") + "\n" +
		LoopText(finish) + "\n" +
		HandoffPolicyText(requiredNoteKind) +
		text("SPEC_GAP") + "\n" +
		text("EXITS") + "\n" +
		text("TRACKING") + "\n" +
		closer + "\n" +
		"When the owner asks for a slice relay, run `slicer ai relay` and confirm its " +
		"Setup with the owner before creating the worktree. Read the role matrix with " +
		"`slicer relay-roles show` and change it with the other `relay-roles` commands, " +
		"never from `.slicer/relay-roles.json`.\n" +
		"For planning, filing, claims, and review, run `slicer ai instructions --rest`; " +
		"it leaves out what this skill already says.\n"
}
