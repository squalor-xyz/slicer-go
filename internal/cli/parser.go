package cli

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Kind is what a flag does when it is given.
type Kind int

const (
	// KindStore keeps one value (or, with Nargs "+", a list); the last
	// occurrence wins.
	KindStore Kind = iota
	// KindAppend adds each occurrence's value to a list.
	KindAppend
	// KindTrue sets the destination to true and takes no value.
	KindTrue
	// KindHelp and KindVersion stop parsing and ask the caller to print help
	// or the version and exit 0.
	KindHelp
	KindVersion
)

// passAliasUsed is the namespace key an Alias flag sets, as Python's
// _PassAlias action sets pass_alias_used.
const passAliasUsed = "pass_alias_used"

// Converter turns a flag's text into its value. A failure returns the
// argparse error text, such as "invalid int value: 'x'".
type Converter func(string) (any, string)

// Flag is one option of a command, with argparse's semantics.
type Flag struct {
	Names    []string // option strings in declaration order, e.g. -r, --recursive
	Dest     string   // namespace key; derived from the first long name when empty
	Kind     Kind
	Nargs    string // "" for one value, "+" for one or more
	Metavar  string // derived from Dest or Choices when empty
	Choices  []string
	Required bool
	Hidden   bool // left out of usage and help (argparse help=SUPPRESS)
	Alias    bool // a deprecated spelling: storing also sets pass_alias_used
	Convert  Converter
}

// Positional is one positional argument of a command.
type Positional struct {
	Dest    string
	Metavar string
	Nargs   string // "" for exactly one, "?", "*" or "+"
	// AfterFlag is the first option string of the flag Python declares this
	// positional after; empty means before every command-specific flag. It
	// orders the "arguments are required" message.
	AfterFlag string
}

// Group is a mutually exclusive group, named by each member's first option
// string.
type Group struct {
	Names    []string
	Required bool
}

// Command is one parser: the root, a subcommand or a nested subcommand.
type Command struct {
	Name        string
	Aliases     []string
	Flags       []Flag
	Positionals []Positional
	Groups      []Group
	Subcommands []*Command
	SubDest     string // namespace key of the chosen subcommand's name
	SubRequired bool
	// ReadsOnly marks a command that never writes (Python reads_only), so an
	// unrecognized --render or --strict gets a hint.
	ReadsOnly bool
}

// Args is the parsed namespace of one invocation.
type Args struct {
	// Path is the chain of command names as typed, e.g. relay-roles, recommend.
	Path   []string
	values map[string]any
	exit   Kind // KindHelp or KindVersion when parsing stopped early
	help   string
}

// Command returns the top-level command name as typed, or "".
func (a *Args) Command() string {
	if len(a.Path) == 0 {
		return ""
	}
	return a.Path[0]
}

// Has reports whether dest has a value.
func (a *Args) Has(dest string) bool { _, ok := a.values[dest]; return ok }

// String returns dest's text value, or "" when it has none.
func (a *Args) String(dest string) string { s, _ := a.values[dest].(string); return s }

// Bool returns dest's store_true value.
func (a *Args) Bool(dest string) bool { b, _ := a.values[dest].(bool); return b }

// Strings returns dest's list value.
func (a *Args) Strings(dest string) []string { l, _ := a.values[dest].([]string); return l }

// Int returns dest's integer value and whether it was given.
func (a *Args) Int(dest string) (int, bool) { n, ok := a.values[dest].(int); return n, ok }

// UsageError is an argparse error: Prog and Usage name the parser that
// failed, Message is the text after "error: ". Command is the top-level
// command and Path the command names when parsing got that far.
type UsageError struct {
	Prog    string
	Usage   string
	Message string
	Command *string
	Path    []string
}

func (e *UsageError) Error() string { return e.Message }

// Parse parses argv, without the program name, against the command table.
func Parse(argv []string) (*Args, error) { return parse(Root(), argv, usageWidth()) }

// usageWidth is argparse's HelpFormatter width: the COLUMNS variable, or 80,
// less two.
func usageWidth() int {
	if n, err := strconv.Atoi(os.Getenv("COLUMNS")); err == nil && n > 0 {
		return n - 2
	}
	return 78
}

