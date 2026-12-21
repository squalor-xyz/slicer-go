// Package migrator converts a hand-written markdown slice tree into canonical
// state, as Python's slicer.migrator and legacy.read_tree: the one-time move
// behind `slicer migrate`.
//
// It only reads. Build runs every check before ops.Migrate writes anything:
// each file must round-trip through package legacy, ids must be unique and
// usable, and each slice's folder must agree with its row's status. Prose that
// belongs to no slice is moved into the index verbatim, never interpreted.
package migrator

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/squalor-xyz/slicer-go/internal/config"
	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/ids"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/legacy"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/render"
)

const (
	space     = `[` + pytext.SpaceClass + `]`
	indexName = "README.md"
	diffLines = 20
)

var (
	passKeyRE    = regexp.MustCompile(`(?i)pass` + space + `+([^` + pytext.SpaceClass + `)(]+)`)
	h1LineRE     = regexp.MustCompile(`(?m)^# `)
	h2LineRE     = regexp.MustCompile(`(?m)^## `)
	collectiveRE = regexp.MustCompile(`(?i)^all(?:$|[^\p{L}\p{N}_])`)
	dependsRE    = regexp.MustCompile(`^\*\*Depends on:\*\*` + space + `*([^(]*?)` + space + `*(\(.*\))?$`)
	leadStatusRE = regexp.MustCompile(`^\*\*(?:(Parked)|Status:` + space + `*([\p{L}\p{N}_]+))\*\*`)
	markupRE     = regexp.MustCompile("[`*]")
	// linkRE is tried where "](" starts; relative excludes the other targets.
	linkRE = regexp.MustCompile(`^\]\(([^)` + pytext.SpaceClass + `]+)(` + space + `+"[^"]*")?\)`)
)

// Report is what a migration found.
type Report struct {
	Items, Slices, Passes, Groups int
	NextID                        string
	ByStatus, BySize, ByTree      []ops.OutlineCount
	OffSchemaSections             []ops.OutlineCount
	TitleDifferences              int
	FindingsDifferences           int
	TreesDifferences              int
	DependsEdges, RoundtripOK     int
	Warnings, Problems            []string
}

// ToDict is the report as `migrate --json` prints it.
func (r *Report) ToDict() jsonio.Object {
	counts := func(tally []ops.OutlineCount) jsonio.Object {
		out := jsonio.Object{}
		for _, c := range tally {
			out = append(out, jsonio.Member{Key: c.Key, Value: jsonio.Int(c.N)})
		}
		return out
	}
	list := func(ss []string) jsonio.Array {
		out := jsonio.Array{}
		for _, s := range ss {
			out = append(out, jsonio.String(s))
		}
		return out
	}
	return jsonio.Object{
		{Key: "items", Value: jsonio.Int(r.Items)},
		{Key: "slices", Value: jsonio.Int(r.Slices)},
		{Key: "passes", Value: jsonio.Int(r.Passes)},
		{Key: "groups", Value: jsonio.Int(r.Groups)},
		{Key: "next_id", Value: jsonio.String(r.NextID)},
		{Key: "by_status", Value: counts(r.ByStatus)},
		{Key: "by_size", Value: counts(r.BySize)},
		{Key: "by_tree", Value: counts(r.ByTree)},
		{Key: "off_schema_sections", Value: counts(r.OffSchemaSections)},
		{Key: "title_differences", Value: jsonio.Int(r.TitleDifferences)},
		{Key: "findings_differences", Value: jsonio.Int(r.FindingsDifferences)},
		{Key: "trees_differences", Value: jsonio.Int(r.TreesDifferences)},
		{Key: "depends_edges", Value: jsonio.Int(r.DependsEdges)},
		{Key: "roundtrip_ok", Value: jsonio.Int(r.RoundtripOK)},
		{Key: "warnings", Value: list(r.Warnings)},
		{Key: "problems", Value: list(r.Problems)},
	}
}

type tree struct {
	index  *legacy.Index
	slices map[string]*legacy.Slice // by the id in the file's heading
	inDone map[string]bool
}

// join is pathlib's dir / name: ".." is kept, so a message names the path as
// the user spelled it.
func join(dir, name string) string {
	if name == "" {
		return dir
	}
	return strings.TrimSuffix(dir, string(filepath.Separator)) + string(filepath.Separator) + filepath.FromSlash(name)
}

