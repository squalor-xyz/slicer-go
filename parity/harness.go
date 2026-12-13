// Package parity runs scenarios through the Python slicer and slicer-go and
// compares their exit codes, stdout, stderr and .slicer/ trees byte for byte.
//
// A scenario is a JSON data file under scenarios/; see README.md.
package parity

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// DefaultPySrc is the Python source path used when SLICER_PY_SRC is unset.
// Relative paths are resolved against the slicer-go module root.
const DefaultPySrc = "../slicer/src"

// RootPlaceholder replaces a run's working directory in stdout and stderr.
const RootPlaceholder = "<ROOT>"

// VersionPlaceholder replaces the version token after "slicer " in stdout
// for commands whose args include "--version", and the "slicer" value of a
// snapshot reply.
const VersionPlaceholder = "<VERSION>"

// FingerprintPlaceholder replaces each part fingerprint of a snapshot reply.
const FingerprintPlaceholder = "<FINGERPRINT>"

// Scenario is one parity scenario file: fixture files written into a fresh
// working directory, then commands run there in order.
type Scenario struct {
	// Fixture maps a slash-separated path relative to the working directory
	// to the file's content.
	Fixture map[string]string `json:"fixture"`
	// Stubs maps a command name to the text of an executable script. Run
	// writes each one, mode 0o755, into a directory inside the working
	// directory but outside .slicer/, and puts that directory first on PATH.
	Stubs map[string]string `json:"stubs"`
	// Symlinks maps a slash-separated path relative to the working directory
	// to the target of a symbolic link made there. A target is relative to the
	// link's directory and stays inside the working directory. Run makes the
	// links after the fixture and before the first command.
	Symlinks map[string]string `json:"symlinks"`
	// Commands holds one argument list per command, without the program.
	Commands [][]string `json:"commands"`
}

// NamedScenario is a scenario together with its file name stem.
type NamedScenario struct {
	Name     string
	Scenario Scenario
}

// Impl is one slicer implementation.
type Impl struct {
	// Name labels the implementation in reports, for example "python".
	Name string
	// Argv is the program and its leading arguments; command arguments follow.
	Argv []string
	// Env holds KEY=VALUE entries added on top of the fixed environment.
	Env []string
}

// Outcome is what one command produced, after normalisation.
type Outcome struct {
	Args     []string
	ExitCode int
	Stdout   string
	Stderr   string
	// Files maps each slash-separated path under .slicer/ to its content.
	Files map[string]string
}

