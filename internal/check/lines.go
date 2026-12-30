package check

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/squalor-xyz/slicer-go/internal/graph"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/paths"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/queries"
	"github.com/squalor-xyz/slicer-go/internal/refs"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

const (
	humanCheck = "[HUMAN CHECK]"
	afterLand  = "[AFTER LAND]"
)

var (
	fenceOpen = regexp.MustCompile("^(`{3,}|~{3,})")
	// backtickSpan is Python's queries.BACKTICK_SPAN.
	backtickSpan = regexp.MustCompile("`[^`\n]+`")
	assignment   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	commandChars = regexp.MustCompile(`^[A-Za-z0-9._+-]+$`)
	testName     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	// lonelyKey is a name made of capitals, digits and underscores, not starting with a digit.
	lonelyKey = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
	// idRun is a run of the characters an item id may hold.
	idRun = regexp.MustCompile(`[A-Za-z0-9._-]+`)
	// quoted is one "..." quote on a line.
	quoted = regexp.MustCompile(`"([^"]*)"`)
	// dottedWord is a run of dots and of the characters isIdentifier accepts.
	dottedWord = regexp.MustCompile(`[\p{L}\p{Nl}\p{Mn}\p{Mc}\p{Nd}\p{Pc}.]+`)
)

// The test-name filters of runners (`go test -run`, `unittest -k`, `pytest
// -k`), not of one project: a filter that matches no test makes the runner
// exit 0 with nothing run.
var testNameFlags = []string{"-run", "-k"}

// Shell builtins and keywords that run but are not on PATH, so they are never
// judged.
var shellWords = map[string]bool{
	"!": true, ".": true, ":": true, "[": true, "[[": true, "{": true, "(": true, "cd": true, "echo": true,
	"printf": true, "test": true, "true": true, "false": true, "export": true, "set": true, "unset": true,
	"source": true, "eval": true, "exec": true, "command": true, "env": true, "time": true, "if": true,
	"then": true, "else": true, "elif": true, "fi": true, "for": true, "while": true, "until": true,
	"do": true, "done": true, "case": true, "esac": true,
}

// Line is one line of a body with its kind: text, fence (an opening or
// closing line) or code.
type Line struct{ Text, Kind string }

// FenceLines returns each line of body with its kind. A fence closes on a
// later line of at least as many of the same character and nothing else; an
// unclosed fence runs to the end, as CommonMark renders it.
func FenceLines(body string) []Line {
	var out []Line
	fence := ""
	for _, line := range strings.Split(body, "\n") {
		text := pytext.Strip(line)
		switch {
		case fence == "":
			if opened := fenceOpen.FindString(text); opened != "" {
				fence = opened
				out = append(out, Line{line, "fence"})
			} else {
				out = append(out, Line{line, "text"})
			}
		case strings.HasPrefix(text, fence) && strings.Trim(text, fence[:1]) == "":
			fence = ""
			out = append(out, Line{line, "fence"})
		default:
			out = append(out, Line{line, "code"})
		}
	}
	return out
}

// skipStatuses is the statuses whose slices keep their history as written:
// done and, when the project has one, retired.
func skipStatuses(st *store.State) map[string]bool {
	skip := map[string]bool{st.Config.DoneStatus: true}
	if st.Config.RetiredStatus != "" {
		skip[st.Config.RetiredStatus] = true
	}
	return skip
}

// checkSection is the Check section of item id's slice, with the item, when
// the item is live and has one.
func checkSection(st *store.State, id string, skip map[string]bool) (*model.Item, *model.Slice, *model.Section, error) {
	item := st.Index.Get(id)
	sl, ok, err := st.Slices.Get(id)
	if err != nil || item == nil || !ok || skip[item.Status] {
		return nil, nil, nil, err
	}
	check := sl.Section("Check")
	if check == nil {
		return nil, nil, nil, nil
	}
	return item, sl, check, nil
}

func itemIDs(st *store.State) []string {
	out := make([]string, len(st.Index.Items))
	for n := range st.Index.Items {
		out[n] = st.Index.Items[n].ID
	}
	return out
}

// VagueAcceptance returns the advisory lines for one live slice whose Check
// or Failing tests give nothing to run. Text only: a Check needs a line
// holding a backticked command, a plain `bash -c` list line, or [HUMAN CHECK],
// or a non-blank line inside a fenced code block, and Failing tests needs a
// backticked name or to start with None. A missing or
// empty section is the empty-section rule's business, and done and retired
// slices keep their history.
func VagueAcceptance(st *store.State, id string) ([]string, error) {
	item := st.Index.Get(id)
	sl, ok, err := st.Slices.Get(id)
	if err != nil || item == nil || !ok || skipStatuses(st)[item.Status] {
		return nil, err
	}
	var lines []string
	if check := sl.Section("Check"); check != nil && pytext.Strip(check.Body) != "" {
		found := false
		fl := FenceLines(check.Body)
		acceptance := acceptanceBlock(fl)
		for n, l := range fl {
			if (l.Kind == "code" && pytext.Strip(l.Text) != "") || backtickSpan.MatchString(l.Text) || strings.Contains(l.Text, humanCheck) ||
				(l.Kind == "text" && !acceptance[n] && func() bool { _, ok := plainBashCommand(l.Text); return ok }()) {
				found = true
				break
			}
		}
		if !found {
			lines = append(lines, id+" / Check: no command or "+humanCheck+" line; say how to tell the slice is done")
		}
	}
	if slices.Contains(queries.PlaceholderSections(sl), "Failing tests") {
		lines = append(lines, id+" / Failing tests: no backticked test name")
	}
	return lines, nil
}

// VagueAcceptanceWarnings is VagueAcceptance for every item, in index order.
func VagueAcceptanceWarnings(st *store.State) ([]string, error) {
	var lines []string
	for _, id := range itemIDs(st) {
		more, err := VagueAcceptance(st, id)
		if err != nil {
			return nil, err
		}
		lines = append(lines, more...)
	}
	return lines, nil
}

// acceptanceLabel matches a text line that starts an Acceptance block: the
// word Acceptance, in any case, after optional indentation and a list marker.
var acceptanceLabel = regexp.MustCompile(`(?i)^\s*(?:(?:[-*+]|\d+\.)\s+)?acceptance`)

// plainBashLine matches a list marker and whitespace followed by `bash -c `
// and a quoted argument.
var plainBashLine = regexp.MustCompile(`^\s*(?:[-*+]|\d+\.)\s+bash -c\s+`)

// plainBashCommand returns the command text of a plain `bash -c` list line:
// a list marker, then `bash -c` and a quoted script ending the line, with an
// optional [AFTER LAND] marker after whitespace. The returned text starts at
// `bash` and leaves out the marker and the [AFTER LAND] marker.
func plainBashCommand(text string) (string, bool) {
	loc := plainBashLine.FindStringIndex(text)
	if loc == nil {
		return "", false
	}
	rest := strings.TrimSpace(text[loc[1]:])
	if strings.HasSuffix(rest, afterLand) {
		rest = strings.TrimSpace(strings.TrimSuffix(rest, afterLand))
	}
	if len(rest) < 2 || (rest[0] != '\'' && rest[0] != '"') || rest[len(rest)-1] != rest[0] {
		return "", false
	}
	return "bash -c " + rest, true
}