// readText reads a legacy file as Python's read_text does.
func readText(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if detail := jsonio.UTF8Error(data); detail != "" {
		return "", refuse("%s: not valid UTF-8: %s", path, detail)
	}
	return jsonio.UniversalNewlines(string(data)), nil
}

func refuse(format string, args ...any) error {
	return &serr.SlicerError{Code: "legacy_format", Message: fmt.Sprintf(format, args...)}
}

// explain turns the mismatch of a file that does not round-trip into the
// refusal, with the start of the diff of what would be lost.
func explain(err error) error {
	var m *legacy.Mismatch
	if !errors.As(err, &m) {
		return err
	}
	diff := render.UnifiedLines(pytext.SplitLines(m.Original), pytext.SplitLines(m.Emitted), "original", "re-emitted", 3)
	hint := ""
	if strings.TrimRight(m.Original, "\n") == strings.TrimRight(m.Emitted, "\n") {
		hint = "; only trailing blank lines differ"
	}
	return refuse("%s: does not round-trip; slicer would lose content%s (see docs/migrate-format.md)\n%s",
		m.Path, hint, strings.Join(diff[:min(diffLines, len(diff))], "\n"))
}

// readTree parses the index and every slice file beside it and in doneDir.
func readTree(source, doneDir string) (*tree, error) {
	indexPath := join(source, indexName)
	// A source that is a file gives ENOTDIR, which Python's exists() also
	// reports as missing.
	if _, err := os.Stat(indexPath); errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return nil, refuse("%s: no index found; expected README.md (see docs/migrate-format.md)", indexPath)
	}
	text, err := readText(indexPath)
	if err != nil {
		return nil, err
	}
	t := &tree{slices: map[string]*legacy.Slice{}, inDone: map[string]bool{}}
	if t.index, err = legacy.RoundTripIndex(text, indexPath); err != nil {
		return nil, explain(err)
	}
	for n, folder := range []string{source, join(source, doneDir)} {
		if info, err := os.Stat(folder); err != nil || !info.IsDir() {
			continue
		}
		entries, err := os.ReadDir(folder)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if !strings.HasSuffix(entry.Name(), ".md") || entry.Name() == indexName {
				continue
			}
			path := join(folder, entry.Name())
			text, err := readText(path)
			if err != nil {
				return nil, err
			}
			parsed, err := legacy.RoundTripSlice(text, path)
			if err != nil {
				return nil, explain(err)
			}
			if t.slices[parsed.ID] != nil {
				return nil, refuse("%s: duplicate slice id %s", path, parsed.ID)
			}
			t.slices[parsed.ID], t.inDone[parsed.ID] = parsed, n == 1
		}
	}
	return t, nil
}

func trimLines(s string) string { return strings.Trim(s, "\n") }

// SplitProse carves the index prose into a preamble, one heading, intro and
// outro per table, and an epilogue. Prose and tables alternate, so each run of
// prose is split at the heading that opens the next table's section.
func SplitProse(ix *legacy.Index) (preamble string, passes []model.PassInfo, epilogue string) {
	var runs []string
	for _, chunk := range ix.Chunks {
		if chunk.Table == nil {
			runs = append(runs, trimLines(strings.Join(chunk.Lines, "\n")))
		}
	}
	tables := len(ix.Tables())
	if tables == 0 {
		if len(runs) > 0 {
			preamble = runs[0]
		}
		return preamble, nil, ""
	}
	for len(runs) < tables+1 {
		runs = append(runs, "")
	}
	for n := range tables {
		before, atHeading := runs[n], ""
		if at := h1LineRE.FindStringIndex(runs[n]); at != nil {
			before, atHeading = trimLines(runs[n][:at[0]]), trimLines(runs[n][at[0]:])
		}
		if n == 0 {
			preamble = before
		} else {
			passes[n-1].Outro = before
		}
		heading, intro, _ := strings.Cut(atHeading, "\n")
		key := fmt.Sprint(n + 1)
		if m := passKeyRE.FindStringSubmatch(heading); m != nil {
			key = m[1]
		}
		passes = append(passes, model.PassInfo{Key: key, Heading: heading, Intro: trimLines(intro)})
	}
	tail := runs[tables]
	if at := h2LineRE.FindStringIndex(tail); at != nil {
		tail, epilogue = trimLines(tail[:at[0]]), trimLines(tail[at[0]:])
	}
	passes[tables-1].Outro = tail
	return preamble, passes, epilogue
}

