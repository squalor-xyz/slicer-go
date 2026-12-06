package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/ai"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/prose"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// aiGolden is a file Python's ai.py produced (internal/ai/testdata/python).
func aiGolden(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "ai", "testdata", "python", name))
	if err != nil {
		t.Fatalf("Python golden %s: %v", name, err)
	}
	return string(data)
}

// printed is what a command prints for text: it ends with one newline.
func printed(text string) string { return strings.TrimRight(text, "\n") + "\n" }

// aiProject is a project with the given config.json body.
func aiProject(t *testing.T, config string) string {
	t.Helper()
	root := rolesProject(t)
	if config != "" {
		writeFile(t, filepath.Join(root, store.DirName, store.ConfigName), config)
	}
	for _, name := range render.TemplateNames {
		writeFile(t, filepath.Join(root, store.DirName, store.TemplatesDirName, name), render.Default(name))
	}
	return root
}

const handoffConfig = `{"implement_finish": "handoff"}` + "\n"
const handoffKindConfig = `{"implement_finish": "handoff", "handoff_requires_note_kind": "review"}` + "\n"

// reasonJSON is the JSON text of the guard's reason.
func reasonJSON(t *testing.T) string {
	t.Helper()
	b, err := json.Marshal(ai.GuardReason())
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestGuard_TrackingFileRead_Denied: a Read of .slicer/index.json in a
// project is denied with the PreToolUse deny JSON carrying GUARD_REASON, and
// the command exits 0.
func TestGuard_TrackingFileRead_Denied(t *testing.T) {
	dir := realTemp(t)
	writeFile(t, filepath.Join(dir, store.DirName, store.ConfigName), "{}\n")
	cwd, err := json.Marshal(dir)
	if err != nil {
		t.Fatal(err)
	}
	payload := `{"tool_name":"Read","tool_input":{"file_path":".slicer/index.json"},"cwd":` + string(cwd) + `}`
	code, out, errOut := runStdin(t, payload, "ai", "guard")
	want := "{\n  \"hookSpecificOutput\": {\n    \"hookEventName\": \"PreToolUse\",\n" +
		"    \"permissionDecision\": \"deny\",\n    \"permissionDecisionReason\": " + reasonJSON(t) + "\n  }\n}\n"
	if code != 0 || out != want || errOut != "" {
		t.Errorf("guard = %d, %q, %q; want 0, %q, \"\"", code, out, errOut, want)
	}
}

// Anything the guard cannot judge is allowed, silently, with exit 0.
func TestGuard_Allows(t *testing.T) {
	dir := realTemp(t)
	writeFile(t, filepath.Join(dir, store.DirName, store.ConfigName), "{}\n")
	cwd, _ := json.Marshal(dir)
	for name, stdin := range map[string]string{
		"empty": "", "bad json": "{", "null": "null", "list": "[]", "number": "42", "object": "{}",
		"null input":  `{"tool_name":"Read","tool_input":null}`,
		"number path": `{"tool_name":"Read","tool_input":{"file_path":42}}`,
		"other tool":  `{"tool_name":"Bash","tool_input":{"file_path":".slicer/index.json"},"cwd":` + string(cwd) + `}`,
		"source file": `{"tool_name":"Read","tool_input":{"file_path":"src/a.json"},"cwd":` + string(cwd) + `}`,
		"cwd number":  `{"tool_name":"Read","tool_input":{"file_path":".slicer/index.json"},"cwd":5}`,
	} {
		if code, out, errOut := runStdin(t, stdin, "ai", "guard"); code != 0 || out != "" || errOut != "" {
			t.Errorf("%s: guard = %d, %q, %q; want 0, empty, empty", name, code, out, errOut)
		}
	}
}

// With no cwd the guard starts from CLAUDE_PROJECT_DIR, then --root.
func TestGuard_MissingCwd_UsesProjectDirThenRoot(t *testing.T) {
	root := rolesProject(t)
	src := filepath.Join(root, "src")
	if err := os.MkdirAll(src, 0o777); err != nil {
		t.Fatal(err)
	}
	payload := `{"tool_name":"Read","tool_input":{"file_path":"../.slicer/index.json"}}`
	t.Setenv("CLAUDE_PROJECT_DIR", src)
	if code, out, _ := runStdin(t, payload, "ai", "guard"); code != 0 || !strings.Contains(out, `"permissionDecision": "deny"`) {
		t.Errorf("guard with CLAUDE_PROJECT_DIR = %d, %q; want a deny", code, out)
	}
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	if code, out, _ := runStdin(t, payload, "ai", "guard", "--root", src); code != 0 || !strings.Contains(out, `"permissionDecision": "deny"`) {
		t.Errorf("guard with --root = %d, %q; want a deny", code, out)
	}
}

// TestAiInstructions_PrintsPythonText: `ai instructions`, bare `ai`, --rest,
// and a handoff project with and without a required note kind print Python's
// text.
func TestAiInstructions_PrintsPythonText(t *testing.T) {
	root := aiProject(t, "")
	for _, args := range [][]string{{"ai", "instructions", "--root", root}, {"ai", "--root", root}} {
		if out := mustRun(t, args...); out != printed(aiGolden(t, "instructions.txt")) {
			t.Errorf("%v differs from Python's instructions text", args)
		}
	}
	if out := mustRun(t, "ai", "instructions", "--rest", "--root", root); out != printed(aiGolden(t, "rest.txt")) {
		t.Error("--rest differs from Python's rest text")
	}
	handoff := aiProject(t, handoffConfig)
	if out := mustRun(t, "ai", "instructions", "--root", handoff); out != printed(aiGolden(t, "instructions-handoff.txt")) {
		t.Error("a handoff project differs from Python's handoff text")
	}
	kind := aiProject(t, handoffKindConfig)
	if out := mustRun(t, "ai", "instructions", "--root", kind); out != printed(aiGolden(t, "instructions-handoff-kind.txt")) {
		t.Error("a project with a required note kind differs from Python's text")
	}
	// --rest never reads the project: a handoff project prints the same.
	if out := mustRun(t, "ai", "instructions", "--rest", "--root", handoff); out != printed(aiGolden(t, "rest.txt")) {
		t.Error("--rest changed with the project")
	}
}

func TestAiInstructions_JSON(t *testing.T) {
	root := aiProject(t, "")
	want, err := jsonio.Encode(jsonio.Object{{Key: "instructions", Value: jsonio.String(aiGolden(t, "instructions.txt"))}})
	if err != nil {
		t.Fatal(err)
	}
	if out := mustRun(t, "ai", "instructions", "--json", "--root", root); out != string(want) {
		t.Errorf("--json = %q; want %q", out, want)
	}
}

// Outside a project, or with a config that does not load, the generic guide is
// printed and stderr says why.
func TestAiInstructions_NoProject_WarnsAndPrintsGeneric(t *testing.T) {
	dir := realTemp(t)
	code, out, errOut := run(t, "ai", "instructions", "--root", dir)
	if code != 0 || out != printed(aiGolden(t, "instructions.txt")) {
		t.Errorf("ai instructions outside a project = %d, %q", code, out)
	}
	if !strings.HasPrefix(errOut, "no .slicer/ found in ") || !strings.HasSuffix(errOut, "; printing the generic guide\n") {
		t.Errorf("stderr = %q; want the discovery error then \"; printing the generic guide\"", errOut)
	}
	bad := aiProject(t, `{"implement_finish": "nope"}`+"\n")
	code, out, errOut = run(t, "ai", "instructions", "--root", bad)
	if code != 0 || out != printed(aiGolden(t, "instructions.txt")) || !strings.HasSuffix(errOut, "; printing the generic guide\n") {
		t.Errorf("ai instructions with a bad config = %d, %q, %q", code, out, errOut)
	}
}

// build-roadmap and getting-started print the built-in prompt byte for byte,
// or the project's override.
func TestAiPrompt_Commands(t *testing.T) {
	root := aiProject(t, "")
	for _, name := range prose.PromptNames {
		if out := mustRun(t, "ai", name, "--root", root); out != prose.Prompt(name) {
			t.Errorf("ai %s = %q; want the built-in prompt", name, out)
		}
		want, err := jsonio.Encode(jsonio.Object{
			{Key: "name", Value: jsonio.String(name)},
			{Key: "prompt", Value: jsonio.String(prose.Prompt(name))},
			{Key: "customized", Value: jsonio.Bool(false)},
		})
		if err != nil {
			t.Fatal(err)
		}
		if out := mustRun(t, "ai", name, "--json", "--root", root); out != string(want) {
			t.Errorf("ai %s --json = %q; want %q", name, out, want)
		}
	}
	if code, _, errOut := runStdin(t, "mine\n", "ai", "set", "getting-started", "--stdin", "--root", root); code != 0 {
		t.Fatalf("ai set = %d, %q", code, errOut)
	}
	if out := mustRun(t, "ai", "getting-started", "--root", root); out != "mine\n" {
		t.Errorf("ai getting-started with an override = %q", out)
	}
	if out := mustRun(t, "ai", "getting-started", "--json", "--root", root); !strings.Contains(out, `"customized": true`) {
		t.Errorf("ai getting-started --json with an override = %q; want customized true", out)
	}
}

func TestAiHooks_PrintsTheSnippetAndWritesNothing(t *testing.T) {
	root := aiProject(t, "")
	before := tree(t, root)
	if out := mustRun(t, "ai", "hooks", "--root", root); out != aiGolden(t, "hooks.json") {
		t.Errorf("ai hooks = %q; want Python's snippet", out)
	}
	out := mustRun(t, "ai", "hooks", "--json", "--root", root)
	if !strings.HasPrefix(out, "{\n  \"settings\": {\n    \"hooks\": {") || strings.Contains(out, "written") {
		t.Errorf("ai hooks --json = %q; want only settings", out)
	}
	if got := tree(t, root); len(got) != len(before) {
		t.Errorf("ai hooks wrote files: %v", keys(got))
	}
	if code, out, _ := run(t, "ai", "hooks", "--force", "--json", "--root", root); code != 2 || errorCode(t, out) != "usage" {
		t.Errorf("ai hooks --force = %d, %q; want usage", code, out)
	}
}

func TestAiHooks_Install(t *testing.T) {
	root := aiProject(t, "")
	target := filepath.Join(root, ".claude", "settings.json")
	if code, out, errOut := run(t, "ai", "hooks", "--install", "--root", root); code != 0 || out != "wrote "+target+"\n" || errOut != "" {
		t.Fatalf("install = %d, %q, %q", code, out, errOut)
	}
	if got := readFile(t, target); got != aiGolden(t, "hooks.json") {
		t.Errorf("settings.json = %q; want Python's snippet", got)
	}
	if out := mustRun(t, "ai", "hooks", "--install", "--root", root); out != "already installed at "+target+"\n" {
		t.Errorf("second install = %q", out)
	}
	out := mustRun(t, "ai", "hooks", "--install", "--json", "--root", root)
	if !strings.Contains(out, "\"written\": []") || strings.Index(out, "\"settings\"") > strings.Index(out, "\"written\"") {
		t.Errorf("install --json = %q; want settings then an empty written", out)
	}
}

func TestAiHooks_Install_KeepsOtherSettings(t *testing.T) {
	root := aiProject(t, "")
	target := filepath.Join(root, ".claude", "settings.json")
	writeFile(t, target, `{"env": {"LOCAL": "yes"}, "hooks": {"PreToolUse": [{"matcher": "Read", "hooks": [{"type": "command", "command": "my-check"}]}]}}`)
	mustRun(t, "ai", "hooks", "--install", "--root", root)
	got := readFile(t, target)
	for _, want := range []string{`"LOCAL": "yes"`, `"my-check"`, `"slicer ai guard"`, `"SessionStart"`} {
		if !strings.Contains(got, want) {
			t.Errorf("settings.json lacks %s:\n%s", want, got)
		}
	}
	if strings.Index(got, `"env"`) > strings.Index(got, `"hooks"`) {
		t.Errorf("settings.json reordered its keys:\n%s", got)
	}
}

func TestAiHooks_Install_ConflictNeedsForce(t *testing.T) {
	root := aiProject(t, "")
	target := filepath.Join(root, ".claude", "settings.json")
	old := `{"hooks": {"PreToolUse": [{"matcher": "Read|Grep|Edit|Write", "hooks": [{"type": "command", "command": "slicer ai guard", "timeout": 99}]}]}}`
	writeFile(t, target, old)
	code, out, errOut := run(t, "ai", "hooks", "--install", "--json", "--root", root)
	if code != 2 || errorCode(t, out) != "state" || readFile(t, target) != old {
		t.Fatalf("install over a conflict = %d, %q; settings %q", code, out, readFile(t, target))
	}
	for _, want := range []string{target, "PreToolUse", "--force", "Nothing was written."} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr %q lacks %q", errOut, want)
		}
	}
	mustRun(t, "ai", "hooks", "--install", "--force", "--root", root)
	if got := readFile(t, target); !strings.Contains(got, `"timeout": 10`) || strings.Contains(got, `"timeout": 99`) {
		t.Errorf("--force left the old handler:\n%s", got)
	}
}