// acceptanceBlock marks which of lines are in an Acceptance block: a text line
// that starts with an Acceptance label and the text lines after it up to the
// first blank line. A fence or code line ends the block and is never in one.
func acceptanceBlock(lines []Line) []bool {
	in := make([]bool, len(lines))
	open := false
	for n, l := range lines {
		switch {
		case l.Kind != "text" || pytext.Strip(l.Text) == "":
			open = false
		case open || acceptanceLabel.MatchString(l.Text):
			open = true
			in[n] = true
		}
	}
	return in
}

// CommandsNow returns the command texts of a Check body that are run now, as
// checkCommands reads them: a [AFTER LAND] line is left out.
func CommandsNow(body string) []string {
	return checkCommands(body, false)
}

// checkCommand is one command text of a Check body. span is true when it is a
// backticked span of a text line, false when it is a code line of a fence or
// a plain `bash -c` list line.
type checkCommand struct {
	text string
	span bool
}

// checkCommands returns the command texts in a Check body: each backticked
// span on a text line, each plain `bash -c` list line, each code line. The
// spans of an Acceptance block are prose and are left out, as ork's Check
// lint reads them. A line marked [AFTER LAND] is left out unless
// withAfterLand is true.
func checkCommands(body string, withAfterLand bool) []string {
	var out []string
	for _, c := range checkCommandSpans(body, withAfterLand) {
		out = append(out, c.text)
	}
	return out
}

// checkCommandSpans is checkCommands with each command marked as a span, a
// plain `bash -c` line or a code line.
func checkCommandSpans(body string, withAfterLand bool) []checkCommand {
	var out []checkCommand
	lines := FenceLines(body)
	acceptance := acceptanceBlock(lines)
	for n, l := range lines {
		if !withAfterLand && strings.Contains(l.Text, afterLand) {
			continue // needs what main does not have yet
		}
		switch {
		case l.Kind == "code" && pytext.Strip(l.Text) != "":
			out = append(out, checkCommand{text: pytext.Strip(l.Text)})
		case l.Kind == "text" && !acceptance[n]:
			if cmd, ok := plainBashCommand(l.Text); ok {
				out = append(out, checkCommand{text: cmd})
			} else {
				for _, span := range backtickSpan.FindAllString(l.Text, -1) {
					out = append(out, checkCommand{text: span[1 : len(span)-1], span: true})
				}
			}
		}
	}
	return out
}

type target struct{ kind, word, detail string }

// targets returns each path argument and literal test name of one command's
// words, in word order. A path has the word as written and, as detail, the
// path PathToken reads from it; a test has one piece of a filter's value and,
// as detail, the flag. A -run piece of a go test run with no -bench word is a
// gotest rather than a test: go test -run matches only declared test functions.
func targets(words, topLevel []string) []target {
	var out []target
	at := 0
	for at < len(words) {
		word := words[at]
		at++
		if word != "" && strings.Trim(word, "<>") == "" {
			at++ // the target may be an output file the command writes
			continue
		}
		flag, rest, eq := strings.Cut(word, "=")
		value := rest
		switch {
		case !eq && slices.Contains(testNameFlags, word) && at < len(words):
			flag, value = word, words[at]
			at++
		case !(eq && slices.Contains(testNameFlags, flag)):
			flag = ""
		}
		if flag != "" {
			kind := "test"
			if flag == "-run" && goTestRun(words) {
				kind = "gotest"
			}
			for _, piece := range testNamePieces(value) {
				out = append(out, target{kind, piece, flag})
			}
			continue
		}
		// A -flag=PATH word names its path after the equals sign.
		if name, value, eq := strings.Cut(word, "="); eq && strings.HasPrefix(name, "-") {
			word = value
		}
		// PathToken refuses ~, :, $ and = already; the rule says so outright.
		if strings.HasPrefix(word, "-") || strings.HasPrefix(word, "/") || strings.HasPrefix(word, "~") ||
			strings.HasPrefix(word, "..") || strings.Contains(word, "://") || strings.Contains(word, "$") ||
			strings.Contains(word, "=") {
			continue
		}
		bare := strings.TrimSuffix(word, "/...") // a recursive package pattern
		if bare == "." || bare == "./" || bare == "..." {
			continue // the root (PathToken refuses these too)
		}
		if path, ok := paths.PathToken(bare, topLevel); ok {
			out = append(out, target{"path", word, path})
		}
	}
	return out
}

// testNamePieces returns the literal test names in a filter value, or none
// when any piece is a pattern. A leading ^ and a trailing $ are dropped;
// | separates names and a / starts a Go subtest. In each piece a leading or
// trailing * is dropped, since it is a plain substring match; an inner * makes
// the value a pattern. A piece that is not a plain identifier holding a letter
// (which includes one with an inner *) means the value is a regex, wildcard or
// spaced pattern, which is not judged.
func testNamePieces(value string) []string {
	var pieces []string
	value = strings.TrimSuffix(strings.TrimPrefix(value, "^"), "$")
	for _, part := range strings.Split(value, "|") {
		piece, _, _ := strings.Cut(part, "/")
		piece = strings.Trim(piece, "*")
		if !testName.MatchString(piece) || !strings.ContainsFunc(piece, func(r rune) bool {
			return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		}) {
			return nil
		}
		pieces = append(pieces, piece)
	}
	return pieces
}

// declaredTests returns the names of the Test, Fuzz and Example functions, methods
// included, that the _test.go files under root declare. A file that does not
// parse declares none, as stringLists reads it.
func declaredTests(root string) []string {
	var names []string
	for _, rel := range refs.WalkFiles(root) {
		if !strings.HasSuffix(rel, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), filepath.Join(root, filepath.FromSlash(rel)), nil, parser.SkipObjectResolution)
		if err != nil {
			continue
		}
		for _, decl := range parsed.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			if name := fn.Name.Name; strings.HasPrefix(name, "Test") || strings.HasPrefix(name, "Fuzz") || strings.HasPrefix(name, "Example") {
				names = append(names, name)
			}
		}
	}
	return names
}

