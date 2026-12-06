package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/config"
	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/feedback"
	"github.com/squalor-xyz/slicer-go/internal/github"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/store"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
)

// The feedback log and the two commands that reach GitHub (Python
// cli_track.py). `feedback` and `feedback-report` are not roadmap writes: they
// take the project lock themselves and never touch the index, history or
// render. `issues-pull` is one, but it fetches before it locks.

func init() {
	handlers["feedback"] = Handler{Run: runFeedback}
	handlers["feedback-report"] = Handler{Run: runFeedbackReport}
	// Python does not mark issues-pull `mutates`: the dispatcher would hold the
	// project lock across gh, which may wait on the network or a login prompt.
	// The handler locks, refuses a merge and heals the render for the write
	// itself, and applies --strict in Python's order.
	handlers["issues-pull"] = Handler{Run: runIssuesPull, Mutating: true, OwnFlagChecks: true}
}

// feedbackShown is how the log is named in output.
const feedbackShown = store.DirName + "/" + feedback.LogName

// locked runs fn under the project lock of root.
func locked(root string, fn func() error) error {
	release, err := store.ProjectLock(root, store.LockTimeout())
	if err != nil {
		return err
	}
	defer release()
	return fn()
}

// pyPath is str(Path(p)): empty parts and "." parts dropped, ".." kept.
func pyPath(p string) string {
	// Windows pathlib reads both separators and prints backslashes; here the two
	// conversions do nothing off Windows, where a backslash is an ordinary
	// character.
	return filepath.FromSlash(pyPathSlash(filepath.ToSlash(p)))
}

// pyPathSlash is pyPath for a path written with forward slashes.
func pyPathSlash(p string) string {
	lead := ""
	if strings.HasPrefix(p, "//") && !strings.HasPrefix(p, "///") {
		lead = "//"
	} else if strings.HasPrefix(p, "/") {
		lead = "/"
	}
	var parts []string
	for _, part := range strings.Split(p, "/") {
		if part != "" && part != "." {
			parts = append(parts, part)
		}
	}
	if joined := strings.Join(parts, "/"); lead+joined != "" {
		return lead + joined
	}
	return "."
}

// sharedEvidence checks a shared entry's flags and returns its evidence.
// Every refusal is usage.
func sharedEvidence(ctx *Context) (string, error) {
	a := ctx.Args
	if a.Has("text") {
		return "", usageError("--text cannot be combined with --proposal; give the evidence with --evidence, --file, or --stdin")
	}
	if pytext.Strip(a.String("proposal")) == "" {
		return "", usageError("--proposal is empty")
	}
	for _, f := range []struct{ flag, dest string }{
		{"--proposal", "proposal"}, {"--tool", "tool"}, {"--by", "by"}, {"--project", "project"}, {"--run", "run"},
	} {
		if a.Has(f.dest) && strings.ContainsAny(a.String(f.dest), "\n\r|") {
			return "", usageError(f.flag + " must be one line with no '|'")
		}
	}
	given := 0
	for _, has := range []bool{a.Has("evidence"), a.Has("file"), a.Bool("stdin")} {
		if has {
			given++
		}
	}
	if given != 1 {
		return "", usageError("give the evidence with exactly one of --evidence, --file, or --stdin")
	}
	var evidence string
	switch {
	case a.Has("evidence"):
		evidence = a.String("evidence")
	case a.Has("file"):
		text, err := readUserFile(a.String("file"))
		if err != nil {
			return "", err
		}
		evidence = text
	default:
		data, err := io.ReadAll(ctx.Stdin)
		if err != nil {
			return "", err
		}
		evidence = jsonio.UniversalNewlines(string(data))
	}
	if pytext.Strip(evidence) == "" {
		return "", usageError("the evidence is empty")
	}
	return evidence, nil
}