// LoadScenario reads and validates one scenario file. Unknown fields,
// trailing data, a missing command list and fixture paths that are empty,
// absolute or leave the working directory are errors.
func LoadScenario(path string) (Scenario, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Scenario{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var s Scenario
	if err := dec.Decode(&s); err != nil {
		return Scenario{}, fmt.Errorf("%s: %w", path, err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return Scenario{}, fmt.Errorf("%s: trailing data after the scenario object", path)
	}
	if len(s.Commands) == 0 {
		return Scenario{}, fmt.Errorf("%s: no commands", path)
	}
	for rel := range s.Fixture {
		if err := checkFixturePath(rel); err != nil {
			return Scenario{}, fmt.Errorf("%s: %w", path, err)
		}
	}
	for name := range s.Stubs {
		if err := checkStubName(name); err != nil {
			return Scenario{}, fmt.Errorf("%s: %w", path, err)
		}
	}
	for rel, target := range s.Symlinks {
		if err := checkSymlink(rel, target); err != nil {
			return Scenario{}, fmt.Errorf("%s: %w", path, err)
		}
	}
	return s, nil
}

// checkSymlink accepts a link path that is a valid fixture path and a
// relative target that, taken from the link's directory, stays inside the
// working directory.
func checkSymlink(rel, target string) error {
	if err := checkFixturePath(rel); err != nil {
		return err
	}
	if target == "" || strings.Contains(target, `\`) || strings.HasPrefix(target, "/") ||
		!filepath.IsLocal(filepath.Join(filepath.Dir(filepath.FromSlash(rel)), filepath.FromSlash(target))) {
		return fmt.Errorf("symlink %q target %q is not a relative slash-separated path inside the working directory", rel, target)
	}
	return nil
}

func checkFixturePath(rel string) error {
	if rel == "" || strings.Contains(rel, `\`) || strings.HasPrefix(rel, "/") || !filepath.IsLocal(filepath.FromSlash(rel)) {
		return fmt.Errorf("fixture path %q is not a local slash-separated path", rel)
	}
	return nil
}

// checkStubName accepts a bare command name: no separators and not a path
// element such as "." or "..".
func checkStubName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("stub name %q is not a bare command name", name)
	}
	return nil
}

// StubDir is the directory, relative to the working directory, that holds
// the scenario's stubs. It is outside .slicer/, so snapshots never see it.
const StubDir = ".parity-stubs"

// LoadScenarios loads every *.json file in dir, sorted by name. A directory
// with no scenario files is an error.
func LoadScenarios(dir string) ([]NamedScenario, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("no scenario files in %s", dir)
	}
	sort.Strings(paths)
	scenarios := make([]NamedScenario, 0, len(paths))
	for _, path := range paths {
		s, err := LoadScenario(path)
		if err != nil {
			return nil, err
		}
		scenarios = append(scenarios, NamedScenario{Name: strings.TrimSuffix(filepath.Base(path), ".json"), Scenario: s})
	}
	return scenarios, nil
}

// PySrc returns the Python source directory: SLICER_PY_SRC, else DefaultPySrc,
// with a relative path resolved against root. When DefaultPySrc is missing and
// root is a linked worktree, the source beside the main checkout is used.
func PySrc(root string, getenv func(string) string) string {
	src := getenv("SLICER_PY_SRC")
	if src == "" {
		src = DefaultPySrc
		if info, err := os.Stat(filepath.Join(root, src)); err != nil || !info.IsDir() {
			if beside := mainCheckoutPySrc(root); beside != "" {
				return beside
			}
		}
	}
	if !filepath.IsAbs(src) {
		src = filepath.Join(root, src)
	}
	return src
}

// FindPython locates the Python slicer: source from SLICER_PY_SRC (default
// DefaultPySrc, relative paths resolved against root) and python3 on PATH.
// It returns a non-empty reason when either is missing.
func FindPython(root string, getenv func(string) string, lookPath func(string) (string, error)) (Impl, string) {
	src := PySrc(root, getenv)
	if info, err := os.Stat(filepath.Join(src, "slicer")); err != nil || !info.IsDir() {
		return Impl{}, fmt.Sprintf("Python slicer source not found: %s has no slicer package; set SLICER_PY_SRC to the Python checkout's src directory", src)
	}
	python, err := lookPath("python3")
	if err != nil {
		return Impl{}, fmt.Sprintf("python3 not found: %v", err)
	}
	return Impl{Name: "python", Argv: []string{python, "-m", "slicer"}, Env: []string{"PYTHONPATH=" + src}}, ""
}

// RequirePython returns the Python implementation, or skips t with the reason
// it is unavailable.
func RequirePython(t testing.TB, root string) Impl {
	t.Helper()
	impl, reason := FindPython(root, os.Getenv, exec.LookPath)
	if reason != "" {
		t.Skip("parity: " + reason)
	}
	return impl
}

// ModuleRoot returns the nearest directory at or above the working directory
// that holds go.mod.
func ModuleRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("go.mod not found above the working directory")
		}
		dir = parent
	}
}

// BuildGo builds ./cmd/slicer from root into a temporary directory and
// returns it as the "go" implementation.
func BuildGo(t testing.TB, root string) Impl {
	t.Helper()
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Fatalf("parity: go tool not found: %v", err)
	}
	bin := filepath.Join(t.TempDir(), "slicer")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	cmd := exec.Command(goTool, "build", "-o", bin, "./cmd/slicer")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("parity: build slicer-go: %v\n%s", err, out)
	}
	return Impl{Name: goName, Argv: []string{bin}}
}

// fixedEnv is the environment every command runs with. Only PATH and, on
// Windows, SYSTEMROOT come from the parent; nothing else leaks in.
func fixedEnv(root string, extra []string, stubs bool) []string {
	tmp := os.TempDir()
	path := os.Getenv("PATH")
	if stubs {
		path = filepath.Join(root, StubDir) + string(os.PathListSeparator) + path
	}
	env := []string{
		"PATH=" + path,
		"HOME=" + root,
		"USERPROFILE=" + root,
		"TMPDIR=" + tmp,
		"TEMP=" + tmp,
		"TMP=" + tmp,
		"LANG=C.UTF-8",
		"LC_ALL=C.UTF-8",
		"TZ=UTC",
		"COLUMNS=80",
		"SLICER_NO_CODE_WARNING=1",
		"PYTHONDONTWRITEBYTECODE=1",
		"PYTHONHASHSEED=0",
		"PYTHONIOENCODING=utf-8",
		"PYTHONUTF8=1",
	}
	if v, ok := os.LookupEnv("SYSTEMROOT"); ok {
		env = append(env, "SYSTEMROOT="+v)
	}
	return append(env, extra...)
}

// Run writes s.Fixture into root, creating it, then runs each command of s
// through impl with root as the working directory. A non-zero exit is an
// outcome; a command that cannot start is an error.
func Run(s Scenario, impl Impl, root string) ([]Outcome, error) {
	if len(impl.Argv) == 0 {
		return nil, fmt.Errorf("%s: empty Argv", impl.Name)
	}
	if err := writeFixture(root, s.Fixture); err != nil {
		return nil, err
	}
	if err := writeSymlinks(root, s.Symlinks); err != nil {
		return nil, err
	}
	if err := writeStubs(root, s.Stubs); err != nil {
		return nil, err
	}
	env := fixedEnv(root, impl.Env, len(s.Stubs) > 0)
	roots := rootForms(root)
	outs := make([]Outcome, 0, len(s.Commands))
	for _, args := range s.Commands {
		argv := append(append([]string{}, impl.Argv[1:]...), args...)
		cmd := exec.Command(impl.Argv[0], argv...)
		cmd.Dir = root
		cmd.Env = env
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		code := 0
		if err := cmd.Run(); err != nil {
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) {
				return nil, fmt.Errorf("%s: run %q: %w", impl.Name, args, err)
			}
			code = exitErr.ExitCode()
		}
		files, err := snapshot(root)
		if err != nil {
			return nil, err
		}
		stdoutText := normalisePaths(stdout.String(), roots)
		if slices.Contains(args, "--version") {
			stdoutText = normaliseVersion(stdoutText)
		}
		stdoutText = normaliseReadyAt(normaliseClaimAt(stdoutText))
		if len(args) > 0 && args[0] == "snapshot" {
			stdoutText = normaliseSnapshot(stdoutText)
		}
		stderrText := normaliseChoices(normalisePaths(stderr.String(), roots))
		if impl.Name == goName {
			stdoutText = dropGoOnlyKeys(dropGoOnlyCheckLint(stdoutText))
			stderrText = dropGoOnlyKeys(dropGoOnlyCheckLint(stderrText))
		}
		outs = append(outs, Outcome{
			Args:     args,
			ExitCode: code,
			Stdout:   stdoutText,
			Stderr:   stderrText,
			Files:    files,
		})
	}
	return outs, nil
}

func writeFixture(root string, fixture map[string]string) error {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	rels := make([]string, 0, len(fixture))
	for rel := range fixture {
		if err := checkFixturePath(rel); err != nil {
			return err
		}
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	for _, rel := range rels {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(fixture[rel]), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// writeSymlinks makes each link in root, creating its parent directories.
func writeSymlinks(root string, links map[string]string) error {
	rels := make([]string, 0, len(links))
	for rel, target := range links {
		if err := checkSymlink(rel, target); err != nil {
			return err
		}
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	for _, rel := range rels {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.Symlink(filepath.FromSlash(links[rel]), path); err != nil {
			return err
		}
	}
	return nil
}

// writeStubs writes each stub as an executable (mode 0o755) file in
// root/StubDir.
func writeStubs(root string, stubs map[string]string) error {
	if len(stubs) == 0 {
		return nil
	}
	dir := filepath.Join(root, StubDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for name, text := range stubs {
		if err := checkStubName(name); err != nil {
			return err
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
			return err
		}
		// WriteFile applies the umask; set the mode itself.
		if err := os.Chmod(path, 0o755); err != nil {
			return err
		}
	}
	return nil
}

// snapshot reads every file under root/.slicer, keyed by slash-separated
// path relative to root. Directories themselves are not recorded.
func snapshot(root string) (map[string]string, error) {
	files := map[string]string{}
	err := filepath.WalkDir(filepath.Join(root, ".slicer"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) && path == filepath.Join(root, ".slicer") {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		text := string(data)
		switch filepath.ToSlash(rel) {
		case ".slicer/log.jsonl":
			text = normaliseWhen(text)
		default:
			text = normaliseClaimAt(text)
		}
		files[filepath.ToSlash(rel)] = text
		return nil
	})
	return files, err
}

// WhenPlaceholder replaces the timestamp of each history line in
// .slicer/log.jsonl: each implementation stamps the time it ran.
const WhenPlaceholder = "<WHEN>"

var whenField = regexp.MustCompile(`"when": "[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z"`)

func normaliseWhen(text string) string {
	return whenField.ReplaceAllLiteralString(text, `"when": "`+WhenPlaceholder+`"`)
}

// atField matches the "at" key in claim and readiness timestamps: each
// implementation stamps the time it ran. A note's "created_at" does not match.
// The optional space after the colon matches compact --lean JSON.
var atField = regexp.MustCompile(`"at": ?"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z"`)

func normaliseClaimAt(text string) string {
	return atField.ReplaceAllLiteralString(text, `"at": "`+WhenPlaceholder+`"`)
}

// readyAt matches the readiness line of `show`: "Ready: true (BY, TIME)".
var readyAt = regexp.MustCompile(`(?m)^(Ready: true \([^\n]*, )[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z\)$`)

// normaliseReadyAt replaces the time of a readiness line with <WHEN>.
func normaliseReadyAt(text string) string {
	return readyAt.ReplaceAllString(text, "${1}"+WhenPlaceholder+")")
}

// rootForms lists the spellings of root a process may print, longest first:
// as given, with symlinks resolved, and with forward slashes.
func rootForms(root string) []string {
	forms := []string{root}
	if abs, err := filepath.Abs(root); err == nil {
		forms = append(forms, abs)
	}
	if real, err := filepath.EvalSymlinks(root); err == nil {
		forms = append(forms, real)
	}
	for _, f := range forms {
		forms = append(forms, filepath.ToSlash(f))
	}
	sort.Slice(forms, func(i, j int) bool { return len(forms[i]) > len(forms[j]) })
	return forms
}

func normalisePaths(text string, roots []string) string {
	for _, root := range roots {
		text = strings.ReplaceAll(text, root, RootPlaceholder)
	}
	return text
}

// Python 3.12.8 and later list argparse choices without quotes in an
// "invalid choice" error; earlier 3.12 releases quote them. Go quotes them.
// Compare the list without quotes, so the pinned Python patch release does not
// decide the result.
var choicesList = regexp.MustCompile(`\(choose from [^)]*\)`)

func normaliseChoices(text string) string {
	return choicesList.ReplaceAllStringFunc(text, func(m string) string {
		return strings.ReplaceAll(m, "'", "")
	})
}

// goName is the Name of the slicer-go Impl.
const goName = "go"

// goOnlyKeys matches the key list of an unknown-config-key error that ends in
// scope_words and commit_render, keys Python 1.24.0 does not have.
var goOnlyKeys = regexp.MustCompile(`(the top-level keys are [\w, ]*), scope_words(?:, commit_render)?`)

func dropGoOnlyKeys(text string) string {
	return goOnlyKeys.ReplaceAllString(text, "${1}")
}

// checkLintMsg is the S128 Check lint's message, absent from Python 1.24.0: a
// Check line that holds two or more backticked commands. In --json it is one
// string of the warnings array, so the quotes bound it.
const checkLintMsg = `[^\s"]+ / Check: a line holds [0-9]+ backticked commands \((?:[^"\\\n]|\\.)*\); a runner such as ork runs only the first, so give each command its own line`

var (
	goOnlyCheckLine  = regexp.MustCompile(`(?m)^warn: ` + checkLintMsg + "\n")
	goOnlyCheckOnly  = regexp.MustCompile(`\[\s*"` + checkLintMsg + `"\s*\]`)
	goOnlyCheckFirst = regexp.MustCompile(`"` + checkLintMsg + `",\s*`)
	goOnlyCheckLast  = regexp.MustCompile(`,\s*"` + checkLintMsg + `"`)
)

// dropGoOnlyCheckLint removes the S128 Check lint from Go's output: its warn
// line of text output, and its element of the warnings array of --json: the
// only element (the array becomes empty), the first or a middle one (with its
// comma), or the last one (with the comma before it).
func dropGoOnlyCheckLint(text string) string {
	text = goOnlyCheckLine.ReplaceAllString(text, "")
	text = goOnlyCheckOnly.ReplaceAllString(text, "[]")
	text = goOnlyCheckFirst.ReplaceAllString(text, "")
	return goOnlyCheckLast.ReplaceAllString(text, "")
}

// mainCheckoutPySrc returns the Python source beside the main checkout when root
// is a linked worktree: git's common directory is the main checkout's .git, and
// MAIN/../slicer/src is used when it exists. It returns "" otherwise.
func mainCheckoutPySrc(root string) string {
	cmd := exec.Command("git", "rev-parse", "--git-common-dir")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	common := strings.TrimSpace(string(out))
	if !filepath.IsAbs(common) {
		common = filepath.Join(root, common)
	}
	src := filepath.Join(filepath.Dir(common), DefaultPySrc)
	if info, err := os.Stat(src); err != nil || !info.IsDir() {
		return ""
	}
	return src
}

var versionToken = regexp.MustCompile(`\bslicer [0-9]\S*`)

func normaliseVersion(text string) string {
	return versionToken.ReplaceAllLiteralString(text, "slicer "+VersionPlaceholder)
}

// A snapshot reply, indented or compact, names the version that built it, and
// its fingerprints hash that version with file times and file numbers.
var (
	snapshotVersion     = regexp.MustCompile(`("slicer": ?)"[^"]*"`)
	snapshotFingerprint = regexp.MustCompile(`("fingerprint": ?)"[0-9a-f]{12}"`)
)