// resolve makes path absolute and resolves the symlinks of the part of it that
// exists, as Python's Path.resolve().
func resolve(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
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

// exists reports whether path, resolved under root, stays inside it and
// exists.
func exists(root, path string) bool {
	full := resolve(filepath.Join(root, path))
	rel, err := filepath.Rel(root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	_, err = os.Stat(full)
	return err == nil
}

// namedBy reports whether a Files path is path, sits below it, or is a
// directory path sits under.
func namedBy(path string, named []string) bool {
	path = strings.TrimRight(path, "/")
	for _, name := range named {
		name = strings.TrimRight(name, "/")
		if path == name || strings.HasPrefix(name, path+"/") || strings.HasPrefix(path, name+"/") {
			return true
		}
	}
	return false
}

// heldInTree returns the names some file under root holds, in one walk that
// stops when all are found.
func heldInTree(root string, names map[string]bool) map[string]bool {
	missing := map[string][]byte{}
	for name := range names {
		missing[name] = []byte(name)
	}
	held := map[string]bool{}
	for _, rel := range refs.WalkFiles(root) {
		if len(missing) == 0 {
			break
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			continue
		}
		for name, needle := range missing {
			if bytes.Contains(data, needle) {
				held[name] = true
				delete(missing, name)
			}
		}
	}
	return held
}

// CheckLineTargets returns the advisory lines for live slices whose Check
// commands name what the tree does not hold. Three kinds, each of which exits 0
// or fails for the wrong reason before round 1: a project path argument that
// does not exist under the root; a -run name of a go test run with no -bench
// word that no test, fuzz or example function in a _test.go file under the root
// contains (go test -run matches only those functions, so a file that merely
// mentions the name does not count); and a literal -run or -k test name of any
// other command that no file in the tree holds. A path the slice's
// files_section names (or a directory above or below one it names) and a name
// its Failing tests section holds are what the slice will create, so they are
// exempt, as is a go test name that some declared function name contains. Commands
// are parsed, never run; a line marked [AFTER LAND] is skipped, and a regex or
// spaced test pattern is not judged. A missing path the root .gitignore ignores
// (see ignoredByRoot) is a setup gap, not a wrong path: it gets the setup-gap
// line, unless a trailing-slash pattern ignores the directory that holds it and that directory exists. Lines come in item order, then word
// order, once per item, kind and word. The tree is walked at most once for the
// names a file holds and at most once for the declared test functions.
func CheckLineTargets(st *store.State, itemIDs []string) ([]string, error) {
	cfg := st.Config
	skip := skipStatuses(st)
	root := resolve(st.Root)
	var topLevel []string
	haveTop := false
	type finding struct{ id, kind, word, detail, command string }
	var found []finding
	unresolved := map[string]bool{}
	var declared []string
	haveDeclared := false
	for _, id := range itemIDs {
		item, sl, check, err := checkSection(st, id, skip)
		if err != nil {
			return nil, err
		}
		if item == nil || check == nil {
			continue
		}
		if !haveTop {
			if topLevel, err = queries.TopLevel(st.Root); err != nil {
				return nil, err
			}
			haveTop = true
		}
		var named []string
		if cfg.FilesSection != "" {
			if named, err = queries.ItemPaths(st, id, topLevel); err != nil {
				return nil, err
			}
		}
		failingBody := ""
		if failing := sl.Section("Failing tests"); failing != nil {
			failingBody = failing.Body
		}
		seen := map[[2]string]bool{}
		for _, command := range checkCommands(check.Body, false) {
			commands, err := ShellCommands(command)
			if err != nil {
				continue // unbalanced quotes: not a command to read
			}
			for _, words := range commands {
				for _, t := range targets(words, topLevel) {
					key := [2]string{t.kind, t.word}
					if seen[key] {
						continue
					}
					seen[key] = true
					if t.kind == "path" {
						if exists(root, t.detail) || namedBy(t.detail, named) {
							continue
						}
					} else if strings.Contains(failingBody, t.word) {
						continue
					} else if t.kind == "gotest" {
						if !haveDeclared {
							declared, haveDeclared = declaredTests(root), true
						}
						if slices.ContainsFunc(declared, func(name string) bool { return strings.Contains(name, t.word) }) {
							continue
						}
					} else {
						unresolved[t.word] = true
					}
					found = append(found, finding{id, t.kind, t.word, t.detail, command})
				}
			}
		}
	}
	var held map[string]bool
	if len(unresolved) > 0 {
		held = heldInTree(st.Root, unresolved)
	}
	var lines []string
	for _, f := range found {
		switch {
		case f.kind == "path" && ignoredByRoot(root, f.detail):
			if dir := path.Dir(path.Clean(f.detail)); !strings.HasSuffix(f.detail, "/") && dir != "." &&
				ignoredDirByRoot(root, dir) && exists(root, dir) {
				continue // a directory pattern ignores the directory that holds it and it exists, so the command writes it
			}
			lines = append(lines, f.id+" / Check: "+f.word+" is ignored by the root .gitignore and does not exist yet (in `"+f.command+"`); "+
				"this is a setup gap, so create the directory before the command runs")
		case f.kind == "path":
			tail := ""
			if cfg.FilesSection != "" {
				tail = ", or name it in " + cfg.FilesSection + " if the slice creates it"
			}
			lines = append(lines, f.id+" / Check: "+f.word+" does not exist in the tree (in `"+f.command+"`); fix the path"+tail)
		case f.kind == "gotest":
			lines = append(lines, f.id+" / Check: no test function in a _test.go file matches "+f.word+" for -run (in `"+f.command+"`); "+
				"a runner that matches no test exits 0, so fix the name or name the test in Failing tests")
		case !held[f.word]:
			lines = append(lines, f.id+" / Check: no file in the tree holds "+f.word+" for "+f.detail+" (in `"+f.command+"`); "+
				"a runner that matches no test exits 0, so fix the name or name the test in Failing tests")
		}
	}
	return lines, nil
}

// unjudgedSpan reports whether a backticked span of Check text is not read as
// a command (adj 16): the [HUMAN CHECK] tag alone, a lone all-caps name with an
// underscore (an env var name), or a text starting with a dash (a flag span
// such as -I -B). text is the span's stripped text.
func unjudgedSpan(text string) bool {
	if text == humanCheck || strings.HasPrefix(text, "-") {
		return true
	}
	return lonelyKey.MatchString(text) && strings.Contains(text, "_") &&
		strings.ContainsFunc(text, func(r rune) bool { return r >= 'A' && r <= 'Z' })
}

// CheckLineCommands returns the advisory lines for live slices whose Check
// commands start with something no shell runs. A relay runs each backticked
// span and each code line of Check as a command, so a span that quotes a key,
// flag, file name or placeholder holds or fails the run. A backticked span is
// not judged when it is the [HUMAN CHECK] tag alone, a lone all-caps name with
// an underscore, or starts with a dash (unjudgedSpan); a fenced code line is
// judged all the same, even when its text repeats such a span. The spans of an
// Acceptance block (a line starting with
// an Acceptance label and the lines after it up to a blank line) are prose and
// are not judged. Every other line is read, [HUMAN CHECK] and [AFTER LAND]
// included, so the other spans on a [HUMAN CHECK] line are judged; a code line
// starting with # is a shell comment and is skipped, and a text with unbalanced
// quotes is not judged. Leading NAME=value words are skipped; the next word is
// judged by notACommand. Lines come in item order, then command and word order,
// once per item and word.
func CheckLineCommands(st *store.State, itemIDs []string) ([]string, error) {
	skip := skipStatuses(st)
	var lines []string
	for _, id := range itemIDs {
		item, _, check, err := checkSection(st, id, skip)
		if err != nil {
			return nil, err
		}
		if item == nil || check == nil {
			continue
		}
		comments := map[string]bool{}
		for _, l := range FenceLines(check.Body) {
			if l.Kind == "code" && strings.HasPrefix(pytext.Strip(l.Text), "#") {
				comments[pytext.Strip(l.Text)] = true
			}
		}
		seen := map[string]bool{}
		for _, c := range checkCommandSpans(check.Body, true) {
			command := c.text
			if comments[command] {
				continue
			}
			if c.span && unjudgedSpan(pytext.Strip(command)) {
				continue
			}
			commands, err := ShellCommands(command)
			if err != nil {
				continue // unbalanced quotes: not a command to read
			}
			for _, words := range commands {
				at := 0
				for at < len(words) && assignment.MatchString(words[at]) {
					at++
				}
				if at == len(words) {
					continue // only assignments
				}
				word := words[at]
				if seen[word] || !notACommand(word) {
					continue
				}
				seen[word] = true
				lines = append(lines, id+" / Check: "+word+" is not a command (in `"+command+"`); each backticked "+
					"span and code line in Check is run as a command, so write keys, flags and file "+
					"names in plain words")
			}
		}
	}
	return lines, nil
}

// CheckLineMultiCommand returns the advisory lines for live slices whose Check
// holds a text line with two or more backticked spans. A runner such as ork
// runs only the first span of a line, so the others never run. Fenced lines
// and the lines of an Acceptance block are not judged. A line whose text
// repeats within one item is reported once. Lines come in item order, then
// line order.
func CheckLineMultiCommand(st *store.State, itemIDs []string) ([]string, error) {
	skip := skipStatuses(st)
	var out []string
	for _, id := range itemIDs {
		item, _, check, err := checkSection(st, id, skip)
		if err != nil {
			return nil, err
		}
		if item == nil || check == nil {
			continue
		}
		lines := FenceLines(check.Body)
		acceptance := acceptanceBlock(lines)
		seen := map[string]bool{}
		for n, l := range lines {
			if l.Kind != "text" || acceptance[n] || seen[l.Text] {
				continue
			}
			if _, ok := plainBashCommand(l.Text); ok {
				continue
			}
			spans := backtickSpan.FindAllString(l.Text, -1)
			if len(spans) < 2 {
				continue
			}
			seen[l.Text] = true
			out = append(out, id+" / Check: a line holds "+strconv.Itoa(len(spans))+" backticked commands ("+
				strings.Join(spans, ", ")+"); a runner such as ork runs only the first, so give each command its own line")
		}
	}
	return out, nil
}

// mainBaseNames are the names CheckLineMainBase takes for a main branch.
var mainBaseNames = []string{"main", "master", "origin/main", "origin/master"}

// CheckLineMainBase returns the advisory lines for live slices whose Check
// holds a git diff against a main branch name (S102). Such a gate compares the
// branch with the current main, so commits main gains after the branch point
// show up and the gate fails once main moves on; main...HEAD diffs against the
// merge base. A command counts when its first word after leading NAME=value
// words is git, the words after git and any -C DIR pairs start with diff, and a
// later word before a -- word is a name in mainBaseNames or a name followed by
// two dots and a word not starting with a dot (so main...HEAD is not flagged).
// Commands are read as CheckLineCommands reads them. Lines come in item order,
// then command order, once per command.
func CheckLineMainBase(st *store.State, itemIDs []string) ([]string, error) {
	skip := skipStatuses(st)
	var lines []string
	for _, id := range itemIDs {
		item, _, check, err := checkSection(st, id, skip)
		if err != nil {
			return nil, err
		}
		if item == nil || check == nil {
			continue
		}
		seen := map[string]bool{}
		for _, command := range checkCommands(check.Body, true) {
			if seen[command] {
				continue
			}
			commands, err := ShellCommands(command)
			if err != nil {
				continue // unbalanced quotes: not a command to read
			}
			for _, words := range commands {
				if name := mainBaseName(words); name != "" {
					seen[command] = true
					lines = append(lines, id+" / Check: `"+command+"` diffs against "+name+" by name, so commits "+name+
						" gains after the branch point show up; diff against the merge base instead ("+name+"...HEAD)")
					break
				}
			}
		}
	}
	return lines, nil
}

// mainBaseName returns the main branch name a git diff command's words compare
// against, or "" when the command is not such a diff.
func mainBaseName(words []string) string {
	at := 0
	for at < len(words) && assignment.MatchString(words[at]) {
		at++
	}
	if at == len(words) || words[at] != "git" {
		return ""
	}
	at++
	for at < len(words) && words[at] == "-C" {
		at += 2
	}
	if at >= len(words) || words[at] != "diff" {
		return ""
	}
	for _, word := range words[at+1:] {
		if word == "--" {
			break
		}
		for _, name := range mainBaseNames {
			if word == name {
				return name
			}
			if rest, ok := strings.CutPrefix(word, name+".."); ok && !strings.HasPrefix(rest, ".") {
				return name
			}
		}
	}
	return ""
}

// goTestRun reports whether words are a go test run with no -bench word (-bench
// or -bench=...). A -bench run commonly names a -run pattern meant to match
// nothing, so it is not judged as one. The words are read as mainBaseName reads
// a git command.
func goTestRun(words []string) bool {
	at := 0
	for at < len(words) && assignment.MatchString(words[at]) {
		at++
	}
	if at == len(words) || words[at] != "go" {
		return false
	}
	at++
	for at < len(words) && words[at] == "-C" {
		at += 2
	}
	if at >= len(words) || words[at] != "test" {
		return false
	}
	for _, word := range words[at+1:] {
		if word == "-bench" || strings.HasPrefix(word, "-bench=") {
			return false
		}
	}
	return true
}

// notACommand reports whether word, the first word of a command, is shaped
// like a key, flag or file name. A shell builtin or keyword and a word holding
// a slash are not judged; a word starting with a dash always is. Any other
// word is flagged only when it has a non-command shape (a character outside
// letters, digits and ._+-, an underscore, a dot before a non-numeric suffix,
// or letters with no lowercase one) and is not on PATH, so PATH can only
// withhold the warning, never cause it.
func notACommand(word string) bool {
	if shellWords[word] || strings.Contains(word, "/") {
		return false
	}
	if strings.HasPrefix(word, "-") {
		return true
	}
	shaped := !commandChars.MatchString(word) || strings.Contains(word, "_")
	if !shaped && strings.Contains(word, ".") {
		suffix := word[strings.LastIndex(word, ".")+1:]
		shaped = suffix == "" || strings.Trim(suffix, "0123456789") != ""
	}
	if !shaped {
		hasAlpha := strings.ContainsFunc(word, func(r rune) bool { return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') })
		hasLower := strings.ContainsFunc(word, func(r rune) bool { return r >= 'a' && r <= 'z' })
		shaped = hasAlpha && !hasLower
	}
	if !shaped {
		return false
	}
	_, err := exec.LookPath(word)
	return err != nil
}

// UnspecifiedWarnings returns one advisory line per open or started slice with
// an empty required section. The test is queries.LiveSpecGaps, the one next
// skips on. A placeholder Failing tests section is left to VagueAcceptance, so
// one gap never gets two lines.
func UnspecifiedWarnings(st *store.State) ([]string, error) {
	var lines []string
	for n := range st.Index.Items {
		item := &st.Index.Items[n]
		empty, _, err := queries.LiveSpecGaps(st, item)
		if err != nil {
			return nil, err
		}
		if len(empty) > 0 {
			lines = append(lines, item.ID+" / "+strings.Join(empty, ", ")+": empty; next skips it as unspecified until filled "+
				"with slicer edit "+item.ID+" --section NAME")
		}
	}
	return lines, nil
}

// ReadyUnsizedWarnings returns one advisory line per live item that is ready
// and lacks a size or an effort, naming only the missing fields and the set
// command. A size is missing when it is nil or the empty text: a loaded item
// with no size key holds the empty text, not nil.
func ReadyUnsizedWarnings(st *store.State) ([]string, error) {
	skip := skipStatuses(st)
	var lines []string
	for n := range st.Index.Items {
		item := &st.Index.Items[n]
		if skip[item.Status] {
			continue
		}
		ready, err := queries.ReadyState(st, item)
		if err != nil {
			return nil, err
		}
		if ready != true {
			continue
		}
		var missing, flags []string
		if item.Size == nil || item.Size == jsonio.String("") {
			missing = append(missing, "size")
			flags = append(flags, "--size SIZE")
		}
		if item.Effort == nil {
			missing = append(missing, "effort")
			flags = append(flags, "--effort 1-3")
		}
		if len(missing) > 0 {
			lines = append(lines, item.ID+" / ready but has no "+strings.Join(missing, ", ")+"; set them with slicer set "+
				item.ID+" "+strings.Join(flags, " "))
		}
	}
	return lines, nil
}

// goTestNames returns the Go test names the backticked spans of a Failing
// tests body give, each once, in span order. It mirrors failingTestNames for Go:
// a span counts when its last dotted part is an identifier starting with Test.
func goTestNames(body string) []string {
	var names []string
	for _, span := range backtickSpan.FindAllString(body, -1) {
		inner := pytext.Strip(span[1 : len(span)-1])
		name := inner[strings.LastIndex(inner, ".")+1:]
		if strings.HasPrefix(name, "Test") && isIdentifier(name) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// FailingTestExistsWarnings returns one advisory line per Go test name that an
// open slice's Failing tests names and a _test.go file under the root already
// declares, in item order, then order of appearance in Failing tests. Only open
// slices are judged; the other statuses keep their history (adj 34). The
// declared names are read once, and only when some open slice names a Go test.
func FailingTestExistsWarnings(st *store.State) ([]string, error) {
	var declared map[string]bool
	var lines []string
	for n := range st.Index.Items {
		item := &st.Index.Items[n]
		if item.Status != st.Config.OpenStatus {
			continue
		}
		sl, ok, err := st.Slices.Get(item.ID)
		if err != nil {
			return nil, err
		}
		if !ok || sl.Section("Failing tests") == nil {
			continue
		}
		names := goTestNames(sl.Section("Failing tests").Body)
		if len(names) == 0 {
			continue
		}
		if declared == nil {
			declared = map[string]bool{}
			for _, name := range declaredTests(resolve(st.Root)) {
				declared[name] = true
			}
		}
		for _, name := range names {
			if declared[name] {
				lines = append(lines, item.ID+" / Failing tests: "+name+
					" already exists as a test in the tree; name a new test or drop it from Failing tests")
			}
		}
	}
	return lines, nil
}

// FailingTestFileWarnings returns advisory lines for live slices whose Failing
// tests and Files sections disagree about test files, only when files_section is
// set and the slice has both sections.
//
// By review the implementer has written the tests, so a slice in review_status
// or reviewing_status gets one line per Go test name that no listed, existing
// regular _test.go file holds as `func NAME(`, and none when it lists no such
// file; each file is read once.
//
// Before review the test may not exist yet, so other live slices are judged by
// spec only: see unlistedTestFiles.
//
// Done and retired slices are not judged. Lines come in item order, then order
// of appearance in Failing tests.
func FailingTestFileWarnings(st *store.State) ([]string, error) {
	cfg := st.Config
	if cfg.FilesSection == "" {
		return nil, nil
	}
	skip := skipStatuses(st)
	root := resolve(st.Root)
	var topLevel []string
	haveTop := false
	contents := map[string]string{}
	var lines []string
	for n := range st.Index.Items {
		item := &st.Index.Items[n]
		if skip[item.Status] {
			continue
		}
		sl, ok, err := st.Slices.Get(item.ID)
		if err != nil {
			return nil, err
		}
		if !ok || sl.Section("Failing tests") == nil || sl.Section(cfg.FilesSection) == nil {
			continue
		}
		if !haveTop {
			if topLevel, err = queries.TopLevel(st.Root); err != nil {
				return nil, err
			}
			haveTop = true
		}
		named, err := queries.ItemPaths(st, item.ID, topLevel)
		if err != nil {
			return nil, err
		}
		if (cfg.ReviewStatus == "" || item.Status != cfg.ReviewStatus) &&
			(cfg.ReviewingStatus == "" || item.Status != cfg.ReviewingStatus) {
			lines = append(lines, unlistedTestFiles(item.ID, sl.Section("Failing tests").Body, named, topLevel)...)
			continue
		}
		var files []string
		for _, p := range named {
			if !strings.HasSuffix(p, "_test.go") || slices.Contains(files, p) || !exists(root, p) {
				continue
			}
			text, read := contents[p]
			if !read {
				full := resolve(filepath.Join(root, filepath.FromSlash(p)))
				data, err := os.ReadFile(full) // a directory fails here too
				if err != nil {
					continue
				}
				text = string(data)
				contents[p] = text
			}
			files = append(files, p)
		}
		if len(files) == 0 {
			continue
		}
		for _, name := range goTestNames(sl.Section("Failing tests").Body) {
			defined := false
			for _, p := range files {
				if strings.Contains(contents[p], "func "+name+"(") {
					defined = true
					break
				}
			}
			if !defined {
				lines = append(lines, item.ID+" / Failing tests: "+name+" is not defined in the Files test file(s) "+
					strings.Join(files, ", ")+"; fix the name or the Files entry")
			}
		}
	}
	return lines, nil
}

// unlistedTestFiles judges a slice before review: one line per backticked
// _test.go path of its Failing tests body that files does not hold. When that
// gives no line, a body naming a Go test while files holds no _test.go path
// gets one line, for its first name.
func unlistedTestFiles(id, failing string, files, topLevel []string) []string {
	isTestFile := func(p string) bool { return strings.HasSuffix(p, "_test.go") }
	var lines []string
	for _, p := range paths.Extract(failing, topLevel) {
		if isTestFile(p) && !slices.Contains(files, p) {
			lines = append(lines, id+" / Failing tests: "+p+" is not listed in Files; add it to Files")
		}
	}
	if len(lines) > 0 || slices.ContainsFunc(files, isTestFile) {
		return lines
	}
	if names := goTestNames(failing); len(names) > 0 {
		lines = append(lines, id+" / Failing tests: "+names[0]+" has no _test.go file in Files; add the test file to Files")
	}
	return lines
}

// ImplementDependencyWarnings returns one advisory line per live slice whose
// Implement section names another live item's id as a whole word (case
// sensitive, not beside a letter, digit or _) when the slice does not reach
// that item through depends_on. Other sections are not judged, nor is the
// slice's own id. Lines come in item order, then in order of appearance.
func ImplementDependencyWarnings(st *store.State) ([]string, error) {
	skip := skipStatuses(st)
	var lines []string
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
		section := sl.Section("Implement")
		if section == nil {
			continue
		}
		body := section.Body
		type hit struct {
			pos int
			id  string
		}
		var hits []hit
		seen := map[string]bool{}
		for m := range st.Index.Items {
			other := &st.Index.Items[m]
			if other.ID == item.ID || skip[other.Status] || seen[other.ID] {
				continue
			}
			pos := wholeWord(body, other.ID)
			if pos < 0 {
				continue
			}
			seen[other.ID] = true
			if !graph.Reaches(st.Index, item.ID, other.ID) {
				hits = append(hits, hit{pos, other.ID})
			}
		}
		slices.SortStableFunc(hits, func(a, b hit) int { return a.pos - b.pos })
		for _, h := range hits {
			lines = append(lines, item.ID+" / Implement: names "+h.id+" but does not depend on it; record it with slicer set "+
				item.ID+" --depends-on "+h.id)
		}
	}
	return lines, nil
}

// implementEditVerbs are the eleven verbs that make a backticked path in an
// Implement line a file the step edits (adj 20).
var implementEditVerbs = []string{"add", "change", "edit", "update", "delete", "remove", "rename", "move", "merge", "write", "replace"}

// ImplementEditWarnings returns advisory lines for live slices whose Implement
// section orders an edit to a backticked path the slice does not cover. A line
// counts when it holds one of implementEditVerbs as a whole word, in any case;
// the whole line is searched. A path that the Not in this slice boundary names,
// or lies under, gives the boundary line even when Files lists it. Otherwise,
// when files_section is set and the slice's section of that name is not blank,
// a path that Files does not cover gives the Files line. Each path is judged
// once per slice. Lines come in item order, then in order of appearance.
func ImplementEditWarnings(st *store.State) ([]string, error) {
	cfg := st.Config
	skip := skipStatuses(st)
	var topLevel []string
	haveTop := false
	var lines []string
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
		section := sl.Section("Implement")
		if section == nil {
			continue
		}
		if !haveTop {
			if topLevel, err = queries.TopLevel(st.Root); err != nil {
				return nil, err
			}
			haveTop = true
		}
		filesBody := ""
		if cfg.FilesSection != "" {
			if files := sl.Section(cfg.FilesSection); files != nil {
				filesBody = files.Body
			}
		}
		checkFiles := pytext.Strip(filesBody) != ""
		var named []string
		if checkFiles {
			if named, err = queries.ItemPaths(st, item.ID, topLevel); err != nil {
				return nil, err
			}
		}
		boundary := paths.Extract(sl.Boundary, topLevel)
		var seen []string
		for _, line := range strings.Split(section.Body, "\n") {
			if !holdsImplementEditVerb(line) {
				continue
			}
			for _, p := range paths.Extract(line, topLevel) {
				if slices.Contains(seen, p) {
					continue
				}
				seen = append(seen, p)
				if underAnyPath(p, boundary) {
					lines = append(lines, item.ID+" / Implement: edits "+p+", which the Not in this slice boundary names; change the step or the boundary")
				} else if checkFiles && !namedBy(p, named) {
					lines = append(lines, item.ID+" / Implement: edits "+p+", which "+cfg.FilesSection+" does not list; add it to "+
						cfg.FilesSection+" or change the step")
				}
			}
		}
	}
	return lines, nil
}

// holdsImplementEditVerb reports whether line holds one of implementEditVerbs as
// a whole word, in any case.
func holdsImplementEditVerb(line string) bool {
	lower := strings.ToLower(line)
	return slices.ContainsFunc(implementEditVerbs, func(verb string) bool { return wholeWord(lower, verb) >= 0 })
}

// underAnyPath reports whether path is one of dirs or lies under one, a trailing
// slash ignored on both.
func underAnyPath(path string, dirs []string) bool {
	path = strings.TrimRight(path, "/")
	for _, dir := range dirs {
		dir = strings.TrimRight(dir, "/")
		if path == dir || strings.HasPrefix(path, dir+"/") {
			return true
		}
	}
	return false
}

// wholeWord returns the index of the first occurrence of word in text that has
// no letter, digit or _ on either side, or -1.
func wholeWord(text, word string) int {
	if word == "" {
		return -1
	}
	isWord := func(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
	for from := 0; ; {
		i := strings.Index(text[from:], word)
		if i < 0 {
			return -1
		}
		i += from
		end := i + len(word)
		before, _ := utf8.DecodeLastRuneInString(text[:i])
		after, _ := utf8.DecodeRuneInString(text[end:])
		if (i == 0 || !isWord(before)) && (end == len(text) || !isWord(after)) {
			return i
		}
		from = i + 1
	}
}

// FilesDirWarnings returns one advisory line per directory path (a files_section
// span ending in /) that does not exist under the project root. A line that says
// (new) is exempt, since the slice creates the directory, and so is a directory
// with another path of the same section below it. Files are not judged, and
// done and retired slices keep their history as written. Lines come in item
// order, then line order, each path once per slice.
func FilesDirWarnings(st *store.State) ([]string, error) {
	cfg := st.Config
	if cfg.FilesSection == "" {
		return nil, nil
	}
	skip := skipStatuses(st)
	root := resolve(st.Root)
	var topLevel []string
	haveTop := false
	var lines []string
	for n := range st.Index.Items {
		item := &st.Index.Items[n]
		sl, ok, err := st.Slices.Get(item.ID)
		if err != nil {
			return nil, err
		}
		var section *model.Section
		if ok {
			section = sl.Section(cfg.FilesSection)
		}
		if skip[item.Status] || section == nil || pytext.Strip(section.Body) == "" {
			continue
		}
		if !haveTop {
			if topLevel, err = queries.TopLevel(st.Root); err != nil {
				return nil, err
			}
			haveTop = true
		}
		all := paths.Extract(section.Body, topLevel)
		var seen []string
		for _, line := range strings.Split(section.Body, "\n") {
			if strings.Contains(line, "(new)") {
				continue
			}
			for _, p := range paths.Extract(line, topLevel) {
				if !strings.HasSuffix(p, "/") || slices.Contains(seen, p) || exists(root, p) {
					continue
				}
				below := false
				for _, other := range all {
					if other != p && strings.HasPrefix(other, p) {
						below = true
						break
					}
				}
				if below {
					continue
				}
				seen = append(seen, p)
				lines = append(lines, item.ID+" / "+cfg.FilesSection+": "+p+
					" does not exist in the tree; fix the path, or mark the line (new) if the slice creates it")
			}
		}
	}
	return lines, nil
}

// MergedScopeBoundaryWarnings returns one advisory line per item that a note
// of a live slice names while the slice's boundary still holds that item's
// title, or else its short title, in any case: the note merged that scope into
// the slice, so the boundary is out of date. Retracted notes and the slice's
// own id are not judged, nor are done and retired slices. Lines come in item
// order, then note order, then the order the note names the ids.
func MergedScopeBoundaryWarnings(st *store.State) ([]string, error) {
	skip := skipStatuses(st)
	var lines []string
	for n := range st.Index.Items {
		item := &st.Index.Items[n]
		if skip[item.Status] {
			continue
		}
		sl, ok, err := st.Slices.Get(item.ID)
		if err != nil {
			return nil, err
		}
		if !ok || pytext.Strip(sl.Boundary) == "" {
			continue
		}
		boundary := pytext.Casefold(sl.Boundary)
		for m := range item.NoteRecords {
			note := &item.NoteRecords[m]
			if note.Retracted() {
				continue
			}
			for _, id := range namedIDs(st.Index, note.Text) {
				if id == item.ID {
					continue
				}
				other := st.Index.Get(id)
				short, _ := other.ShortTitle.(jsonio.String)
				for _, text := range []string{other.Title, string(short)} {
					if text != "" && strings.Contains(boundary, pytext.Casefold(text)) {
						lines = append(lines, item.ID+` / Not in this slice: names "`+text+`", the scope of `+id+
							", which note "+note.ID+" merged into this slice; update the boundary")
						break
					}
				}
			}
		}
	}
	return lines, nil
}

// namedIDs returns the ids of the index items text names, each once, in order
// of first appearance. A range PREFIXN-PREFIXM names every item of that prefix
// numbered N to M, in number order. A dot, dash or _ at either end of a word is
// punctuation.
func namedIDs(index *model.Index, text string) []string {
	var out []string
	add := func(id string) {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	for _, word := range idRun.FindAllString(text, -1) {
		word = strings.Trim(word, "._-")
		prefix, from, to, ok := idRange(word)
		if !ok {
			if index.Get(word) != nil {
				add(word)
			}
			continue
		}
		type hit struct {
			number int
			id     string
		}
		var hits []hit
		for n := range index.Items {
			p, number, ok := splitID(index.Items[n].ID)
			if ok && p == prefix && number >= from && number <= to {
				hits = append(hits, hit{number, index.Items[n].ID})
			}
		}
		slices.SortStableFunc(hits, func(a, b hit) int { return a.number - b.number })
		for _, h := range hits {
			add(h.id)
		}
	}
	return out
}

// idRange reads word as PREFIXN-PREFIXM with one prefix. With N > M no number
// is in the range, so it names nothing.
func idRange(word string) (prefix string, from, to int, ok bool) {
	for at := range len(word) {
		if word[at] != '-' {
			continue
		}
		first, n, firstOK := splitID(word[:at])
		last, m, lastOK := splitID(word[at+1:])
		if firstOK && lastOK && first == last {
			return first, n, m, true
		}
	}
	return "", 0, 0, false
}

// splitID cuts an id into its prefix and the number it ends in.
func splitID(id string) (prefix string, number int, ok bool) {
	prefix = strings.TrimRight(id, "0123456789")
	number, err := strconv.Atoi(id[len(prefix):])
	return prefix, number, err == nil
}

// StaleListQuoteWarnings returns one advisory line per "..." quote in a live
// slice that ends a list whose last element has moved on. A quote is judged only
// against the path:N or path:N-M spans on its own text line, outside code
// fences. A missing file is CheckLineTargets' case, not this one's. Each file is
// read once. Lines come in item, section, line, then quote order.
func StaleListQuoteWarnings(st *store.State) ([]string, error) {
	skip := skipStatuses(st)
	root := resolve(st.Root)
	var topLevel []string
	haveTop := false
	contents := map[string][]string{}
	fileLines := func(path string) []string {
		all, read := contents[path]
		if !read {
			if exists(root, path) {
				if data, err := os.ReadFile(filepath.Join(root, path)); err == nil {
					all = strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
				}
			}
			contents[path] = all
		}
		return all
	}
	var lines []string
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
		if !haveTop {
			if topLevel, err = queries.TopLevel(st.Root); err != nil {
				return nil, err
			}
			haveTop = true
		}
		for _, section := range sl.Sections {
			for _, line := range FenceLines(section.Body) {
				if line.Kind != "text" {
					continue
				}
				spans := paths.AnchoredSpans(line.Text, topLevel)
				if len(spans) == 0 {
					continue
				}
				for _, m := range quoted.FindAllStringSubmatch(backtickSpan.ReplaceAllString(line.Text, " "), -1) {
					if warning, stale := staleListQuote(m[1], spans, fileLines); stale {
						lines = append(lines, item.ID+" / "+section.Heading+": "+warning)
					}
				}
			}
		}
	}
	return lines, nil
}

// staleListQuote returns the warning for quote when no line that spans cite
// holds it and one holds its head, the text through the last list separator,
// followed by another last element. The first such span is named.
func staleListQuote(quote string, spans []paths.AnchoredSpan, fileLines func(string) []string) (string, bool) {
	cut := 0
	for _, separator := range []string{", ", " and ", " or "} {
		if at := strings.LastIndex(quote, separator); at >= 0 {
			cut = max(cut, at+len(separator))
		}
	}
	head, tail := quote[:cut], quote[cut:]
	if cut == 0 || pytext.Strip(tail) == "" {
		return "", false
	}
	warning := ""
	for _, span := range spans {
		all := fileLines(span.Path)
		from, to := max(span.From, 1), min(span.To, len(all))
		if from > to {
			continue
		}
		cited := all[from-1 : to]
		if slices.ContainsFunc(cited, func(line string) bool { return strings.Contains(line, quote) }) {
			return "", false
		}
		if warning != "" {
			continue
		}
		for _, line := range cited {
			_, rest, found := strings.Cut(line, head)
			if !found {
				continue
			}
			if end := strings.IndexAny(rest, "\"`"); end >= 0 {
				rest = rest[:end]
			}
			if now := pytext.Strip(rest); now != "" && now != tail {
				at := span.Path + ":" + strconv.Itoa(span.From)
				if span.To != span.From {
					at += "-" + strconv.Itoa(span.To)
				}
				warning = `"` + quote + `" ends a list with "` + tail + `", but ` + at + ` reads "` + now +
					`" there; update the quote or the anchor`
			}
			break
		}
	}
	return warning, warning != ""
}

// NoteSpecDriftWarnings returns one advisory line per test name that a note of
// a live slice carries and its Failing tests section does not list, and per
// configured scope word, in any case, that a note holds and Implement does not.
// Each half is judged only when its section has text; retracted notes are not
// judged, nor are done and retired slices. Lines come in item order, then note
// order, test names before scope words.
func NoteSpecDriftWarnings(st *store.State) ([]string, error) {
	skip := skipStatuses(st)
	var lines []string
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
		var failing, implement string
		if s := sl.Section("Failing tests"); s != nil {
			failing = pytext.Strip(s.Body)
		}
		if s := sl.Section("Implement"); s != nil {
			implement = pytext.Casefold(pytext.Strip(s.Body))
		}
		listed := testIdentifiers(failing)
		for m := range item.NoteRecords {
			note := &item.NoteRecords[m]
			if note.Retracted() {
				continue
			}
			if failing != "" {
				for _, name := range testIdentifiers(note.Text) {
					if !slices.Contains(listed, name) {
						lines = append(lines, item.ID+" / Failing tests: note "+note.ID+" names "+name+
							", which the section does not list; update it")
					}
				}
			}
			if implement != "" {
				text := pytext.Casefold(note.Text)
				for _, word := range st.Config.ScopeWords {
					if folded := pytext.Casefold(word); strings.Contains(text, folded) && !strings.Contains(implement, folded) {
						lines = append(lines, item.ID+" / Implement: note "+note.ID+` says "`+word+
							`", which the section does not mention; widen it`)
					}
				}
			}
		}
	}
	return lines, nil
}

// testIdentifiers returns the test names text holds, backticked or not, each
// once, in order of first appearance. As in failingTestNames, the last dotted
// part of a word counts. In prose it must be Test or test followed by something
// other than a lowercase letter, so "tests" and "Testing" are not names.
func testIdentifiers(text string) []string {
	var names []string
	for _, word := range dottedWord.FindAllString(text, -1) {
		word = strings.Trim(word, ".")
		name := word[strings.LastIndex(word, ".")+1:]
		rest, ok := strings.CutPrefix(name, "Test")
		if !ok {
			rest, ok = strings.CutPrefix(name, "test")
		}
		next, size := utf8.DecodeRuneInString(rest)
		if ok && size > 0 && !unicode.IsLower(next) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// FilesAnchorWarnings returns one advisory line per live slice's files_section
// span whose anchor drops its path. paths.BadAnchors decides which spans: a
// comma list of ranges or :LINE:COL names no path, so that path is missing
// from the item's paths without a word. Done and retired slices keep their
// history as written. The project root is listed at most once, and only when
// some section has text to read. Lines come in item order, then span order.
func FilesAnchorWarnings(st *store.State) ([]string, error) {
	cfg := st.Config
	if cfg.FilesSection == "" {
		return nil, nil
	}
	skip := skipStatuses(st)
	var topLevel []string
	haveTop := false
	var lines []string
	for n := range st.Index.Items {
		item := &st.Index.Items[n]
		sl, ok, err := st.Slices.Get(item.ID)
		if err != nil {
			return nil, err
		}
		var section *model.Section
		if ok {
			section = sl.Section(cfg.FilesSection)
		}
		if skip[item.Status] || section == nil || pytext.Strip(section.Body) == "" {
			continue
		}
		if !haveTop {
			if topLevel, err = queries.TopLevel(st.Root); err != nil {
				return nil, err
			}
			haveTop = true
		}
		for _, a := range paths.BadAnchors(section.Body, topLevel) {
			lines = append(lines, item.ID+" / "+cfg.FilesSection+": "+a.Span+" has an anchor that is not :N or :N-M, "+
				"so "+a.Path+" is not in the item's paths; cite one range per span, such as "+a.Path+":N-M")
		}
	}
	return lines, nil
}

// ListCopyWarnings returns one advisory line per test file that holds a literal
// copy of a Go list a live slice changes: Implement backticks the name, a
// non-test .go file of files_section declares it as a package-level var of
// string literals, and a _test.go file beside that file, which files_section
// does not name, has two of the elements on one line. Lines come in item order,
// then the order Implement names the lists, then test file path order. Each
// source file and directory is read once.
func ListCopyWarnings(st *store.State) ([]string, error) {
	cfg := st.Config
	if cfg.FilesSection == "" {
		return nil, nil
	}
	skip := skipStatuses(st)
	root := resolve(st.Root)
	var topLevel []string
	haveTop := false
	lists := map[string]map[string][]string{} // source path: list name: literals
	tests := map[string]map[string]string{}   // directory: test file path: content
	var lines []string
	for n := range st.Index.Items {
		item := &st.Index.Items[n]
		if skip[item.Status] {
			continue
		}
		sl, ok, err := st.Slices.Get(item.ID)
		if err != nil {
			return nil, err
		}
		if !ok || sl.Section("Implement") == nil {
			continue
		}
		names := backtickedIdentifiers(sl.Section("Implement").Body)
		if len(names) == 0 {
			continue
		}
		if !haveTop {
			if topLevel, err = queries.TopLevel(st.Root); err != nil {
				return nil, err
			}
			haveTop = true
		}
		named, err := queries.ItemPaths(st, item.ID, topLevel)
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			sources := map[string]string{} // test file path: the list's source
			for _, p := range named {
				if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || !exists(root, p) {
					continue
				}
				if _, read := lists[p]; !read {
					lists[p] = stringLists(filepath.Join(root, filepath.FromSlash(p)))
				}
				literals := lists[p][name]
				if literals == nil {
					continue
				}
				dir := path.Dir(p)
				if _, read := tests[dir]; !read {
					tests[dir] = testFiles(root, dir)
				}
				for test, text := range tests[dir] {
					if _, found := sources[test]; !found && !slices.Contains(named, test) && holdsCopy(text, literals) {
						sources[test] = p
					}
				}
			}
			for _, test := range slices.Sorted(maps.Keys(sources)) {
				lines = append(lines, item.ID+" / Implement: changes "+name+" ("+sources[test]+"), and "+test+
					" holds a literal copy of it; add "+test+" to "+cfg.FilesSection)
			}
		}
	}
	return lines, nil
}

// backtickedIdentifiers returns the Go identifiers body backticks, each once, in
// order of first appearance.
func backtickedIdentifiers(body string) []string {
	var names []string
	for _, span := range backtickSpan.FindAllString(body, -1) {
		if name := span[1 : len(span)-1]; isIdentifier(name) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// stringLists returns each package-level var of one Go file whose value is a
// composite literal of string literals, with its elements as stringLiterals
// gives them. A file that does not parse has none.
func stringLists(file string) map[string][]string {
	parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	lists := map[string][]string{}
	for _, decl := range parsed.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.VAR {
			continue
		}
		for _, spec := range gen.Specs {
			value := spec.(*ast.ValueSpec)
			if len(value.Names) != len(value.Values) {
				continue
			}
			for n, name := range value.Names {
				if literals := stringLiterals(value.Values[n]); literals != nil {
					lists[name.Name] = literals
				}
			}
		}
	}
	return lists
}

// stringLiterals returns the distinct elements of a composite literal of string
// literals, each as a double-quoted Go string literal, or nil for any other
// expression.
func stringLiterals(expr ast.Expr) []string {
	composite, ok := expr.(*ast.CompositeLit)
	if !ok {
		return nil
	}
	var literals []string
	for _, element := range composite.Elts {
		basic, ok := element.(*ast.BasicLit)
		if !ok || basic.Kind != token.STRING {
			return nil
		}
		text, _ := strconv.Unquote(basic.Value) // a parsed literal unquotes
		if literal := strconv.Quote(text); !slices.Contains(literals, literal) {
			literals = append(literals, literal)
		}
	}
	return literals
}

// testFiles returns the content of each readable _test.go file of dir, a slash
// path under root, keyed by its path from root.
func testFiles(root, dir string) map[string]string {
	full := filepath.Join(root, filepath.FromSlash(dir))
	entries, err := os.ReadDir(full)
	if err != nil {
		return nil
	}
	files := map[string]string{}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		if data, err := os.ReadFile(filepath.Join(full, e.Name())); err == nil {
			files[path.Join(dir, e.Name())] = string(data)
		}
	}
	return files
}

// holdsCopy reports whether one line of text holds two of the literals.
func holdsCopy(text string, literals []string) bool {
	for _, line := range strings.Split(text, "\n") {
		held := 0
		for _, literal := range literals {
			if strings.Contains(line, literal) {
				held++
			}
		}
		if held >= 2 {
			return true
		}
	}
	return false
}
