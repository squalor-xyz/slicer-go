// Package prose reads and addresses the roadmap prose and the catalog of an
// index: the prose blocks behind `slicer prose list/show/edit`, the catalog
// records behind `slicer goals` and `slicer catalog`, the embedded workflow
// that `slicer recommended-workflow` prints and the built-in prompts that
// `slicer ai show/set/reset` override. It is pure: values in, values out, no
// I/O.
package prose

import (
	"embed"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/queries"
)

// RecommendedWorkflow is generic-recommended-project-workflow.md, the text
// `slicer recommended-workflow` prints. It does not depend on the project.
//
//go:embed generic-recommended-project-workflow.md
var RecommendedWorkflow string

// PromptNames are the prompts a project may override, in Python's order.
var PromptNames = []string{"build-roadmap", "getting-started"}

// prompts holds the built-in text of each prompt, copied from Python
// ai.py's BUILD_ROADMAP and GETTING_STARTED.
//
//go:embed prompts/*.md
var prompts embed.FS

// Prompt returns the built-in text of prompt name, or "" for a name that is
// not one of PromptNames.
func Prompt(name string) string {
	if !slices.Contains(PromptNames, name) {
		return ""
	}
	data, err := prompts.ReadFile("prompts/" + name + ".md")
	if err != nil {
		return ""
	}
	return string(data)
}

// Kinds are the catalog kinds in display order.
var Kinds = []string{"goal", "non_goal", "requirement", "constraint", "decision", "assumption"}

// headings name each kind's group in catalog and goals output.
var headings = map[string]string{
	"goal":        "Goals",
	"non_goal":    "Non-goals",
	"requirement": "Requirements",
	"constraint":  "Constraints",
	"decision":    "Decisions",
	"assumption":  "Assumptions",
}

// Heading returns the group heading of kind, such as "Non-goals".
func Heading(kind string) string { return headings[kind] }

// passFields are the prose fields of a pass, in order.
var passFields = []string{"heading", "intro", "outro"}

// validForms ends every unknown-reference message.
const validForms = "valid forms: preamble, goals, non_goals, epilogue, " +
	"pass.<key>.heading, pass.<key>.intro, pass.<key>.outro"

// previewWidth is the longest preview, in characters, before it is cut.
const previewWidth = 48

// Block is one prose block and its reference.
type Block struct{ Ref, Text string }

// Blocks returns every prose block of ix in order: preamble, goals,
// non_goals, the heading, intro and outro of each pass, then epilogue.
func Blocks(ix *model.Index) []Block {
	blocks := []Block{{"preamble", ix.Preamble}, {"goals", ix.Goals}, {"non_goals", ix.NonGoals}}
	for _, p := range ix.Passes {
		blocks = append(blocks,
			Block{"pass." + p.Key + ".heading", p.Heading},
			Block{"pass." + p.Key + ".intro", p.Intro},
			Block{"pass." + p.Key + ".outro", p.Outro})
	}
	return append(blocks, Block{"epilogue", ix.Epilogue})
}

// Lines counts the lines of text: one more than its newlines, and 0 for
// empty text.
func Lines(text string) int {
	if text == "" {
		return 0
	}
	return strings.Count(text, "\n") + 1
}

// Preview returns the first line of text that is not blank, stripped, cut
// to 47 characters and an ellipsis when it is longer than 48; "" when every
// line is blank.
func Preview(text string) string {
	for _, line := range strings.Split(text, "\n") {
		line = pytext.Strip(line)
		if line == "" {
			continue
		}
		if utf8.RuneCountInString(line) > previewWidth {
			r := []rune(line)
			return string(r[:previewWidth-1]) + "…"
		}
		return line
	}
	return ""
}

func stateError(format string, args ...any) error {
	return &serr.SlicerError{Code: "state", Message: fmt.Sprintf(format, args...)}
}

// Resolve returns the text of the block ref names: preamble, goals,
// non_goals, epilogue or pass.KEY.FIELD, where the last dot separates FIELD
// (heading, intro or outro) from KEY. An unknown block or field, an empty
// key and an undeclared pass are code state.
func Resolve(ix *model.Index, ref string) (string, error) {
	text, err := block(ix, ref)
	if err != nil {
		return "", err
	}
	return *text, nil
}

// Put replaces the text of the block ref names in ix, with Resolve's
// references and errors; on an error ix is unchanged.
func Put(ix *model.Index, ref, text string) error {
	field, err := block(ix, ref)
	if err != nil {
		return err
	}
	*field = text
	return nil
}

