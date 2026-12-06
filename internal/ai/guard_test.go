package ai

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
)

// project is a directory holding .slicer/config.json, with symlinks in its
// path resolved as the guard resolves them.
func project(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	initProject(t, dir)
	return dir
}

func initProject(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".slicer"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".slicer", "config.json"), []byte("{}\n"), 0o666); err != nil {
		t.Fatal(err)
	}
}

// payload is a PreToolUse payload for tool on path, with extra tool input.
func payload(tool, path string, extra ...jsonio.Member) jsonio.Object {
	key := "file_path"
	if tool == "Grep" {
		key = "path"
	}
	input := jsonio.Object{{Key: key, Value: jsonio.String(path)}}
	input = append(input, extra...)
	return jsonio.Object{
		{Key: "tool_name", Value: jsonio.String(tool)},
		{Key: "tool_input", Value: input},
	}
}

func denied(p jsonio.Object, root string) bool { return GuardDecision(p, root) != "" }

func TestGuardDecision_TrackingStateAndRenderAreDenied(t *testing.T) {
	root := project(t)
	for _, c := range []struct{ tool, path string }{
		{"Read", ".slicer/index.json"}, {"Read", ".slicer/config.json"}, {"Read", ".slicer/relay-roles.json"},
		{"Edit", ".slicer/slices/s439.json"}, {"Edit", ".slicer/slices/done/old.json"},
		{"Edit", ".slicer/templates/state.json"}, {"Edit", ".slicer/prompts/state.json"},
		{"Write", ".slicer/log.jsonl"}, {"Read", ".slicer/render/slices/s439.md"},
		{"Grep", ".slicer"}, {"Grep", ".slicer/slices"}, {"Grep", ".slicer/slices/done"}, {"Grep", ".slicer/render"},
		{"Grep", ".slicer/render/ROADMAP.md"}, {"Grep", ".slicer/index.json"}, {"Grep", ".slicer/log.jsonl"},
		// Case variants are the same files on a case-insensitive disk.
		{"Read", ".slicer/index.JSON"}, {"Read", ".SLICER/index.json"}, {"Write", ".SLICER/LOG.JSONL"},
		{"Read", ".slicer/RENDER/view.md"}, {"Grep", ".SLICER/SLICES"},
	} {
		if !denied(payload(c.tool, filepath.Join(root, c.path)), root) {
			t.Errorf("%s %s was allowed", c.tool, c.path)
		}
	}
}

func TestGuardDecision_OrdinaryFilesAreAllowed(t *testing.T) {
	root := project(t)
	for _, c := range []struct{ tool, path string }{
		{"Read", "src/code.py"}, {"Read", ".slicer-backup/index.json"}, {"Read", "src/config.json"},
		{"Read", ".slicer/templates/slice.md"}, {"Edit", ".slicer/prompts/review.md"},
		{"Write", ".slicer/templates/slice.md"}, {"Grep", ".slicer/templates"}, {"Grep", ".slicer/prompts"},
		{"Grep", "."},
	} {
		if denied(payload(c.tool, filepath.Join(root, c.path)), root) {
			t.Errorf("%s %s was denied", c.tool, c.path)
		}
	}
	for _, tool := range []string{"Bash", "Glob", "Unknown"} {
		if denied(payload(tool, filepath.Join(root, ".slicer/index.json")), root) {
			t.Errorf("tool %s was judged", tool)
		}
	}
	noPath := jsonio.Object{{Key: "tool_name", Value: jsonio.String("Grep")}, {Key: "tool_input", Value: jsonio.Object{}}}
	if denied(noPath, root) {
		t.Error("a Grep with no path was denied")
	}
}

func TestGuardDecision_GrepGlob(t *testing.T) {
	root := project(t)
	glob := func(g string) bool {
		return denied(payload("Grep", filepath.Join(root, ".slicer/templates"), jsonio.Member{Key: "glob", Value: jsonio.String(g)}), root)
	}
	for _, g := range []string{"*.json", "**/*.json", "s[0-9]*.[j]son", "*", "config.*", "????.json", "*.{md,json}", "**/*.{js,{md,json}}", "*.JSON"} {
		if !glob(g) {
			t.Errorf("Grep glob %q was allowed", g)
		}
	}
	for _, g := range []string{"*.md", "**/*.txt", "*.jsonl", "*.json.bak", "*.{md,txt}"} {
		if glob(g) {
			t.Errorf("Grep glob %q was denied", g)
		}
	}
}

func TestGlobCouldMatchJSON(t *testing.T) {
	for _, g := range []string{"*.json", "**/*.json", "s[0-9]*.[j]son", "*", "config.*", "????.json",
		"*.{md,json}", "**/*.{js,{md,json}}", "*.[!j]son", "config.json", "**/index.json"} {
		if !globCouldMatchJSON(g) {
			t.Errorf("globCouldMatchJSON(%q) = false", g)
		}
	}
	for _, g := range []string{"*.md", "**/*.txt", "*.jsonl", "*.json.bak", "*.{md,txt}", "a.md", "*.js", "a}"} {
		if globCouldMatchJSON(g) {
			t.Errorf("globCouldMatchJSON(%q) = true", g)
		}
	}
	// More than 64 alternatives, or an unclosed brace, lean toward a match.
	many := "{" + strings.Repeat("a,", 64) + "a}.md"
	for _, g := range []string{many, "{a,b", "{{", "*.{md", "}{"} {
		if !globCouldMatchJSON(g) {
			t.Errorf("globCouldMatchJSON(%q) = false; want true", g)
		}
	}
}