// runFeedback appends to, prints or exports the local feedback log. Every
// usage check comes before the project is looked up and the lock is taken.
func runFeedback(ctx *Context) (int, error) {
	a := ctx.Args
	sharedFlags := false
	for _, dest := range []string{"tool", "evidence", "by", "project", "run"} {
		sharedFlags = sharedFlags || a.Has(dest)
	}
	out := a.Has("out")
	if out {
		if a.Has("kind") || a.Has("item") || a.Has("text") || a.Has("file") || a.Bool("stdin") || a.Has("proposal") || sharedFlags {
			return 0, usageError("--out cannot be combined with --kind, --text, --file, --stdin, --item, " +
				"--proposal, --evidence, --tool, --by, --project, or --run")
		}
	} else if a.Bool("force") {
		return 0, usageError("--force is valid only with --out")
	}
	if !a.Has("proposal") && sharedFlags {
		return 0, usageError("--tool, --evidence, --by, --project and --run need --proposal")
	}
	appending := a.Has("kind")
	if !appending && !out && (a.Has("item") || a.Has("text") || a.Has("file") || a.Bool("stdin") || a.Has("proposal")) {
		return 0, usageError("--text, --file, --stdin, --item, and --proposal need --kind")
	}
	var body string
	if appending {
		if err := feedback.RequireKind(a.String("kind")); err != nil {
			return 0, err
		}
		if a.Has("proposal") {
			text, err := sharedEvidence(ctx)
			if err != nil {
				return 0, err
			}
			body = text
		} else {
			if bodySources(a) != 1 {
				return 0, usageError("give the feedback body with exactly one of --text, --file, or --stdin")
			}
			text, err := bodyFrom(ctx, "")
			if err != nil {
				return 0, err
			}
			if text != nil {
				body = *text
			}
		}
	}
	root, err := store.Discover(a.String("root"))
	if err != nil {
		return 0, err
	}
	var shared *feedback.Shared
	if appending && a.Has("proposal") {
		cfg, err := config.Load(filepath.Join(root, store.DirName, store.ConfigName))
		if err != nil {
			return 0, err
		}
		by, err := vcs.Identity(root, cfg.ClaimOwner, a.String("by"))
		if err != nil {
			return 0, err
		}
		shared = &feedback.Shared{Proposal: a.String("proposal"), Evidence: body, By: by,
			Tool: pytext.Strip(a.String("tool")), Project: pytext.Strip(a.String("project"))}
		if shared.Tool == "" {
			shared.Tool = feedback.DefaultTool
		}
		if shared.Project == "" {
			shared.Project = filepath.Base(root)
		}
		if run := pytext.Strip(a.String("run")); run != "" {
			shared.Run = &run
		}
	}
	err = locked(root, func() error {
		switch {
		case appending:
			text := body
			if shared != nil {
				text = ""
			}
			entry, existing, err := feedback.Append(root, a.String("kind"), text, a.String("item"), shared)
			if err != nil {
				return err
			}
			message := "added feedback to " + feedbackShown
			if existing {
				message = fmt.Sprintf("feedback %s is already in %s (at %s); nothing added", entry.Key, feedbackShown, entry.At)
			}
			_, err = emit(ctx, jsonio.Object{{Key: "path", Value: jsonio.String(feedbackShown)},
				{Key: "entry", Value: entry.ToDict()}, {Key: "existing", Value: jsonio.Bool(existing)}}, message)
			return err
		case out:
			// Python's Path(args.out) normalises the text before anything uses it.
			shown := pyPath(a.String("out"))
			if err := feedback.Export(root, shown, a.Bool("force")); err != nil {
				return err
			}
			_, err := emit(ctx, jsonio.Object{{Key: "path", Value: jsonio.String(feedbackShown)},
				{Key: "out", Value: jsonio.String(shown)}}, "wrote "+feedbackShown+" to "+shown)
			return err
		}
		entries, err := feedback.Read(root)
		if err != nil {
			return err
		}
		text := "no feedback entries in " + feedbackShown
		list := jsonio.Array{}
		if len(entries) > 0 {
			data, err := os.ReadFile(feedback.LogPath(root))
			if err != nil {
				return err
			}
			text = strings.TrimRight(string(data), "\n")
		}
		for _, e := range entries {
			list = append(list, e.ToDict())
		}
		_, err = emit(ctx, jsonio.Object{{Key: "path", Value: jsonio.String(feedbackShown)},
			{Key: "entries", Value: list}}, text)
		return err
	})
	return 0, err
}

