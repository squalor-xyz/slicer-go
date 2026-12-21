package check

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/prose"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
	"github.com/squalor-xyz/slicer-go/internal/sync"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
	"github.com/squalor-xyz/slicer-go/internal/verify"
)

// Report is what one check run found. Only the render lists, stale sync and
// problems fail the check; warnings are advice.
type Report struct {
	StaleRender        []string
	StaleRenderDetails []render.StaleDetail
	OrphanRender       []string
	StaleSync          []string
	Problems           []string
	Warnings           []string
}

// OK reports whether the check passed.
func (r *Report) OK() bool {
	return len(r.StaleRender) == 0 && len(r.OrphanRender) == 0 && len(r.StaleSync) == 0 && len(r.Problems) == 0
}

// StaleRenderKind is roadmap_only for the merge's leftover, mixed for other
// stale renders, and "" when no render is stale.
//
// roadmap_only needs every stale path to be a whole-roadmap render, every
// stale cause to be content or conflict_markers (a missing file, an older
// render format or an unstamped header is not a merge), and no orphan, stale
// sync or problem. Any other stale render, including a roadmap render beside
// one of those, is mixed, so the merge line does not claim the case.
func (r *Report) StaleRenderKind() string {
	if len(r.StaleRender) == 0 {
		return ""
	}
	mergeShape := len(r.OrphanRender) == 0 && len(r.StaleSync) == 0 && len(r.Problems) == 0
	for _, rel := range r.StaleRender {
		if rel != render.RoadmapName && rel != render.RoadmapHTMLName {
			mergeShape = false
		}
	}
	for _, d := range r.StaleRenderDetails {
		if d.Cause != "content" && d.Cause != "conflict_markers" {
			mergeShape = false
		}
	}
	if mergeShape {
		return "roadmap_only"
	}
	return "mixed"
}

func stringArray(list []string) jsonio.Array {
	out := make(jsonio.Array, len(list))
	for n, s := range list {
		out[n] = jsonio.String(s)
	}
	return out
}

// ToDict is the report's JSON form, in Python's order: ok, the stale render
// lists, stale_render_kind when a render is stale, then the rest.
func (r *Report) ToDict() jsonio.Object {
	details := make(jsonio.Array, len(r.StaleRenderDetails))
	for n, d := range r.StaleRenderDetails {
		details[n] = d.ToDict()
	}
	out := jsonio.Object{
		{Key: "ok", Value: jsonio.Bool(r.OK())},
		{Key: "stale_render", Value: stringArray(r.StaleRender)},
		{Key: "stale_render_details", Value: details},
	}
	if kind := r.StaleRenderKind(); kind != "" {
		out = append(out, jsonio.Member{Key: "stale_render_kind", Value: jsonio.String(kind)})
	}
	return append(out,
		jsonio.Member{Key: "orphan_render", Value: stringArray(r.OrphanRender)},
		jsonio.Member{Key: "stale_sync", Value: stringArray(r.StaleSync)},
		jsonio.Member{Key: "problems", Value: stringArray(r.Problems)},
		jsonio.Member{Key: "warnings", Value: stringArray(r.Warnings)},
	)
}

func findingLine(f verify.Finding) string {
	if f.Item != "" {
		return f.Item + ": " + f.Message
	}
	return f.Message
}

// Run composes the checks, as Python check.run: render staleness against the
// planned render, stale sync targets, the offline integrity checks, and the
// advisory warnings. It reads and never writes. It returns the planned render
// and its comparison with the render directory, which `check --diff` shows.
func Run(st *store.State) (*Report, map[string][]byte, *render.Diff, error) {
	expected, err := render.Plan(st)
	if err != nil {
		return nil, nil, nil, err
	}
	diff, err := render.Compare(expected, st.RenderDir())
	if err != nil {
		return nil, nil, nil, err
	}
	report := &Report{}
	if st.Config.CommitRender {
		report.StaleRender = slices.Concat(diff.Missing, diff.Differing)
		slices.Sort(report.StaleRender)
		byFile := map[string]render.StaleDetail{}
		for _, d := range diff.Details {
			byFile[d.File] = d
		}
		for _, rel := range report.StaleRender {
			report.StaleRenderDetails = append(report.StaleRenderDetails, byFile[rel])
		}
		report.OrphanRender = slices.Clone(diff.Orphans)
	}

	plans, err := sync.Check(st)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, p := range plans {
		if p.Stale {
			report.StaleSync = append(report.StaleSync, p.Path+": "+p.Detail)
		}
	}

	offline, err := verify.Offline(st)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, f := range offline.Problems() {
		report.Problems = append(report.Problems, findingLine(f))
	}
	entryProblems, err := ops.ChangelogProblems(st)
	if err != nil {
		return nil, nil, nil, err
	}
	report.Problems = append(report.Problems, entryProblems...)
	for _, f := range offline.Findings {
		if f.Level == "warn" {
			report.Warnings = append(report.Warnings, findingLine(f))
		}
	}
	report.Warnings = append(report.Warnings, siblingCollisions(st)...)
	if advice := LegacyRolesAdvice(st.Root); advice != "" {
		report.Warnings = append(report.Warnings, advice)
	}
	report.Warnings = append(report.Warnings, gitignoreWarnings(st)...)
	report.Warnings = append(report.Warnings, untrackedSliceWarnings(st)...)
	report.Warnings = append(report.Warnings, promptWarnings(st)...)
	ids := itemIDs(st)
	for _, more := range []func() ([]string, error){
		func() ([]string, error) { return VagueAcceptanceWarnings(st) },
		func() ([]string, error) { return CheckLineTargets(st, ids) },
		func() ([]string, error) { return ChangelogSpecWarnings(st, ids) },
		func() ([]string, error) { return CheckLineCommands(st, ids) },
		func() ([]string, error) { return CheckLineMultiCommand(st, ids) },
		func() ([]string, error) { return CheckLineMainBase(st, ids) },
		func() ([]string, error) { return CheckLineCounts(st, ids) },
		func() ([]string, error) { return UnspecifiedWarnings(st) },
		func() ([]string, error) { return ReadyUnsizedWarnings(st) },
		func() ([]string, error) { return FilesAnchorWarnings(st) },
		func() ([]string, error) { return NoteSpecDriftWarnings(st) },
		func() ([]string, error) { return StaleListQuoteWarnings(st) },
		func() ([]string, error) { return MergedScopeBoundaryWarnings(st) },
		func() ([]string, error) { return FilesDirWarnings(st) },
		func() ([]string, error) { return FailingTestFileWarnings(st) },
		func() ([]string, error) { return FailingTestExistsWarnings(st) },
		func() ([]string, error) { return ListCopyWarnings(st) },
		func() ([]string, error) { return ImplementDependencyWarnings(st) },
		func() ([]string, error) { return ImplementEditWarnings(st) },
	} {
		lines, err := more()
		if err != nil {
			return nil, nil, nil, err
		}
		report.Warnings = append(report.Warnings, lines...)
	}
	if pin := prose.PinMismatch(st.Config.RelayContract); pin != "" {
		report.Warnings = append(report.Warnings, pin)
	}
	return report, expected, diff, nil
}

