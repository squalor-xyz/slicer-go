package render

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/ids"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// Plan returns the full expected contents of .slicer/render/, keyed by
// slash path relative to it: ROADMAP.md, ROADMAP.html and one markdown file
// per item that has a slice body. Templates are read in Python's order
// (roadmap.md, row.md, then slice.md), so the first problem reported is the
// same.
func Plan(st *store.State) (map[string][]byte, error) {
	cfg, ix := st.Config, st.Index
	roadmapTemplate, err := Template(st, "roadmap.md")
	if err != nil {
		return nil, err
	}
	rowTemplate, err := Template(st, "row.md")
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	if out[RoadmapName], err = RenderRoadmap(ix, cfg, roadmapTemplate, rowTemplate); err != nil {
		return nil, err
	}
	if out[RoadmapHTMLName], err = RenderHTML(ix, cfg); err != nil {
		return nil, err
	}
	// Python renders the relay-roles matrix to RELAY-ROLES.md. Its port has
	// not landed; rendering without it would delete that file as an orphan.
	if info, err := os.Stat(filepath.Join(st.Dir(), RelayRolesName)); err == nil && info.Mode().IsRegular() {
		return nil, &serr.SlicerError{Code: "not_implemented", Message: fmt.Sprintf(
			"slicer-go cannot render %s from %s yet", RelayRolesRenderName, RelayRolesName)}
	}
	sliceTemplate, err := Template(st, "slice.md")
	if err != nil {
		return nil, err
	}
	for n := range ix.Items {
		it := &ix.Items[n]
		sl, ok, err := st.Slices.Get(it.ID)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		// Write joins this onto the render root, so a bad id would escape it.
		if err := ids.RequireValid(it.ID); err != nil {
			return nil, err
		}
		data, err := renderSlice(sl, sliceTemplate, it.RenderedNotes(), headerLines(ix, it))
		if err != nil {
			return nil, err
		}
		out[SlicesSubdir+"/"+it.ID+".md"] = data
	}
	return out, nil
}

var formatRE = regexp.MustCompile(` Render format: (\p{Nd}+)\. `)

// RenderedFormat returns the render format a generated file's first line
// records. A legacy banner, a malformed number or a line that is not a
// banner has none.
func RenderedFormat(head string) (int, bool) {
	if !strings.HasPrefix(head, BannerPrefix) {
		return 0, false
	}
	m := formatRE.FindStringSubmatch(head)
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(pyDigits(m[1]))
	return n, err == nil
}

var (
	conflictOpen  = regexp.MustCompile(`(?m)^<<<<<<< `)
	conflictClose = regexp.MustCompile(`(?m)^>>>>>>> `)
)

// HasConflictMarkers reports whether text holds a Git conflict: an opening
// and a closing marker line.
func HasConflictMarkers(text string) bool {
	return conflictOpen.MatchString(text) && conflictClose.MatchString(text)
}

// StaleDetail says why one generated file is stale. Cause is missing,
// renderer_format, unknown_provenance, conflict_markers or content; Rendered
// and Running are set only for renderer_format.
type StaleDetail struct {
	File, Cause       string
	Rendered, Running *int
}

// Detail is the human explanation of the cause.
func (d StaleDetail) Detail() string {
	switch d.Cause {
	case "missing":
		return "file is missing; run `slicer render`"
	case "conflict_markers":
		return "holds merge conflict markers; any slicer write regenerates it, or run `slicer render`"
	case "renderer_format":
		return fmt.Sprintf("rendered with render format %d, running render format %d; "+
			"the renderer format differs, and state or templates may also have changed; "+
			"run `slicer render`", *d.Rendered, *d.Running)
	case "unknown_provenance":
		return "the header records no readable render format, so its provenance is unknown; run `slicer render`"
	}
	return "content differs from state at the same render format; run `slicer render`"
}

// ToDict is the detail's JSON form.
func (d StaleDetail) ToDict() jsonio.Object {
	out := jsonio.Object{{Key: "file", Value: jsonio.String(d.File)}, {Key: "cause", Value: jsonio.String(d.Cause)}}
	if d.Cause == "renderer_format" {
		out = append(out, jsonio.Member{Key: "rendered_format", Value: jsonio.Int(*d.Rendered)},
			jsonio.Member{Key: "running_format", Value: jsonio.Int(*d.Running)})
	}
	return append(out, jsonio.Member{Key: "detail", Value: jsonio.String(d.Detail())})
}

// Diff is how a render directory differs from a plan. Orphans are generated
// files no planned file matches; Kept are files without the banner, which
// belong to someone else and are left alone.
type Diff struct {
	Missing, Differing []string
	Details            []StaleDetail
	Orphans, Kept      []string
}

