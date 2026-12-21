package check

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/queries"
	"github.com/squalor-xyz/slicer-go/internal/store"
	"github.com/squalor-xyz/slicer-go/internal/unittestscan"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
)

// pySpace is Python's regular-expression \s for a str: every character
// str.isspace holds for.
const pySpace = `[\t-\r\x1c-\x20\x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}]`

var (
	// A test count a Check line states, such as "runs 4 tests" or "ran 1 test".
	// Go's \b and \d read ASCII only, where Python's read every Unicode word
	// character and decimal digit.
	countClaim = regexp.MustCompile(`(?i)\b(?:runs?|ran)` + pySpace + `+(\d+)` + pySpace + `+tests?\b`)
	// `changelog add ID`, then the text flag of that command. Python's \b
	// before `changelog` is checked by hand: see changelogAddQuoting.
	changelogAdd = regexp.MustCompile(`changelog` + pySpace + `+add` + pySpace + `+([A-Za-z0-9][A-Za-z0-9._-]*)`)
	// A spec line that opts out of the changelog entry, in any case.
	noChangelogEntry = regexp.MustCompile(`(?i)\b(?:no` + pySpace + `+changelog` + pySpace + `+entry|without` + pySpace + `+a` + pySpace +
		`+changelog` + pySpace + `+entry|skip` + pySpace + `+the` + pySpace + `+changelog|changelog` + pySpace + `+not` + pySpace + `+needed)\b`)
	textFlag = regexp.MustCompile(`--text(?:=|` + pySpace + `+)`)
)

// unittestValues maps each option of `python -m unittest [discover]` that takes
// a value to what it sets; unittestFlags change nothing that is selected.
var (
	unittestValues = map[string]string{
		"-k": "k", "-s": "s", "--start-directory": "s", "-t": "t", "--top-level-directory": "t",
		"-p": "p", "--pattern": "p", "--durations": "",
	}
	unittestFlags = []string{"-v", "-q", "-f", "-c", "-b", "--verbose", "--quiet", "--failfast", "--catch", "--buffer", "--locals"}
)

func isWordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) }

// leadEnds returns every index at which Python's _LEAD_PREFIX can end in
// line: a list marker (`-`, `*`, `+`, or digits and `.` or `)`) and white
// space, a bold marker, a backtick and `./`, each optional, in that order.
// The regular expression backtracks over each, so every length counts.
func leadEnds(line string) []int {
	ends := []int{0}
	extend := func(step func(at int) []int) {
		var next []int
		for _, at := range ends {
			next = append(next, at)
			for _, more := range step(at) {
				if !slices.Contains(next, more) {
					next = append(next, more)
				}
			}
		}
		ends = next
	}
	extend(func(at int) []int {
		marker := -1
		if at < len(line) && strings.IndexByte("-*+", line[at]) >= 0 {
			marker = at + 1
		} else {
			i := at
			for i < len(line) {
				r, size := utf8.DecodeRuneInString(line[i:])
				if !unicode.IsDigit(r) {
					break
				}
				i += size
			}
			if i > at && i < len(line) && (line[i] == '.' || line[i] == ')') {
				marker = i + 1
			}
		}
		if marker < 0 {
			return nil
		}
		out := []int{marker}
		for i := marker; i < len(line); {
			r, size := utf8.DecodeRuneInString(line[i:])
			if !pytext.IsSpace(r) {
				break
			}
			i += size
			out = append(out, i)
		}
		return out
	})
	for _, literal := range []string{"**", "`", "./"} {
		extend(func(at int) []int {
			if strings.HasPrefix(line[at:], literal) {
				return []int{at + len(literal)}
			}
			return nil
		})
	}
	return ends
}

// startsWithPath reports whether line leads with path: after an optional list
// marker, bold marker, backtick and `./`, and not followed by more of a name.
func startsWithPath(line, path string) bool {
	for _, at := range leadEnds(line) {
		rest, ok := strings.CutPrefix(line[at:], path)
		if !ok {
			continue
		}
		if rest == "" {
			return true
		}
		if r, _ := utf8.DecodeRuneInString(rest); !isWordRune(r) && !strings.ContainsRune("/.-", r) {
			return true
		}
	}
	return false
}