func TestAiHooks_Install_Refusals(t *testing.T) {
	for name, c := range map[string]struct{ settings, stderr string }{
		"bad json":       {"{bad", "nothing was written"},
		"list":           {"[]", "settings and hooks must be JSON objects; nothing was written"},
		"hooks list":     {`{"hooks": []}`, "settings and hooks must be JSON objects; nothing was written"},
		"event not list": {`{"hooks": {"PreToolUse": {}}}`, "hooks.PreToolUse must be a list; nothing was written"},
	} {
		root := aiProject(t, "")
		target := filepath.Join(root, ".claude", "settings.json")
		writeFile(t, target, c.settings)
		code, out, errOut := run(t, "ai", "hooks", "--install", "--force", "--json", "--root", root)
		if code != 2 || errorCode(t, out) != "state" || !strings.Contains(errOut, target) || !strings.Contains(errOut, c.stderr) {
			t.Errorf("%s: install = %d, %q, %q", name, code, out, errOut)
		}
		if readFile(t, target) != c.settings {
			t.Errorf("%s: the settings file changed", name)
		}
	}
	root := aiProject(t, "")
	if err := os.MkdirAll(filepath.Join(root, ".claude", "settings.json"), 0o777); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := run(t, "ai", "hooks", "--install", "--json", "--root", root); code != 2 ||
		errorCode(t, out) != "state" || !strings.Contains(errOut, "not a regular file; nothing was written") {
		t.Errorf("a directory at the settings path: install = %d, %q, %q", code, out, errOut)
	}
	outside := realTemp(t)
	if code, out, _ := run(t, "ai", "hooks", "--install", "--json", "--root", outside); code != 2 || errorCode(t, out) != "state" {
		t.Errorf("install outside a project = %d, %q; want state", code, out)
	}
	if _, err := os.Stat(filepath.Join(outside, ".claude")); err == nil {
		t.Error("install outside a project made .claude")
	}
}

