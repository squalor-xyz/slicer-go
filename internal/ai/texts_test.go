package ai

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/prose"
	"github.com/squalor-xyz/slicer-go/parity"
)

// The golden files under testdata/python/ are what the Python slicer's ai.py
// prints for fixed arguments. generate.py writes them, next to the constants it
// dumps into prompts/; TestPrompts_RegenerateMatchesCommitted fails when
// either directory differs from a fresh run of the script, apart from the
// divergences prompts/README.md records.
func golden(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "python", name))
	if err != nil {
		t.Fatalf("Python golden %s: %v; run generate.py (see TestPrompts_RegenerateMatchesCommitted)", name, err)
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

// TestPrompts_RegenerateMatchesCommitted runs generate.py as `python3 -I -B`
// into a temporary directory and compares what it writes with the committed
// prompts/ and testdata/python/ files. It skips without the Python checkout
// (SLICER_PY_SRC) or python3.
func TestPrompts_RegenerateMatchesCommitted(t *testing.T) {
	root, err := parity.ModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	impl := parity.RequirePython(t, root)
	src := strings.TrimPrefix(impl.Env[0], "PYTHONPATH=")
	script, err := filepath.Abs("generate.py")
	if err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	cmd := exec.Command(impl.Argv[0], "-I", "-B", script, "--py-src", src, "--out", out)
	cmd.Dir = out
	cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1")
	if combined, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate.py: %v\n%s", err, combined)
	}
	// The files besides README.md diverge from Python by owner decision (S89).
	compareTree(t, filepath.Join(out, "prompts"), "prompts",
		map[string]bool{"README.md": true, "INSTRUCTIONS.txt": true, "PLAN.txt": true})
	compareTree(t, filepath.Join(out, "golden"), filepath.Join("testdata", "python"), map[string]bool{
		"instructions.txt": true, "instructions-kind.txt": true, "instructions-handoff.txt": true,
		"instructions-handoff-kind.txt": true, "rest.txt": true,
	})
}

// compareTree fails t for each file under generated that is missing from, or
// differs in, committed, and for each committed file generated lacks.
func compareTree(t *testing.T, generated, committed string, ignore map[string]bool) {
	t.Helper()
	names := func(dir string) []string {
		var out []string
		entries, err := os.ReadDir(dir)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		for _, e := range entries {
			if !e.IsDir() && !ignore[e.Name()] {
				out = append(out, e.Name())
			}
		}
		return out
	}
	gen, com := names(generated), names(committed)
	for _, name := range gen {
		want, err := os.ReadFile(filepath.Join(generated, name))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(committed, name))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			t.Errorf("%s/%s is not committed; run generate.py", committed, name)
		case err != nil:
			t.Fatal(err)
		default:
			sameText(t, committed+"/"+name, string(got), string(want))
		}
	}
	for _, name := range com {
		if !slices.Contains(gen, name) {
			t.Errorf("%s/%s is committed but generate.py no longer writes it", committed, name)
		}
	}
}
