package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/output"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
)

// Version is the slicer-go version that --version and --about print. A release
// build replaces it with -ldflags "-X .../internal/cli.Version=X.Y.Z"; an
// unstamped build keeps the development version. It is a variable because the
// linker's -X flag cannot set a constant.
var Version = "0.0.0-dev"

// description and sourceURL are what --about prints, as Python's _DESCRIPTION
// and __url__ do.
const (
	description = "roadmap and slice manager"
	sourceURL   = "https://github.com/squalor-xyz/slicer"
)

// opt is a flag that stores one value.
func opt(names ...string) Flag { return Flag{Names: names} }

// on is a store_true flag.
func on(names ...string) Flag { return Flag{Names: names, Kind: KindTrue} }

func (f Flag) meta(m string) Flag       { f.Metavar = m; return f }
func (f Flag) dest(d string) Flag       { f.Dest = d; return f }
func (f Flag) app() Flag                { f.Kind = KindAppend; return f }
func (f Flag) req() Flag                { f.Required = true; return f }
func (f Flag) hide() Flag               { f.Hidden = true; return f }
func (f Flag) plus() Flag               { f.Nargs = "+"; return f }
func (f Flag) choices(c ...string) Flag { f.Choices = c; return f }
func (f Flag) conv(c Converter) Flag    { f.Convert = c; return f }

// The flags many commands share (Python cli_parser's common parents).
var (
	fRoot   = opt("--root")
	fJSON   = on("--json")
	fLean   = on("--lean")
	fRender = on("--render")
	fStrict = on("--strict")
	fCheck  = on("--check")
	fRecur  = on("-r", "--recursive")
)

// reads is --root, --json and --lean, then more.
func reads(more ...Flag) []Flag { return append([]Flag{fRoot, fJSON, fLean}, more...) }

// writes is reads plus --render and --strict, then more.
func writes(more ...Flag) []Flag {
	return append([]Flag{fRoot, fJSON, fLean, fRender, fStrict}, more...)
}

// pos is a positional; nargs is "", "?", "*" or "+".
func pos(dest, nargs string) Positional { return Positional{Dest: dest, Nargs: nargs} }

// posMeta is a positional with its own metavar.
func posMeta(dest, metavar, nargs string) Positional {
	return Positional{Dest: dest, Metavar: metavar, Nargs: nargs}
}

var pyIntPattern = regexp.MustCompile(`^[+-]?[0-9]+(_[0-9]+)*$`)

// pyInt parses s as Python's int(str) does for decimal text.
func pyInt(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if !pyIntPattern.MatchString(s) {
		return 0, false
	}
	n, err := strconv.Atoi(strings.ReplaceAll(s, "_", ""))
	return n, err == nil
}

// intType is argparse's type=int.
func intType(s string) (any, string) {
	if n, ok := pyInt(s); ok {
		return n, ""
	}
	return nil, "invalid int value: " + pytext.Repr(s)
}

// nonNegative accepts an integer >= 0.
func nonNegative(s string) (any, string) {
	if n, ok := pyInt(s); ok && n >= 0 {
		return n, ""
	}
	return nil, "must be a nonnegative integer"
}

// positive accepts an integer >= 1.
func positive(s string) (any, string) {
	if n, ok := pyInt(s); ok && n >= 1 {
		return n, ""
	}
	return nil, "must be an integer >= 1"
}

// Context is what a handler gets: its parsed arguments and the streams to
// read and write. Under --strict the output streams are buffers flushed only
// on success.
type Context struct {
	Args           *Args
	Stdin          io.Reader
	Stdout, Stderr io.Writer

	// LiveStderr is the process's stderr even under --strict, when Stderr is a
	// buffer dropped if the handler fails. A message Python writes straight to
	// sys.stderr, such as the render heal's, goes here. nil means Stderr.
	LiveStderr io.Writer

	// rendered is how many render files the mutation's render wrote, nil
	// when it did not render; renderErr is a --render failure after the
	// save.
	rendered  *int
	renderErr error

	// last holds the lines WriteLast kept for the end of the output.
	last []string

	// collect, when set, takes a read's result instead of Stdout, for -r and
	// snapshot: the shaped JSON value, or the text.
	collect func(jsonio.Value)
	// loaded, when set, is the project's state, already loaded by snapshot.
	loaded *store.State
}

// load returns the state of the project --root names, or the one the caller
// already loaded.
func (c *Context) load() (*store.State, error) {
	if c.loaded != nil {
		return c.loaded, nil
	}
	return store.Load(c.Args.String("root"))
}