// repoOf is the repository a command works on: --repo, else issues_repo.
// what is "destination" or "source" in the refusal when there is none.
func repoOf(a *Args, root, what string) (string, error) {
	repo := ""
	if a.Has("repo") {
		repo = a.String("repo")
	} else {
		cfg, err := config.Load(filepath.Join(root, store.DirName, store.ConfigName))
		if err != nil {
			return "", err
		}
		repo = cfg.IssuesRepo
	}
	if repo == "" {
		return "", usageError("no " + what + " repository: pass --repo OWNER/REPO or set issues_repo in " +
			store.DirName + "/" + store.ConfigName)
	}
	if err := github.RequireRepo(repo); err != nil {
		return "", err
	}
	return repo, nil
}

// runFeedbackReport files bug and feature entries (or the kinds named) from
// the log as GitHub issues. It takes the lock to read the entries and again to
// record each filed one, and never holds it across gh.
func runFeedbackReport(ctx *Context) (int, error) {
	a := ctx.Args
	dry := a.Bool("dry_run")
	if dry == a.Bool("yes") {
		return 0, usageError("pass exactly one of --dry-run (preview) or --yes (file the issues)")
	}
	var kinds []string
	for _, kind := range a.Strings("kind") {
		if !contains(kinds, kind) {
			kinds = append(kinds, kind)
		}
	}
	if len(kinds) == 0 {
		kinds = []string{"bug", "feature"}
	}
	for _, kind := range kinds {
		if !contains(feedback.Kinds, kind) {
			return 0, usageError(fmt.Sprintf("unknown feedback kind %s; choose from %s", pytext.Repr(kind), strings.Join(feedback.Kinds, ", ")))
		}
	}
	root, err := store.Discover(a.String("root"))
	if err != nil {
		return 0, err
	}
	repo, err := repoOf(a, root, "destination")
	if err != nil {
		return 0, err
	}
	var selected []feedback.Hashed
	if err := locked(root, func() error {
		done, err := feedback.ReportedHashes(root, repo)
		if err != nil {
			return err
		}
		all, err := feedback.HashedEntries(root)
		if err != nil {
			return err
		}
		for _, h := range all {
			if done[h.Hash] || !contains(kinds, h.Entry.Kind) {
				continue
			}
			if a.Has("item") && (h.Entry.Item == "" || h.Entry.Item != a.String("item")) {
				continue
			}
			selected = append(selected, h)
		}
		return nil
	}); err != nil {
		return 0, err
	}
	shape := func(h feedback.Hashed) jsonio.Object {
		o := jsonio.Object{{Key: "entry", Value: jsonio.String(h.Hash)}, {Key: "kind", Value: jsonio.String(h.Entry.Kind)},
			{Key: "at", Value: jsonio.String(h.Entry.At)}}
		if h.Entry.Item != "" {
			o = append(o, jsonio.Member{Key: "item", Value: jsonio.String(h.Entry.Item)})
		}
		return append(o, jsonio.Member{Key: "title", Value: jsonio.String(feedback.IssueTitle(h.Entry))})
	}
	document := func(dryRun bool, issues, unmarked jsonio.Array) jsonio.Object {
		return jsonio.Object{{Key: "repo", Value: jsonio.String(repo)}, {Key: "dry_run", Value: jsonio.Bool(dryRun)},
			{Key: "issues", Value: issues}, {Key: "unmarked", Value: unmarked}}
	}
	if len(selected) == 0 {
		return emit(ctx, document(dry, jsonio.Array{}, jsonio.Array{}),
			"nothing to file to "+repo+" from "+feedbackShown, "issues", "unmarked")
	}
	if dry {
		issues := jsonio.Array{}
		var blocks []string
		for _, h := range selected {
			body := feedback.IssueBody(h.Entry)
			issues = append(issues, append(shape(h), jsonio.Member{Key: "body", Value: jsonio.String(body)}))
			blocks = append(blocks, "would file to "+repo+": "+feedback.IssueTitle(h.Entry)+"\n"+body)
		}
		return emit(ctx, document(true, issues, jsonio.Array{}), strings.TrimRight(strings.Join(blocks, "\n"), "\n"), "unmarked")
	}
	filed, unmarked := jsonio.Array{}, jsonio.Array{}
	var urls []string
	for position, h := range selected {
		number, url, err := github.CreateIssue(repo, feedback.IssueTitle(h.Entry), feedback.IssueBody(h.Entry))
		if err != nil {
			var se *serr.SlicerError
			if !errors.As(err, &se) || se.Code != "external" {
				return 0, err
			}
			earlier := strings.Join(urls, ", ")
			if earlier == "" {
				earlier = "none"
			}
			return 0, &serr.SlicerError{Code: "external", Message: fmt.Sprintf(
				"stopped at entry %d of %d (%s at %s): %s. Filed and recorded before it: %s",
				position+1, len(selected), h.Entry.Kind, h.Entry.At, se.Message, earlier)}
		}
		issue := append(shape(h), jsonio.Member{Key: "issue", Value: jsonio.Int(number)}, jsonio.Member{Key: "url", Value: jsonio.String(url)})
		// Record only an entry that still reads as it did when it was sent.
		if err := locked(root, func() error {
			current, err := feedback.HashedEntries(root)
			if err != nil {
				return err
			}
			for _, c := range current {
				if c.Hash == h.Hash {
					if err := feedback.RecordFiled(root, h.Hash, repo, number, url); err != nil {
						return err
					}
					filed = append(filed, issue)
					urls = append(urls, url)
					return nil
				}
			}
			unmarked = append(unmarked, issue)
			fmt.Fprintf(ctx.Stderr, "slicer: filed %s, but the %s entry at %s changed while it was sent, so it is not marked; "+
				"a later run may file it again\n", url, h.Entry.Kind, h.Entry.At)
			return nil
		}); err != nil {
			return 0, err
		}
	}
	// Filed entries first, then the unmarked ones, as Python lists them.
	var lines []string
	for _, set := range []jsonio.Array{filed, unmarked} {
		for _, issue := range set {
			lines = append(lines, "filed "+memberText(issue, "url")+" "+memberText(issue, "title"))
		}
	}
	return emit(ctx, document(false, filed, unmarked), strings.Join(lines, "\n"), "issues", "unmarked")
}