func normaliseSnapshot(text string) string {
	text = snapshotVersion.ReplaceAllString(text, `${1}"`+VersionPlaceholder+`"`)
	return snapshotFingerprint.ReplaceAllString(text, `${1}"`+FingerprintPlaceholder+`"`)
}

// Compare runs s through a in work/a and through b in work/b and returns
// Report of the outcomes: empty when every command matched.
func Compare(s Scenario, a, b Impl, work string) (string, error) {
	outsA, err := Run(s, a, filepath.Join(work, "a"))
	if err != nil {
		return "", err
	}
	outsB, err := Run(s, b, filepath.Join(work, "b"))
	if err != nil {
		return "", err
	}
	return Report(a.Name, outsA, b.Name, outsB), nil
}

const pythonDefaultRow = "| {{position}} | {{idcell}} | {{title}} | {{size}} | {{effort}} | {{trees}} | {{findings}} | {{status}} |\n"

var roadmapNumber = regexp.MustCompile(`(?m)^\| [0-9]+ \| `)
var roadmapSeparator = regexp.MustCompile(`(?m)^\|---\|`)
var roadmapGroup = regexp.MustCompile(`(?m)^(\| [^|\n]+ \|(?: \|)+) \|$`)
var htmlNumber = regexp.MustCompile(`(<tr class="[^"]+">)<td>[0-9]+</td>`)
var renderedCount = regexp.MustCompile(`(?m)^rendered ([0-9]+) file\(s\)$`)

