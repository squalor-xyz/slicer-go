package cli

// The command table: every subcommand and flag of Python
// src/slicer/cli_parser.py build_parser(), in its order. Names, option
// strings, nargs, choices, required flags, mutually exclusive groups and
// argparse-level type checks match Python; help wording is not carried.
// Surface maps the table to its option strings for the docs tests.

func cmd(name string, flags []Flag, positionals ...Positional) *Command {
	return &Command{Name: name, Flags: flags, Positionals: positionals}
}

func (c *Command) group(required bool, names ...string) *Command {
	c.Groups = append(c.Groups, Group{Names: names, Required: required})
	return c
}

func (c *Command) subs(dest string, required bool, subs ...*Command) *Command {
	c.SubDest, c.SubRequired, c.Subcommands = dest, required, subs
	return c
}

func (c *Command) alias(names ...string) *Command {
	c.Aliases = append(c.Aliases, names...)
	return c
}

// mergeDriver is a git merge driver command: base, ours, theirs.
func mergeDriver(name string) *Command {
	return cmd(name, []Flag{fRoot}, pos("base", ""), pos("ours", ""), pos("theirs", ""))
}

// ids is the "id [id ...]" positional of the batch status commands.
var ids = pos("id", "+")

// releaseTarget is --release-target and its hidden, deprecated --pass, both
// into pass_key (Python _release_target_flags).
func releaseTarget() []Flag {
	alias := opt("--pass").dest("pass_key").hide()
	alias.Alias = true
	return []Flag{opt("--release-target").dest("pass_key"), alias}
}

// readsOnly marks c as a command that never writes.
func (c *Command) readsOnly() *Command {
	c.ReadsOnly = true
	return c
}