// block returns the index field that holds the block ref names.
func block(ix *model.Index, ref string) (*string, error) {
	switch ref {
	case "preamble":
		return &ix.Preamble, nil
	case "goals":
		return &ix.Goals, nil
	case "non_goals":
		return &ix.NonGoals, nil
	case "epilogue":
		return &ix.Epilogue, nil
	}
	rest, isPass := strings.CutPrefix(ref, "pass.")
	dot := strings.LastIndex(rest, ".")
	if !isPass || dot < 0 {
		return nil, stateError("unknown prose block %s; %s", pytext.Repr(ref), validForms)
	}
	key, field := rest[:dot], rest[dot+1:]
	if !slices.Contains(passFields, field) {
		return nil, stateError("unknown prose field %s; %s", pytext.Repr(field), validForms)
	}
	if key == "" {
		return nil, stateError("a pass reference needs a key; %s", validForms)
	}
	var declared []string
	for n := range ix.Passes {
		p := &ix.Passes[n]
		if p.Key == key {
			switch field {
			case "heading":
				return &p.Heading, nil
			case "intro":
				return &p.Intro, nil
			}
			return &p.Outro, nil
		}
		declared = append(declared, p.Key)
	}
	names := "none"
	if len(declared) > 0 {
		names = strings.Join(declared, ", ")
	}
	return nil, stateError("no pass %s; declared passes: %s", pytext.Repr(key), names)
}

// NormalizeKind reads a --kind value: stripped, casefolded as Python's
// str.casefold does (queries.Casefold), with "-" read as "_", so non-goal
// is non_goal and deciſion is decision. An empty value is no filter and
// returns "". Anything else that is not a kind is code usage.
func NormalizeKind(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	return CanonicalKind(raw)
}

// CanonicalKind reads the kind `catalog add --kind` names, as NormalizeKind
// does, except that an empty value is not a kind either.
func CanonicalKind(raw string) (string, error) {
	kind := strings.ReplaceAll(queries.Casefold(pytext.Strip(raw)), "-", "_")
	if !slices.Contains(Kinds, kind) {
		return "", &serr.SlicerError{Code: "usage", Message: fmt.Sprintf(
			"unknown catalog kind %s; known: %s", pytext.Repr(raw), strings.Join(Kinds, ", "))}
	}
	return kind, nil
}

// Records returns the catalog records of kind, or of every kind when kind
// is "", grouped by kind in Kinds order. Within a kind the active records
// come first in catalog order; with retired, the retired ones follow them.
func Records(c *model.Catalog, kind string, retired bool) []model.CatalogRecord {
	out := []model.CatalogRecord{}
	for _, k := range Kinds {
		if kind != "" && k != kind {
			continue
		}
		for _, wantRetired := range []bool{false, true} {
			if wantRetired && !retired {
				continue
			}
			for _, r := range c.Records {
				if r.Kind == k && (r.Status == "retired") == wantRetired {
					out = append(out, r)
				}
			}
		}
	}
	return out
}

// Find returns the record with id, matched exactly, or code no_such_record.
func Find(c *model.Catalog, id string) (model.CatalogRecord, error) {
	for _, r := range c.Records {
		if r.ID == id {
			return r, nil
		}
	}
	return model.CatalogRecord{}, &serr.SlicerError{Code: "no_such_record", Message: "no such record: " + id}
}

// CitedBy returns the ids of the items that cite id, in index order.
func CitedBy(ix *model.Index, id string) []string {
	out := []string{}
	for _, it := range ix.Items {
		if slices.Contains(it.Cites, id) {
			out = append(out, it.ID)
		}
	}
	return out
}

// RecordLines returns the text lines of one record: "  ID  TITLE", marked
// "  retired" when retired; then, indented by four spaces, each line of a
// body that is not blank and, for a retired record, its reason and successor.
func RecordLines(r model.CatalogRecord) []string {
	head := "  " + r.ID + "  " + r.Title
	retired := r.Status == "retired"
	if retired {
		head += "  retired"
	}
	lines := []string{head}
	if pytext.Strip(r.Body) != "" {
		for _, line := range splitLines(r.Body) {
			lines = append(lines, "    "+line)
		}
	}
	if retired {
		line := "    Retired: " + r.Reason + "."
		if r.Successor != "" {
			line += " Successor: " + r.Successor + "."
		}
		lines = append(lines, line)
	}
	return lines
}

// GroupedLines returns records as text: a heading per kind, the record
// lines under it, and a blank line between kinds. records must be grouped
// by kind, as Records returns them.
func GroupedLines(records []model.CatalogRecord) []string {
	var lines []string
	for i, r := range records {
		if i == 0 || records[i-1].Kind != r.Kind {
			if i > 0 {
				lines = append(lines, "")
			}
			lines = append(lines, Heading(r.Kind))
		}
		lines = append(lines, RecordLines(r)...)
	}
	return lines
}

// GoalsText is the goals or non-goals prose as `slicer goals` prints it:
// without its trailing newlines, or "" when it is only whitespace.
func GoalsText(text string) string {
	if pytext.Strip(text) == "" {
		return ""
	}
	return strings.TrimRight(text, "\n")
}

// splitLines splits s as Python's str.splitlines() does: at \n, \r, \r\n,
// \v, \f, \x1c, \x1d, \x1e, U+0085, U+2028 and U+2029, with no empty last
// line after a final break.
func splitLines(s string) []string {
	var lines []string
	start := 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch r {
		case '\n', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x85, 0x2028, 0x2029:
		case '\r':
			if strings.HasPrefix(s[i+1:], "\n") {
				size = 2
			}
		default:
			i += size
			continue
		}
		lines = append(lines, s[start:i])
		i += size
		start = i
	}
	if start < len(s) {
		lines = append(lines, s[start:])
	}
	return lines
}