// acceptedPositionDifference recognizes only the explicitly accepted default
// template and roadmap position column differences.
func acceptedPositionDifference(path, a, b string) bool {
	strip := func(s string) string {
		switch path {
		case "row":
			if s == pythonDefaultRow {
				return strings.Replace(s, "| {{position}} ", "", 1)
			}
		case "row-json":
			return strings.Replace(s, strconv.Quote(pythonDefaultRow), strconv.Quote(strings.Replace(pythonDefaultRow, "| {{position}} ", "", 1)), 1)
		case ".slicer/render/ROADMAP.md":
			if !strings.Contains(s, "| # | Slice |") {
				return s
			}
			s = strings.ReplaceAll(s, "| # | Slice |", "| Slice |")
			s = roadmapSeparator.ReplaceAllString(s, "|")
			s = roadmapGroup.ReplaceAllString(s, "$1")
			return roadmapNumber.ReplaceAllString(s, "| ")
		case ".slicer/render/ROADMAP.html":
			s = strings.ReplaceAll(s, "<th>#</th>", "")
			s = strings.ReplaceAll(s, `<tr class="group"><td></td>`, `<tr class="group">`)
			return htmlNumber.ReplaceAllString(s, "$1")
		}
		return s
	}
	return a != b && (strip(a) == b || strip(b) == a)
}

