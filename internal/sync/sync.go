package sync

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/config"
	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// The details a plan reports.
const (
	DetailMissing = "file not found"
	DetailStale   = "line is stale"
)

// Plan is one target compared with its file: Stale when the file is missing
// or would change, with Detail saying which; a current target has no detail.
type Plan struct {
	Target, Path, Detail string
	Stale                bool
}

// ToDict is the plan's JSON form, {target, path, stale, detail}.
func (p Plan) ToDict() jsonio.Object {
	return jsonio.Object{
		{Key: "target", Value: jsonio.String(p.Target)},
		{Key: "path", Value: jsonio.String(p.Path)},
		{Key: "stale", Value: jsonio.Bool(p.Stale)},
		{Key: "detail", Value: jsonio.String(p.Detail)},
	}
}

// Check plans every target against the files on disk, in config order, and
// writes nothing.
func Check(st *store.State) ([]Plan, error) {
	plans := make([]Plan, 0, len(st.Config.SyncTargets))
	for _, t := range st.Config.SyncTargets {
		p, _, err := plan(st, t)
		if err != nil {
			return nil, err
		}
		plans = append(plans, p)
	}
	return plans, nil
}

// Sync plans each target in config order and writes it when it is stale and
// its file exists, before planning the next: a later target on the same file
// sees what an earlier one wrote, and a target that fails leaves the earlier
// writes in place. A missing file is reported, never created.
func Sync(st *store.State) ([]Plan, error) {
	plans := make([]Plan, 0, len(st.Config.SyncTargets))
	for _, t := range st.Config.SyncTargets {
		p, text, err := plan(st, t)
		if err != nil {
			return nil, err
		}
		if p.Stale && p.Detail == DetailStale {
			if err := os.WriteFile(targetPath(st, t), []byte(text), 0o666); err != nil {
				return nil, &serr.SlicerError{Code: "io", Message: err.Error()}
			}
		}
		plans = append(plans, p)
	}
	return plans, nil
}

func targetPath(st *store.State, t config.SyncTarget) string {
	p := filepath.FromSlash(t.Path)
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(st.Root, p)
}

// plan reads t's file and returns its plan and the text it should hold. The
// order of failures is Python's: a stat error Python's Path.is_file ignores
// (ENOENT, ENOTDIR, EBADF, ELOOP, plus three Windows codes; see
// isIgnoredStatError) or a non-regular file is a stale plan; any other stat
// error is code io; then a match count other than t.Count is
// code config; then the pointers and t.Template are expanded (code render for
// an unknown placeholder). The text is read with Python's universal newlines
// (CRLF and a lone CR become LF) and the synced text keeps LF. Each match is
// replaced by the expanded template, taken literally.
func plan(st *store.State, t config.SyncTarget) (Plan, string, error) {
	p := Plan{Target: t.Name, Path: t.Path}
	path := targetPath(st, t)
	info, err := os.Stat(path)
	if isIgnoredStatError(err) || err == nil && !info.Mode().IsRegular() {
		p.Stale, p.Detail = true, DetailMissing
		return p, "", nil
	}
	if err != nil {
		return p, "", &serr.SlicerError{Code: "io", Message: err.Error()}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return p, "", &serr.SlicerError{Code: "io", Message: err.Error()}
	}
	text := strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\r", "\n")
	re, err := regexp.Compile("(?m)" + t.Match)
	if err != nil {
		return p, "", &serr.SlicerError{Code: "config", Message: fmt.Sprintf(
			"sync target %s: match %s is not a valid regular expression: %v", pytext.Repr(t.Name), pytext.Repr(t.Match), err)}
	}
	matches := re.FindAllStringIndex(text, -1)
	if len(matches) != t.Count {
		return p, "", &serr.SlicerError{Code: "config", Message: fmt.Sprintf(
			"sync target %s: pattern %s matched %d lines in %s, expected %d",
			pytext.Repr(t.Name), pytext.Repr(t.Match), len(matches), t.Path, t.Count)}
	}
	line, err := renderTarget(st.Config, st.Index, t)
	if err != nil {
		return p, "", err
	}
	var b strings.Builder
	last := 0
	for _, m := range matches {
		b.WriteString(text[last:m[0]])
		b.WriteString(line)
		last = m[1]
	}
	b.WriteString(text[last:])
	synced := b.String()
	if synced != text {
		p.Stale, p.Detail = true, DetailStale
	}
	return p, synced, nil
}

// renderTarget expands t.Template with {{next}}, {{later}}, {{count}} (every
// row), {{open}} and {{done}} (the rows with open_status and done_status,
// exclude flags or not); both pointers are worked out whichever the template
// uses.
func renderTarget(cfg *config.Config, ix *model.Index, t config.SyncTarget) (string, error) {
	next, err := NextPointer(cfg, ix)
	if err != nil {
		return "", err
	}
	later, err := LaterPointer(cfg, ix)
	if err != nil {
		return "", err
	}
	open, done := 0, 0
	for n := range ix.Items {
		if ix.Items[n].Status == cfg.OpenStatus {
			open++
		}
		if ix.Items[n].Status == cfg.DoneStatus {
			done++
		}
	}
	return render.Expand(t.Template, map[string]string{"next": next, "later": later,
		"count": strconv.Itoa(len(ix.Items)), "open": strconv.Itoa(open), "done": strconv.Itoa(done)})
}

