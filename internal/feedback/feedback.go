// Package feedback is the local feedback log, .slicer/feedback.md (Python
// feedback.py).
//
// A use-log an agent appends to while working in slicer: a friction, a bug, a
// feature idea that is not a roadmap item yet. It is gitignored, never parsed
// back into roadmap state, and never rendered. Callers hold the project lock.
//
// `feedback-report` files entries as GitHub issues and remembers which ones in
// a gitignored sidecar, .slicer/feedback-reported.json, so the log bytes are
// never rewritten. An entry is known by the sha256 of its header and body.
//
// Each entry also has the key of the tool feedback entry that ork, slicer and
// adj share (`ork ai feedback`), so slicer and ork give one entry the same key
// and an append the log already holds is not written twice. An entry written
// with the shared fields stores them in its header; an older entry's key is
// computed from its kind and first line, the way ork reads this log.
package feedback

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// File names under .slicer/ and the constants of the log and its sidecar.
const (
	LogName        = "feedback.md"
	DefaultTool    = "slicer"
	SidecarName    = "feedback-reported.json"
	SidecarVersion = 1
	TitleLimit     = 120
)

// Kinds are the kinds `feedback --kind` accepts.
var Kinds = []string{"friction", "bug", "feature", "deterministic-check"}

// Now is the time stamp of a new entry, UTC to the second. Tests replace it.
var Now = func() string { return time.Now().UTC().Format("2006-01-02T15:04:05Z") }

// nonSpace is Python's \S for a str: any character that is not str.isspace().
const nonSpace = `[^\t-\r\x1c-\x20\x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}]`

var header = regexp.MustCompile(strings.ReplaceAll(
	`^<!-- slicer-feedback at=(S+) kind=(S+?)`+
		`(?: key=(S+) tool=(S*) by=(S*) project=(S*)(?: run=(S*))?)?`+
		`(?: item=(.*))? -->$`, "S", nonSpace))

