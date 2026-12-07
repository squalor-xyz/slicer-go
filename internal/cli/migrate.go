package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/config"
	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/migrator"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

func init() {
	handlers["migrate"] = Handler{
		Run: runMigrate,
		// A migration that creates the roadmap has no project of its own to
		// lock yet, and must not take the lock of one above it. A --dry-run
		// of a configured project locks too, as Python.
		Locks: func(a *Args) bool {
			return regularFile(filepath.Join(a.String("root"), store.DirName, store.ConfigName))
		},
		Mutating:     true,
		ChangesState: func(a *Args) bool { return !a.Bool("dry_run") },
	}
}

// regularFile is Python's Path.is_file.
func regularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// runMigrate is Python cmd_migrate: it converts the legacy tree --from names
// into the tracking directory of the --root directory itself. It prints the
// census; a tree with problems is refused at exit 1 and --dry-run writes
// nothing. Under --render --strict the migration and its render land together
// or the directory is restored, and a refusal prints nothing.
func runMigrate(ctx *Context) (int, error) {
	a := ctx.Args
	root, err := outlinePath(a.String("root"), ".")
	if err != nil {
		return 0, err
	}
	from := "docs/slices"
	if a.Has("source") {
		from = a.String("source")
	}
	source, err := outlinePath(a.String("root"), from)
	if err != nil {
		return 0, err
	}
	base := filepath.Join(root, store.DirName)
	cfg := config.New()
	if path := filepath.Join(base, store.ConfigName); regularFile(path) {
		if cfg, err = config.Load(path); err != nil {
			return 0, err
		}
	}
	// migrate replaces config.json and index.json, so a roadmap that has items
	// is not overwritten by accident.
	if err := refuseExistingRoadmap(base, a.Bool("force") || a.Bool("dry_run")); err != nil {
		return 0, err
	}

	renderRoot := filepath.Join(base, store.RenderDirName)
	index, specs, report, err := migrator.Build(source, cfg, filepath.Join(renderRoot, render.SlicesSubdir), renderRoot)
	if err != nil {
		return 0, err
	}
	lines := migrateLines(source, cfg, report)
	say := func() (int, error) { return emit(ctx, report.ToDict(), strings.Join(lines, "\n")) }

	strict := a.Bool("strict")
	if len(report.Problems) > 0 {
		if strict {
			return serr.CheckFailed, nil
		}
		lines = append(lines, "refusing to write: fix the problems above, or re-run with --dry-run to inspect")
		if _, err := say(); err != nil {
			return 0, err
		}
		return serr.CheckFailed, nil
	}
	if a.Bool("dry_run") {
		lines = append(lines, fmt.Sprintf("would write %s/ under %s (nothing written)", store.DirName, root))
		return say()
	}

	write := func() error {
		n, err := ops.Migrate(root, cfg, index, specs)
		lines = append(lines, fmt.Sprintf("wrote      %d files under %s", n, base))
		return err
	}
	if strict {
		err = ops.Restoring(base, func() error {
			if err := write(); err != nil {
				return err
			}
			n, err := renderMigrated(root)
			ctx.rendered = &n
			return err
		})
		if err != nil {
			return 0, err
		}
		return say()
	}
	if err := write(); err != nil {
		return 0, err
	}
	if a.Bool("render") {
		st, err := store.Load(root)
		if err != nil {
			ctx.renderErr = err
		} else if err := ctx.Mutate(st, func() error { return nil }); err != nil {
			return 0, err
		}
	}
	return say()
}

// refuseExistingRoadmap refuses with already_exists when the index in base has
// items, unless replacing is allowed. An index that cannot be read refuses
// either way.
func refuseExistingRoadmap(base string, allowed bool) error {
	path := filepath.Join(base, store.IndexName)
	if !regularFile(path) {
		return nil
	}
	doc, err := jsonio.Read(path)
	if err != nil {
		return err
	}
	index, err := model.IndexFromDict(doc)
	if err != nil {
		return err
	}
	if len(index.Items) == 0 || allowed {
		return nil
	}
	return &serr.SlicerError{Code: "already_exists", Message: fmt.Sprintf(
		"%s already has a roadmap (%d items); migrate would replace it -- pass --force to overwrite, "+
			"or --dry-run to preview", base, len(index.Items))}
}

// renderMigrated renders the roadmap just written under root, restoring the
// render folder if a write fails, and returns how many files it touched.
func renderMigrated(root string) (int, error) {
	st, err := store.Load(root)
	if err != nil {
		return 0, err
	}
	expected, err := render.Plan(st)
	if err != nil {
		return 0, err
	}
	diff, err := render.Compare(expected, st.RenderDir())
	if err != nil {
		return 0, err
	}
	touched, err := writeRender(expected, st.RenderDir(), diff)
	return len(touched), err
}

// migrateLines is the census migrate prints.
func migrateLines(source string, cfg *config.Config, r *migrator.Report) []string {
	var sections []string
	for _, c := range r.OffSchemaSections[:min(6, len(r.OffSchemaSections))] {
		sections = append(sections, fmt.Sprintf("%s %d", c.Key, c.N))
	}
	lines := []string{
		"source     " + source,
		fmt.Sprintf("index      %d passes, %d group rows, %d items, next id %s", r.Passes, r.Groups, r.Items, r.NextID),
		"status     " + statusTally(&store.State{Config: cfg}, r.ByStatus),
		"sizes      " + countsText(r.BySize),
		fmt.Sprintf("slices     %d parsed, %d round-trip byte-identical", r.Slices, r.RoundtripOK),
		fmt.Sprintf("sections   %d off-schema: %s", len(r.OffSchemaSections), strings.Join(sections, ", ")),
		fmt.Sprintf("depends    %d edges", r.DependsEdges),
		fmt.Sprintf("reconcile  %d title, %d findings, %d trees differences - both sides kept",
			r.TitleDifferences, r.FindingsDifferences, r.TreesDifferences),
	}
	for _, w := range r.Warnings {
		lines = append(lines, "warn       "+w)
	}
	for _, p := range r.Problems {
		lines = append(lines, "PROBLEM    "+p)
	}
	return lines
}