// codeEnd returns where the fenced block or inline code span starting at i
// ends, or -1. It is the two alternatives of Python's CODE_RE, which needs a
// back-reference that Go's regexp lacks.
func codeEnd(text string, i int) int {
	fence := func(at int) bool {
		return strings.HasPrefix(text[at:], "```") || strings.HasPrefix(text[at:], "~~~")
	}
	if (i == 0 || text[i-1] == '\n') && fence(i) {
		for j := i + 3; j < len(text); j++ {
			if text[j-1] == '\n' && fence(j) {
				if end := strings.IndexByte(text[j+3:], '\n'); end >= 0 {
					return j + 3 + end
				}
				return len(text)
			}
		}
	}
	run := func(at int) int {
		n := 0
		for at+n < len(text) && text[at+n] == '`' {
			n++
		}
		return n
	}
	opening := run(i)
	if opening == 0 {
		return -1
	}
	// A span closes at the next backtick run that is long enough; it may wrap
	// across lines.
	if next := strings.IndexByte(text[i+opening:], '`'); next >= 0 {
		if closing := i + opening + next; run(closing) >= opening {
			return closing + opening
		}
	}
	// Otherwise half the opening run closes on the other half, an empty span.
	if opening >= 2 {
		return i + 2*(opening/2)
	}
	return -1
}

// RewriteLinks re-bases the relative markdown links of text, written beside the
// files they point at in fromDir, for a document that will live in toDir. URLs,
// anchors, absolute targets and code are left as they are.
func RewriteLinks(text, fromDir, toDir string) string {
	if fromDir == toDir {
		return text
	}
	var out strings.Builder
	at := 0
	for i := 0; i < len(text); {
		end := codeEnd(text, i)
		if end < 0 {
			i++
			continue
		}
		out.WriteString(rewriteProse(text[at:i], fromDir, toDir))
		out.WriteString(text[i:end])
		at, i = end, end
	}
	out.WriteString(rewriteProse(text[at:], fromDir, toDir))
	return out.String()
}

func relative(target string) bool {
	for _, prefix := range []string{"http://", "https://", "#", "/"} {
		if strings.HasPrefix(target, prefix) {
			return false
		}
	}
	return true
}

func rewriteProse(text, fromDir, toDir string) string {
	var out strings.Builder
	done := 0
	for i := 0; ; {
		next := strings.Index(text[i:], "](")
		if next < 0 {
			break
		}
		start := i + next
		i = start + 1
		if !relative(text[start+2:]) {
			continue
		}
		m := linkRE.FindStringSubmatch(text[start:])
		if m == nil {
			continue
		}
		path, anchor, hasAnchor := strings.Cut(m[1], "#")
		if hasAnchor {
			anchor = "#" + anchor
		}
		moved, err := filepath.Rel(toDir, resolve(fromDir, path))
		if err != nil {
			continue
		}
		out.WriteString(text[done:start])
		out.WriteString("](" + moved + anchor + m[2] + ")")
		done, i = start+len(m[0]), start+len(m[0])
	}
	out.WriteString(text[done:])
	return out.String()
}

// resolve is Python's (dir / path).resolve() for an absolute dir: each symlink
// is followed before a ".." after it applies.
func resolve(dir, path string) string {
	current := filepath.VolumeName(dir) + string(filepath.Separator)
	rest := dir[len(filepath.VolumeName(dir)):]
	for _, part := range strings.Split(filepath.ToSlash(rest)+"/"+path, "/") {
		switch part {
		case "", ".":
		case "..":
			current = filepath.Dir(current)
		default:
			current = filepath.Join(current, part)
			if real, err := filepath.EvalSymlinks(current); err == nil {
				current = real
			}
		}
	}
	return current
}

// bare strips inline markup and runs of space, so a comparison reports meaning:
// the index writes finding ids plain and the slice files as code spans.
func bare(s string) string {
	return strings.Join(pytext.Fields(markupRE.ReplaceAllString(s, "")), " ")
}