func serror(code, format string, args ...any) error {
	return &serr.SlicerError{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Entry is one parsed or appended entry. Shared says the header carried the
// shared fields (key, tool, by, project), whose values are then set; Item is
// empty when there is none and Run is nil when the header had no run.
type Entry struct {
	At, Kind, Key, Text                   string
	Shared                                bool
	Tool, Proposal, Evidence, By, Project string
	Item                                  string
	Run                                   *string
}

// ToDict is the entry's JSON with its keys in the fixed order the JSON output
// uses.
func (e Entry) ToDict() jsonio.Object {
	o := jsonio.Object{
		{Key: "at", Value: jsonio.String(e.At)}, {Key: "kind", Value: jsonio.String(e.Kind)},
		{Key: "key", Value: jsonio.String(e.Key)}, {Key: "text", Value: jsonio.String(e.Text)},
	}
	if e.Shared {
		o = append(o,
			jsonio.Member{Key: "tool", Value: jsonio.String(e.Tool)},
			jsonio.Member{Key: "proposal", Value: jsonio.String(e.Proposal)},
			jsonio.Member{Key: "evidence", Value: jsonio.String(e.Evidence)},
			jsonio.Member{Key: "by", Value: jsonio.String(e.By)},
			jsonio.Member{Key: "project", Value: jsonio.String(e.Project)})
	}
	if e.Item != "" {
		o = append(o, jsonio.Member{Key: "item", Value: jsonio.String(e.Item)})
	}
	if e.Run != nil {
		o = append(o, jsonio.Member{Key: "run", Value: jsonio.String(*e.Run)})
	}
	return o
}

// Shared is the extra a shared entry carries: a one-line proposal, the
// evidence, the tool the entry is about, who reports it, the project and an
// optional run id (nil or empty for none).
type Shared struct {
	Proposal, Evidence, Tool, By, Project string
	Run                                   *string
}

// ToolSlug is the tool's name in a key: lowercased, other characters as '-',
// ends trimmed; "tool" if empty.
func ToolSlug(tool string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(tool) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	if slug := strings.Trim(b.String(), "-"); slug != "" {
		return slug
	}
	return "tool"
}

// EntryKey is `tool-feedback-SLUG-HASH`, as ork's ToolFeedbackKey computes it.
func EntryKey(tool, kind, proposal string) string {
	slug := ToolSlug(tool)
	if kind == "bug" {
		kind = "friction"
	}
	norm := strings.ToLower(strings.Join(pytext.Fields(proposal), " "))
	sum := sha256.Sum256([]byte(slug + "\x00" + kind + "\x00" + norm))
	return "tool-feedback-" + slug + "-" + hex.EncodeToString(sum[:])[:8]
}

// firstLine is the first non-empty line, stripped: what ork reads as an older
// entry's proposal.
func firstLine(text string) string {
	for _, line := range pytext.SplitLines(text) {
		if s := pytext.Strip(line); s != "" {
			return s
		}
	}
	return ""
}

// RequireKind refuses a kind that is not one of Kinds, as code usage.
func RequireKind(kind string) error {
	for _, k := range Kinds {
		if k == kind {
			return nil
		}
	}
	return serror("usage", "unknown feedback kind %s; choose one of %s", pytext.Repr(kind), strings.Join(Kinds, ", "))
}

// LogPath is the feedback log of the project at root.
func LogPath(root string) string { return filepath.Join(root, store.DirName, LogName) }

// SidecarPath is the file that remembers which entries were filed.
func SidecarPath(root string) string { return filepath.Join(root, store.DirName, SidecarName) }

// quote is urllib.parse.quote(value, safe=""): every byte but a letter, digit
// or one of "_.-~" is %XX.
func quote(value string) string {
	var b strings.Builder
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || strings.IndexByte("_.-~", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func hexValue(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

// unquote is urllib.parse.unquote(value): "%XX" becomes its byte, a "%" that
// starts no hex pair stays, and bytes that are not UTF-8 read as U+FFFD.
func unquote(value string) string {
	var b []byte
	for i := 0; i < len(value); i++ {
		if value[i] == '%' && i+2 < len(value) && hexValue(value[i+1]) >= 0 && hexValue(value[i+2]) >= 0 {
			b = append(b, byte(hexValue(value[i+1])<<4|hexValue(value[i+2])))
			i += 2
			continue
		}
		b = append(b, value[i])
	}
	return string([]rune(string(b)))
}

func readText(path string) (string, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) {
		return "", serror("io", "%s: not valid UTF-8", path)
	}
	return string(data), nil
}

// Append adds one entry, or returns the one the log already holds under its
// key. With shared the entry is a shared one: the body is the proposal, a
// blank line and the evidence, and the header carries the shared fields.
// Without it text is the body. The bool says whether the entry was already
// there; then nothing is written.
func Append(root, kind, text, item string, shared *Shared) (Entry, bool, error) {
	if err := RequireKind(kind); err != nil {
		return Entry{}, false, err
	}
	at := Now()
	var entry Entry
	var head string
	if shared == nil {
		text = strings.TrimRight(text, "\n")
		if pytext.Strip(text) == "" {
			return Entry{}, false, serror("usage", "feedback text is empty")
		}
		entry = Entry{At: at, Kind: kind, Key: EntryKey(DefaultTool, kind, firstLine(text)), Text: text}
		head = "<!-- slicer-feedback at=" + at + " kind=" + kind
	} else {
		proposal := pytext.Strip(shared.Proposal)
		evidence := strings.Trim(shared.Evidence, "\n")
		if proposal == "" || pytext.Strip(evidence) == "" {
			return Entry{}, false, serror("usage", "a shared feedback entry needs a proposal and evidence")
		}
		key := EntryKey(shared.Tool, kind, proposal)
		entry = Entry{
			At: at, Kind: kind, Key: key, Text: proposal + "\n\n" + evidence, Shared: true, Tool: shared.Tool,
			Proposal: proposal, Evidence: evidence, By: shared.By, Project: shared.Project,
		}
		head = "<!-- slicer-feedback at=" + at + " kind=" + kind + " key=" + key + " tool=" + quote(shared.Tool) +
			" by=" + quote(shared.By) + " project=" + quote(shared.Project)
		if shared.Run != nil && *shared.Run != "" {
			head += " run=" + quote(*shared.Run)
			run := *shared.Run
			entry.Run = &run
		}
	}
	held, err := Read(root)
	if err != nil {
		return Entry{}, false, err
	}
	for _, e := range held {
		if e.Key == entry.Key {
			return e, true, nil
		}
	}
	if err := store.EnsureGitignore(root, LogName); err != nil {
		return Entry{}, false, err
	}
	if item != "" {
		entry.Item = item
		head += " item=" + item
	}
	path := LogPath(root)
	before, err := readText(path)
	if err != nil {
		return Entry{}, false, err
	}
	if before != "" {
		// Keep earlier bytes as they are; only separate the new entry from them.
		if !strings.HasSuffix(before, "\n") {
			before += "\n"
		}
		before += "\n"
	}
	if err := jsonio.WriteAtomic(path, []byte(before+head+" -->\n"+entry.Text+"\n")); err != nil {
		return Entry{}, false, err
	}
	return entry, false, nil
}

func entryFrom(m []string, text string) Entry {
	at, kind, key, tool, by, project, item := m[1], m[2], m[3], m[4], m[5], m[6], m[8]
	var e Entry
	if key == "" {
		e = Entry{At: at, Kind: kind, Key: EntryKey(DefaultTool, kind, firstLine(text)), Text: text}
	} else {
		proposal, evidence, _ := strings.Cut(text, "\n")
		e = Entry{
			At: at, Kind: kind, Key: unquote(key), Text: text, Shared: true, Tool: unquote(tool), Proposal: proposal,
			Evidence: strings.TrimLeft(evidence, "\n"), By: unquote(by), Project: unquote(project),
		}
	}
	e.Item = item
	return e
}

type parsed struct {
	header string
	entry  Entry
}

// parse reads each entry with the header line it was read from.
func parse(root string) ([]parsed, error) {
	text, err := readText(LogPath(root))
	if err != nil {
		return nil, err
	}
	type head struct {
		line  string
		match []string
		body  []string
	}
	var heads []*head
	for _, line := range pytext.SplitLines(text) {
		if m := header.FindStringSubmatch(line); m != nil {
			heads = append(heads, &head{line: line, match: m})
		} else if len(heads) > 0 {
			last := heads[len(heads)-1]
			last.body = append(last.body, line)
		}
	}
	out := make([]parsed, 0, len(heads))
	for _, h := range heads {
		e := entryFrom(h.match, strings.Trim(strings.Join(h.body, "\n"), "\n"))
		// The run group is present, even when empty, only when the header had it.
		if run := runOf(h.line); run != nil {
			e.Run = run
		}
		out = append(out, parsed{h.line, e})
	}
	return out, nil
}

// runOf is the unquoted run value of a header that has a run= field, else nil.
// The regexp's run group cannot tell an empty run= from none.
func runOf(line string) *string {
	m := header.FindStringSubmatchIndex(line)
	if m == nil || m[14] < 0 {
		return nil
	}
	run := unquote(line[m[14]:m[15]])
	return &run
}

// Read is every entry of the log in file order; a missing log has none.
func Read(root string) ([]Entry, error) {
	entries, err := parse(root)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, len(entries))
	for n, p := range entries {
		out[n] = p.entry
	}
	return out, nil
}

// Hashed is an entry with the sha256 of its header line and body, the key a
// report is stored under.
type Hashed struct {
	Hash  string
	Entry Entry
}

// HashedEntries is every entry with its hash.
func HashedEntries(root string) ([]Hashed, error) {
	entries, err := parse(root)
	if err != nil {
		return nil, err
	}
	out := make([]Hashed, len(entries))
	for n, p := range entries {
		sum := sha256.Sum256([]byte(p.header + "\n" + p.entry.Text))
		out[n] = Hashed{Hash: hex.EncodeToString(sum[:]), Entry: p.entry}
	}
	return out, nil
}

// IssueTitle is `[kind] first line`, cut so the whole title is at most
// TitleLimit characters.
func IssueTitle(e Entry) string {
	first := ""
	if lines := pytext.SplitLines(pytext.Strip(e.Text)); len(lines) > 0 {
		first = pytext.Strip(lines[0])
	}
	title := strings.TrimRightFunc("["+e.Kind+"] "+first, pytext.IsSpace)
	if runes := []rune(title); len(runes) > TitleLimit {
		title = strings.TrimRightFunc(string(runes[:TitleLimit-1]), pytext.IsSpace) + "…"
	}
	return title
}

// IssueBody is the text of the issue filed for e.
func IssueBody(e Entry) string {
	head := []string{"Kind: " + e.Kind, "At: " + e.At}
	if e.Item != "" {
		head = append(head, "Item: "+e.Item)
	}
	return strings.Join(head, "\n") + "\n\n" + e.Text + "\n\n" +
		"Filed by `slicer feedback-report` from a local `slicer feedback` entry.\n"
}

// Reported is the sidecar's records in append order; empty when nothing was
// filed.
func Reported(root string) (jsonio.Array, error) {
	path := SidecarPath(root)
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, nil
	}
	data, err := jsonio.Read(path)
	if err != nil {
		return nil, err
	}
	obj, _ := data.(jsonio.Object)
	var records jsonio.Array
	var version jsonio.Value
	haveList := false
	for _, m := range obj {
		switch m.Key {
		case "reported":
			records, haveList = m.Value.(jsonio.Array)
		case "version":
			version = m.Value
		}
	}
	if obj == nil || !haveList {
		return nil, serror("corrupt", "%s: expected {version, reported: [...]}", path)
	}
	if n, ok := version.(jsonio.Number); ok {
		if v, err := strconv.Atoi(string(n)); err == nil && v > SidecarVersion {
			return nil, serror("schema_too_new", "%s: written by a newer slicer (schema %d; this build knows %d). "+
				"Upgrade slicer to open this project.", path, v, SidecarVersion)
		}
	}
	return records, nil
}

// ReportedHashes is the entries already filed to repo. GitHub names are
// case-insensitive, so this is too.
func ReportedHashes(root, repo string) (map[string]bool, error) {
	records, err := Reported(root)
	if err != nil {
		return nil, err
	}
	done := map[string]bool{}
	for _, r := range records {
		obj, ok := r.(jsonio.Object)
		if !ok {
			continue
		}
		var entry, filedTo string
		for _, m := range obj {
			s, _ := m.Value.(jsonio.String)
			switch m.Key {
			case "entry":
				entry = string(s)
			case "repo":
				filedTo = string(s)
			}
		}
		if pytext.Casefold(filedTo) == pytext.Casefold(repo) {
			done[entry] = true
		}
	}
	return done, nil
}

// RecordFiled appends one filed issue to the sidecar, gitignoring it first.
// Callers hold the lock.
func RecordFiled(root, hash, repo string, issue int, url string) error {
	if err := store.EnsureGitignore(root, SidecarName); err != nil {
		return err
	}
	records, err := Reported(root)
	if err != nil {
		return err
	}
	records = append(append(jsonio.Array{}, records...), jsonio.Object{
		{Key: "entry", Value: jsonio.String(hash)}, {Key: "repo", Value: jsonio.String(repo)},
		{Key: "issue", Value: jsonio.Int(issue)}, {Key: "url", Value: jsonio.String(url)},
	})
	return jsonio.WriteJSON(SidecarPath(root), jsonio.Object{
		{Key: "version", Value: jsonio.Int(SidecarVersion)}, {Key: "reported", Value: records},
	})
}

// resolve is Path.resolve(): absolute, with symlinks followed as far as the
// path exists.
func resolve(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	return abs
}

// Export copies the log's exact bytes to dest, which may be anywhere.
func Export(root, dest string, force bool) error {
	source := LogPath(root)
	info, err := os.Stat(source)
	if err != nil || !info.Mode().IsRegular() {
		return serror("usage", "no feedback log at %s; nothing to write", source)
	}
	data, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	if resolve(dest) == resolve(source) {
		return serror("state", "--out cannot be the feedback log itself")
	}
	if existing, err := os.Stat(dest); err == nil && !force {
		same := false
		if existing.Mode().IsRegular() {
			if held, err := os.ReadFile(dest); err == nil && string(held) == string(data) {
				same = true
			}
		}
		if !same {
			return serror("state", "%s already exists with different content; pass --force to replace it", dest)
		}
	}
	return jsonio.WriteAtomic(dest, data)
}
