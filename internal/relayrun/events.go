package relayrun

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
)

// Now is the clock. Tests replace it; everything else takes `now` as a
// parameter, and a zero `now` means this clock.
var Now = func() time.Time { return time.Now().UTC().Truncate(time.Second) }

func orNow(now time.Time) time.Time {
	if now.IsZero() {
		return Now()
	}
	return now
}

const stampLayout = "2006-01-02T15:04:05Z"

// Stamp is t as the ledger writes it: UTC to the second.
func Stamp(t time.Time) string { return t.UTC().Format(stampLayout) }

// stampPattern is what Python's strptime("%Y-%m-%dT%H:%M:%SZ") reads: the
// fields need not be zero padded.
var stampPattern = regexp.MustCompile(`^([0-9]{4})-([0-9]{1,2})-([0-9]{1,2})T([0-9]{1,2}):([0-9]{1,2}):([0-9]{1,2})Z$`)

// ParseStamp reads a ledger timestamp; ok is false for text that is not one or
// that names an impossible date or time.
func ParseStamp(text string) (time.Time, bool) {
	m := stampPattern.FindStringSubmatch(text)
	if m == nil {
		return time.Time{}, false
	}
	n := make([]int, 7)
	for i := 1; i <= 6; i++ {
		n[i], _ = strconv.Atoi(m[i])
	}
	if n[1] < 1 || n[2] < 1 || n[2] > 12 || n[3] < 1 || n[4] > 23 || n[5] > 59 || n[6] > 59 {
		return time.Time{}, false
	}
	t := time.Date(n[1], time.Month(n[2]), n[3], n[4], n[5], n[6], 0, time.UTC)
	if t.Day() != n[3] { // the day does not exist in that month
		return time.Time{}, false
	}
	return t, true
}

// mustStamp is ParseStamp for a stamp the fold already accepted.
func mustStamp(text string) time.Time {
	t, _ := ParseStamp(text)
	return t
}

// ElapsedText is how long from the stamp start to end, as 5s, 1m05s or 1h02m,
// never negative. The board and `relay-run list` both show it.
func ElapsedText(start string, end time.Time) string {
	return DurationText(int(end.Sub(mustStamp(start)) / time.Second))
}

// DurationText is a length of time as 5s, 1m05s or 1h02m, never negative.
func DurationText(seconds int) string {
	seconds = max(0, seconds)
	switch {
	case seconds < 60:
		return fmt.Sprintf("%ds", seconds)
	case seconds < 3600:
		return fmt.Sprintf("%dm%02ds", seconds/60, seconds%60)
	}
	return fmt.Sprintf("%dh%02dm", seconds/3600, seconds%3600/60)
}

// Fields are the free-text members of a step event, in the order the wire
// carries them.
type Fields struct{ Role, Agent, Vendor, Model, Reasoning, Task string }

func (f Fields) members() []jsonio.Member {
	return []jsonio.Member{
		{Key: "role", Value: jsonio.String(f.Role)}, {Key: "agent", Value: jsonio.String(f.Agent)},
		{Key: "vendor", Value: jsonio.String(f.Vendor)}, {Key: "model", Value: jsonio.String(f.Model)},
		{Key: "reasoning", Value: jsonio.String(f.Reasoning)}, {Key: "task", Value: jsonio.String(f.Task)},
	}
}

// fieldNames are the free-text members of a step event.
var fieldNames = []string{"role", "agent", "vendor", "model", "reasoning", "task"}

// BeginEvent is the event that starts a run.
func BeginEvent(run string, at time.Time, items []string, worktree string) Event {
	list := jsonio.Array{}
	for _, item := range items {
		list = append(list, jsonio.String(item))
	}
	return Event{
		{Key: "v", Value: jsonio.Int(Version)}, {Key: "event", Value: jsonio.String("begin")},
		{Key: "run", Value: jsonio.String(run)}, {Key: "at", Value: jsonio.String(Stamp(at))},
		{Key: "items", Value: list}, {Key: "worktree", Value: jsonio.String(worktree)},
	}
}

// StepSpec describes a step event. WaitingOn marks a `start` event as a wait,
// Question says what it asks and Answer what it answers, Reason says why a
// `fail` event failed and Verdict closes a gate round; each is left out when
// not given, so every other event is the line an older slicer wrote.
type StepSpec struct {
	Run, Step, Phase, Parent, WaitingOn, Reason, Verdict string
	At                                                   time.Time
	Question, Answer                                     Event
	Fields
}