// acceptedRenderCount checks both the output and the changed files: Go must
// have rewritten exactly one additional file, the position-only HTML change.
func acceptedRenderCount(prevA, prevB, a, b Outcome) bool {
	if len(a.Args) < 3 || a.Args[0] != "template" || (a.Args[1] != "set" && a.Args[1] != "reset") || a.Args[2] != "row.md" || !slices.Contains(a.Args, "--render") {
		return false
	}
	ma, mb := renderedCount.FindAllStringSubmatch(a.Stdout, -1), renderedCount.FindAllStringSubmatch(b.Stdout, -1)
	if len(ma) != 1 || len(mb) != 1 {
		return false
	}
	na, ea := strconv.Atoi(ma[0][1])
	nb, eb := strconv.Atoi(mb[0][1])
	if ea != nil || eb != nil || nb != na+1 || strings.Replace(a.Stdout, ma[0][0], mb[0][0], 1) != b.Stdout {
		return false
	}
	const html = ".slicer/render/ROADMAP.html"
	pa, hasPA := prevA.Files[html]
	pb, hasPB := prevB.Files[html]
	ca, hasCA := a.Files[html]
	cb, hasCB := b.Files[html]
	if !hasPA || !hasPB || !hasCA || !hasCB || pa != ca || pb == cb || !acceptedPositionDifference(html, pb, cb) {
		return false
	}
	for _, path := range unionKeys(prevA.Files, a.Files) {
		if path == html {
			continue
		}
		beforeA, hadA := prevA.Files[path]
		afterA, hasA := a.Files[path]
		beforeB, hadB := prevB.Files[path]
		afterB, hasB := b.Files[path]
		if (hadA != hasA || beforeA != afterA) != (hadB != hasB || beforeB != afterB) {
			return false
		}
	}
	for _, path := range unionKeys(prevB.Files, b.Files) {
		if path == html {
			continue
		}
		beforeA, hadA := prevA.Files[path]
		afterA, hasA := a.Files[path]
		beforeB, hadB := prevB.Files[path]
		afterB, hasB := b.Files[path]
		if (hadA != hasA || beforeA != afterA) != (hadB != hasB || beforeB != afterB) {
			return false
		}
	}
	return true
}