// helpFlag is the -h/--help option argparse adds to every parser.
var helpFlag = Flag{Names: []string{"-h", "--help"}, Dest: "help", Kind: KindHelp}

func parse(root *Command, argv []string, width int) (*Args, error) {
	a := &Args{values: map[string]any{}}
	st := &state{args: a, width: width}
	extras, err := st.parseKnown(root, "slicer", argv)
	if err != nil {
		return nil, err
	}
	if a.exit != 0 {
		return a, nil
	}
	if len(extras) > 0 {
		return nil, st.errorf(root, "slicer", "unrecognized arguments: %s", strings.Join(extras, " "))
	}
	return a, nil
}

type state struct {
	args  *Args
	width int
}

func (st *state) errorf(c *Command, prog, format string, v ...any) *UsageError {
	e := &UsageError{Prog: prog, Usage: usage(c, prog, st.width), Message: fmt.Sprintf(format, v...),
		Path: append([]string(nil), st.args.Path...)}
	if name := st.args.Command(); name != "" {
		e.Command = &name
	}
	return e
}

// action is a flag or positional being parsed; positional subcommand
// choice uses parser.
type action struct {
	flag   *Flag
	pos    *Positional
	parser bool
}

func (c *Command) flagsWithHelp() []*Flag {
	out := []*Flag{&helpFlag}
	for i := range c.Flags {
		out = append(out, &c.Flags[i])
	}
	return out
}

func flagDest(f *Flag) string {
	if f.Dest != "" {
		return f.Dest
	}
	name := f.Names[0]
	for _, n := range f.Names {
		if strings.HasPrefix(n, "--") {
			name = n
			break
		}
	}
	return strings.ReplaceAll(strings.TrimLeft(name, "-"), "-", "_")
}

// actionName is argparse's _get_action_name.
func (c *Command) actionName(act action) string {
	switch {
	case act.flag != nil:
		return strings.Join(act.flag.Names, "/")
	case act.pos != nil:
		if act.pos.Metavar != "" {
			return act.pos.Metavar
		}
		return act.pos.Dest
	default:
		return c.SubDest
	}
}

type optTuple struct {
	flag     *Flag // nil for an unknown option
	opt      string
	explicit *string
	sep      bool
}

var negativeNumber = regexp.MustCompile(`^-\d+$|^-\d*\.\d+$`)

// parseOptional is argparse's _parse_optional: nil means a positional token.
func (st *state) parseOptional(c *Command, prog, s string, flags []*Flag) (*optTuple, error) {
	if s == "" || s[0] != '-' {
		return nil, nil
	}
	byName := func(name string) *Flag {
		for _, f := range flags {
			for _, n := range f.Names {
				if n == name {
					return f
				}
			}
		}
		return nil
	}
	if f := byName(s); f != nil {
		return &optTuple{flag: f, opt: s}, nil
	}
	if len(s) == 1 {
		return nil, nil
	}
	if i := strings.IndexByte(s, '='); i >= 0 {
		if f := byName(s[:i]); f != nil {
			v := s[i+1:]
			return &optTuple{flag: f, opt: s[:i], explicit: &v, sep: true}, nil
		}
	}
	var tuples []optTuple
	if strings.HasPrefix(s, "--") {
		prefix, explicit, sep := s, (*string)(nil), false
		if i := strings.IndexByte(s, '='); i >= 0 {
			v := s[i+1:]
			prefix, explicit, sep = s[:i], &v, true
		}
		for _, f := range flags {
			for _, n := range f.Names {
				if strings.HasPrefix(n, prefix) {
					tuples = append(tuples, optTuple{flag: f, opt: n, explicit: explicit, sep: sep})
				}
			}
		}
	} else {
		short, rest := s[:2], s[2:]
		for _, f := range flags {
			for _, n := range f.Names {
				if n == short {
					v := rest
					tuples = append(tuples, optTuple{flag: f, opt: n, explicit: &v})
				} else if strings.HasPrefix(n, s) {
					tuples = append(tuples, optTuple{flag: f, opt: n})
				}
			}
		}
	}
	if len(tuples) > 1 {
		names := make([]string, len(tuples))
		for i, t := range tuples {
			names[i] = t.opt
		}
		return nil, st.errorf(c, prog, "ambiguous option: %s could match %s", s, strings.Join(names, ", "))
	}
	if len(tuples) == 1 {
		return &tuples[0], nil
	}
	if negativeNumber.MatchString(s) || strings.Contains(s, " ") {
		return nil, nil
	}
	return &optTuple{opt: s}, nil
}