// dumpJSON writes payload as it is, compact under --lean and indented
// otherwise, as Python's _dump_json.
func dumpJSON(ctx *Context, payload jsonio.Value) error {
	encode := jsonio.Encode
	if ctx.Args.Bool("lean") {
		encode = jsonio.EncodeCompact
	}
	b, err := encode(payload)
	if err != nil {
		return err
	}
	_, err = ctx.Stdout.Write(b)
	return err
}

// WriteLast prints a line that must end the text output, after any render
// summary, as Python's _write_last: a warning a reader must not miss belongs
// at the tail. Under --render the line is held for the dispatcher to print
// last; otherwise it is printed at once.
func (c *Context) WriteLast(line string) {
	if c.Args.Bool("render") && !c.Args.Bool("dry_run") {
		c.last = append(c.last, line)
		return
	}
	fmt.Fprintln(c.Stdout, line)
}

// RenderMode is the ops mode of a wrapped mutation's --render and --strict:
// save only, save then render, or render first. A --dry-run renders
// nothing.
func (c *Context) RenderMode() ops.Mode {
	return ops.ModeFor(c.Args.Bool("render") && !c.Args.Bool("dry_run"), c.Args.Bool("strict"))
}

// Mutate runs mutate through ops.RenderGated in the invocation's render mode
// and records what the render did for the dispatcher to report. A --render
// failure after mutate saved (without --strict) is not the handler's error:
// the change landed, so the handler prints its result and the dispatcher
// reports the failure. Any other failure comes back.
func (c *Context) Mutate(st *store.State, mutate func() error) error {
	return c.MutateIn(st, c.RenderMode(), mutate)
}

// MutateIn is Mutate in a mode the command chooses, as done --render, which
// is always render-first.
func (c *Context) MutateIn(st *store.State, mode ops.Mode, mutate func() error) error {
	saved := false
	touched, err := ops.RenderGated(st, mode, func() error {
		if err := mutate(); err != nil {
			return err
		}
		saved = true
		return nil
	})
	if err != nil {
		if mode == ops.SaveThenRender && saved {
			c.renderErr = err
			return nil
		}
		return err
	}
	if mode != ops.SaveOnly {
		n := len(touched)
		c.rendered = &n
	}
	return nil
}

// Handler runs one command path. Run returns the exit status of a completed
// command (0, or 1 for a failed check) or a *errors.SlicerError. Locks
// reports whether this invocation writes and so runs under the project lock;
// nil means it never does. Mutating is Python's _mutating wrapper: --strict
// and --check need --render (a --dry-run does not render), and under
// --render --strict the handler's output is held until it succeeds. After a
// wrapped handler that rendered through Context.Mutate succeeds, the
// dispatcher prints "rendered N file(s)" (to stderr under --print-id, not at
// all under --json); when the render failed after the save it prints
// "slicer: saved, but render failed: ...; run `slicer render`" to stderr and
// exits 1. A handler that is not wrapped reads those flags itself, and so
// does a wrapped one with OwnFlagChecks: the dispatcher then skips its
// --strict and --check usage checks so the handler's own checks run in
// Python's order (next, which Python does not wrap, config, whose reads
// refuse those flags with their own message, and issues-pull, which Python
// wraps only around its write and checks --strict itself before it fetches).
// After a wrapped handler that
// rendered succeeds, --check runs the check gate (postCheck): silent when it
// passes, the report lines and a closing line on stderr and exit 1 when not.
type Handler struct {
	Run           func(*Context) (int, error)
	Locks         func(*Args) bool
	Mutating      bool
	OwnFlagChecks bool
	// ChangesState is Python's _changes_state: it reports whether this
	// invocation changes tracking state, so a git merge in progress refuses
	// it (before the lock, and again once the lock is held, as Python's main
	// and _begin_write do) and a locked one heals a stale render first. nil
	// means never. next --start locks and writes but is not marked, as
	// Python's next --start runs no merge refusal; HealsOnLock makes it heal
	// the render, unless a merge is in progress, as Python's _heal_render
	// does at the next --start sites.
	ChangesState func(*Args) bool
	HealsOnLock  bool
	// LockFirst skips the merge refusal before the lock: the handler's write
	// takes the lock itself in Python (config), so the refusal comes only
	// under the lock, after the lock file exists.
	LockFirst bool
}

func alwaysChanges(*Args) bool { return true }

// Dispatcher parses argv against Root and runs the handler registered for
// the command path ("show", "relay-roles/recommend").
type Dispatcher struct {
	Root     *Command
	Handlers map[string]Handler
	// Stdin is what a handler reads with --stdin or "-"; nil reads nothing.
	Stdin io.Reader
}