// Stale reports whether writing the plan would change anything.
func (d *Diff) Stale() bool { return len(d.Missing)+len(d.Differing)+len(d.Orphans) > 0 }

func differingDetail(rel string, got []byte) StaleDetail {
	text := string(got)
	if HasConflictMarkers(text) {
		return StaleDetail{File: rel, Cause: "conflict_markers"}
	}
	head, _, _ := strings.Cut(text, "\n")
	have, ok := RenderedFormat(head)
	if !ok {
		return StaleDetail{File: rel, Cause: "unknown_provenance"}
	}
	if have != RenderFormat {
		running := RenderFormat
		return StaleDetail{File: rel, Cause: "renderer_format", Rendered: &have, Running: &running}
	}
	return StaleDetail{File: rel, Cause: "content"}
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// Compare compares a plan with the render directory at root. It reads each
// planned file to compare its bytes, and reads each unplanned .md or .html
// file to tell an orphan from a foreign file by its first line.
func Compare(expected map[string][]byte, root string) (*Diff, error) {
	diff := &Diff{}
	rels := make([]string, 0, len(expected))
	for rel := range expected {
		rels = append(rels, rel)
	}
	slices.Sort(rels)
	for _, rel := range rels {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if !isFile(path) {
			diff.Missing = append(diff.Missing, rel)
			diff.Details = append(diff.Details, StaleDetail{File: rel, Cause: "missing"})
			continue
		}
		got, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if string(got) != string(expected[rel]) {
			diff.Differing = append(diff.Differing, rel)
			diff.Details = append(diff.Details, differingDetail(rel, got))
		}
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return diff, nil
	}
	var generated []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !(strings.HasSuffix(d.Name(), ".md") || strings.HasSuffix(d.Name(), ".html")) {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		generated = append(generated, filepath.ToSlash(rel))
		return err
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(generated, comparePaths)
	for _, rel := range generated {
		if _, ok := expected[rel]; ok {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return nil, err
		}
		head, _, _ := strings.Cut(string(data), "\n")
		if strings.HasPrefix(head, BannerPrefix) {
			diff.Orphans = append(diff.Orphans, rel)
		} else {
			diff.Kept = append(diff.Kept, rel)
		}
	}
	return diff, nil
}

// changed is the sorted union of the missing and differing files.
func changed(diff *Diff) []string {
	out := slices.Concat(diff.Missing, diff.Differing)
	slices.Sort(out)
	return slices.Compact(out)
}

// Write writes only the missing and differing files and deletes only the
// orphans, returning the paths it touched. It is not atomic: files written
// before a failure stay written.
func Write(expected map[string][]byte, root string, diff *Diff) ([]string, error) {
	var touched []string
	for _, rel := range changed(diff) {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
			return touched, err
		}
		if err := os.WriteFile(path, expected[rel], 0o666); err != nil {
			return touched, err
		}
		touched = append(touched, rel)
	}
	for _, rel := range diff.Orphans {
		if err := os.Remove(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
			return touched, err
		}
		touched = append(touched, rel)
	}
	return touched, nil
}

// WriteAtomic is Write that leaves root byte for byte unchanged when any
// write fails: it snapshots every file the write would replace or delete,
// notes the ones it would create, and on failure restores the snapshot and
// returns code render.
func WriteAtomic(expected map[string][]byte, root string, diff *Diff) ([]string, error) {
	saved := map[string][]byte{}
	var savedOrder, created []string
	all := slices.Concat(diff.Missing, diff.Differing, diff.Orphans)
	slices.Sort(all)
	for _, rel := range slices.Compact(all) {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if !isFile(path) {
			created = append(created, rel)
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		saved[rel] = data
		savedOrder = append(savedOrder, rel)
	}
	touched, err := Write(expected, root, diff)
	if err == nil {
		return touched, nil
	}
	if rerr := restore(root, saved, savedOrder, created); rerr != nil {
		return nil, rerr
	}
	var se *serr.SlicerError
	if errors.As(err, &se) {
		return nil, err
	}
	return nil, renderError("could not write render output, left it unchanged: %v", err)
}

// restore undoes a failed WriteAtomic: it rewrites the bytes it replaced or
// deleted and deletes the files it had created.
func restore(root string, saved map[string][]byte, order, created []string) error {
	for _, rel := range order {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
			return err
		}
		if err := os.WriteFile(path, saved[rel], 0o666); err != nil {
			return err
		}
	}
	for _, rel := range created {
		if path := filepath.Join(root, filepath.FromSlash(rel)); isFile(path) {
			if err := os.Remove(path); err != nil {
				return err
			}
		}
	}
	return nil
}