func cat(parts ...[]Flag) []Flag {
	var out []Flag
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// Root returns the slicer command table: a new value on each call.
func Root() *Command {
	minTrust := opt("--min-trust").choices("unverified", "machine-confirmed", "human-reviewed")
	return cmd("slicer", []Flag{
		fRoot,
		{Names: []string{"--version"}, Kind: KindVersion},
		on("--about"),
	}).subs("command", true,
		cmd("ai", reads(on("--rest"))).subs("ai_command", false,
			cmd("instructions", reads(on("--rest"))),
			cmd("build-roadmap", reads()),
			cmd("getting-started", reads()),
			cmd("show", reads(on("--default")), pos("name", "")),
			cmd("set", writes(fCheck, opt("--file"), on("--stdin")), pos("name", "")),
			cmd("reset", writes(fCheck), pos("name", "")),
			cmd("skill", reads(opt("--output").meta("PATH"), on("--install"), on("--force"))),
			cmd("hooks", reads(on("--install"), on("--force"))),
			cmd("guard", []Flag{fRoot}),
			cmd("relay", []Flag{fRoot, on("--init-roles"), on("--force"), fJSON, fLean}),
			cmd("relay-roles", reads()),
			cmd("relay-orchestrator", []Flag{fRoot, on("--session"), fJSON, fLean}),
			cmd("relay-brief", []Flag{
				fRoot,
				opt("--worktree").req(),
				opt("--branch").req(),
				opt("--run").req(),
				opt("--step").req(),
				opt("--well-specified").req(),
				opt("--split").req(),
				opt("--parallel").meta("ID").app(),
				opt("--prefer-agent").meta("AGENT"),
				opt("--select").meta("ROLE=ROW_ID").app(),
				fJSON, fLean,
			}, pos("id", "")),
		),
		cmd("init", reads(on("--force"), opt("--id-prefix"), opt("--id-width").conv(intType), opt("--id"),
			on("--relay-roles"))),
		cmd("setup-git", reads(on("--hook"), on("--attributes"))).group(false, "--hook", "--attributes"),
		cmd("merge-index", []Flag{fRoot}, pos("base", ""), pos("ours", ""), pos("theirs", ""), pos("path", "?")),
		mergeDriver("merge-relay-roles"),
		mergeDriver("merge-slice"),
		mergeDriver("merge-item"),
		cmd("import", writes(on("--skeleton"), on("--dry-run"), on("--force"),
			opt("--from").dest("legacy_from").hide()), pos("file", "?")),
		cmd("migrate", writes(opt("--from").dest("source"), on("--dry-run"), on("--force"))),
		cmd("next", writes(
			fRecur,
			opt("-n").conv(nonNegative),
			opt("--max-attempts").meta("N").conv(positive),
			opt("--batch").meta("K").conv(positive),
			on("--disjoint"),
			opt("--tree"),
			opt("--size"),
			opt("--flag").meta("PATTERN").app(),
			opt("--no-flag").meta("PATTERN").app(),
			on("--start"),
			on("--show"),
			opt("--notes-kind").app(),
			minTrust,
			opt("--notes-budget").conv(intType),
			on("--ready"),
			opt("--section").app(),
			opt("--owner"),
			opt("--status"),
			opt("--start-to").meta("KEY"),
			on("--path"),
		)),
		cmd("plan-parallel", reads(
			opt("--width").meta("N").conv(positive),
			opt("--max-attempts").meta("N").conv(positive),
			opt("--tree"),
			opt("--size"),
			opt("--flag").meta("PATTERN").app(),
			opt("--no-flag").meta("PATTERN").app(),
		)).readsOnly(),
		cmd("next-id", reads()),
		cmd("id-prefix", writes(on("--dry-run")), pos("prefix", "?")),
		cmd("renumber", writes(on("--dry-run"))),
		cmd("list", reads(cat([]Flag{
			fRecur,
			on("--envelope"),
			on("--all"),
			opt("--status").app(),
			on("--in-work"),
			on("--review"),
			on("--held"),
			opt("--discovered-from"),
			opt("--parent"),
			opt("--tree").app(),
			opt("--touching").meta("PATH").app(),
		}, releaseTarget(), []Flag{
			opt("--wave").meta("N"),
			opt("--flag").app(),
			opt("--sort").choices("score", "effort"),
		})...)).readsOnly(),
		cmd("deps", reads(opt("--format").choices("mermaid"), opt("--overlap").meta("ID").plus()), pos("id", "?")).
			readsOnly(),
		cmd("find", reads(opt("--in").dest("fields"), opt("--title-exact").meta("TITLE")), pos("pattern", "?")).
			readsOnly(),
		cmd("show", reads(
			opt("--section").app(),
			opt("--notes-kind").app(),
			minTrust,
			opt("--notes-budget").conv(intType),
			on("--context"),
		), pos("id", "")).readsOnly(),
		cmd("sections", reads()).readsOnly(),
		cmd("config", writes(fCheck, on("--unset")), pos("key", "?"), pos("value", "?")),
		cmd("recommended-workflow", reads()),
		cmd("add", writes(cat([]Flag{
			opt("--depends-on").app(),
			opt("--short-title"),
			opt("--discovered-from"),
			opt("--parent"),
			opt("--id"),
			on("--print-id"),
			opt("--key"),
			opt("--size"),
			opt("--tree").app(),
			opt("--findings"),
			opt("--status"),
		}, releaseTarget(), []Flag{
			opt("--wave").meta("N"),
			opt("--importance").conv(intType),
			opt("--urgency").conv(intType),
			opt("--effort").conv(intType),
			opt("--section").meta("NAME"),
			opt("--text"),
			opt("--file"),
			on("--stdin"),
		})...), pos("title", "")),
		cmd("promote", writes(on("--force"), opt("--file"), on("--stdin"), opt("--boundary")), pos("id", "")),
		cmd("move", writes(opt("--before"), opt("--after"), opt("--to").conv(intType)), pos("id", "")),
		cmd("sort", writes(opt("--by").choices("score", "effort"))),
		cmd("set", writes(cat([]Flag{
			opt("--title"),
			opt("--short-title"),
			opt("--status"),
			opt("--size"),
			opt("--tree").app(),
			opt("--findings"),
			opt("--depends-on").app(),
		}, releaseTarget(), []Flag{
			opt("--wave").meta("N"),
			opt("--flag").app(),
			opt("--add-flag").app(),
			opt("--remove-flag").app(),
			on("--no-flags"),
			opt("--group"),
			opt("--parent"),
			opt("--discovered-from"),
			opt("--importance").conv(intType),
			opt("--urgency").conv(intType),
			opt("--effort").conv(intType),
			on("--no-effort"),
			opt("--attempts").conv(intType),
		})...), ids),
		cmd("edit", writes(
			opt("--section").app(),
			on("--boundary"),
			on("--lead"),
			on("--append"),
			opt("--text").app(),
			opt("--file").app(),
			on("--stdin"),
		), pos("id", "")),
		cmd("refs", writes(on("--fix")), pos("id", "*")),
		cmd("decide", writes(opt("--text"), opt("--file"), on("--stdin")), pos("id", "")),
		cmd("ready", reads(opt("--by").req(), opt("--note")), pos("id", "")),
		cmd("note", writes(
			opt("--kind"),
			opt("--owner"),
			opt("--stale-after"),
			opt("--text"),
			opt("--file"),
			on("--stdin"),
		), pos("id", "")),
		cmd("feedback", reads(
			opt("--kind"),
			opt("--item"),
			opt("--text"),
			opt("--file"),
			on("--stdin"),
			opt("--proposal"),
			opt("--evidence"),
			opt("--tool"),
			opt("--by"),
			opt("--project"),
			opt("--run"),
			opt("--out"),
			on("--force"),
		)),
		cmd("feedback-report", reads(opt("--repo"), opt("--kind").app(), opt("--item"), on("--dry-run"), on("--yes"))),
		cmd("issues-pull", writes(opt("--repo"), opt("--limit").conv(intType), on("--dry-run"))),
		cmd("note-verify", writes(opt("--note-id").req(), opt("--owner")), pos("id", "")),
		cmd("note-attest", writes(opt("--note-id").req(), opt("--owner").req()), pos("id", "")),
		cmd("note-retract", writes(opt("--note-id").req(), opt("--reason").req(), opt("--owner")), pos("id", "")),
		cmd("done", reads(fRender, fCheck, opt("--note"), opt("--owner")), ids),
		cmd("land", reads(fRender, opt("--branch").req(), opt("--note").req(), opt("--owner")), pos("id", "")),
		cmd("start", writes(opt("--note"), opt("--owner")), ids),
		cmd("release", writes(opt("--owner")), ids),
		cmd("handoff", writes(fCheck, opt("--note"), opt("--owner")), ids),
		cmd("reject", writes(opt("--note").req(), opt("--to"), opt("--owner")), ids),
		cmd("park", writes(opt("--note")), ids),
		cmd("unpark", writes(opt("--note")), ids),
		cmd("prose", []Flag{fRoot}).subs("prose_command", true,
			cmd("list", reads()),
			cmd("show", reads(), pos("ref", "")),
			cmd("edit", writes(opt("--text"), opt("--file"), on("--stdin")), pos("ref", "")),
			cmd("add-pass", writes(opt("--heading"), opt("--after")), pos("key", "")),
			cmd("drop-pass", writes(), pos("key", "")),
		),
		cmd("template", []Flag{fRoot}).subs("template_command", true,
			cmd("list", reads()),
			cmd("show", reads(on("--default")), pos("name", "")),
			cmd("set", writes(fCheck, opt("--file"), on("--stdin")), pos("name", "")),
			cmd("reset", writes(fCheck), pos("name", "")),
		),
		cmd("changelog", []Flag{fRoot}).subs("changelog_command", true,
			cmd("add", reads(opt("--category"), opt("--text"), on("--stdin"), on("--replace")), pos("id", "")),
			cmd("assemble", reads(on("--dry-run"))),
			cmd("import", reads(on("--dry-run"))),
		),
		cmd("remove", writes(opt("--reason"), on("--purge"), on("--force"), on("--dry-run")), pos("id", "")).
			group(true, "--reason", "--purge"),
		cmd("retire", writes(opt("--reason").req(), on("--force"), on("--dry-run")), pos("id", "")),
		cmd("render", reads()),
		cmd("sync", reads(fCheck)),
		cmd("verify", reads(opt("--landed").meta("ID"), opt("--on").meta("REF"))),
		cmd("check", reads(fRecur, on("--diff"), opt("--item").meta("ID"), on("--summary"), on("--errors-only"))),
		cmd("goals", reads(on("--retired"))),
		cmd("catalog", []Flag{fRoot}).subs("catalog_command", true,
			cmd("add", writes(opt("--kind").req(), opt("--body"), opt("--file"), on("--stdin")),
				Positional{Dest: "title", AfterFlag: "--kind"}),
			cmd("list", reads(opt("--kind"), on("--retired"))),
			cmd("show", reads(), pos("id", "")),
			cmd("edit", writes(opt("--title"), opt("--body"), opt("--file"), on("--stdin")), pos("id", "")),
			cmd("retire", writes(opt("--reason").req(), opt("--successor")), pos("id", "")),
			cmd("move", writes(opt("--before").meta("ID"), opt("--after").meta("ID")), pos("id", "")).
				group(true, "--before", "--after"),
			cmd("cite", writes(), pos("item", ""), posMeta("ids", "ID", "+")),
			cmd("uncite", writes(), pos("item", ""), posMeta("ids", "ID", "+")),
		),
		cmd("relay-roles", []Flag{fRoot}).subs("relay_roles_command", true,
			cmd("show", reads()),
			cmd("recommend", reads(
				opt("--well-specified").meta("yes|no").req(),
				opt("--split").meta("yes|no").req(),
				opt("--prefer-agent").meta("AGENT"),
				opt("--select").meta("ROLE=ROW_ID").app(),
			), pos("id", "")),
			cmd("init", writes(on("--force"), on("--replace-legacy"))),
			cmd("add", writes(roleRowFlags(true)...)),
			cmd("set", writes(roleRowFlags(false)...), pos("id", "")),
			cmd("remove", writes(), pos("id", "")),
			cmd("move", writes(opt("--before").meta("ID"), on("--last")), pos("id", "")),
			cmd("rule-add", writes(), pos("text", "")),
			cmd("rule-edit", writes(opt("--file")), pos("id", ""), pos("text", "?")),
			cmd("rule-remove", writes(), pos("id", "")),
			cmd("apply", writes(opt("--file"), on("--stdin"), on("--dry-run"))),
		),
		cmd("relay-run", []Flag{fRoot}).subs("relay_run_command", true,
			cmd("begin", reads(opt("--worktree").meta("PATH")), posMeta("items", "ID", "+")),
			cmd("step", reads(
				opt("--step"),
				opt("--role"),
				opt("--agent"),
				opt("--vendor"),
				opt("--model"),
				opt("--reasoning"),
				opt("--phase").meta("start|done|fail|wait").req(),
				opt("--waiting-on").meta("owner|approval"),
				opt("--reason").meta("TEXT"),
				opt("--verdict").meta("pass|fail"),
				opt("--task"),
				opt("--parent").meta("STEP"),
			), pos("run", "")),
			cmd("ask", reads(
				opt("--step").req(),
				opt("--title").req(),
				opt("--option").meta("LABEL:SUMMARY").app(),
				opt("--recommend").meta("LABEL"),
				on("--blocker"),
				opt("--key").meta("AREA.TOPIC"),
				opt("--reasoning").meta("TEXT"),
			), pos("run", "")),
			cmd("answer", reads(
				opt("--option").meta("LABEL"),
				opt("--text"),
				opt("--why"),
				opt("--by").meta("NAME"),
				on("--get"),
			), pos("run", ""), posMeta("question", "QUESTION_ID", "")),
			cmd("end", reads(
				opt("--outcome").meta("pass|fail|stopped").req(),
				opt("--close-steps").meta("done|fail"),
				opt("--reason").meta("TEXT"),
			), pos("run", "")),
			cmd("list", reads(on("--active")), posMeta("run", "RUN", "?")),
			cmd("stats", reads(opt("--since").meta("DATE"))),
		),
		cmd("stats", reads(fRecur)).readsOnly(),
		cmd("snapshot", []Flag{
			opt("--root").dest("snapshot_roots").app(),
			fJSON, fLean, fRecur,
			opt("--parts"),
			opt("--since").meta("FILE"),
		}),
		cmd("status", reads(fRecur)).readsOnly(),
		cmd("log", reads(
			opt("--limit").conv(intType),
			opt("--item").app(),
			opt("--action").app(),
			opt("--by").app(),
			opt("--since"),
			opt("--until"),
			on("--oldest-first"),
		)).readsOnly(),
		cmd("tui", []Flag{fRoot}).alias("ui"),
	)
}

// roleRowFlags are the row fields of relay-roles add (role required) and set.
func roleRowFlags(roleRequired bool) []Flag {
	role := opt("--role")
	if roleRequired {
		role = role.req()
	}
	return []Flag{
		role,
		opt("--size"),
		opt("--effort"),
		opt("--importance"),
		opt("--urgency"),
		opt("--well-specified"),
		opt("--split"),
		opt("--sliver"),
		opt("--agent"),
		opt("--vendor"),
		opt("--model"),
		opt("--reasoning"),
		opt("--note"),
	}
}