// handlers is the registry each command's slice fills in as it lands.
var handlers = map[string]Handler{}

// Run runs one slicer invocation with the built-in handlers, reading the
// process's standard input, and returns the process exit status.
func Run(argv []string, stdout, stderr io.Writer) int {
	return (&Dispatcher{Root: Root(), Handlers: handlers, Stdin: os.Stdin}).Run(argv, stdout, stderr)
}

// passAliasNote is printed to stderr once a command line using --pass parses.
const passAliasNote = "slicer: --pass is deprecated; use --release-target (same value). " +
	"The `pass` JSON field and `by_pass` stay as aliases of `release_target` and `by_release_target`."

// readOnlyFlagHint follows an "unrecognized arguments" error on a command that
// only reads, naming the --render and --strict flags typed in argv: it says to
// drop them and gives the command to run without them. Tokens after "--" are
// data and are kept as typed. It returns "" when argv holds neither flag.
func readOnlyFlagHint(argv []string) string {
	var dropped, kept []string
	for i, tok := range argv {
		if tok == "--" {
			kept = append(kept, argv[i:]...)
			break
		}
		name := strings.SplitN(tok, "=", 2)[0]
		if name == "--render" || name == "--strict" {
			if !slices.Contains(dropped, name) {
				dropped = append(dropped, name)
			}
			continue
		}
		kept = append(kept, tok)
	}
	if len(dropped) == 0 {
		return ""
	}
	quoted := make([]string, len(kept))
	for i, tok := range kept {
		quoted[i] = pytext.ShlexQuote(tok)
	}
	return "; this command only reads and does not render: drop " + strings.Join(dropped, " and ") +
		" and run `slicer " + strings.Join(quoted, " ") + "`"
}

// aboutCommand is the parser Python builds for a command line holding --about.
func aboutCommand() *Command {
	return cmd("slicer", []Flag{on("--about"), fRoot, fJSON, fLean})
}

// options is argv up to a "--": only those tokens can ask for --json or --about.
func options(argv []string) []string {
	for i, tok := range argv {
		if tok == "--" {
			return argv[:i]
		}
	}
	return argv
}