// memberText is the text of key in a JSON object value.
func memberText(v jsonio.Value, key string) string {
	obj, _ := v.(jsonio.Object)
	for _, m := range obj {
		if m.Key == key {
			s, _ := m.Value.(jsonio.String)
			return string(s)
		}
	}
	return ""
}

// issuesPullLimit is the default --limit.
const issuesPullLimit = 30

// runIssuesPull files a project's open GitHub issues as unscored roadmap
// rows. The fetch runs without the project lock; the write takes it, refuses a
// merge, heals a stale render, reloads, and goes through Mutate so --render
// and --strict behave as for add.
func runIssuesPull(ctx *Context) (int, error) {
	a := ctx.Args
	limit, ok := a.Int("limit")
	if !ok {
		limit = issuesPullLimit
	}
	if limit < 1 || limit > 100 {
		return 0, usageError(fmt.Sprintf("--limit must be 1-100, not %d", limit))
	}
	dry := a.Bool("dry_run")
	renderOn := a.Bool("render") && !dry
	if a.Bool("strict") && !renderOn {
		return 0, usageError("--strict has no effect without --render")
	}
	root, err := store.Discover(a.String("root"))
	if err != nil {
		return 0, err
	}
	repo, err := repoOf(a, root, "source")
	if err != nil {
		return 0, err
	}
	issues, err := github.ListOpenIssues(repo, limit)
	if err != nil {
		return 0, err
	}
	st, err := store.Load(root)
	if err != nil {
		return 0, err
	}
	pulled, err := ops.PullIssues(st, repo, issues, false)
	if err != nil {
		return 0, err
	}
	if dry {
		return emitPulled(ctx, repo, pulled, true)
	}
	return 0, locked(root, func() error {
		// Python's _begin_write: refuse a merge, then heal a stale render.
		if err := requireNoMerge(root); err != nil {
			return err
		}
		// Python's _heal_render writes to sys.stderr itself, so the warning
		// survives a --strict failure that drops the buffered stderr.
		live := ctx.LiveStderr
		if live == nil {
			live = ctx.Stderr
		}
		healReport(live, root)
		st, err := store.Load(root)
		if err != nil {
			return err
		}
		// A row may have been filed while gh ran, so decide again on fresh state.
		pulled, err := ops.PullIssues(st, repo, issues, false)
		if err != nil {
			return err
		}
		var created []string
		if slicesAnyNew(pulled) {
			if err := ctx.Mutate(st, func() error {
				var err error
				pulled, err = ops.PullIssues(st, repo, issues, true)
				return err
			}); err != nil {
				return err
			}
			for _, p := range pulled {
				if !p.Existing {
					created = append(created, p.ID)
				}
			}
		}
		if _, err := emitPulled(ctx, repo, pulled, false); err != nil {
			return err
		}
		if len(created) > 0 {
			verb, rank := "are", "they rank"
			if len(created) == 1 {
				verb, rank = "is", "it ranks"
			}
			fmt.Fprintf(ctx.Stderr, "slicer: %s %s unscored (importance 2, urgency 2, no effort), so %s on nothing; "+
				"score with `slicer set ID` later.\n", strings.Join(created, ", "), verb, rank)
		}
		return nil
	})
}