// LegacyRolesAdvice says what to do about a leftover relay-roles.md under the
// root's .slicer directory, or returns "" when there is none. Nothing reads
// that file any more. The same command removes it either way, but once the
// JSON exists it keeps the matrix someone built instead of writing the
// example.
func LegacyRolesAdvice(root string) string {
	base := filepath.Join(root, store.DirName)
	if info, err := os.Stat(filepath.Join(base, store.LegacyRolesName)); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	legacy := store.DirName + "/" + store.LegacyRolesName
	matrix := store.DirName + "/" + store.RolesName
	if _, err := os.Stat(filepath.Join(base, store.RolesName)); err == nil {
		return "legacy_relay_roles: " + legacy + " is ignored; the matrix is " + matrix +
			". Run `slicer relay-roles init --replace-legacy` to remove the old file and keep the matrix."
	}
	return "legacy_relay_roles: " + legacy + " is ignored; the matrix is now " + matrix +
		". Run `slicer relay-roles init --replace-legacy` to write the example matrix and remove the old file."
}

// promptWarnings warns about prompt files that are typos or hold unresolved
// merge conflicts: prompt files merge as plain text. Dotfiles (Finder's
// .DS_Store, editor swap files, jsonio's temporary files) are never prompts
// and are skipped.
func promptWarnings(st *store.State) []string {
	entries, err := os.ReadDir(st.PromptsDir())
	if err != nil {
		return nil
	}
	var warnings []string
	for _, e := range entries { // ReadDir sorts by file name, as Python's sorted glob
		path := filepath.Join(st.PromptsDir(), e.Name())
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
			continue
		}
		name, known := strings.CutSuffix(e.Name(), ".md")
		if !known || !slices.Contains(prose.PromptNames, name) {
			warnings = append(warnings, path+": unknown prompt file; choose "+strings.Join(prose.PromptNames, ", ")+
				"; use `slicer ai show NAME` and `slicer ai set NAME --file FILE`")
		} else if jsonio.HasConflictMarkers(path) {
			warnings = append(warnings, path+": prompt holds Git conflict markers; inspect with `slicer ai show "+name+"` "+
				"and replace with `slicer ai set "+name+" --file FILE`")
		}
	}
	return warnings
}

// siblingCollisions returns a warning for each id new on both sides that
// collides by case or has different titles here and in a sibling worktree.
// An id both checkouts inherited from their merge base is one item that one
// side retitled, which merges cleanly, so only an id new on both sides can
// collide.
func siblingCollisions(st *store.State) []string {
	if !vcs.IsRepo(st.Root) {
		return nil
	}
	var warnings []string
	ours := map[string]int{}
	for n := range st.Index.Items {
		ours[pytext.Casefold(st.Index.Items[n].ID)] = n
	}
	oursHead, _ := vcs.Resolve(st.Root, "HEAD")
	siblings, indexes := ops.SiblingIndexes(st.Root)
	for n, path := range siblings {
		var inherited map[string]bool // read once per sibling, only for a possible clash
		for i := range indexes[n].Items {
			theirs := &indexes[n].Items[i]
			at, ok := ours[pytext.Casefold(theirs.ID)]
			if !ok {
				continue
			}
			mine := &st.Index.Items[at]
			if mine.ID == theirs.ID && mine.Title == theirs.Title {
				continue
			}
			if inherited == nil {
				inherited = map[string]bool{}
				for value := range verify.InheritedIDs(st, oursHead, path) {
					inherited[pytext.Casefold(value)] = true
				}
			}
			if inherited[pytext.Casefold(theirs.ID)] {
				continue
			}
			name := filepath.Base(path)
			if mine.ID != theirs.ID {
				warnings = append(warnings, mine.ID+" here and "+theirs.ID+" in worktree "+name+" differ only in case; "+
					"the slice files will collide on merge as one file on a case-insensitive filesystem. "+
					"File this checkout's item under a new id before merging.")
			} else {
				warnings = append(warnings, theirs.ID+" is "+pytext.Repr(mine.Title)+" here but "+pytext.Repr(theirs.Title)+
					" in worktree "+name+"; the two will collide on merge. File this checkout's item "+
					"under a new id before merging.")
			}
		}
	}
	return warnings
}