// Run parses argv, applies the shared flags, takes the project lock for a
// writing invocation, and runs the handler. A usage error prints argparse's
// usage and error lines to stderr and exits 2; with --json among the options
// (before any "--") the error envelope also goes to stdout.
func (d *Dispatcher) Run(argv []string, stdout, stderr io.Writer) int {
	jsonOption := contains(options(argv), "--json")
	about := contains(options(argv), "--about")
	root := d.Root
	if about {
		root = aboutCommand()
	}
	a, err := parse(root, argv, usageWidth())
	if err != nil {
		var ue *UsageError
		if !errors.As(err, &ue) {
			return fail(stdout, stderr, &serr.SlicerError{Code: "io", Message: err.Error()}, jsonOption)
		}
		message := ue.Message
		if strings.HasPrefix(message, "unrecognized arguments:") && root.at(ue.Path) != nil && root.at(ue.Path).ReadsOnly {
			message += readOnlyFlagHint(argv)
		}
		if jsonOption {
			writeEnvelope(stdout, &serr.SlicerError{Code: "usage", Message: message, Command: ue.Command})
		}
		io.WriteString(stderr, ue.Usage)
		fmt.Fprintf(stderr, "%s: error: %s\n", ue.Prog, message)
		return serr.Usage
	}
	switch a.exit {
	case KindHelp:
		io.WriteString(stdout, a.help)
		return serr.OK
	case KindVersion:
		fmt.Fprintf(stdout, "slicer %s\n", Version)
		return serr.OK
	}
	if about {
		return emitAbout(stdout, a)
	}
	if a.Bool(passAliasUsed) {
		fmt.Fprintln(stderr, passAliasNote)
	}
	command := a.Command()
	jsonOut := a.Bool("json")

	path := strings.Join(a.Path, "/")
	h, ok := d.Handlers[path]
	if !ok || h.Run == nil {
		return fail(stdout, stderr, &serr.SlicerError{Code: "not_implemented",
			Message: fmt.Sprintf("slicer-go does not implement `slicer %s` yet", strings.Join(a.Path, " ")),
			Command: &command}, jsonOut)
	}
	// -r reads every project below the start: no merge refusal, lock or flag
	// check of one project applies. snapshot reads -r itself.
	if a.Bool("recursive") && path != "snapshot" {
		code, err := runRecursive(&Context{Args: a, Stdin: d.Stdin, Stdout: stdout, Stderr: stderr, LiveStderr: stderr}, h.Run)
		if err != nil {
			return fail(stdout, stderr, slicerError(err, command), jsonOut)
		}
		return code
	}
	// Python's root is Path(args.root) when --root is given, else the working
	// directory; the merge refusal names it.
	project := a.String("root")
	if project == "" {
		if cwd, err := os.Getwd(); err == nil {
			project = cwd
		}
	}
	changes := h.ChangesState != nil && h.ChangesState(a)
	// Python's main refuses a state change during a git merge before it takes
	// the lock, so a locked project reports the merge, not the lock.
	if changes && !h.LockFirst {
		if err := requireNoMerge(project); err != nil {
			return fail(stdout, stderr, slicerError(err, command), jsonOut)
		}
	}
	if h.Locks != nil && h.Locks(a) {
		release, err := store.ProjectLock(project, store.LockTimeout())
		if err != nil {
			return fail(stdout, stderr, slicerError(err, command), jsonOut)
		}
		defer release()
		// Python's _begin_write: under the lock, refuse a merge again, then
		// heal a stale render before the handler runs.
		if changes {
			if err := requireNoMerge(project); err != nil {
				return fail(stdout, stderr, slicerError(err, command), jsonOut)
			}
			healReport(stderr, project)
		} else if h.HealsOnLock && !vcs.MergeInProgress(project) {
			healReport(stderr, project)
		}
	}

	ctx := &Context{Args: a, Stdin: d.Stdin, Stdout: stdout, Stderr: stderr, LiveStderr: stderr}
	if ctx.Stdin == nil {
		ctx.Stdin = strings.NewReader("")
	}
	var outBuf, errBuf bytes.Buffer
	strict := false
	if h.Mutating {
		usageErr := func(msg string) int {
			return fail(stdout, stderr, &serr.SlicerError{Code: "usage", Message: msg, Command: &command}, jsonOut)
		}
		renderOn := a.Bool("render") && !a.Bool("dry_run")
		if a.Bool("strict") && !renderOn && !h.OwnFlagChecks {
			return usageErr("--strict has no effect without --render")
		}
		if a.Bool("check") && !renderOn && !h.OwnFlagChecks {
			return usageErr("--check has no effect without --render")
		}
		strict = a.Bool("strict")
	}
	if strict {
		ctx.Stdout, ctx.Stderr = &outBuf, &errBuf
	}
	code, err := h.Run(ctx)
	if err != nil {
		return fail(stdout, stderr, slicerError(err, command), jsonOut)
	}
	if strict {
		stderr.Write(errBuf.Bytes())
		stdout.Write(outBuf.Bytes())
	}
	if h.Mutating && code != serr.OK {
		printLast(ctx, stdout)
	}
	if h.Mutating && code == serr.OK {
		code = renderTail(ctx, stdout, stderr)
		printLast(ctx, stdout)
		// Python's _mutating runs the gate after a change that rendered: not
		// after a render that failed, and not after a write that changed
		// nothing unless --strict (whose buffered change always reaches it).
		if code == serr.OK && a.Bool("check") && (strict || ctx.rendered != nil) {
			code, err = postCheck(&Context{Args: a, Stdout: stdout, Stderr: stderr}, command)
			if err != nil {
				return fail(stdout, stderr, slicerError(err, command), jsonOut)
			}
		}
	}
	return code
}

// printLast prints the lines the handler held for the end of the output
// (Python's _print_trailing).
func printLast(ctx *Context, stdout io.Writer) {
	for _, line := range ctx.last {
		fmt.Fprintln(stdout, line)
	}
}

// renderTail is the end of Python's _mutating wrapper after the handler
// succeeded: a render that failed after the save is reported on stderr with
// exit 1, because the change landed and only render/ is stale; a render
// that ran prints its file count, to stderr under --print-id and not at all
// under --json.
func renderTail(ctx *Context, stdout, stderr io.Writer) int {
	if ctx.renderErr != nil {
		fmt.Fprintf(stderr, "slicer: saved, but render failed: %s; run `slicer render`\n", ctx.renderErr)
		return serr.CheckFailed
	}
	if ctx.rendered != nil && !ctx.Args.Bool("json") {
		w := stdout
		if ctx.Args.Bool("print_id") {
			w = stderr
		}
		fmt.Fprintf(w, "rendered %d file(s)\n", *ctx.rendered)
	}
	return serr.OK
}

// at returns the command reached by path from c, or nil.
func (c *Command) at(path []string) *Command {
	cur := c
	for _, name := range path {
		if cur = cur.subcommand(name); cur == nil {
			return nil
		}
	}
	return cur
}