// parts splits a comma-separated cell, dropping empty parts.
func parts(cell string) []string {
	var out []string
	for _, part := range strings.Split(cell, ",") {
		if part = pytext.Strip(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// tally counts values, largest count first and then by value.
func tally(values []string) []ops.OutlineCount {
	var out []ops.OutlineCount
	at := map[string]int{}
	for _, v := range values {
		n, seen := at[v]
		if !seen {
			n = len(out)
			at[v] = n
			out = append(out, ops.OutlineCount{Key: v})
		}
		out[n].N++
	}
	slices.SortFunc(out, func(a, b ops.OutlineCount) int {
		return cmp.Or(cmp.Compare(b.N, a.N), cmp.Compare(a.Key, b.Key))
	})
	return out
}

// Build parses and reconciles the tree at source, which must be absolute. It
// writes nothing. The slices are in the order of their index items. renderDir
// and indexRenderDir are where the slice markdown and the roadmap will be
// rendered; each document's relative links are re-based for its destination.
//
// A tree slicer cannot reproduce is an error (legacy_format); anything else
// wrong with it is listed in the report's Problems, and the caller must not
// write while there are any.
func Build(source string, cfg *config.Config, renderDir, indexRenderDir string) (*model.Index, []model.Slice, *Report, error) {
	t, err := readTree(source, cfg.DoneDir)
	if err != nil {
		return nil, nil, nil, err
	}
	index, err := model.IndexFromDict(jsonio.Object{})
	if err != nil {
		return nil, nil, nil, err
	}
	index.Version = model.SchemaVersion
	index.IDPrefix, index.IDWidth = cfg.IDPrefix, cfg.IDWidth
	report := &Report{RoundtripOK: len(t.slices) + 1}
	problem := func(format string, args ...any) {
		report.Problems = append(report.Problems, fmt.Sprintf(format, args...))
	}

	forIndex := func(s string) string { return RewriteLinks(s, source, indexRenderDir) }
	preamble, passes, epilogue := SplitProse(t.index)
	index.Preamble, index.Epilogue = forIndex(preamble), forIndex(epilogue)
	for _, p := range passes {
		index.Passes = append(index.Passes, model.PassInfo{
			Key: p.Key, Heading: forIndex(p.Heading), Intro: forIndex(p.Intro), Outro: forIndex(p.Outro),
		})
	}
	report.Passes = len(index.Passes)

	seen, known := map[string]bool{}, map[string]bool{}
	itemRows := 0
	for n, table := range t.index.Tables() {
		group := ""
		for _, row := range table.Rows {
			id, isItem := row.Item()
			if !isItem {
				group = row.Cells[0]
				report.Groups++
				continue
			}
			itemRows++
			// A row may hold any text as an id, including one that would be
			// written as a path.
			if !ids.IsValid(id) {
				problem("%s is not a usable id: it would be written as a filename", pytext.Repr(id))
				continue
			}
			if seen[id] {
				problem("duplicate id %s in the index", id)
				continue
			}
			seen[id] = true
			size := row.Cells[2]
			trees, literal := []string{row.Cells[3]}, true
			if !collectiveRE.MatchString(row.Cells[3]) {
				trees, literal = parts(row.Cells[3]), false
			}
			status, err := cfg.StatusForLabel(row.Cells[5])
			if err != nil {
				problem("%s", err.Error())
				continue
			}
			title := row.Cells[1]
			sl := t.slices[id]
			if sl != nil {
				title = sl.Title
			}
			known[id] = true
			index.Items = append(index.Items, model.Item{
				ID: id, Title: title, ShortTitle: jsonio.String(row.Cells[1]), Status: status, HasSlice: sl != nil,
				Size: jsonio.String(pytext.Strip(legacy.StripFlags(size))), Flags: legacy.Flags(size),
				Trees: trees, TreesLiteral: literal, Findings: jsonio.String(row.Cells[4]),
				PassKey: index.Passes[n].Key, Group: group, Importance: 2, Urgency: 2,
			})
		}
	}

	var written []model.Slice
	var offSchema []string
	forSlice := func(s string) string { return RewriteLinks(s, source, renderDir) }
	fixAll := func(blocks []string) []string {
		var out []string
		for _, b := range blocks {
			out = append(out, forSlice(b))
		}
		return out
	}
	for n := range index.Items {
		item := &index.Items[n]
		ls := t.slices[item.ID]
		if ls == nil {
			problem("%s: index row has no slice file", item.ID)
			continue
		}
		meta, err := legacy.ParseMeta(ls.Meta, item.ID)
		if err != nil {
			return nil, nil, nil, err
		}
		var dependsNote *string
		if ls.Depends != "" {
			if m := dependsRE.FindStringSubmatch(ls.Depends); m != nil {
				item.DependsOn = parts(m[1])
			}
			dependsNote = &ls.Depends
		}
		report.DependsEdges += len(item.DependsOn)
		var sections []model.Section
		for _, s := range ls.Sections {
			sections = append(sections, model.Section{Heading: s.Heading, Body: forSlice(s.Body)})
			if !slices.Contains(cfg.Sections, s.Heading) {
				offSchema = append(offSchema, s.Heading)
			}
		}
		boundary := model.ExtractBoundary(sections, cfg.Boundary, nil)
		written = append(written, model.Slice{
			ID: ls.ID, Title: ls.Title, Lead: fixAll(ls.Lead), DependsNote: dependsNote, Sections: sections,
			Boundary: boundary, Notes: fixAll(ls.Notes), FindingsNote: meta.Findings, Size: meta.Size,
			Flags: meta.Flags, TreesNote: meta.Trees, TreesPlural: meta.TreesPlural,
		})

		// The cells as the row has them; the item holds them unchanged.
		short, findings := string(item.ShortTitle.(jsonio.String)), string(item.Findings.(jsonio.String))
		if bare(short) != bare(ls.Title) {
			report.TitleDifferences++
		}
		if bare(findings) != bare(meta.Findings) {
			report.FindingsDifferences++
		}
		if bare(strings.Join(item.Trees, ", ")) != bare(meta.Trees) {
			report.TreesDifferences++
		}

		if inDone := t.inDone[item.ID]; inDone != (item.Status == cfg.DoneStatus) {
			where := "open"
			if inDone {
				where = "done/"
			}
			problem("%s: status %s disagrees with its location (%s)", item.ID, pytext.Repr(item.Status), where)
		}
		for _, block := range ls.Lead {
			m := leadStatusRE.FindStringSubmatch(block)
			if m == nil {
				continue
			}
			claimed := strings.ToLower(m[1] + m[2])
			isStatus := slices.ContainsFunc(cfg.Statuses, func(s config.Status) bool { return s.Key == claimed })
			if isStatus && claimed != item.Status {
				report.Warnings = append(report.Warnings, fmt.Sprintf("%s: prose says %s but the index says %s; index wins",
					item.ID, pytext.Repr(claimed), pytext.Repr(item.Status)))
			}
		}
	}

	for _, item := range index.Items {
		for _, id := range item.DependsOn {
			if !known[id] {
				problem("%s: depends on unknown id %s", item.ID, id)
			}
		}
	}
	if itemRows == 0 {
		problem("no index table was found; expected a header '%s' (see docs/migrate-format.md)", legacy.TableHeader)
	}
	var orphans []string
	for id := range t.slices {
		if !known[id] {
			orphans = append(orphans, id)
		}
	}
	slices.Sort(orphans)
	for _, id := range orphans {
		problem("%s: slice file has no index row; expected an index row for %s (see docs/migrate-format.md)", id, id)
	}

	var itemIDs, statuses, sizes, trees []string
	for _, item := range index.Items {
		itemIDs = append(itemIDs, item.ID)
		statuses = append(statuses, item.Status)
		if size := string(item.Size.(jsonio.String)); size != "" {
			for _, flag := range item.Flags {
				size += " [" + flag + "]"
			}
			sizes = append(sizes, size)
		}
		trees = append(trees, item.Trees...)
	}
	index.NextID = ids.HighWater(itemIDs, cfg.IDPrefix)
	report.NextID = ids.FormatID(cfg.IDPrefix, index.NextID, cfg.IDWidth)
	report.Items, report.Slices = len(index.Items), len(written)
	report.ByStatus, report.BySize, report.ByTree = tally(statuses), tally(sizes), tally(trees)
	report.OffSchemaSections = tally(offSchema)
	return index, written, report, nil
}