// nargsPattern is argparse's _get_nargs_pattern over the token classes
// A (argument), O (option) and - (the "--" marker).
func nargsPattern(nargs string, optional bool) string {
	var p string
	switch nargs {
	case "":
		p = "(-*A-*)"
	case "?":
		p = "(-*A?-*)"
	case "*":
		p = "(-*[A-]*)"
	case "+":
		p = "(-*A[A-]*)"
	case "0":
		p = "(-*-*)"
	case "PARSER":
		p = "(-*A[-AO]*)"
	}
	if optional {
		p = strings.ReplaceAll(p, "-*", "")
		p = strings.ReplaceAll(p, "-", "")
	}
	return p
}

func flagNargs(f *Flag) string {
	switch f.Kind {
	case KindStore, KindAppend:
		return f.Nargs
	}
	return "0"
}

func actNargs(act action) string {
	switch {
	case act.flag != nil:
		return flagNargs(act.flag)
	case act.pos != nil:
		return act.pos.Nargs
	}
	return "PARSER"
}

// parseKnown is argparse's parse_known_args for command c over tokens,
// writing into st.args and returning the tokens nobody consumed.
func (st *state) parseKnown(c *Command, prog string, tokens []string) ([]string, error) {
	flags := c.flagsWithHelp()
	var positionals []action
	for i := range c.Positionals {
		positionals = append(positionals, action{pos: &c.Positionals[i]})
	}
	if len(c.Subcommands) > 0 {
		positionals = append(positionals, action{parser: true})
	}

	opts := map[int]*optTuple{}
	var pattern strings.Builder
	afterDashes := false
	for i, tok := range tokens {
		if afterDashes {
			pattern.WriteByte('A')
			continue
		}
		if tok == "--" {
			pattern.WriteByte('-')
			afterDashes = true
			continue
		}
		t, err := st.parseOptional(c, prog, tok, flags)
		if err != nil {
			return nil, err
		}
		if t == nil {
			pattern.WriteByte('A')
		} else {
			opts[i] = t
			pattern.WriteByte('O')
		}
	}
	pat := pattern.String()

	seen := map[action]bool{}
	seenNonDefault := map[action]bool{}
	var extras []string
	stopped := false

	takeAction := func(act action, args []string, optString string) error {
		seen[act] = true
		value, nonDefault, err := st.values(c, prog, act, args)
		if err != nil {
			return err
		}
		if nonDefault {
			seenNonDefault[act] = true
			if act.flag != nil {
				for _, g := range c.Groups {
					if !groupHas(g, act.flag) {
						continue
					}
					for other := range seenNonDefault {
						if other.flag != nil && other.flag != act.flag && groupHas(g, other.flag) {
							return st.errorf(c, prog, "argument %s: not allowed with argument %s",
								c.actionName(act), c.actionName(other))
						}
					}
				}
			}
		}
		switch {
		case act.parser:
			name := args[0]
			sub := c.subcommand(name)
			if c.SubDest != "" {
				st.args.values[c.SubDest] = name
			}
			st.args.Path = append(st.args.Path, name)
			rest, err := st.parseKnown(sub, prog+" "+sub.Name, args[1:])
			if err != nil {
				return err
			}
			stopped = st.args.exit != 0
			extras = append(extras, rest...)
		case act.pos != nil:
			if value != nil {
				st.args.values[act.pos.Dest] = value
			}
		default:
			f := act.flag
			switch f.Kind {
			case KindTrue:
				st.args.values[flagDest(f)] = true
			case KindStore:
				st.args.values[flagDest(f)] = value
				if f.Alias {
					st.args.values[passAliasUsed] = true
				}
			case KindAppend:
				prev, _ := st.args.values[flagDest(f)].([]string)
				st.args.values[flagDest(f)] = append(append([]string(nil), prev...), value.(string))
			default:
				st.args.exit = f.Kind
				if f.Kind == KindHelp {
					st.args.help = helpText(c, prog, st.width)
				}
				stopped = true
			}
		}
		return nil
	}

	consumePositionals := func(start int) (int, error) {
		counts := matchPartial(positionals, pat[start:])
		for i, n := range counts {
			act := positionals[i]
			args := append([]string(nil), tokens[start:start+n]...)
			if act.parser {
				if strings.HasPrefix(pat[start:], "-") {
					args = args[1:]
				}
			} else if strings.Contains(pat[start:start+n], "-") {
				for j, s := range args {
					if s == "--" {
						args = append(args[:j], args[j+1:]...)
						break
					}
				}
			}
			start += n
			if err := takeAction(act, args, ""); err != nil {
				return 0, err
			}
			if stopped {
				return start, nil
			}
		}
		positionals = positionals[len(counts):]
		return start, nil
	}

	consumeOptional := func(start int) (int, error) {
		t := opts[start]
		f, optString, explicit, sep := t.flag, t.opt, t.explicit, t.sep
		type pending struct {
			act  action
			args []string
			opt  string
		}
		var todo []pending
		var stop int
		for {
			if f == nil {
				extras = append(extras, tokens[start])
				return start + 1, nil
			}
			act := action{flag: f}
			if explicit != nil {
				n := matchArgument(act, "A")
				if n == 0 && optString[1] != '-' && *explicit != "" {
					if sep || (*explicit)[0] == '-' {
						return 0, st.errorf(c, prog, "argument %s: ignored explicit argument %s", c.actionName(act), pyRepr(*explicit))
					}
					todo = append(todo, pending{act, nil, optString})
					optString = "-" + (*explicit)[:1]
					next := (*Flag)(nil)
					for _, cand := range flags {
						for _, n := range cand.Names {
							if n == optString {
								next = cand
							}
						}
					}
					if next == nil {
						extras = append(extras, "-"+*explicit)
						stop = start + 1
						break
					}
					f = next
					rest := (*explicit)[1:]
					switch {
					case rest == "":
						explicit, sep = nil, false
					case rest[0] == '=':
						r := rest[1:]
						explicit, sep = &r, true
					default:
						explicit, sep = &rest, false
					}
					continue
				}
				if n == 1 {
					stop = start + 1
					todo = append(todo, pending{act, []string{*explicit}, optString})
					break
				}
				return 0, st.errorf(c, prog, "argument %s: ignored explicit argument %s", c.actionName(act), pyRepr(*explicit))
			}
			n := matchArgument(act, pat[start+1:])
			if n < 0 {
				return 0, st.errorf(c, prog, "argument %s: %s", c.actionName(act), nargsError(flagNargs(f)))
			}
			stop = start + 1 + n
			todo = append(todo, pending{act, tokens[start+1 : stop], optString})
			break
		}
		for _, p := range todo {
			if err := takeAction(p.act, p.args, p.opt); err != nil {
				return 0, err
			}
			if stopped {
				return stop, nil
			}
		}
		return stop, nil
	}

	maxOpt := -1
	for i := range opts {
		if i > maxOpt {
			maxOpt = i
		}
	}
	start := 0
	for start <= maxOpt && !stopped {
		next := start
		for next <= maxOpt {
			if _, ok := opts[next]; ok {
				break
			}
			next++
		}
		if start != next {
			end, err := consumePositionals(start)
			if err != nil {
				return nil, err
			}
			if stopped {
				return nil, nil
			}
			if end > start {
				start = end
				continue
			}
			start = end
		}
		if _, ok := opts[start]; !ok {
			extras = append(extras, tokens[start:next]...)
			start = next
		}
		end, err := consumeOptional(start)
		if err != nil {
			return nil, err
		}
		start = end
	}
	if stopped {
		return nil, nil
	}
	stop, err := consumePositionals(start)
	if err != nil {
		return nil, err
	}
	if stopped {
		return nil, nil
	}
	extras = append(extras, tokens[stop:]...)

	// Required arguments, in Python's declaration order: positionals declared
	// before the command's own flags, then each flag followed by the
	// positionals declared after it.
	var missing []string
	missingPositionals := func(after string) {
		for i := range c.Positionals {
			p := &c.Positionals[i]
			act := action{pos: p}
			if p.AfterFlag == after && !seen[act] && (p.Nargs == "" || p.Nargs == "+") {
				missing = append(missing, c.actionName(act))
			}
		}
	}
	missingPositionals("")
	if len(c.Subcommands) > 0 && c.SubRequired && !seen[action{parser: true}] {
		missing = append(missing, c.actionName(action{parser: true}))
	}
	for _, f := range flags {
		if f.Required && !seen[action{flag: f}] {
			missing = append(missing, c.actionName(action{flag: f}))
		}
		missingPositionals(f.Names[0])
	}
	if len(missing) > 0 {
		return nil, st.errorf(c, prog, "the following arguments are required: %s", strings.Join(missing, ", "))
	}
	for _, g := range c.Groups {
		if !g.Required {
			continue
		}
		found := false
		var names []string
		for _, f := range flags {
			if groupHas(g, f) {
				names = append(names, c.actionName(action{flag: f}))
				found = found || seenNonDefault[action{flag: f}]
			}
		}
		if !found {
			return nil, st.errorf(c, prog, "one of the arguments %s is required", strings.Join(names, " "))
		}
	}
	return extras, nil
}