// emitAbout prints the --about text, or its JSON object under --json.
func emitAbout(stdout io.Writer, a *Args) int {
	payload := jsonio.Object{
		{Key: "name", Value: jsonio.String("slicer")},
		{Key: "version", Value: jsonio.String(Version)},
		{Key: "description", Value: jsonio.String(description)},
		{Key: "url", Value: jsonio.String(sourceURL)},
		{Key: "issues", Value: jsonio.String(sourceURL + "/issues")},
	}
	text := fmt.Sprintf("slicer %s\n%s\nSource: %s\nIssues: %s/issues", Version, description, sourceURL, sourceURL)
	b, err := output.Emit(payload, text, output.Options{JSON: a.Bool("json"), Lean: a.Bool("lean")})
	if err != nil {
		return fail(stdout, io.Discard, &serr.SlicerError{Code: "io", Message: err.Error()}, false)
	}
	stdout.Write(b)
	return serr.OK
}

// slicerError returns err as a SlicerError naming command; an error that is
// not a deliberate failure is reported with code io.
func slicerError(err error, command string) *serr.SlicerError {
	var se *serr.SlicerError
	if errors.As(err, &se) {
		cp := *se
		cp.Command = &command
		return &cp
	}
	return &serr.SlicerError{Code: "io", Message: err.Error(), Command: &command}
}

// fail prints "slicer: MESSAGE" to stderr and, in JSON mode, the error
// envelope to stdout, and returns the error's exit status.
func fail(stdout, stderr io.Writer, e *serr.SlicerError, jsonOut bool) int {
	fmt.Fprintf(stderr, "slicer: %s\n", e.Message)
	if jsonOut {
		writeEnvelope(stdout, e)
	}
	return e.ExitCode()
}

// writeEnvelope writes the JSON error envelope. Encoding three strings
// cannot fail, so an encoder error writes nothing.
func writeEnvelope(w io.Writer, e *serr.SlicerError) {
	if b, err := output.ErrorJSON(e); err == nil {
		w.Write(b)
	}
}

// Seams the tests replace: the merge probe the write path runs before and
// under the project lock, the two render steps of healReport that read and
// write the disk, and the code-location check snapshot runs. migrate's strict
// render writes through writeRender too. Nothing else assigns them.
var (
	requireNoMerge      = vcs.RequireNoMerge
	compareRender       = render.Compare
	writeRender         = render.WriteAtomic
	codeLocationWarning = vcs.CodeLocationWarning
)

// silentHealCode reports whether a render.Plan failure of this code is one
// Python's _heal_render swallows. Python catches StateError whatever its
// code (and ConfigError), and render.Plan returns code state (a missing
// template), config, corrupt, io (a template, prompt or relay-roles file that
// is not readable text) or schema_too_new (a relay-roles.json written by a
// newer slicer). Every other code, such as render (a RenderError), is warned.
func silentHealCode(code string) bool {
	switch code {
	case "state", "config", "corrupt", "io", "schema_too_new":
		return true
	}
	return false
}

// healReport regenerates the render files that are stale (missing, differing
// or orphaned) before a locked write and tells w which ones, as Python's
// _heal_render. The render directory is the one of the project store.Load
// discovers from root, which may be a subdirectory. A project whose state
// cannot be loaded, or with no render directory, is left alone: the write
// itself reports a load failure, and a project with no render directory has
// not opted in. A plan that fails with a state, config, corrupt, io or
// schema_too_new error (a missing template is a state error) is left alone too, as Python catches
// StateError and ConfigError and returns; any other failure (a render error,
// or a compare or write failure) leaves the render unchanged and says so on w.
func healReport(w io.Writer, root string) {
	st, err := store.Load(root)
	if err != nil {
		return
	}
	renderDir := st.RenderDir()
	info, err := os.Stat(renderDir)
	if err != nil || !info.IsDir() {
		return
	}
	expected, err := render.Plan(st)
	if err != nil {
		var se *serr.SlicerError
		if errors.As(err, &se) && silentHealCode(se.Code) {
			return
		}
		fmt.Fprintf(w, "slicer: could not regenerate the stale render: %v; run `slicer render`\n", err)
		return
	}
	diff, err := compareRender(expected, renderDir)
	if err != nil {
		fmt.Fprintf(w, "slicer: could not regenerate the stale render: %v; run `slicer render`\n", err)
		return
	}
	if !diff.Stale() {
		return
	}
	touched, err := writeRender(expected, renderDir, diff)
	if err != nil {
		fmt.Fprintf(w, "slicer: could not regenerate the stale render: %v; run `slicer render`\n", err)
		return
	}
	slices.Sort(touched)
	fmt.Fprintf(w, "slicer: regenerated stale render files before this write: %s\n", strings.Join(touched, ", "))
}
