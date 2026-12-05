package render

import (
	"embed"
	"fmt"
	"path/filepath"
	"strings"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// The default templates, as Python's src/slicer/templates/ holds them.
// `slicer init` copies them into .slicer/templates/ and `slicer template
// reset` restores them; a render reads only the project's copies.
//
//go:embed templates/*.md
var defaultTemplates embed.FS

// TemplateNames are the built-in templates, in Python's order.
var TemplateNames = []string{"slice.md", "roadmap.md", "row.md", "relay-brief.md"}

// RelayBriefKeys are the placeholders relay-brief.md may use.
var RelayBriefKeys = []string{
	"id", "title", "size", "effort", "worktree", "branch", "run", "step",
	"roles", "finish_override", "commit_title", "parallel", "contract",
}

// Default returns the built-in text of a template, or "" for an unknown name.
func Default(name string) string {
	data, err := defaultTemplates.ReadFile("templates/" + name)
	if err != nil {
		return ""
	}
	return string(data)
}

// Defaults returns every built-in template by name.
func Defaults() map[string]string {
	out := map[string]string{}
	for _, name := range TemplateNames {
		out[name] = Default(name)
	}
	return out
}

// Effective returns a project's text for a template, or the default when
// the project has no file (text is nil).
func Effective(name string, text *string) string {
	if text == nil {
		return Default(name)
	}
	return *text
}

// IsCustomized reports whether a project's copy differs from the default; a
// missing file counts as the default.
func IsCustomized(name string, text *string) bool {
	return text != nil && *text != Default(name)
}

// Require returns nil for a template name, or an unknown_template error that
// lists the valid ones.
func Require(name string) error {
	for _, known := range TemplateNames {
		if name == known {
			return nil
		}
	}
	return &serr.SlicerError{Code: "unknown_template", Message: fmt.Sprintf(
		"%s is not a template; the templates are %s", pytext.Repr(name), strings.Join(TemplateNames, ", "))}
}

// Template reads one of the project's templates from .slicer/templates/,
// or the text a staged `template set` holds for it. A missing file is code
// state: a render never falls back to the default.
func Template(st *store.State, name string) (string, error) {
	text, err := st.TemplateExact(name)
	if err != nil {
		return "", err
	}
	if text == nil {
		return "", templateMissing(st.TemplatePath(name), name)
	}
	return *text, nil
}

// RequireTemplateText reads root's copy of template name byte for byte, as
// `slicer template show` prints it, without loading the project. A missing
// file is the state error a render gives.
func RequireTemplateText(root, name string) (string, error) {
	text, err := store.ReadTemplateExact(root, name)
	if err != nil {
		return "", err
	}
	if text == nil {
		return "", templateMissing(filepath.Join(root, store.DirName, store.TemplatesDirName, name), name)
	}
	return *text, nil
}

func templateMissing(path, name string) error {
	return &serr.SlicerError{Code: "state", Message: fmt.Sprintf(
		"%s: template missing; run `slicer template reset %s` to restore it", path, name)}
}
