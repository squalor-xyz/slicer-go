package cli

import (
	"io"
	"strconv"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// `slicer changelog add|assemble|import` (Python cli_changelog.py). They change
// no tracking state: the entry files and the changelog lie outside .slicer/, so
// the project lock is held for every one of them (Python's `mutates`) but no
// merge refusal or render heal runs, and they take no --render or --strict.
// Each write is ops.Changelog*.
func init() {
	for name, run := range map[string]func(*Context) (int, error){
		"changelog/add": runChangelogAdd, "changelog/assemble": runChangelogAssemble, "changelog/import": runChangelogImport,
	} {
		handlers[name] = Handler{Run: run, Locks: alwaysLocks}
	}
}

// changelogText is the entry text of `changelog add`: --text exactly, or all
// of stdin. Neither, or both, is code usage.
func changelogText(ctx *Context) (string, error) {
	a := ctx.Args
	switch {
	case a.Has("text") && a.Bool("stdin"):
		return "", usageError("choose only one of --text and --stdin")
	case a.Has("text"):
		return a.String("text"), nil
	case a.Bool("stdin"):
		data, err := io.ReadAll(ctx.Stdin)
		if err != nil {
			return "", err
		}
		return jsonio.UniversalNewlines(string(data)), nil
	}
	return "", usageError("changelog add needs the entry text: pass --text TEXT or --stdin")
}

// listedFiles is the JSON list of the entry files a run acts on.
func listedFiles(files []ops.ChangelogFile) jsonio.Array {
	out := jsonio.Array{}
	for _, f := range files {
		out = append(out, jsonio.Object{{Key: "file", Value: jsonio.String(f.File)},
			{Key: "category", Value: jsonio.String(f.Category)}})
	}
	return out
}

// runChangelogAdd writes one item's entry file.
func runChangelogAdd(ctx *Context) (int, error) {
	a := ctx.Args
	text, err := changelogText(ctx)
	if err != nil {
		return 0, err
	}
	st, err := store.Load(a.String("root"))
	if err != nil {
		return 0, err
	}
	added, err := ops.ChangelogAdd(st, a.String("id"), optional(a, "category"), text, a.Bool("replace"))
	if err != nil {
		return 0, err
	}
	verb := "wrote"
	if added.Replaced {
		verb = "replaced"
	}
	return emit(ctx, jsonio.Object{
		{Key: "id", Value: jsonio.String(added.ID)},
		{Key: "path", Value: jsonio.String(added.Path)},
		{Key: "category", Value: jsonio.String(added.Category)},
		{Key: "replaced", Value: jsonio.Bool(added.Replaced)},
	}, verb+" "+added.Path)
}

// runChangelogAssemble writes every entry into the Unreleased section and
// deletes the files; with --dry-run it prints the changelog it would write.
func runChangelogAssemble(ctx *Context) (int, error) {
	st, err := store.Load(ctx.Args.String("root"))
	if err != nil {
		return 0, err
	}
	run, err := ops.ChangelogAssemble(st, ctx.Args.Bool("dry_run"))
	if err != nil {
		return 0, err
	}
	payload := jsonio.Object{
		{Key: "changelog", Value: jsonio.String(run.Changelog)},
		{Key: "dry_run", Value: jsonio.Bool(run.DryRun)},
		{Key: "entries", Value: listedFiles(run.Entries)},
	}
	if run.DryRun {
		payload = append(payload, jsonio.Member{Key: "text", Value: jsonio.String(run.Text)})
		if ctx.Args.Bool("json") {
			return emit(ctx, payload, "", "entries")
		}
		// Not emit: it ends the text with a newline, and the changelog is whole as it is.
		_, err := io.WriteString(ctx.Stdout, run.Text)
		return 0, err
	}
	text := "no entry files; nothing to assemble"
	if n := len(run.Entries); n > 0 {
		noun := "entries"
		if n == 1 {
			noun = "entry"
		}
		text = "assembled " + strconv.Itoa(n) + " " + noun + " into " + run.Changelog + " and removed their files"
	}
	return emit(ctx, payload, text, "entries")
}

// runChangelogImport splits the Unreleased section into one entry file per
// bullet.
func runChangelogImport(ctx *Context) (int, error) {
	st, err := store.Load(ctx.Args.String("root"))
	if err != nil {
		return 0, err
	}
	run, err := ops.ChangelogImport(st, ctx.Args.Bool("dry_run"))
	if err != nil {
		return 0, err
	}
	verb, left := "wrote", "left"
	if run.DryRun {
		verb, left = "would write", "would leave"
	}
	var lines []string
	for _, f := range run.Entries {
		if f.Category != "" {
			lines = append(lines, verb+" "+f.File+" ("+f.Category+")")
		} else {
			lines = append(lines, verb+" "+f.File)
		}
	}
	if len(run.Entries) > 0 {
		lines = append(lines, left+" the Unreleased section of "+run.Changelog+" empty")
	} else {
		lines = append(lines, "nothing to import in "+run.Changelog)
	}
	return emit(ctx, jsonio.Object{
		{Key: "changelog", Value: jsonio.String(run.Changelog)},
		{Key: "dry_run", Value: jsonio.Bool(run.DryRun)},
		{Key: "entries", Value: listedFiles(run.Entries)},
	}, strings.Join(lines, "\n"), "entries")
}