// Report describes the first command whose exit code, stdout, stderr or
// .slicer/ files differ, with unified diffs, or returns "" when none differ.
func Report(nameA string, outsA []Outcome, nameB string, outsB []Outcome) string {
	total := max(len(outsA), len(outsB))
	for i := 0; i < total; i++ {
		var b strings.Builder
		if i >= len(outsA) || i >= len(outsB) {
			fmt.Fprintf(&b, "command %d of %d: ran in only one implementation\n", i+1, total)
			return b.String()
		}
		oa, ob := outsA[i], outsB[i]
		if oa.ExitCode != ob.ExitCode {
			fmt.Fprintf(&b, "exit code: %s %d, %s %d\n", nameA, oa.ExitCode, nameB, ob.ExitCode)
		}
		stdoutAccepted := false
		if len(oa.Args) >= 3 && slices.Equal(oa.Args[:3], []string{"template", "show", "row.md"}) {
			kind := "row"
			if slices.Contains(oa.Args, "--json") {
				kind = "row-json"
			}
			stdoutAccepted = acceptedPositionDifference(kind, oa.Stdout, ob.Stdout)
		}
		if !stdoutAccepted && i > 0 {
			stdoutAccepted = acceptedRenderCount(outsA[i-1], outsB[i-1], oa, ob)
		}
		if d := unifiedDiff(nameA, nameB, oa.Stdout, ob.Stdout); d != "" && !stdoutAccepted {
			b.WriteString("stdout:\n" + d)
		}
		if d := unifiedDiff(nameA, nameB, oa.Stderr, ob.Stderr); d != "" {
			b.WriteString("stderr:\n" + d)
		}
		for _, path := range unionKeys(oa.Files, ob.Files) {
			ca, inA := oa.Files[path]
			cb, inB := ob.Files[path]
			switch {
			case !inB:
				fmt.Fprintf(&b, "only in %s: %s\n", nameA, path)
			case !inA:
				fmt.Fprintf(&b, "only in %s: %s\n", nameB, path)
			default:
				kind := path
				if path == ".slicer/templates/row.md" {
					kind = "row"
				}
				if acceptedPositionDifference(kind, ca, cb) {
					continue
				}
				if d := unifiedDiff(nameA, nameB, ca, cb); d != "" {
					fmt.Fprintf(&b, "file %s:\n%s", path, d)
				}
			}
		}
		if b.Len() > 0 {
			return fmt.Sprintf("command %d of %d: %q\n", i+1, total, oa.Args) + b.String()
		}
	}
	return ""
}