func groupHas(g Group, f *Flag) bool {
	for _, n := range g.Names {
		if n == f.Names[0] {
			return true
		}
	}
	return false
}

func (c *Command) subcommand(name string) *Command {
	for _, s := range c.Subcommands {
		if s.Name == name {
			return s
		}
		for _, al := range s.Aliases {
			if al == name {
				return s
			}
		}
	}
	return nil
}

// subcommandNames lists the subcommand choices, each alias after its command.
func (c *Command) subcommandNames() []string {
	var names []string
	for _, s := range c.Subcommands {
		names = append(names, s.Name)
		names = append(names, s.Aliases...)
	}
	return names
}

// values is argparse's _get_values plus the default comparison: it converts
// and checks args and reports whether the value differs from the default.
func (st *state) values(c *Command, prog string, act action, args []string) (any, bool, error) {
	if act.parser {
		names := c.subcommandNames()
		if c.subcommand(args[0]) == nil {
			return nil, false, st.errorf(c, prog, "argument %s: invalid choice: %s (choose from %s)",
				c.actionName(act), pyRepr(args[0]), reprList(names))
		}
		return args[0], true, nil
	}
	if act.pos != nil {
		switch act.pos.Nargs {
		case "":
			return args[0], true, nil
		case "?":
			if len(args) == 0 {
				return nil, false, nil
			}
			return args[0], true, nil
		default:
			return append([]string{}, args...), true, nil
		}
	}
	f := act.flag
	if flagNargs(f) == "0" {
		return nil, true, nil
	}
	convert := func(s string) (any, error) {
		if f.Convert != nil {
			v, msg := f.Convert(s)
			if msg != "" {
				return nil, st.errorf(c, prog, "argument %s: %s", c.actionName(act), msg)
			}
			s2, isString := v.(string)
			if !isString {
				return v, nil
			}
			s = s2
		}
		if len(f.Choices) > 0 && !contains(f.Choices, s) {
			return nil, st.errorf(c, prog, "argument %s: invalid choice: %s (choose from %s)",
				c.actionName(act), pyRepr(s), reprList(f.Choices))
		}
		return s, nil
	}
	if f.Nargs == "+" {
		out := make([]string, 0, len(args))
		for _, s := range args {
			v, err := convert(s)
			if err != nil {
				return nil, false, err
			}
			out = append(out, fmt.Sprint(v))
		}
		return out, true, nil
	}
	v, err := convert(args[0])
	if err != nil {
		return nil, false, err
	}
	return v, true, nil
}