// StepEvent is a step event.
func StepEvent(s StepSpec) Event {
	e := Event{
		{Key: "v", Value: jsonio.Int(Version)}, {Key: "event", Value: jsonio.String("step")},
		{Key: "run", Value: jsonio.String(s.Run)}, {Key: "at", Value: jsonio.String(Stamp(s.At))},
		{Key: "step", Value: jsonio.String(s.Step)}, {Key: "phase", Value: jsonio.String(s.Phase)},
	}
	e = append(e, s.Fields.members()...)
	e = append(e, jsonio.Member{Key: "parent", Value: jsonio.String(s.Parent)})
	if s.WaitingOn != "" {
		e = append(e, jsonio.Member{Key: "waiting_on", Value: jsonio.String(s.WaitingOn)})
	}
	if s.Question != nil {
		e = append(e, jsonio.Member{Key: "question", Value: s.Question})
	}
	if s.Answer != nil {
		e = append(e, jsonio.Member{Key: "answer", Value: s.Answer})
	}
	if s.Reason != "" {
		e = append(e, jsonio.Member{Key: "reason", Value: jsonio.String(s.Reason)})
	}
	if s.Verdict != "" {
		e = append(e, jsonio.Member{Key: "verdict", Value: jsonio.String(s.Verdict)})
	}
	return e
}

// EndEvent is the event that closes a run.
func EndEvent(run string, at time.Time, outcome string) Event {
	return Event{
		{Key: "v", Value: jsonio.Int(Version)}, {Key: "event", Value: jsonio.String("end")},
		{Key: "run", Value: jsonio.String(run)}, {Key: "at", Value: jsonio.String(Stamp(at))},
		{Key: "outcome", Value: jsonio.String(outcome)},
	}
}

// QuestionPayload is the `question` object of an ask event, keys in the order
// of the run report's line.
func QuestionPayload(id, title string, options []Option, recommend string, blocker bool, key, reasoning string) Event {
	list := jsonio.Array{}
	for _, o := range options {
		list = append(list, jsonio.Object{{Key: "label", Value: jsonio.String(o.Label)}, {Key: "summary", Value: jsonio.String(o.Summary)}})
	}
	return Event{
		{Key: "id", Value: jsonio.String(id)}, {Key: "title", Value: jsonio.String(title)},
		{Key: "options", Value: list}, {Key: "recommend", Value: jsonio.String(recommend)},
		{Key: "blocker", Value: jsonio.Bool(blocker)}, {Key: "key", Value: jsonio.String(key)},
		{Key: "reasoning", Value: jsonio.String(reasoning)},
	}
}

// AnswerPayload is the `answer` object of an answer event.
func AnswerPayload(question, option, text, why, by string) Event {
	return Event{
		{Key: "question", Value: jsonio.String(question)}, {Key: "option", Value: jsonio.String(option)},
		{Key: "text", Value: jsonio.String(text)}, {Key: "why", Value: jsonio.String(why)},
		{Key: "by", Value: jsonio.String(by)},
	}
}

// get is the member key of o.
func get(o jsonio.Object, key string) (jsonio.Value, bool) {
	for _, m := range o {
		if m.Key == key {
			return m.Value, true
		}
	}
	return nil, false
}

// str is the string member key of e, or "" when it is absent or not a string.
func str(e Event, key string) string {
	v, _ := get(e, key)
	s, _ := v.(jsonio.String)
	return string(s)
}

// kind is the event's `event` member.
func kind(e Event) string { return str(e, "event") }

// eventKey is what makes two events the same event: every member, whichever
// file holds it, whatever its key order.
func eventKey(e Event) string {
	b, err := jsonio.EncodeCompact(sortKeys(e))
	if err != nil {
		return fmt.Sprintf("%v", []jsonio.Member(e))
	}
	return string(b)
}

func sortKeys(v jsonio.Value) jsonio.Value {
	switch v := v.(type) {
	case jsonio.Object:
		out := make(jsonio.Object, len(v))
		for i, m := range v {
			out[i] = jsonio.Member{Key: m.Key, Value: sortKeys(m.Value)}
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].Key < out[j].Key })
		return out
	case jsonio.Array:
		out := make(jsonio.Array, len(v))
		for i, x := range v {
			out[i] = sortKeys(x)
		}
		return out
	}
	return v
}

// pyStr is Python's str() of a JSON value read from a ledger, "" when absent.
func pyStr(v jsonio.Value, ok bool) string {
	if !ok {
		return ""
	}
	switch v := v.(type) {
	case jsonio.String:
		return string(v)
	case jsonio.Number:
		return string(v)
	case jsonio.Int:
		return strconv.FormatInt(int64(v), 10)
	case jsonio.Bool:
		if v {
			return "True"
		}
		return "False"
	case jsonio.Null:
		return "None"
	}
	b, err := jsonio.EncodeCompact(v)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(string(b), "\n")
}

// pyTruthy is Python's bool() of a JSON value read from a ledger.
func pyTruthy(v jsonio.Value, ok bool) bool {
	if !ok {
		return false
	}
	switch v := v.(type) {
	case jsonio.Bool:
		return bool(v)
	case jsonio.String:
		return v != ""
	case jsonio.Number:
		f, err := strconv.ParseFloat(string(v), 64)
		return err != nil || f != 0
	case jsonio.Int:
		return v != 0
	case jsonio.Array:
		return len(v) > 0
	case jsonio.Object:
		return len(v) > 0
	}
	return false
}

