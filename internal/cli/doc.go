// Package cli is the Go port of Python slicer/cli.py and cli_parser.py: the
// command table, an argparse-compatible parser and the dispatcher.
//
// commands.go holds every subcommand and flag of Python's build_parser():
// option strings, nargs, choices, required flags, mutually exclusive groups
// and argparse-level integer checks. Help wording is not carried. Surface
// exposes the option strings to the docs tests.
//
// parser.go follows argparse's parse_args: options and positionals mix in any
// order, "--x v" and "--x=v" are the same, an unambiguous long-option prefix
// is accepted, -nVALUE works for a short option, a repeated store flag keeps
// the last value and an append flag collects every value, "--" ends the
// options and argparse's positional matching (including its quirk that an
// optional positional is consumed empty when an option follows) is kept.
// Errors carry argparse's messages and usage text, wrapped at COLUMNS less
// two (78 when unset). A subcommand's --root overrides the top-level one.
//
// common.go holds the shared flags and the dispatcher. A usage error prints
// the usage and "PROG: error: MESSAGE" to stderr and exits 2; when --json is
// among the options (before any "--") the error envelope also goes to stdout
// first, with command null until the top-level command parsed. An
// "unrecognized arguments" error naming --render or --strict on a read-only
// command (show, list, ...) gains a hint to drop those flags and the command
// to run without them. --about anywhere among the options switches to a small
// parser that accepts only --root, --json and --lean and prints the about
// text or its JSON object. A parsed --pass prints its deprecation note to
// stderr. A command path with no registered handler fails with code
// not_implemented (exit 2) until its slice lands. A handler whose Locks
// reports true for the invocation runs under the project's .slicer/lock
// (internal/store ProjectLock, released on every path). A handler marked
// Mutating gets Python's _mutating wrapper: --strict or --check without
// --render, or with --dry-run, is code usage, and under --render --strict
// its stdout and stderr are buffered and written only when it succeeds; on
// failure only the error is printed. Such a handler runs its mutation
// through Context.Mutate, which calls ops.RenderGated in the mode of
// Context.RenderMode (save only, save then render, render first). After it
// succeeds the dispatcher ends the output as Python's _mutating does (S19):
// a render that ran prints "rendered N file(s)" (to stderr under --print-id,
// not at all under --json), and a --render that failed after the save
// prints "slicer: saved, but render failed: MESSAGE; run `slicer render`" to
// stderr and exits 1. A handler that changed nothing (add's keyed retry)
// does not call Mutate and prints no count. --check (S28) then runs the check
// gate on the landed state (postCheck, Python's _post_check), but only after a
// change that rendered, or any --strict one: silent when check passes; when it
// fails the report lines and "slicer: COMMAND landed, but check failed; run
// `slicer check` for the report" go to stderr and the exit is 1, with the
// handler's own output on stdout. A handler prints a line that must end the
// output with Context.WriteLast (Python's _write_last): under --render it is
// held until after the render summary. Context.Stdin is the process's standard
// input for --stdin and "-".
//
// track.go registers add, set, move and sort (S19), each wrapped and under
// the project lock. add files every field flag through ops.Add, with
// --section and --text, --file or --stdin seeding the slice; a --key another
// item was filed under prints "existing ID TITLE" (the id alone under
// --print-id) and changes nothing. It prints "added ID TITLE" with the
// release target and the slice section, or the id under --print-id
// (refused with --json), and warns on stderr about an unscored open or
// started item and an undeclared release target. set takes one or more
// ids, or "-" to read them from stdin, and prints "updated ID" lines or the
// item JSON (an array for a batch); a no_such_item id that is a catalog
// record names `slicer catalog show`. move prints "ID is now at position N"
// and sort "sorted by BY: N item(s) moved" or "already sorted by BY".
//
// track.go also registers the lifecycle commands (S21), wrapped and under
// the project lock: start, release, handoff, reject, park, unpark and done
// take one or more ids or "-" and print "ID -> LABEL" ("ID -> LABEL,
// unclaimed" for handoff and reject, "ID released" for release) or the
// item JSON (an array for a batch). After a successful start, each id that
// another worktree or branch names (vcs.Elsewhere) gets the stderr line
// "slicer: ID is also named by NAME[, NAME]"; it never refuses the start and
// is held with the rest of the output under --strict. While changelog_path is
// set, start then writes each started id's changelog step lines
// (check.ChangelogStepWarnings) to stderr as "warn: " lines, once per id; a
// step check that cannot read the slices is one "warn: changelog step not
// checked" line, and the start still exits as it did. done --render is
// always render-first (Context.MutateIn), as Python's done uses
// render_gated. done and land resolve the actor (--owner) before looking up
// ids or checking git, as Python does. land is not wrapped: it checks the
// branch (ops.CheckLanding), marks the item done render-first and prints "ID ->
// done", "rendered N file(s)", "git commands left to run:" and the
// commands, or {item, branch, tip, worktree, commands} under --json. It
// runs none of the commands. Python's land then runs check on the landed state
// (S28): silent when it passes, otherwise the report lines and "slicer: land
// landed, but check failed; run `slicer check` for the report" on stderr and
// exit 1. When changelog_path and changelog_require_entry are set, handoff
// (after its output, once per item) and land (after its output, before the
// check) write "slicer: ID has no changelog entry FILE; write it with `slicer
// changelog add ID [--category NAME] --text TEXT`" to stderr for each item whose
// entry file is missing (ops.ChangelogMissingEntries); a refused command does
// not, and the stdout and JSON are unchanged. Not yet ported: Python's land
// refuses with code run_active while a relay run that names the item is still
// active.
//
// changelog.go registers `slicer changelog add|assemble|import` (S35) under the
// project lock, a dry run included, but unwrapped: they take no --render or
// --strict, and since the entry files and the changelog lie outside .slicer/
// they are no state change, so a merge in progress does not refuse them and a
// stale render is not healed. add takes the item id and --text or --stdin
// (neither or both is code usage; --stdin reads all of stdin) and --category
// (one of changelog_categories, and only with categories configured), and
// prints "wrote PATH", or "replaced PATH" with --replace over an existing
// entry, or {id, path, category, replaced}. assemble prints "assembled N
// entry|entries into CHANGELOG and removed their files" or "no entry files;
// nothing to assemble", and {changelog, dry_run, entries: [{file, category}]};
// --dry-run prints the changelog text it would write, byte for byte and with no
// line added (with --json, as a text member after the entries). import prints
// "wrote|would write FILE (CATEGORY)" per entry and "left|would leave the
// Unreleased section of CHANGELOG empty", or "nothing to import in CHANGELOG",
// with the same JSON. The entries list stays under --lean. The text, the
// layout and the refusals (changelog_off, changelog_missing,
// changelog_no_heading, changelog_unreleased_not_empty, changelog_entry,
// changelog_entry_exists, changelog_category, changelog_import) are
// internal/changelog and ops.Changelog*.
//
// track.go also registers remove and retire (S22), wrapped and under the
// project lock, which a --dry-run takes too without a merge refusal or heal.
// remove takes --reason or --purge, retire only --reason; --force overrides
// the blockers. A retire prints "ID retired · REASON" and "     id stays
// claimed; still listed as LABEL", or the item JSON with "mode": "retire"
// last; in a Git work tree, when the slice file moved, one stderr line names
// the move and "git add -A .slicer/slices", since slicer never writes the Git
// index. A purge prints "ID deleted · id freed|kept burned: WHY", or {id,
// mode, id_freed, reason, file_removed}. --dry-run previews with {id, mode,
// dry_run, blockers, file, id_freed, reason} and writes nothing.
//
// track.go also registers the slice-text commands (S20), wrapped and under
// the project lock: promote prints "promoted ID -> PATH" or the slice JSON;
// edit (exactly one of --section, --boundary or --lead, with --append for a
// section) prints "updated ID / TARGET" or {id, section|boundary|lead};
// note prints "added note to ID", decide "recorded decision for ID" (and a
// "still unspecified" line for a slice with gaps), both with "; run
// `slicer render`" unless --render was given, and ready "ID ready,
// recorded by BY" or the item JSON with ready and ready_reason. The body of
// edit, note and decide comes from --text, --file or --stdin, or else from
// $EDITOR (vi when unset) on a temporary .md file; an editor exiting
// non-zero is code editor_aborted. promote then prints `warn:` lines for the
// new slice from internal/check (vague acceptance, Check-line targets,
// changelog spec lines, Check-line commands and unittest counts), in the text
// only and after any render summary. refs checks the file:line references in the lead, boundary,
// sections and notes of the named items, or of every item that is neither
// done nor retired and whose slice file exists, through internal/refs, and prints one line
// per reference and a summary, or {fix, items, references, counts, fixed,
// drift}; it exits 1 while any reference needs attention. A path that leaves
// the project root is reported as outside_root, is not read and does not
// need attention. It reads without the lock unless --fix is given: --fix takes
// the lock and rewrites moved
// references (ops.FixRefs), and --render and --strict apply only with --fix
// and render only when something was fixed.
//
// track.go also registers next-id and id-prefix (S54). next-id takes no lock
// and prints the next official id, or {id}: this checkout's counter, raised
// to clear sibling worktrees' (ops.IDFloor), with codes bad_id, corrupt and
// case_collision when there is none to hand out. In a linked worktree `add`
// files a provisional id instead, so it does not take this one.
// id-prefix is wrapped and runs under the project lock in every form, but is a
// state change only with a prefix and no --dry-run, so only then does a merge
// in progress refuse it and a stale render heal. With no argument it prints
// the prefix or {prefix}. With one, which may differ from the current prefix
// in case only (else code usage), it runs ops.SetIDPrefix and prints "id
// prefix changed OLD -> NEW; next id ID", "id prefix is already NEW; next id
// ID", or {from, to, changed, next_id}; --dry-run writes nothing, says "would
// change" and adds dry_run. That next id is this checkout's counter alone.
// --render renders even with no argument or nothing to change.
//
// runRenumber (renumber, S141) runs ops.Renumber under the project lock. It
// is a state change except under --dry-run, so only a real run is refused
// during a merge and heals a stale render. It prints one "OLD -> NEW" line per
// pair, or "no provisional ids", or {renumbered: [{from, to}]} with dry_run
// when it is a dry run, which writes nothing and renders nothing. A real run
// renders with --render.
//
// setup.go registers `slicer init` (S18), without the project lock: it runs
// ops.Init on --root or the working directory and prints "initialised DIR",
// "next id ID" when --id was given, a relay-roles hint while no
// relay-roles.json exists and, in a Git work tree, the merge-driver setup
// (why the drivers exist and the `git config` commands that enable them), or
// {"root", "dir"} under --json. --relay-roles (S29) writes the example
// matrix and prints "wrote PATH", or "kept PATH: ..." for an existing one,
// and adds relay_roles (the path) under --json.
//
// setup.go also registers `slicer setup-git` and the merge drivers
// merge-index, merge-item, merge-slice and merge-relay-roles (S30, S126), none of them a state
// change. setup-git prints the `git config` commands that enable the drivers
// (a JSON array under --json), or under --hook the post-merge hook ({"hook",
// "install"}). --attributes first runs ops.RefreshAttributes, which locks the
// project and refuses a merge: the text form reports what it wrote on stderr,
// and --json is {"commands", "attributes": {"path", "changed"}}. A driver
// takes the base, ours and theirs paths and runs internal/merge; merge-index
// also takes the index's path (%P, optional), which names its project. merge-index
// and merge-item exit 1 after one stderr line per conflict or problem, merge-relay-roles
// names on stderr each id it reissued, and an input that is not UTF-8 exits 1.
//
// verify.go registers `slicer verify` (S27), without the project lock: it
// prints the offline findings, then the git ones (internal/verify), one
// "LEVEL ITEM MESSAGE" line each with "-" for no item, or "N items verified;
// nothing to report", or {checked, git, errors, findings} under --json, and
// exits 1 when any finding is an error. --landed ID prints whether the item
// is done and committed on --on REF (HEAD by default), or the landed report
// under --json, and exits 1 when it has not landed; --on without --landed is
// code usage.
//
// render.go registers `slicer render` (S12): it plans, compares and writes
// .slicer/render/ without the project lock, printing "rendered N file(s)" or
// "render already current", or {"written": [...]} under --json. A failed
// write keeps what it wrote and is code io.
//
// sync.go registers `slicer sync` (S26), without the project lock and not
// wrapped: it writes each stale sync target (internal/sync) and prints "wrote
// PATH" for each, or "sync targets already current". With --check it writes
// nothing, prints "stale PATH: DETAIL" for each stale target or "sync targets
// are current", and exits 1 when any target is stale. --json prints the list
// of {target, path, stale, detail}.
//
// check.go registers `slicer check` (S28), without the project lock: the
// report of internal/check plus the slices' own `slicer ...` examples whose
// flags the parser rejects (problems), as finding lines ("stale render:",
// "orphan render:", "stale sync:", "problem:", "warn:") and one closing line
// ("check passed: N items, render and sync current", "check passed with
// warnings" or "check failed: COUNTS; STEPS") and one counts line ("check: E
// errors, W warnings, exit C"), or the report as JSON. --diff puts each stale
// file's unified diff (internal/render Unified, cut at 30 lines) under its
// line; the roadmap-only merge leftover gets its own line. --errors-only drops
// the warn lines and keeps the rest, the counts line included. It exits 1 when
// the check failed.
//
// next.go registers `slicer next` (S14), without the project lock unless
// --start is given: Python's
// flag checks in Python's order, then one pickup from internal/queries
// (-n offset, --tree, --size, --flag, --no-flag, --max-attempts, --status for
// the review queue or a custom status), --ready's bounded pickup with
// --section and --notes-kind, --path, and --batch K with --disjoint. Output
// carries the held, capped, unknown_files, unspecified, in_work_elsewhere
// (read from sibling git worktrees by queries.SiblingWork) and
// claimed_elsewhere skips. Nothing eligible prints {"item": null, "blocked":
// [...]} (or {"items": [], ...}) with the blocked lines, "nothing unmarked",
// "nothing in review" or "nothing in STATUS", and exits 2. --start (S21)
// starts the pick, or every item of a batch, for --owner with ops.Start
// before printing it, and renders as a wrapped command for --render and
// --strict. Python's next is not wrapped, so its handler sets OwnFlagChecks
// and runNext's own --strict check runs in Python's order. With a
// custom --status, --start claims the pick in place with ops.ClaimInQueue, and
// --start-to moves it to that status as well. A pickup that changes no status
// and no claim renders nothing. --show adds the pick's slice to the payload
// and its markdown, without the banner, to the text.
//
// Note packs (S65): --min-trust or --notes-budget, on next with --ready or on
// show, picks each item's notes with queries.SelectNotes (Python
// note_pack.select), --notes-kind narrowing it, and judges stale_after at one
// time per call; each item of a batch gets its own budget. The item's and
// slice's notes become the selected ones and a note_pack manifest joins the
// JSON. In text, each item's part ends with a "Note pack  " line holding the
// manifest, after the selected notes where the view does not already print
// them (show without --section does); next prints its blocked and skip lines
// after the last item. next checks every pick's pack before --start claims
// anything. A negative --notes-budget is code usage and a stale_after that is
// not a timestamp with a zone is code corrupt. Without either flag nothing
// expires.
//
// status.go registers `slicer status` (S59), without the project lock: the
// Next line (or "nothing unmarked"), the Progress line (item count, rounded
// percent done and the status tally), the Blocked block, next's skips and the
// open items only a sibling worktree has; JSON is {next, census, blocked},
// the skips and only_in_sibling. It exits 0 even with nothing to pick.
//
// recursive.go runs list, check, status, stats and next under -r (S36) once in
// every project at or below --root, or the working directory, never above it
// (store.DiscoverAll), with the same handler as without -r. Text output heads
// each project with "== PATH ==", the path relative to the start and "."
// for the start itself; --json prints {"projects": [{path, exit, result}]},
// with error {code, message} instead of result for a project that failed. A
// directory that cannot be searched is an io entry. The exit is the worst
// one. It takes no lock and is not refused during a merge. next -r with
// --start, --render, --owner or --start-to is code usage; no project at all is
// code no_project.
//
// snapshot.go registers `slicer snapshot` (S36), without the project lock: the
// dashboard view of internal/snapshot for each --root in argument order, or
// the working directory, and under -r for every project at or below each. It
// requires --json (code usage) and prints {snapshot, slicer, contract,
// projects}; --parts picks the parts (default items,goals,runs,status,health;
// also deps) and --since FILE or - names an earlier reply, whose unchanged
// parts are answered without a value. A project that fails is an entry with
// error {code, message, command} and the exit is the worst one. A bad --parts
// or --since value is one stderr line and exit 2, with no error envelope. The
// code-location warning (vcs.CodeLocationWarning) goes to stderr once for each
// --root; no other command prints it yet.
//
// prose.go registers the prose, catalog, template, prompt and config
// commands. The reads (goals, prose list/show, catalog list/show, template
// show, ai show, config without a VALUE, recommended-workflow) take no lock;
// catalog list --kind casefolds the kind. The writes (S25) are wrapped and
// run under the project lock: prose edit ("updated REF" or "REF unchanged"),
// catalog add ("added ID  KIND  TITLE"), edit, retire, move ("updated ID",
// "retired ID", "moved ID"), cite and uncite ("ID cites IDS"), template
// set/reset ("replaced NAME", "reset NAME"), ai set/reset (no render hint)
// and config KEY VALUE or KEY --unset ("KEY: OLD -> NEW", with "(default)"
// after an unset that left one). template set and ai set read the exact text
// of --file or --stdin. A cite, template, prompt or config write that would
// change nothing prints "ID unchanged", "NAME is already that text", "NAME
// is already the default" or "KEY is already VALUE" and writes, logs and
// renders nothing. config checks its own flags: --render, --strict and
// --check on a read are usage, and --render --check on a write runs the check
// gate once the write has rendered (S28). template show
// --default and ai show need no project; ai show outside a project prints the
// built-in prompt.
//
// relay.go registers the relay-roles commands (S29). show and recommend take
// no lock and write nothing: show prints the matrix Markdown, or {relay_roles,
// rows, rules, revision} under --json; recommend prints each role's row and
// why it was chosen ([override], [preferred_agent], [matrix_order]) with its
// alternatives, from --well-specified, --split, --prefer-agent and --select
// alone, never the environment. init, add, set, remove, move, rule-add,
// rule-edit and rule-remove are wrapped and run under the project lock; an
// edit that changes nothing prints "ID unchanged" and writes, logs and
// renders nothing. apply reads a change set from --file (relative to --root)
// or --stdin. It prints one line per step, "dry run: nothing was written"
// under --dry-run, then "revision X", or "revision X (unchanged)" when
// nothing changed. It takes the lock unless --dry-run is given.
//
// feedback.go registers `feedback`, `feedback-report` and `issues-pull` (S34).
// feedback and feedback-report are not roadmap writes: they take the project
// lock themselves and never touch the index, history or render. feedback
// appends one entry to .slicer/feedback.md (--kind with --text, --file or
// --stdin, or with --proposal and --evidence for a shared entry), prints the
// log, or with --out copies its exact bytes to a path that Python's Path
// normalises first. Every usage refusal comes before the project is looked up
// and the lock is taken; an empty body is refused by the log under the lock. An
// entry whose key the log already holds is not written again ("nothing
// added"). feedback-report needs exactly one of --dry-run and --yes, files the
// bug and feature entries (or each --kind) not yet filed to the repository
// (--repo, else issues_repo) and prints "would file to REPO: TITLE" with the
// body, or "filed URL TITLE". It holds the lock to read and again to record
// each filed issue in .slicer/feedback-reported.json, never across gh, and
// records an entry only when it still hashes to what was sent; otherwise it
// reports it as unmarked on stderr. A gh failure stops the batch with code
// external, naming the entry and the issues already filed. issues-pull fetches
// the open issues (--limit 1-100, default 30) with no lock, then, unless
// --dry-run, takes the lock, refuses a merge, heals a stale render, reloads and
// files one unscored open row per new issue (key github:REPO#N; a known key is
// reused in any status); a pull that files nothing writes and renders nothing.
// Python does not wrap issues-pull, so its handler sets OwnFlagChecks, checks
// --strict before it fetches, and writes the heal warning to the live stderr
// (Context.LiveStderr). gh is reached only through internal/github.
//
// ai.go registers the ai commands that print agent-facing text (S32).
// instructions (also bare ai, with --rest), build-roadmap, getting-started,
// skill, hooks, relay and relay-orchestrator print text assembled by
// internal/ai from the project's config, or the generic text outside a
// project (instructions then warns on stderr). relay and relay-orchestrator
// print the relay contract; under --json they print the contract's ordered
// data, and a project whose relay pin differs from the contract version is
// refused with code contract_mismatch. relay --init-roles writes the default
// role matrix under the project lock and refuses an existing one without
// --force. relay-roles is relay-roles show. relay-brief prints the brief for
// one slice from --worktree, --branch, --run, --step, --well-specified and
// --split, and reads only. skill --output PATH writes the printed bytes to
// PATH; --install writes the .claude, .agents and .grok skill copies under the
// project, never the home directory; either flag alone is enough, and both
// together do both. hooks prints the settings
// snippet, or with --install merges it into .claude/settings.json, keeping
// other settings, and refuses a conflicting slicer hook without --force.
// guard reads a PreToolUse payload on stdin and prints a deny decision as
// JSON when the call would read or edit tracking state directly, else
// nothing; it always exits 0.
package cli