// slicesAnyNew reports whether a pull would file at least one row.
func slicesAnyNew(pulled []ops.Pulled) bool {
	for _, p := range pulled {
		if !p.Existing {
			return true
		}
	}
	return false
}

// emitPulled prints what a pull filed, or in a dry run would file.
func emitPulled(ctx *Context, repo string, pulled []ops.Pulled, dry bool) (int, error) {
	items := jsonio.Array{}
	created, reused := jsonio.Array{}, jsonio.Array{}
	var fresh, again []string
	for _, p := range pulled {
		var id jsonio.Value = jsonio.Null{}
		if p.ID != "" {
			id = jsonio.String(p.ID)
		}
		items = append(items, jsonio.Object{{Key: "number", Value: jsonio.Number(p.Number)}, {Key: "title", Value: jsonio.String(p.Title)},
			{Key: "key", Value: jsonio.String(p.Key)}, {Key: "id", Value: id}, {Key: "existing", Value: jsonio.Bool(p.Existing)}})
		switch {
		case p.Existing:
			reused = append(reused, jsonio.String(p.ID))
			again = append(again, fmt.Sprintf("reused %s  #%s  %s", p.ID, p.Number, p.Title))
		case dry:
			fresh = append(fresh, fmt.Sprintf("would file #%s  %s", p.Number, p.Title))
		default:
			created = append(created, jsonio.String(p.ID))
			fresh = append(fresh, fmt.Sprintf("filed %s  #%s  %s", p.ID, p.Number, p.Title))
		}
	}
	lines := append(fresh, again...)
	if !slicesAnyNew(pulled) {
		lines = append(lines, "nothing new to file from "+repo)
	}
	return emit(ctx, jsonio.Object{{Key: "repo", Value: jsonio.String(repo)}, {Key: "dry_run", Value: jsonio.Bool(dry)},
		{Key: "created", Value: created}, {Key: "reused", Value: reused}, {Key: "items", Value: items}},
		strings.Join(lines, "\n"), "created", "reused")
}
