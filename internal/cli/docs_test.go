package cli

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/config"
	"github.com/squalor-xyz/slicer-go/internal/migrator"
)

func readDoc(t *testing.T, parts ...string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(append([]string{"..", ".."}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// The refusal messages and comments under internal/ cite pages as
// docs/NAME.md. Every cited page exists, and docs/migrate-format.md, which the
// migrate refusals name, describes the layout migrate reads.
func TestDocs_MigrateFormatPage_Exists(t *testing.T) {
	cite := regexp.MustCompile(`docs/[a-z-]+\.md`)
	cited := map[string][]string{}
	err := filepath.WalkDir(filepath.Join("..", "..", "internal"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, page := range cite.FindAllString(string(data), -1) {
			cited[page] = append(cited[page], path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cited["docs/migrate-format.md"]; !ok {
		t.Fatal("no refusal under internal/ cites docs/migrate-format.md any more; update this test")
	}
	for page, from := range cited {
		if _, err := os.Stat(filepath.Join("..", "..", page)); err != nil {
			t.Errorf("%s is cited by %s but does not exist", page, from[0])
		}
	}

	text := readDoc(t, "docs", "migrate-format.md")
	for _, want := range []string{
		"README.md                 the index, with this exact name",
		"```\n| # | Slice | Size | Trees | Findings | Status |\n|---|---|---|---|---|---|\n```",
		"Line 1 is `# <id> — <title>`. The separator is an em dash (U+2014)",
		"The separators are middots (U+00B7)",
		"**Findings:**",
		"**Depends on:**",
		"legacy_format",
		"round-trip",
		"--dry-run",
		// The problem is raised when no table holds an item row.
		"no item row in any table with the header above",
		// The round-trip refusal puts the pointer before its diff.
		"The message carries `(see docs/migrate-format.md)`",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("docs/migrate-format.md does not mention %q", want)
		}
	}
	for _, not := range []string{"no table with the header above", "The message ends with"} {
		if strings.Contains(text, not) {
			t.Errorf("docs/migrate-format.md still says %q, which the code does not do", not)
		}
	}
}

// The tree under "## A minimal tree" in docs/migrate-format.md is what a reader
// copies first. Each file is a code span naming its path, a colon, and a fenced
// block. The files are written out and migrator.Build, with the default
// configuration, finds nothing wrong with them.
//
// ork:passes-on-base: the example migrated already when this test was added; it
// guards the page against a later edit that breaks it.
func TestDocs_MigrateFormat_MinimalExampleMigrates(t *testing.T) {
	page := readDoc(t, "docs", "migrate-format.md")
	const heading = "\n## A minimal tree\n"
	at := strings.Index(page, heading)
	if at < 0 {
		t.Fatalf("docs/migrate-format.md has no %q section", strings.TrimSpace(heading))
	}
	// The blocks hold "## " headings of their own, so only a heading outside a
	// fence ends the section.
	section := page[at+len(heading):]

	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	label := regexp.MustCompile("^`([^`]+)`:$")
	var written []string
	pending, inBlock, lang, body := "", false, "", []string(nil)
	for _, line := range strings.Split(section, "\n") {
		if !inBlock && strings.HasPrefix(line, "## ") {
			break
		}
		switch {
		case !inBlock && strings.HasPrefix(line, "```"):
			inBlock, lang, body = true, strings.TrimPrefix(line, "```"), nil
		case inBlock && line == "```":
			inBlock = false
			if lang == "sh" {
				continue
			}
			if pending == "" {
				t.Fatalf("a %q block has no path before it", lang)
			}
			path := filepath.Join(root, filepath.FromSlash(pending))
			if rel, err := filepath.Rel(root, path); err != nil || strings.HasPrefix(rel, "..") {
				t.Fatalf("the page names %q, which is outside the project", pending)
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(strings.Join(body, "\n")+"\n"), 0o666); err != nil {
				t.Fatal(err)
			}
			written = append(written, pending)
			pending = ""
		case inBlock:
			body = append(body, line)
		default:
			if m := label.FindStringSubmatch(line); m != nil {
				pending = m[1]
			}
		}
	}
	if inBlock {
		t.Fatal("a code block in the minimal tree section is never closed")
	}
	if len(written) != 3 {
		t.Fatalf("the minimal tree section names %d files %v, want 3", len(written), written)
	}

	render := filepath.Join(root, ".slicer", "render")
	index, _, report, err := migrator.Build(filepath.Join(root, "roadmap"), config.New(), filepath.Join(render, "slices"), render)
	if err != nil {
		t.Fatalf("the minimal tree does not migrate: %v", err)
	}
	if len(report.Problems) != 0 {
		t.Errorf("the minimal tree migrates with problems:\n%s", strings.Join(report.Problems, "\n"))
	}
	if len(index.Items) != 2 {
		t.Errorf("the minimal tree migrates to %d items, want 2", len(index.Items))
	}
}

// internal/relayrun/stats.go cites the measurement rules of `relay-run stats`
// in docs/commands.md. The section is there and states the three rules the
// comments name; the comments point at it.
func TestDocs_CommandsPage_StatsRulesNamed(t *testing.T) {
	page := readDoc(t, "docs", "commands.md")
	const heading = "\n#### relay-run stats measurement rules\n"
	at := strings.Index(page, heading)
	if at < 0 {
		t.Fatalf("docs/commands.md has no %q section", strings.TrimSpace(heading))
	}
	section := page[at+len(heading):]
	if end := strings.Index(section, "\n#"); end >= 0 {
		section = section[:end]
	}
	for _, want := range []string{
		"has ended",        // when a run is measured
		"implementer step", // ... and what it needs
		"fix round",        // how a fix round is derived
		"no round kind",    // ... because none is recorded
		"gate verdict",     // how older gate verdicts count
		"counts as failed", // ... older gates
		"waits",            // waits are recorded only later
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the stats rules section does not state %q", want)
		}
	}
	// A run without an implementer step is still counted by outcome.
	if !strings.Contains(section, "is counted by outcome and listed per run, but adds nothing to the measured figures") {
		t.Error("the stats rules section does not say a run with no implementer step is counted by outcome")
	}
	if strings.Contains(section, "adds nothing to the totals") {
		t.Error("the stats rules section says such a run adds nothing to the totals; it is counted by outcome")
	}

	stats := readDoc(t, "internal", "relayrun", "stats.go")
	if n := strings.Count(stats, "docs/commands.md#relay-run-stats-measurement-rules"); n < 2 {
		t.Errorf("internal/relayrun/stats.go points at the rules section %d times, want 2", n)
	}
}

// docs/commands.md names every command as the code span `slicer NAME`, a
// nested one as `slicer NAME SUB`. The closing backtick is part of the match,
// so `slicer next-id` does not stand in for `slicer next`.
func TestDocs_CommandsPage_ListsEveryCommand(t *testing.T) {
	page, err := os.ReadFile(filepath.Join("..", "..", "docs", "commands.md"))
	if err != nil {
		t.Fatal(err)
	}
	var missing []string
	for path := range Surface() {
		if path == "__top__" {
			continue
		}
		span := "`slicer " + strings.ReplaceAll(path, "/", " ") + "`"
		if !strings.Contains(string(page), span) {
			missing = append(missing, span)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("docs/commands.md does not list:\n%s", strings.Join(missing, "\n"))
	}
}