// stateErr is a deliberate failure of the given code.
func stateErr(code, format string, args ...any) error {
	return &serr.SlicerError{Code: code, Message: fmt.Sprintf(format, args...)}
}

func badField(format string, args ...any) error { return stateErr("bad_run_field", format, args...) }

// OneLine is a value that fits on one line of the board and in one ledger
// event: stripped, with no line break, and not blank when required.
func OneLine(name, value string, required bool) (string, error) {
	text := pytext.Strip(value)
	if strings.ContainsAny(text, "\n\r") {
		return "", badField("%s must be one line", name)
	}
	if required && text == "" {
		return "", badField("%s may not be blank", name)
	}
	return text, nil
}

// Choice is value when it is one of allowed, else code bad_run_field.
func Choice(name, value string, allowed []string) (string, error) {
	if !slices.Contains(allowed, value) {
		return "", badField("%s %s is not one of %s", name, pytext.Repr(value), strings.Join(allowed, ", "))
	}
	return value, nil
}

// The separators of the run report's `owner needed` line. QuestionFields
// refuses a value that would break the line.
const (
	fieldSeparator  = "|"
	optionSeparator = ";"
	labelSeparator  = ":"
)

// plain is a question value that sits in a `|`-separated report line: one
// line, no `|`.
func plain(name, value string, required, spaces bool) (string, error) {
	text, err := OneLine(name, value, required)
	if err != nil {
		return "", err
	}
	if strings.Contains(text, fieldSeparator) {
		return "", badField("%s may not contain `%s`, which separates the fields of the report line", name, fieldSeparator)
	}
	if !spaces && strings.IndexFunc(text, pytext.IsSpace) >= 0 {
		return "", badField("%s may not contain whitespace", name)
	}
	return text, nil
}

// QuestionFields checks the fields of an owner question, in the shape of the
// run report's `owner needed` line: a title, 2 to 4 LABEL:SUMMARY options
// with distinct labels, the label of the preferred one, an AREA.TOPIC key and
// the reasoning. No value but the reasoning holds a `|`, and no label or
// summary holds a `;`, so the report line parses back; the label ends at the
// first `:`.
func QuestionFields(title string, options []string, recommend, key, reasoning string) (string, []Option, string, string, string, error) {
	fail := func(err error) (string, []Option, string, string, string, error) {
		return "", nil, "", "", "", err
	}
	title, err := plain("title", title, true, true)
	if err != nil {
		return fail(err)
	}
	if len(options) < OptionsMin || len(options) > OptionsMax {
		return fail(badField("a question takes %d to %d --option LABEL:SUMMARY, not %d", OptionsMin, OptionsMax, len(options)))
	}
	var parsed []Option
	for _, raw := range options {
		label, summary, found := strings.Cut(raw, labelSeparator)
		if !found {
			return fail(badField("option %s is not LABEL%sSUMMARY", pytext.Repr(raw), labelSeparator))
		}
		if label, err = plain("option label", label, true, true); err != nil {
			return fail(err)
		}
		if summary, err = plain("option summary", summary, true, true); err != nil {
			return fail(err)
		}
		if strings.Contains(label, optionSeparator) || strings.Contains(summary, optionSeparator) {
			return fail(badField("option %s may not contain `%s`, which separates the options", pytext.Repr(raw), optionSeparator))
		}
		if slices.ContainsFunc(parsed, func(o Option) bool { return o.Label == label }) {
			return fail(badField("option label %s is used twice", pytext.Repr(label)))
		}
		parsed = append(parsed, Option{Label: label, Summary: summary})
	}
	if recommend, err = plain("recommend", recommend, false, true); err != nil {
		return fail(err)
	}
	if recommend != "" && !slices.ContainsFunc(parsed, func(o Option) bool { return o.Label == recommend }) {
		labels := make([]string, len(parsed))
		for i, o := range parsed {
			labels[i] = o.Label
		}
		return fail(badField("--recommend %s is not an option label: %s", pytext.Repr(recommend), strings.Join(labels, ", ")))
	}
	if key, err = plain("key", key, false, false); err != nil {
		return fail(err)
	}
	if reasoning, err = OneLine("reasoning", reasoning, false); err != nil {
		return fail(err)
	}
	return title, parsed, recommend, key, reasoning, nil
}

// stepID is a plain number, which the shared ledger issues, or a checkout's
// prefix and a number, which its own file issues (FallbackStepPrefix).
var stepID = regexp.MustCompile(`^(?:c[0-9a-f]{8}-[0-9]+|[0-9]+)$`)

// questionID is `q` and a number, which the shared ledger issues, or a
// checkout's prefix first, which its own file issues, as for a step.
var questionID = regexp.MustCompile(`^(c[0-9a-f]{8}-)?q([0-9]+)$`)

// ValidStepID reports whether a step id may appear in a ledger.
func ValidStepID(s string) bool { return stepID.MatchString(s) }