func excluded(cfg *config.Config, it *model.Item) bool {
	for _, f := range it.Flags {
		if slices.Contains(cfg.ExcludeFlags, f) {
			return true
		}
	}
	return false
}

// NextItem is the row the sync next pointer names: the first row in table
// order whose status is open_status and that carries no exclude flag, or nil.
// Unlike `slicer next` it neither ranks nor skips blocked or held rows.
func NextItem(cfg *config.Config, ix *model.Index) *model.Item {
	for n := range ix.Items {
		it := &ix.Items[n]
		if it.Status == cfg.OpenStatus && !excluded(cfg, it) {
			return it
		}
	}
	return nil
}

// NextPointer is pointers.next_format expanded with the NextItem's {{id}} and
// {{title}} (its short title when set), or pointers.next_empty as written
// when there is none.
func NextPointer(cfg *config.Config, ix *model.Index) (string, error) {
	it := NextItem(cfg, ix)
	if it == nil {
		return cfg.NextEmpty, nil
	}
	return render.Expand(cfg.NextFormat, map[string]string{"id": it.ID, "title": it.DisplayTitle()})
}

func malformed(what string) error {
	return &serr.SlicerError{Code: "config", Message: what}
}

// laterString reads an optional string member of a pointers.later object.
func laterString(obj jsonio.Object, key, def, what string) (string, error) {
	for _, m := range obj {
		if m.Key != key {
			continue
		}
		s, ok := m.Value.(jsonio.String)
		if !ok {
			return "", malformed(what + " must be a string")
		}
		return string(s), nil
	}
	return def, nil
}

// LaterPointer is the pointers.later summary: for each group in order, the
// ids of the rows with the group's status and no exclude flag, in table
// order, less the first when skip_first is set; a group with rows becomes its
// prefix and the ids joined by item_sep. The parts, then a non-empty suffix,
// are joined by group_sep. Missing keys default to group_sep "; ", item_sep
// "/", no groups, no skip, no prefix and no suffix; a group without a string
// status matches no row, and skip_first counts as Python's truthiness. Any
// other value of the wrong type is code config, where Python fails with a
// TypeError or AttributeError.
func LaterPointer(cfg *config.Config, ix *model.Index) (string, error) {
	spec, ok := cfg.Later.(jsonio.Object)
	if !ok {
		return "", malformed("pointers.later must be an object")
	}
	groupSep, err := laterString(spec, "group_sep", "; ", "pointers.later.group_sep")
	if err != nil {
		return "", err
	}
	itemSep, err := laterString(spec, "item_sep", "/", "pointers.later.item_sep")
	if err != nil {
		return "", err
	}
	suffix, err := laterString(spec, "suffix", "", "pointers.later.suffix")
	if err != nil {
		return "", err
	}
	var groups jsonio.Array
	for _, m := range spec {
		if m.Key == "groups" {
			if groups, ok = m.Value.(jsonio.Array); !ok {
				return "", malformed("pointers.later.groups must be a list")
			}
		}
	}
	var parts []string
	for _, g := range groups {
		group, ok := g.(jsonio.Object)
		if !ok {
			return "", malformed("a pointers.later group must be an object")
		}
		prefix, err := laterString(group, "prefix", "", "a pointers.later group's prefix")
		if err != nil {
			return "", err
		}
		status, hasStatus, skipFirst := "", false, false
		for _, m := range group {
			switch m.Key {
			case "status":
				// Python compares any value with the row's status: only a
				// string can match.
				var s jsonio.String
				s, hasStatus = m.Value.(jsonio.String)
				status = string(s)
			case "skip_first":
				skipFirst = truthy(m.Value)
			}
		}
		var ids []string
		for n := range ix.Items {
			it := &ix.Items[n]
			if hasStatus && it.Status == status && !excluded(cfg, it) {
				ids = append(ids, it.ID)
			}
		}
		if skipFirst && len(ids) > 0 {
			ids = ids[1:]
		}
		if len(ids) > 0 {
			parts = append(parts, prefix+strings.Join(ids, itemSep))
		}
	}
	if suffix != "" {
		parts = append(parts, suffix)
	}
	return strings.Join(parts, groupSep), nil
}

// truthy reports whether Python counts a JSON value as true.
func truthy(v jsonio.Value) bool {
	switch v := v.(type) {
	case nil, jsonio.Null:
		return false
	case jsonio.Bool:
		return bool(v)
	case jsonio.String:
		return v != ""
	case jsonio.Int:
		return v != 0
	case jsonio.Float:
		return v != 0
	case jsonio.Number:
		f, err := strconv.ParseFloat(string(v), 64)
		return err != nil || f != 0
	case jsonio.Array:
		return len(v) > 0
	case jsonio.Object:
		return len(v) > 0
	}
	return true
}