func TestAiHooks_Install_RefusesASymlink(t *testing.T) {
	root := aiProject(t, "")
	real := filepath.Join(realTemp(t), "real.json")
	writeFile(t, real, `{"keep": true}`+"\n")
	if err := os.MkdirAll(filepath.Join(root, ".claude"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(root, ".claude", "settings.json")); err != nil {
		t.Skipf("no symlinks: %v", err)
	}
	for _, flags := range [][]string{{}, {"--force"}} {
		args := append([]string{"ai", "hooks", "--install", "--json", "--root", root}, flags...)
		if code, out, errOut := run(t, args...); code != 2 || errorCode(t, out) != "state" || !strings.Contains(errOut, "refusing a symlink settings path") {
			t.Errorf("%v = %d, %q, %q", flags, code, out, errOut)
		}
		if readFile(t, real) != `{"keep": true}`+"\n" {
			t.Errorf("%v wrote through the symlink", flags)
		}
	}
}

func TestAiSkill_PrintsPythonText(t *testing.T) {
	for name, c := range map[string]struct{ config, golden string }{
		"done": {"", "skill.txt"}, "handoff": {handoffConfig, "skill-handoff.txt"},
		"kind": {`{"handoff_requires_note_kind": "review"}` + "\n", "skill-kind.txt"},
	} {
		root := aiProject(t, c.config)
		if out := mustRun(t, "ai", "skill", "--root", root); out != printed(aiGolden(t, c.golden)) {
			t.Errorf("%s: ai skill differs from Python's %s", name, c.golden)
		}
	}
	root := aiProject(t, "")
	if code, out, _ := run(t, "ai", "skill", "--force", "--json", "--root", root); code != 2 || errorCode(t, out) != "usage" {
		t.Errorf("--force alone = %d, %q; want usage", code, out)
	}
}

func TestAiSkill_Install(t *testing.T) {
	root := aiProject(t, handoffConfig)
	paths := []string{".claude/skills/slicer/SKILL.md", ".agents/skills/slicer/SKILL.md", ".grok/skills/slicer/SKILL.md"}
	var want string
	for _, p := range paths {
		want += "wrote " + filepath.Join(root, filepath.FromSlash(p)) + "\n"
	}
	if code, out, errOut := run(t, "ai", "skill", "--install", "--root", root); code != 0 || out != want || errOut != "" {
		t.Fatalf("install = %d, %q, %q; want %q", code, out, errOut, want)
	}
	for _, p := range paths {
		if got := readFile(t, filepath.Join(root, filepath.FromSlash(p))); got != aiGolden(t, "skill-handoff.txt") {
			t.Errorf("%s differs from Python's handoff skill", p)
		}
	}
	if code, _, errOut := run(t, "ai", "skill", "--install", "--root", root); code != 0 {
		t.Errorf("the same text again = %d, %q; want 0", code, errOut)
	}
	first := filepath.Join(root, filepath.FromSlash(paths[0]))
	writeFile(t, first, "mine\n")
	code, out, errOut := run(t, "ai", "skill", "--install", "--json", "--root", root)
	if code != 2 || errorCode(t, out) != "state" || !strings.Contains(errOut, "different text already exists at "+first) ||
		!strings.Contains(errOut, "Nothing was written.") {
		t.Errorf("install over different text = %d, %q, %q", code, out, errOut)
	}
	if readFile(t, first) != "mine\n" || readFile(t, filepath.Join(root, filepath.FromSlash(paths[1]))) != aiGolden(t, "skill-handoff.txt") {
		t.Error("a refused install changed a file")
	}
	mustRun(t, "ai", "skill", "--install", "--force", "--root", root)
	if readFile(t, first) != aiGolden(t, "skill-handoff.txt") {
		t.Error("--force did not replace the file")
	}
}

func TestAiSkill_Output(t *testing.T) {
	root := aiProject(t, "")
	out := mustRun(t, "ai", "skill", "--output", "skill/SKILL.md", "--root", root)
	target := filepath.Join(root, "skill", "SKILL.md")
	if out != "wrote "+target+"\n" || readFile(t, target) != aiGolden(t, "skill.txt") {
		t.Errorf("--output = %q; file differs from Python's skill", out)
	}
	if _, err := os.Stat(filepath.Join(root, ".claude")); err == nil {
		t.Error("--output without --install wrote the installed copies")
	}
}

// TestAiRelay_PrintsPythonText: the relay of a project with no matrix, of the
// generic case, of a handoff project and of one with a required note kind.
func TestAiRelay_PrintsPythonText(t *testing.T) {
	root := aiProject(t, "")
	if out := mustRun(t, "ai", "relay", "--root", root); out != printed(aiGolden(t, "relay-project.txt")) {
		t.Error("ai relay in a project with no matrix differs from Python's relay-project.txt")
	}
	dir := realTemp(t)
	code, out, errOut := run(t, "ai", "relay", "--root", dir)
	if code != 0 || out != printed(aiGolden(t, "relay.txt")) || !strings.HasSuffix(errOut, "; printing the generic guide\n") {
		t.Errorf("ai relay outside a project = %d, %q, %q", code, out, errOut)
	}
	// The finish step and the required note kind come from the project.
	handoff := mustRun(t, "ai", "relay", "--root", aiProject(t, handoffConfig))
	if !strings.Contains(handoff, "Close the slice with `slicer handoff ID --render --check`.") || strings.Contains(handoff, "slicer done ID --note") {
		t.Error("ai relay in a handoff project does not close with handoff alone")
	}
	kind := mustRun(t, "ai", "relay", "--root", aiProject(t, handoffKindConfig))
	if !strings.Contains(kind, "This project sets handoff_requires_note_kind to 'review'.") {
		t.Error("ai relay in a project with a required note kind lacks its policy")
	}
}

// A project's matrix goes under "## Roles matrix" and replaces the paragraph
// that says there is none.
func TestAiRelay_ProjectMatrix(t *testing.T) {
	root := aiProject(t, "")
	writeFile(t, rolesPath(root), schema2Matrix)
	out := mustRun(t, "ai", "relay", "--root", root)
	if !strings.Contains(out, "## Roles matrix\n\n") || !strings.Contains(out, "| r1 | Implementer | whole slice, size S | Codex |") {
		t.Errorf("ai relay lacks the project's matrix under the Roles matrix heading")
	}
	if strings.Contains(out, "This project has no role matrix.") {
		t.Error("ai relay says the project has no matrix")
	}
}

func TestAiRelay_JSONKeys(t *testing.T) {
	root := aiProject(t, "")
	out := mustRun(t, "ai", "relay", "--json", "--root", root)
	v, err := jsonio.Decode([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range v.(jsonio.Object) {
		got = append(got, m.Key)
	}
	want := "contract,pinned,check_command,relay,setup,order,land,report,outcomes,stop,changes,roles,gate,finding_kinds,conformance,tool_feedback"
	if strings.Join(got, ",") != want {
		t.Errorf("keys = %v; want %s", got, want)
	}
	if !strings.Contains(out, "\"contract\": \"relay v13\"") || !strings.Contains(out, "\"pinned\": null") || !strings.Contains(out, "\"check_command\": \"\"") {
		t.Errorf("--json lacks the contract, a null pin or an empty check command:\n%s", out[:200])
	}
	// --lean drops empty values, but the fixed machine contract keeps its fields.
	lean := mustRun(t, "ai", "relay", "--json", "--lean", "--root", root)
	for _, key := range []string{`"pinned":null`, `"check_command":""`, `"setup":[`, `"order":[`, `"roles":[`} {
		if !strings.Contains(lean, key) {
			t.Errorf("lean --json lacks %s", key)
		}
	}
}

// A project that pins another relay contract is refused where the contract is
// served, and the refusal also holds when its config does not load.
func TestAiRelay_PinMismatch_Refused(t *testing.T) {
	for name, config := range map[string]string{
		"pinned":         `{"relay_contract": 12}` + "\n",
		"unloadable":     `{"relay_contract": 12, "implement_finish": "nope"}` + "\n",
		"unreadable pin": `{"relay_contract": "x"}` + "\n",
	} {
		root := aiProject(t, config)
		for _, args := range [][]string{{"ai", "relay"}, {"ai", "relay-orchestrator"}} {
			code, out, errOut := run(t, append(args, "--json", "--root", root)...)
			if code != 2 || errorCode(t, out) != "contract_mismatch" || out == "" {
				t.Errorf("%s: %v = %d, %q, %q; want contract_mismatch", name, args, code, out, errOut)
			}
			if name != "unreadable pin" && !strings.Contains(errOut, "this project pins relay v12, but this slicer serves relay v13") {
				t.Errorf("%s: %v stderr = %q", name, args, errOut)
			}
		}
	}
	root := aiProject(t, `{"relay_contract": 13}`+"\n")
	if code, _, errOut := run(t, "ai", "relay", "--root", root); code != 0 {
		t.Errorf("a matching pin = %d, %q; want 0", code, errOut)
	}
}

func TestAiRelayOrchestrator_PrintsPythonText(t *testing.T) {
	for name, c := range map[string]struct {
		config string
		args   []string
		golden string
	}{
		"done":            {"", nil, "orchestrator.txt"},
		"handoff":         {handoffConfig, nil, "orchestrator-handoff.txt"},
		"kind":            {`{"implement_finish": "done", "handoff_requires_note_kind": "review"}` + "\n", nil, "orchestrator-kind.txt"},
		"session":         {"", []string{"--session"}, "orchestrator-session.txt"},
		"session handoff": {handoffConfig, []string{"--session"}, "orchestrator-session-handoff.txt"},
	} {
		root := aiProject(t, c.config)
		args := append([]string{"ai", "relay-orchestrator", "--root", root}, c.args...)
		if out := mustRun(t, args...); out != printed(aiGolden(t, c.golden)) {
			t.Errorf("%s: ai relay-orchestrator differs from Python's %s", name, c.golden)
		}
	}
	root := aiProject(t, "")
	out := mustRun(t, "ai", "relay-orchestrator", "--session", "--json", "--root", root)
	if !strings.HasSuffix(out, "\"session\": true\n}\n") || !strings.HasPrefix(out, "{\n  \"contract\": \"relay v13\",\n  \"pinned\": null,\n  \"orchestrator\": ") {
		t.Errorf("relay-orchestrator --session --json has the wrong shape:\n%s", out[:120])
	}
}

// relay-roles is relay-roles show; --init-roles writes the example matrix and renders.
func TestAiRelayRoles_IsRelayRolesShow(t *testing.T) {
	root := aiProject(t, "")
	writeFile(t, rolesPath(root), schema2Matrix)
	want := mustRun(t, "relay-roles", "show", "--root", root)
	if got := mustRun(t, "ai", "relay-roles", "--root", root); got != want {
		t.Errorf("ai relay-roles = %q; want %q", got, want)
	}
	empty := aiProject(t, "")
	if code, out, _ := run(t, "ai", "relay-roles", "--json", "--root", empty); code != 2 || errorCode(t, out) != "no_relay_roles" {
		t.Errorf("ai relay-roles with no matrix = %d, %q; want no_relay_roles", code, out)
	}
}

func TestAiRelay_InitRoles(t *testing.T) {
	root := aiProject(t, "")
	out := mustRun(t, "ai", "relay", "--init-roles", "--root", root)
	if want := "wrote " + rolesPath(root); !strings.HasPrefix(out, want) {
		t.Errorf("--init-roles = %q; want it to start with %q", out, want)
	}
	if _, err := os.Stat(rolesPath(root)); err != nil {
		t.Errorf("no matrix written: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, store.DirName, "render", "RELAY-ROLES.md")); err != nil {
		t.Errorf("--init-roles did not render the matrix: %v", err)
	}
	// A second run refuses to replace the matrix until --force.
	if code, out, _ := run(t, "ai", "relay", "--init-roles", "--json", "--root", root); code != 2 {
		t.Errorf("second --init-roles = %d, %q; want a refusal", code, out)
	}
	mustRun(t, "ai", "relay", "--init-roles", "--force", "--root", root)
	if code, out, _ := run(t, "ai", "relay", "--force", "--json", "--root", root); code != 2 || errorCode(t, out) != "usage" {
		t.Errorf("--force without --init-roles = %d, %q; want usage", code, out)
	}
}

func TestAiRelayBrief(t *testing.T) {
	root := sliceProject(t)
	args := func(more ...string) []string {
		return append([]string{"ai", "relay-brief", "S01", "--worktree", "/w/S01", "--branch", "S01-b", "--run", "R1",
			"--step", "7", "--well-specified", "yes", "--split", "no", "--root", root}, more...)
	}
	if code, out, _ := run(t, append(args(), "--json")...); code != 2 || errorCode(t, out) != "no_slice" {
		t.Fatalf("relay-brief without a slice = %d, %q; want no_slice", code, out)
	}
	mustRun(t, "promote", "S01", "--root", root)
	if code, out, _ := run(t, append(args(), "--json")...); code != 2 || errorCode(t, out) != "unspecified" {
		t.Fatalf("relay-brief of an unspecified slice = %d, %q; want unspecified", code, out)
	}
	mustRun(t, "edit", "S01", "--section", "Implement", "--text", "Do it.", "--root", root)
	mustRun(t, "edit", "S01", "--section", "Check", "--text", "`go test` passes", "--root", root)
	if code, out, _ := run(t, append(args(), "--json")...); code != 2 || errorCode(t, out) != "no_relay_roles" {
		t.Fatalf("relay-brief with no matrix = %d, %q; want no_relay_roles", code, out)
	}
	mustRun(t, "relay-roles", "init", "--root", root)
	out := mustRun(t, args("--parallel", "S02", "--parallel", "S01")...)
	for _, want := range []string{
		"First run `slicer ai relay-orchestrator` and follow it.", "# Orchestrator for S01: One", "Contract: relay v13",
		"Worktree: /w/S01", "Branch: S01-b", "RUN=R1", "Orchestrator step: 7", "Parallel slices: S02",
		"with title `S01: One`", "- implementer: ", "- orchestrator: ",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("relay-brief lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Parallel slices: S02, S01") || strings.Contains(out, "## Finish override") {
		t.Errorf("relay-brief lists the slice itself as parallel, or has a finish override in a done project:\n%s", out)
	}
	js := mustRun(t, append(args(), "--json")...)
	v, err := jsonio.Decode([]byte(js))
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, m := range v.(jsonio.Object) {
		keys = append(keys, m.Key)
	}
	if strings.Join(keys, ",") != "brief,roles,contract,check_command" {
		t.Errorf("relay-brief --json keys = %v; want brief,roles,contract,check_command", keys)
	}
}
