package ai

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/prose"
)

// The golden files under testdata/python/ are what the Python slicer's ai.py
// printed for fixed arguments when they were captured. They, like the files
// under prompts/, are committed and edited by hand.
func golden(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "python", name))
	if err != nil {
		t.Fatalf("Python golden %s: %v; the file is committed under testdata/python/", name, err)
	}
	return string(data)
}

// sameText fails t with the first line where got and want differ.
func sameText(t *testing.T, name, got, want string) {
	t.Helper()
	if got == want {
		return
	}
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := 0; i < max(len(g), len(w)); i++ {
		var gl, wl string
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if gl != wl || i >= len(g) || i >= len(w) {
			t.Errorf("%s differs from Python at line %d (got %d lines, want %d):\n got: %q\nwant: %q", name, i+1, len(g), len(w), gl, wl)
			return
		}
	}
}

// TestAiInstructions_MatchesPython: `ai instructions`, `ai instructions
// --rest`, the handoff finish and a required note kind each print the golden
// text byte for byte: Python's, plus the S89 sentence.
func TestAiInstructions_MatchesPython(t *testing.T) {
	for _, c := range []struct{ file, got string }{
		{"instructions.txt", InstructionsText("done", "")},
		{"rest.txt", RestText()},
		{"instructions-handoff.txt", InstructionsText("handoff", "")},
		{"instructions-kind.txt", InstructionsText("done", "review")},
		{"instructions-handoff-kind.txt", InstructionsText("handoff", "review")},
	} {
		t.Run(c.file, func(t *testing.T) { sameText(t, c.file, c.got, golden(t, c.file)) })
	}
}

// TestAiTexts_MatchPython: the loop, the handoff policy, the skill, the relay
// and the orchestrator contract, in each variant, match Python byte for byte.
func TestAiTexts_MatchPython(t *testing.T) {
	roles := golden(t, "roles-sample.md")
	for _, c := range []struct{ file, got string }{
		{"loop.txt", LoopText("done")},
		{"loop-handoff.txt", LoopText("handoff")},
		{"handoff-policy.txt", HandoffPolicyText("review")},
		{"skill.txt", SkillText("done", "")},
		{"skill-handoff.txt", SkillText("handoff", "")},
		{"skill-kind.txt", SkillText("done", "review")},
		{"relay.txt", RelayText("done", "", RelayOptions{})},
		{"relay-handoff.txt", RelayText("handoff", "", RelayOptions{})},
		{"relay-kind.txt", RelayText("done", "review", RelayOptions{})},
		{"relay-roles.txt", RelayText("done", "", RelayOptions{Roles: &roles, InProject: true})},
		{"relay-project.txt", RelayText("done", "", RelayOptions{InProject: true})},
		{"orchestrator.txt", OrchestratorText("done", "", false)},
		{"orchestrator-handoff.txt", OrchestratorText("handoff", "", false)},
		{"orchestrator-kind.txt", OrchestratorText("done", "review", false)},
		{"orchestrator-session.txt", OrchestratorText("done", "", true)},
		{"orchestrator-session-handoff.txt", OrchestratorText("handoff", "", true)},
	} {
		t.Run(c.file, func(t *testing.T) { sameText(t, c.file, c.got, golden(t, c.file)) })
	}
}

// TestAiContract_MatchesPython: the relay contract data that `--json` carries
// encodes as Python's does, key order included.
func TestAiContract_MatchesPython(t *testing.T) {
	for _, c := range []struct {
		file                  string
		finish                string
		orchestrator, session bool
	}{
		{"contract.json", "done", false, false},
		{"contract-handoff.json", "handoff", false, false},
		{"contract-orchestrator.json", "done", true, false},
		{"contract-session.json", "handoff", true, true},
	} {
		t.Run(c.file, func(t *testing.T) {
			payload, err := RelayContract(c.finish, c.orchestrator, c.session)
			if err != nil {
				t.Fatal(err)
			}
			got, err := jsonio.Encode(payload)
			if err != nil {
				t.Fatal(err)
			}
			sameText(t, c.file, string(got), golden(t, c.file))
		})
	}
}

func TestRelayContract_SessionNeedsOrchestrator(t *testing.T) {
	if _, err := RelayContract("done", false, true); err == nil {
		t.Error("RelayContract(session without orchestrator) succeeded; Python raises ValueError")
	}
}

// TestHooksSettings_MatchesPython: the printed hooks snippet is Python's, with
// its key order.
func TestHooksSettings_MatchesPython(t *testing.T) {
	got, err := jsonio.Encode(HooksSettings())
	if err != nil {
		t.Fatal(err)
	}
	sameText(t, "hooks.json", string(got), golden(t, "hooks.json"))
}

// TestPromptTexts_MatchProse: the two built-in prompts internal/prose embeds
// are the constants Python's ai.py holds.
func TestPromptTexts_MatchProse(t *testing.T) {
	sameText(t, "getting-started", prose.Prompt("getting-started"), text("GETTING_STARTED"))
	sameText(t, "build-roadmap", prose.Prompt("build-roadmap"), text("BUILD_ROADMAP"))
}

// TestContractVersion_MatchesProse: the relay contract version the pin check
// compares is the one the relay text carries, and the pin message is Python's.
func TestContractVersion_MatchesProse(t *testing.T) {
	if got := ContractVersion(); got != prose.RelayContract {
		t.Errorf("ai.py RELAY_CONTRACT = %d; internal/prose.RelayContract = %d", got, prose.RelayContract)
	}
	if got, want := ContractLine(), "relay v"+strconv.Itoa(prose.RelayContract); got != want {
		t.Errorf("ContractLine() = %q; want %q", got, want)
	}
	pinned := 12
	sameText(t, "pin-mismatch.txt", prose.PinMismatch(&pinned), golden(t, "pin-mismatch.txt"))
}