func TestExpandBraces(t *testing.T) {
	got, ok := expandBraces("a{b,c{d,e}}f", 64)
	if want := []string{"abf", "acdf", "acef"}; !ok || strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("expandBraces = %q, %v; want %q", got, ok, want)
	}
	if _, ok := expandBraces("{a,b", 64); ok {
		t.Error("an unclosed brace expanded")
	}
	if got, ok := expandBraces("a}", 64); !ok || len(got) != 1 || got[0] != "a}" {
		t.Errorf("expandBraces(a}) = %q, %v; want the literal", got, ok)
	}
	// Exactly limit alternatives expand; one more is refused.
	if got, ok := expandBraces("{a,b}{c,d}", 4); !ok || len(got) != 4 {
		t.Errorf("expandBraces at the limit = %q, %v; want 4 alternatives", got, ok)
	}
	if got, ok := expandBraces("{a,b,c,d,e}", 4); ok {
		t.Errorf("expandBraces over the limit = %q, true; want a refusal", got)
	}
}

func TestGuardDecision_NearestProjectDecides(t *testing.T) {
	root := project(t)
	nested := filepath.Join(root, ".worktrees", "target")
	initProject(t, nested)
	for _, c := range []struct {
		tool, path string
		want       bool
	}{
		{"Read", ".slicer/index.json", true}, {"Edit", ".slicer/slices/new.json", true},
		{"Grep", ".slicer", true}, {"Read", "src/config.json", false}, {"Read", ".slicer/templates/slice.md", false},
	} {
		// The main session reaching into the nested worktree, and the worktree session reaching out.
		if got := denied(payload(c.tool, filepath.Join(nested, c.path)), root); got != c.want {
			t.Errorf("main session, nested %s %s: denied = %v; want %v", c.tool, c.path, got, c.want)
		}
		if got := denied(payload(c.tool, filepath.Join(nested, c.path)), nested); got != c.want {
			t.Errorf("nested session, nested %s %s: denied = %v; want %v", c.tool, c.path, got, c.want)
		}
	}
	if !denied(payload("Read", filepath.Join(root, ".slicer/index.json")), nested) {
		t.Error("a nested session reading the main index was allowed")
	}
}

func TestGuardDecision_NoEnclosingProjectAllows(t *testing.T) {
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for dir := outside; ; dir = filepath.Dir(dir) {
		if info, err := os.Stat(filepath.Join(dir, ".slicer", "config.json")); err == nil && info.Mode().IsRegular() {
			t.Skip("a project encloses the temp directory")
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	if denied(payload("Read", filepath.Join(outside, ".slicer/index.json")), outside) {
		t.Error("a path with no enclosing project was denied")
	}
}

func TestGuardDecision_RelativePathUsesRoot(t *testing.T) {
	root := project(t)
	src := filepath.Join(root, "src")
	if err := os.MkdirAll(src, 0o777); err != nil {
		t.Fatal(err)
	}
	if !denied(payload("Read", "../.slicer/index.json"), src) {
		t.Error("../.slicer/index.json from src/ was allowed")
	}
	if denied(payload("Read", "code.py"), src) {
		t.Error("src/code.py was denied")
	}
}

// A symlink is judged by the project its target lives in.
func TestGuardDecision_SymlinkTargetUsesResolvedProject(t *testing.T) {
	root := project(t)
	other := project(t)
	link := filepath.Join(root, "alias.json")
	if err := os.Symlink(filepath.Join(other, ".slicer", "index.json"), link); err != nil {
		t.Skipf("no symlinks: %v", err)
	}
	if !denied(payload("Read", link), root) {
		t.Error("a symlink to another project's index was allowed")
	}
}

func TestGuardDecision_MalformedPayloadsAllow(t *testing.T) {
	root := project(t)
	for name, p := range map[string]jsonio.Object{
		"empty":        {},
		"null input":   {{Key: "tool_name", Value: jsonio.String("Read")}, {Key: "tool_input", Value: jsonio.Null{}}},
		"number path":  {{Key: "tool_name", Value: jsonio.String("Read")}, {Key: "tool_input", Value: jsonio.Object{{Key: "file_path", Value: jsonio.Int(42)}}}},
		"empty path":   payload("Read", ""),
		"number tool":  {{Key: "tool_name", Value: jsonio.Int(1)}, {Key: "tool_input", Value: jsonio.Object{}}},
		"list input":   {{Key: "tool_name", Value: jsonio.String("Read")}, {Key: "tool_input", Value: jsonio.Array{}}},
		"wrong key":    {{Key: "tool_name", Value: jsonio.String("Grep")}, {Key: "tool_input", Value: jsonio.Object{{Key: "file_path", Value: jsonio.String(filepath.Join(root, ".slicer/index.json"))}}}},
		"missing tool": {{Key: "tool_input", Value: jsonio.Object{{Key: "file_path", Value: jsonio.String(filepath.Join(root, ".slicer/index.json"))}}}},
	} {
		if denied(p, root) {
			t.Errorf("%s: denied", name)
		}
	}
}

func TestGuardReason_NamesTheCliReads(t *testing.T) {
	for _, command := range []string{"slicer show ID --json --lean", "slicer list --json --lean",
		"slicer log --json --lean", "slicer ai instructions"} {
		if !strings.Contains(GuardReason(), command) {
			t.Errorf("GUARD_REASON %q lacks %q", GuardReason(), command)
		}
	}
}

func TestGuardDecision_ReturnsGuardReason(t *testing.T) {
	root := project(t)
	if got := GuardDecision(payload("Read", filepath.Join(root, ".slicer/index.json")), root); got != GuardReason() {
		t.Errorf("GuardDecision = %q; want GUARD_REASON %q", got, GuardReason())
	}
}