func unionKeys(a, b map[string]string) []string {
	keys := make([]string, 0, len(a)+len(b))
	for k := range a {
		keys = append(keys, k)
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

// splitLines splits text into lines that keep their trailing newline; only
// the last line may lack one.
func splitLines(text string) []string {
	var lines []string
	for text != "" {
		i := strings.IndexByte(text, '\n')
		if i < 0 {
			lines = append(lines, text)
			break
		}
		lines = append(lines, text[:i+1])
		text = text[i+1:]
	}
	return lines
}

type diffOp struct {
	kind       byte // ' ', '-' or '+'
	line       string
	aPos, bPos int // lines of a and b before this op
}

// diffOps returns a shortest edit script from a to b by longest common
// subsequence.
func diffOps(a, b []string) []diffOp {
	lcs := make([][]int, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var ops []diffOp
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			ops = append(ops, diffOp{' ', a[i], i, j})
			i++
			j++
		case j == len(b) || (i < len(a) && lcs[i+1][j] >= lcs[i][j+1]):
			ops = append(ops, diffOp{'-', a[i], i, j})
			i++
		default:
			ops = append(ops, diffOp{'+', b[j], i, j})
			j++
		}
	}
	return ops
}

const diffContext = 3

// unifiedDiff returns a unified diff from a to b with three lines of
// context, or "" when they are equal.
func unifiedDiff(nameA, nameB, a, b string) string {
	if a == b {
		return ""
	}
	ops := diffOps(splitLines(a), splitLines(b))
	var out strings.Builder
	fmt.Fprintf(&out, "--- %s\n+++ %s\n", nameA, nameB)
	i := 0
	for i < len(ops) {
		for i < len(ops) && ops[i].kind == ' ' {
			i++
		}
		if i == len(ops) {
			break
		}
		start := max(0, i-diffContext)
		end := i
		for j := i; j < len(ops); {
			if ops[j].kind != ' ' {
				j++
				end = j
				continue
			}
			k := j
			for k < len(ops) && ops[k].kind == ' ' {
				k++
			}
			if k == len(ops) || k-j > 2*diffContext {
				break
			}
			j = k
		}
		stop := min(len(ops), end+diffContext)
		aLen, bLen := 0, 0
		for _, op := range ops[start:stop] {
			if op.kind != '+' {
				aLen++
			}
			if op.kind != '-' {
				bLen++
			}
		}
		fmt.Fprintf(&out, "@@ -%s +%s @@\n", hunkRange(ops[start].aPos, aLen), hunkRange(ops[start].bPos, bLen))
		for _, op := range ops[start:stop] {
			out.WriteByte(op.kind)
			out.WriteString(op.line)
			if !strings.HasSuffix(op.line, "\n") {
				out.WriteString("\n\\ No newline at end of file\n")
			}
		}
		i = stop
	}
	return out.String()
}

func hunkRange(pos, n int) string {
	switch n {
	case 0:
		return fmt.Sprintf("%d,0", pos)
	case 1:
		return fmt.Sprintf("%d", pos+1)
	default:
		return fmt.Sprintf("%d,%d", pos+1, n)
	}
}