// singleQuoted reports whether line holds, at at, one single-quoted string
// with no apostrophe inside, closing where a value ends: before white space, a
// backtick, light punctuation or the line end.
func singleQuoted(line string, at int) bool {
	if at >= len(line) || line[at] != '\'' {
		return false
	}
	next := strings.IndexByte(line[at+1:], '\'')
	if next < 0 {
		return false
	}
	end := at + 1 + next + 1
	if end == len(line) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(line[end:])
	return pytext.IsSpace(r) || strings.ContainsRune("`.,;:)", r)
}

// changelogAddQuoting is Python's _changelog_add_quoting: how the lines quote
// `changelog add ITEM_ID --text`. The id must be the whole word after
// `changelog add`, in any case. Then the first --text after it, with = or
// white space, is read: a double quote is the first kind; a single quote not
// starting one apostrophe-free string that closes where a value ends is the
// second. Any other value is not judged. It returns the first line of each
// kind as written (doubleLine, apostropheLine), empty when no line is of that
// kind.
func changelogAddQuoting(id string, lines []string) (doubleLine, apostropheLine string) {
	want := pytext.Casefold(id)
	for _, line := range lines {
		changelogAddIDs(line, func(got string, end int) {
			if pytext.Casefold(got) != want {
				return
			}
			flag := textFlag.FindStringIndex(line[end:])
			if flag == nil {
				return
			}
			at := end + flag[1]
			switch {
			case strings.HasPrefix(line[at:], `"`):
				if doubleLine == "" {
					doubleLine = line
				}
			case strings.HasPrefix(line[at:], "'") && !singleQuoted(line, at):
				if apostropheLine == "" {
					apostropheLine = line
				}
			}
		})
	}
	return doubleLine, apostropheLine
}

// changelogAddIDs calls visit with the id as written and the index just after
// it, for each `changelog add ID` in line that starts at a word boundary.
func changelogAddIDs(line string, visit func(id string, end int)) {
	for pos := 0; pos <= len(line); {
		loc := changelogAdd.FindStringSubmatchIndex(line[pos:])
		if loc == nil {
			return
		}
		from := pos
		start, end := from+loc[0], from+loc[1]
		if r, _ := utf8.DecodeLastRuneInString(line[:start]); start > 0 && isWordRune(r) {
			pos = start + 1 // not at a word boundary
			continue
		}
		pos = end
		visit(line[from+loc[2]:from+loc[3]], end)
	}
}

// hasChangelogStep reports whether a line holds `changelog add ID` for id, in
// any case, with or without a --text flag.
func hasChangelogStep(id string, lines []string) bool {
	want := pytext.Casefold(id)
	found := false
	for _, line := range lines {
		changelogAddIDs(line, func(got string, _ int) {
			found = found || pytext.Casefold(got) == want
		})
	}
	return found
}

// unfenced returns the text of each line that is not a fence marker.
func unfenced(read []Line) []string {
	var out []string
	for _, l := range read {
		if l.Kind != "fence" {
			out = append(out, l.Text)
		}
	}
	return out
}

// otherChangelogDir reports whether a directory of path is named for a
// changelog and path is outside entriesDir. The directories are every part of
// a path ending in a slash, else every part but the last; the name matches
// case-insensitively.
func otherChangelogDir(path, entriesDir string) bool {
	bare := strings.TrimRight(path, "/")
	folders := strings.Split(bare, "/")
	if !strings.HasSuffix(path, "/") {
		folders = folders[:len(folders)-1]
	}
	if !slices.ContainsFunc(folders, func(f string) bool { return strings.Contains(pytext.Casefold(f), "changelog") }) {
		return false
	}
	return bare != entriesDir && !strings.HasPrefix(bare, entriesDir+"/")
}

// ChangelogSpecWarnings returns the advisory lines for live slices whose spec
// sends the changelog entry the wrong way. Only while changelog_path is set,
// since then a slice writes its entry with `slicer changelog add` instead of
// editing that file. Kinds: a text line that leads with changelog_path (a list
// marker, bold, backtick and `./` may come first); a files_section path in a
// missing directory named for a changelog that is not changelog_entries_dir; a
// `changelog add` line for the slice's own id whose --text value is
// double-quoted, or single-quoted with an apostrophe inside; a non-fence line
// that says the slice has no changelog entry ("no changelog entry", "without a
// changelog entry", "skip the changelog", "changelog not needed", any case); and
// the missing-step line of an Implement section with no `changelog add` line
// for the slice's own id. A path mid-line, another item's id and done or
// retired slices are not judged. Lines come in item order, then section order,
// then kind order, once per item, section and kind (the directory kind once per
// path), and the missing-step line last for its item.
func ChangelogSpecWarnings(st *store.State, itemIDs []string) ([]string, error) {
	return changelogWarnings(st, itemIDs, false)
}