// matchArgument is argparse's _match_argument: how many of the classified
// tokens an option takes, or -1 when they do not fit.
func matchArgument(act action, pat string) int {
	m := regexp.MustCompile("^" + nargsPattern(actNargs(act), true)).FindStringSubmatch(pat)
	if m == nil {
		return -1
	}
	return len(m[1])
}

func nargsError(nargs string) string {
	switch nargs {
	case "?":
		return "expected at most one argument"
	case "+":
		return "expected at least one argument"
	}
	return "expected one argument"
}

// matchPartial is argparse's _match_arguments_partial: the token counts of
// the longest prefix of positionals that the pattern can satisfy.
func matchPartial(positionals []action, pat string) []int {
	for i := len(positionals); i > 0; i-- {
		var b strings.Builder
		b.WriteByte('^')
		for _, act := range positionals[:i] {
			b.WriteString(nargsPattern(actNargs(act), false))
		}
		if m := regexp.MustCompile(b.String()).FindStringSubmatch(pat); m != nil {
			counts := make([]int, i)
			for j := range counts {
				counts[j] = len(m[j+1])
			}
			return counts
		}
	}
	return nil
}

// pyRepr quotes s as Python's repr does for printable text.
func pyRepr(s string) string {
	if strings.Contains(s, "'") && !strings.Contains(s, `"`) {
		return `"` + strings.ReplaceAll(s, `\`, `\\`) + `"`
	}
	r := strings.ReplaceAll(s, `\`, `\\`)
	return "'" + strings.ReplaceAll(r, "'", `\'`) + "'"
}

func reprList(items []string) string {
	quoted := make([]string, len(items))
	for i, s := range items {
		quoted[i] = pyRepr(s)
	}
	return strings.Join(quoted, ", ")
}

func contains(items []string, s string) bool {
	for _, x := range items {
		if x == s {
			return true
		}
	}
	return false
}

// metavar is argparse's default metavar: the explicit one, the choices in
// braces, or the destination (upper-cased for an option).
func flagMetavar(f *Flag) string {
	switch {
	case f.Metavar != "":
		return f.Metavar
	case len(f.Choices) > 0:
		return "{" + strings.Join(f.Choices, ",") + "}"
	}
	return strings.ToUpper(flagDest(f))
}

func formatArgs(nargs, metavar string) string {
	switch nargs {
	case "?":
		return "[" + metavar + "]"
	case "*":
		return "[" + metavar + " ...]"
	case "+":
		return metavar + " [" + metavar + " ...]"
	case "PARSER":
		return metavar + " ..."
	}
	return metavar
}

func flagUsage(f *Flag) string {
	if flagNargs(f) == "0" {
		return f.Names[0]
	}
	return f.Names[0] + " " + formatArgs(f.Nargs, flagMetavar(f))
}

// usageParts returns the option and positional parts of c's usage line, split
// as argparse splits them before wrapping.
func usageParts(c *Command) (opt, pos []string) {
	flags := c.flagsWithHelp()
	var optText []string
	done := map[*Flag]bool{}
	for _, f := range flags {
		if f.Hidden || done[f] {
			continue
		}
		var group *Group
		for i := range c.Groups {
			if groupHas(c.Groups[i], f) {
				group = &c.Groups[i]
			}
		}
		if group == nil {
			u := flagUsage(f)
			if !f.Required {
				u = "[" + u + "]"
			}
			optText = append(optText, u)
			continue
		}
		var members []string
		for _, g := range flags {
			if groupHas(*group, g) {
				done[g] = true
				members = append(members, flagUsage(g))
			}
		}
		if group.Required {
			optText = append(optText, "("+strings.Join(members, " | ")+")")
		} else {
			optText = append(optText, "["+strings.Join(members, " | ")+"]")
		}
	}
	var posText []string
	for _, p := range c.Positionals {
		m := p.Metavar
		if m == "" {
			m = p.Dest
		}
		posText = append(posText, formatArgs(p.Nargs, m))
	}
	if len(c.Subcommands) > 0 {
		posText = append(posText, formatArgs("PARSER", "{"+strings.Join(c.subcommandNames(), ",")+"}"))
	}
	return splitParts(strings.Join(optText, " ")), splitParts(strings.Join(posText, " "))
}

// splitParts is argparse's part regexp, \(.*?\)+(?=\s|$)|\[.*?\]+(?=\s|$)|\S+:
// a bracketed run ending at a closing bracket that ends a word is one part,
// anything else splits on spaces.
func splitParts(text string) []string {
	var parts []string
	i := 0
	for i < len(text) {
		if text[i] == ' ' {
			i++
			continue
		}
		end := -1
		if open := text[i]; open == '(' || open == '[' {
			close := byte(')')
			if open == '[' {
				close = ']'
			}
			for j := i + 1; j < len(text) && end < 0; j++ {
				if text[j] != close {
					continue
				}
				k := j
				for k < len(text) && text[k] == close {
					k++
				}
				if k == len(text) || text[k] == ' ' {
					end = k
				}
			}
		}
		if end < 0 {
			end = i
			for end < len(text) && text[end] != ' ' {
				end++
			}
		}
		parts = append(parts, text[i:end])
		i = end
	}
	return parts
}

// usage is argparse's format_usage for c, wrapped to width.
func usage(c *Command, prog string, width int) string {
	const prefix = "usage: "
	opt, pos := usageParts(c)
	full := strings.Join(append([]string{prog}, append(append([]string{}, opt...), pos...)...), " ")
	if len(prefix)+len(full) <= width {
		return prefix + full + "\n"
	}
	getLines := func(parts []string, indent string, withPrefix bool) []string {
		var lines, line []string
		lineLen := len(indent) - 1
		if withPrefix {
			lineLen = len(prefix) - 1
		}
		for _, part := range parts {
			if lineLen+1+len(part) > width && len(line) > 0 {
				lines = append(lines, indent+strings.Join(line, " "))
				line = nil
				lineLen = len(indent) - 1
			}
			line = append(line, part)
			lineLen += len(part) + 1
		}
		if len(line) > 0 {
			lines = append(lines, indent+strings.Join(line, " "))
		}
		if withPrefix && len(lines) > 0 {
			lines[0] = lines[0][len(indent):]
		}
		return lines
	}
	var lines []string
	if float64(len(prefix)+len(prog)) <= 0.75*float64(width) {
		indent := strings.Repeat(" ", len(prefix)+len(prog)+1)
		switch {
		case len(opt) > 0:
			lines = getLines(append([]string{prog}, opt...), indent, true)
			lines = append(lines, getLines(pos, indent, false)...)
		case len(pos) > 0:
			lines = getLines(append([]string{prog}, pos...), indent, true)
		default:
			lines = []string{prog}
		}
	} else {
		indent := strings.Repeat(" ", len(prefix))
		lines = getLines(append(append([]string{}, opt...), pos...), indent, false)
		if len(lines) > 1 {
			lines = append(getLines(opt, indent, false), getLines(pos, indent, false)...)
		}
		lines = append([]string{prog}, lines...)
	}
	return prefix + strings.Join(lines, "\n") + "\n"
}

// helpText is the -h output: the usage line, then the arguments. Its wording
// may differ from Python's.
func helpText(c *Command, prog string, width int) string {
	var b strings.Builder
	b.WriteString(usage(c, prog, width))
	if len(c.Positionals) > 0 || len(c.Subcommands) > 0 {
		b.WriteString("\npositional arguments:\n")
		for _, p := range c.Positionals {
			m := p.Metavar
			if m == "" {
				m = p.Dest
			}
			b.WriteString("  " + m + "\n")
		}
		for _, s := range c.Subcommands {
			name := s.Name
			if len(s.Aliases) > 0 {
				name += " (" + strings.Join(s.Aliases, ", ") + ")"
			}
			b.WriteString("  " + name + "\n")
		}
	}
	b.WriteString("\noptions:\n")
	for _, f := range c.flagsWithHelp() {
		if f.Hidden {
			continue
		}
		names := make([]string, len(f.Names))
		for i, n := range f.Names {
			names[i] = n
			if flagNargs(f) != "0" {
				names[i] += " " + formatArgs(f.Nargs, flagMetavar(f))
			}
		}
		b.WriteString("  " + strings.Join(names, ", ") + "\n")
	}
	return b.String()
}

// Surface maps each command path to its sorted option strings, the shape the
// drift check compares: "__top__" holds the root's options, a nested
// command's path joins the names with "/", and an alias is its own path.
// -h/--help is left out, as extract.py leaves it out.
func Surface() map[string][]string {
	out := map[string][]string{}
	var walk func(c *Command, path string)
	walk = func(c *Command, path string) {
		names := []string{}
		for _, f := range c.Flags {
			names = append(names, f.Names...)
		}
		sort.Strings(names)
		out[path] = names
		for _, s := range c.Subcommands {
			for _, name := range append([]string{s.Name}, s.Aliases...) {
				p := name
				if path != "__top__" {
					p = path + "/" + name
				}
				walk(s, p)
			}
		}
	}
	walk(Root(), "__top__")
	return out
}