// ChangelogStepWarnings returns only the opt-out and missing-step lines of
// ChangelogSpecWarnings, for `slicer start`. It applies the same gate and skip.
func ChangelogStepWarnings(st *store.State, itemIDs []string) ([]string, error) {
	return changelogWarnings(st, itemIDs, true)
}

// changelogWarnings is ChangelogSpecWarnings; with stepOnly it keeps only the
// opt-out and missing-step lines.
func changelogWarnings(st *store.State, itemIDs []string, stepOnly bool) ([]string, error) {
	cfg := st.Config
	if cfg.ChangelogPath == "" {
		return nil, nil
	}
	skip := skipStatuses(st)
	changelog := strings.ReplaceAll(cfg.ChangelogPath, `\`, "/")
	entriesDir := strings.Trim(strings.ReplaceAll(cfg.ChangelogEntriesDir, `\`, "/"), "/")
	root := resolve(st.Root)
	var topLevel []string
	haveTop := false
	var lines []string
	for _, id := range itemIDs {
		item := st.Index.Get(id)
		sl, ok, err := st.Slices.Get(id)
		if err != nil {
			return nil, err
		}
		if item == nil || !ok || skip[item.Status] {
			continue
		}
		entry := ops.EntryRel(cfg, id)
		var files *model.Section
		if cfg.FilesSection != "" {
			files = sl.Section(cfg.FilesSection)
		}
		optOut := false
		for n := range sl.Sections {
			section := &sl.Sections[n]
			where := id + " / " + section.Heading
			read := FenceLines(section.Body)
			if !stepOnly {
				for _, l := range read {
					if l.Kind == "text" && startsWithPath(l.Text, changelog) {
						lines = append(lines, where+": a line starts with "+changelog+" as a file to edit; this project writes "+
							"changelog entries one file per slice, so name "+entry+" (written by slicer "+
							"changelog add "+id+") instead")
						break
					}
				}
				if section == files {
					if !haveTop {
						if topLevel, err = queries.TopLevel(st.Root); err != nil {
							return nil, err
						}
						haveTop = true
					}
					named, err := queries.ItemPaths(st, id, topLevel)
					if err != nil {
						return nil, err
					}
					for _, path := range named {
						if otherChangelogDir(path, entriesDir) && !exists(root, path) {
							lines = append(lines, where+": "+path+" is not the changelog entries directory; entries live in "+
								entriesDir+"/, so name "+entry)
						}
					}
				}
				doubleLine, apostropheLine := changelogAddQuoting(id, unfenced(read))
				if doubleLine != "" {
					lines = append(lines, where+": the spec text "+strconv.Quote(doubleLine)+" holds a slicer changelog add "+id+
						" --text that is double-quoted, which the shell expands; single-quote it with no apostrophe inside")
				}
				if apostropheLine != "" {
					lines = append(lines, where+": the spec text "+strconv.Quote(apostropheLine)+" holds a slicer changelog add "+id+
						" --text that is single-quoted with an apostrophe, which ends the single-quoted string early; reword it without one")
				}
			}
			if slices.ContainsFunc(read, func(l Line) bool {
				return l.Kind == "text" && noChangelogEntry.MatchString(l.Text)
			}) {
				optOut = true
				lines = append(lines, where+": the spec says it has no changelog entry, but changelog_path is set; "+
					"this project needs "+entry+" (written by slicer changelog add "+id+")")
			}
		}
		if optOut {
			continue
		}
		var implement []string
		if s := sl.Section("Implement"); s != nil {
			implement = unfenced(FenceLines(s.Body))
		}
		if !hasChangelogStep(id, implement) {
			lines = append(lines, id+" / Implement: no `slicer changelog add "+id+"` line, but changelog_path is set; "+
				"this project needs "+entry+", so add that line with the entry text")
		}
	}
	return lines, nil
}

// failingTestNames returns the method names the backticked spans of a Failing
// tests body give, each once. A span counts when its last dotted component is
// an identifier starting with `test`, so `Class.test_name` gives `test_name`.
func failingTestNames(body string) []string {
	var names []string
	for _, span := range backtickSpan.FindAllString(body, -1) {
		inner := pytext.Strip(span[1 : len(span)-1])
		name := inner[strings.LastIndex(inner, ".")+1:]
		if strings.HasPrefix(name, "test") && isIdentifier(name) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// isIdentifier approximates Python's str.isidentifier.
func isIdentifier(s string) bool {
	for n, r := range s {
		start := r == '_' || unicode.IsLetter(r) || unicode.Is(unicode.Nl, r)
		if !start && (n == 0 || !(unicode.IsDigit(r) || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Mc, r) || unicode.Is(unicode.Pc, r))) {
			return false
		}
	}
	return s != ""
}

// unittestSelection returns (start, top, pattern, -k values) of one `python -m
// unittest` command, or false. Anything before `-m unittest` (an interpreter,
// assignments) is passed over; then an optional `discover`, then only the
// options in unittestValues and unittestFlags, each value in its own word. -s,
// -t and -p need `discover`, as unittest's main parser does not take them. A
// positional argument, any other option, an equals-sign form or no -k gives
// false. The defaults are unittest's.
func unittestSelection(words []string) (start, top, pattern string, values []string, ok bool) {
	at := -1
	for n := 0; n+1 < len(words); n++ {
		if words[n] == "-m" && words[n+1] == "unittest" {
			at = n + 2
			break
		}
	}
	if at < 0 {
		return
	}
	discover := at < len(words) && words[at] == "discover"
	if discover {
		at++
	}
	start, pattern = ".", "test*.py"
	for at < len(words) {
		word := words[at]
		at++
		if slices.Contains(unittestFlags, word) {
			continue
		}
		dest, known := unittestValues[word]
		if !known || at == len(words) || (slices.Contains([]string{"s", "t", "p"}, dest) && !discover) {
			return "", "", "", nil, false
		}
		value := words[at]
		at++
		switch dest {
		case "k":
			values = append(values, value)
		case "s":
			start = value
		case "t":
			top = value
		case "p":
			pattern = value
		}
	}
	if len(values) == 0 {
		return "", "", "", nil, false
	}
	if top == "" {
		top = start
	}
	return start, top, pattern, values, true
}

// under is rel below root, or rel itself when it is absolute.
func under(root, rel string) string {
	if filepath.IsAbs(rel) {
		return rel
	}
	return filepath.Join(root, rel)
}

func isRelativeTo(path, base string) bool {
	if path == base {
		return true
	}
	rel, err := filepath.Rel(base, path)
	return err == nil && !filepath.IsAbs(rel) && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// CheckLineCounts returns the advisory lines for live slices whose Check line
// states a unittest -k test count that the tree and the Failing tests section
// do not give. A text line is judged when it holds one backticked span, one
// count such as "runs 4 tests" outside it, and the span is one `python -m
// unittest` command unittestSelection reads. The count expected is the existing
// tests -k selects, read by unittestscan without importing, plus the Failing
// tests names -k matches that are not among them. A scan with anything
// uncertain, [AFTER LAND] lines and fenced lines are not judged. Lines come in
// item order, then Check line order, once per item and line; each start, top
// and pattern is scanned at most once per call.
func CheckLineCounts(st *store.State, itemIDs []string) ([]string, error) {
	skip := skipStatuses(st)
	root := resolve(st.Root)
	scans := map[[3]string]*unittestscan.Scan{}
	var lines []string
	for _, id := range itemIDs {
		item, sl, check, err := checkSection(st, id, skip)
		if err != nil {
			return nil, err
		}
		if item == nil || check == nil {
			continue
		}
		var names []string
		if failing := sl.Section("Failing tests"); failing != nil {
			names = failingTestNames(failing.Body)
		}
		seen := map[string]bool{}
		for _, l := range FenceLines(check.Body) {
			line := l.Text
			if l.Kind != "text" || strings.Contains(line, afterLand) || seen[line] {
				continue
			}
			spans := backtickSpan.FindAllString(line, -1)
			claims := countClaim.FindAllStringSubmatch(backtickSpan.ReplaceAllString(line, " "), -1)
			if len(spans) != 1 || len(claims) != 1 {
				continue
			}
			command := spans[0][1 : len(spans[0])-1]
			commands, err := ShellCommands(command)
			if err != nil || len(commands) != 1 {
				continue // unbalanced quotes, or more than one command: not one to read
			}
			start, top, pattern, values, ok := unittestSelection(commands[0])
			if !ok {
				continue
			}
			startDir, topDir := resolve(under(root, start)), resolve(under(root, top))
			if !(isRelativeTo(topDir, root) && isRelativeTo(startDir, topDir) && isDir(topDir) && isDir(startDir)) {
				continue // a missing path is CheckLineTargets' warning
			}
			key := [3]string{startDir, topDir, pattern}
			scan, done := scans[key]
			if !done {
				rel := func(dir string) string {
					r, _ := filepath.Rel(root, dir)
					return filepath.ToSlash(r)
				}
				scan = unittestscan.Discover(root, rel(startDir), rel(topDir), pattern)
				scans[key] = scan
			}
			if scan == nil || len(scan.Uncertain) > 0 {
				continue
			}
			patterns := make([]string, len(values))
			for n, value := range values {
				patterns[n] = unittestscan.SelectPattern(value)
			}
			matches := func(name string) bool {
				return slices.ContainsFunc(patterns, func(p string) bool { return pytext.FnMatch(name, p) })
			}
			var existing []string
			held := map[string]bool{}
			for _, full := range scan.IDs {
				if matches(full) {
					existing = append(existing, full)
					held[full[strings.LastIndex(full, ".")+1:]] = true
				}
			}
			added := 0
			for _, name := range names {
				if !held[name] && matches(name) {
					added++
				}
			}
			expected := len(existing) + added
			stated := strings.TrimLeft(claims[0][1], "0") // int() of the digits, as text
			if stated == "" {
				stated = "0"
			}
			if stated == strconv.Itoa(expected) {
				continue
			}
			seen[line] = true
			lines = append(lines, id+" / Check: -k "+strings.Join(values, " -k ")+" selects "+strconv.Itoa(expected)+" tests ("+
				strconv.Itoa(len(existing))+" in the tree, "+strconv.Itoa(added)+" more named in Failing tests), not the "+
				stated+" this line states (in `"+command+"`); fix the count or the pattern")
		}
	}
	return lines, nil
}

// untrackedSliceWarnings returns one line per item marked as having a slice
// whose slice file git does not track, in item order. A commit that takes the
// item's file without that slice file gives a branch that merges it the mark
// without the slice.
func untrackedSliceWarnings(st *store.State) []string {
	untracked := vcs.UntrackedUnder(st.Root, store.DirName+"/"+store.SlicesDirName)
	if len(untracked) == 0 {
		return nil
	}
	var warnings []string
	for _, it := range st.Index.Items {
		if !it.HasSlice {
			continue
		}
		rel, err := filepath.Rel(st.Root, st.FindSliceFile(it.ID))
		if err != nil {
			continue // no file: verify reports it
		}
		path := filepath.ToSlash(rel)
		if slices.Contains(untracked, path) {
			warnings = append(warnings, it.ID+": slice file "+path+" is untracked by git while the item is marked as "+
				"having a slice; git add it in the same commit as "+store.DirName+"/"+store.ItemsDirName+"/"+it.ID+".json"+
				", or a branch that merges this commit gets the item without its slice")
		}
	}
	return warnings
}

// gitignoreWarnings returns the lines init writes that .slicer/.gitignore
// lacks, as one warning. A write in a linked worktree puts a missing line in
// the repo's info/exclude instead (the file is tracked), so only main can fix
// the file everyone shares. A file that cannot be read gives none: it is
// advice, like the lines themselves.
func gitignoreWarnings(st *store.State) []string {
	missing, err := ops.MissingGitignoreLines(st.Root, st.Config.CommitRender)
	if err != nil || len(missing) == 0 {
		return nil
	}
	return []string{store.DirName + "/.gitignore lacks " + strings.Join(missing, ", ") + "; " +
		"run `slicer setup-git --attributes` on main to add them"}
}
