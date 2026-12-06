package relayrun

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/store"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
)

// LegacyLedgerPath is the ledger inside a checkout's own .slicer/: the
// pre-shared location, still the one outside git.
func LegacyLedgerPath(root string) string {
	return filepath.Join(root, store.DirName, LedgerName)
}

// CommonLedgerPath is the repo-wide ledger when root is a git worktree root.
// A project below the worktree root keeps its own ledger: the other worktrees'
// ledgers are of another project there, and so would a shared one be.
func CommonLedgerPath(root string) (string, bool) {
	if !vcs.AtWorktreeRoot(root) {
		return "", false
	}
	common, ok := vcs.GitCommonDir(root)
	if !ok {
		return "", false
	}
	return filepath.Join(common, CommonDir, LedgerName), true
}

// LedgerPath is where root appends and reads its runs.
func LedgerPath(root string) string {
	if path, ok := CommonLedgerPath(root); ok {
		return path
	}
	return LegacyLedgerPath(root)
}

// resolve is the absolute path of p with symlinks resolved, or just absolute
// when it cannot be resolved.
func resolve(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = p
	}
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		return r
	}
	return filepath.Clean(abs)
}

// pathName is the last component of a resolved path, "" for a root.
func pathName(p string) string {
	if filepath.Dir(p) == p {
		return ""
	}
	return filepath.Base(p)
}

// FallbackStepPrefix is the prefix a checkout's own ledger file puts on the
// step ids it issues: `c`, eight hex digits and `-`. The hex digits start
// SHA-256 over the checkout's resolved path, so one checkout gets the same
// prefix on every call and two checkouts differ with the odds of a 32-bit hash
// collision. The letter keeps an id from being all digits, so no fallback id
// is a shared-ledger number.
func FallbackStepPrefix(root string) string {
	sum := sha256.Sum256([]byte(resolve(root)))
	return "c" + hex.EncodeToString(sum[:])[:8] + "-"
}

// numberAfter is the number in id once prefix is stripped, when id carries
// prefix and what is left is plain ASCII digits.
func numberAfter(id, prefix string) (int, bool) {
	rest, ok := strings.CutPrefix(id, prefix)
	if !ok || rest == "" {
		return 0, false
	}
	for _, c := range rest {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(rest)
	return n, err == nil
}

// NextStepID is the id for a new step of run: one past the largest number
// among the run's steps whose id carries prefix. The shared ledger takes no
// prefix, so its numbering counts only plain numbers and skips the prefixed
// ids a checkout's own file holds.
func NextStepID(run *Run, prefix string) string {
	top := 0
	for _, s := range run.Steps {
		if n, ok := numberAfter(s.ID, prefix); ok {
			top = max(top, n)
		}
	}
	return prefix + strconv.Itoa(top+1)
}

// NextQuestionID is `q` and one past the largest number among the run's
// questions that carry prefix, like NextStepID.
func NextQuestionID(run *Run, prefix string) string {
	top := 0
	for _, s := range run.Steps {
		for _, q := range s.Questions {
			if m := questionID.FindStringSubmatch(q.ID); m != nil && m[1] == prefix {
				n, _ := strconv.Atoi(m[2])
				top = max(top, n)
			}
		}
	}
	return prefix + "q" + strconv.Itoa(top+1)
}

func corrupt(path string, line int, message string) error {
	return &serr.SlicerError{Code: "corrupt", Message: fmt.Sprintf(
		"%s:%d: %s. The ledger is disposable: fix or delete that line, or delete the file", path, line, message)}
}

var required = map[string][]string{
	"begin": {"run", "at", "items", "worktree"},
	"step":  append([]string{"run", "at", "step", "phase"}, append(slices.Clone(fieldNames), "parent")...),
	"end":   {"run", "at", "outcome"},
}

// intOf reads a JSON integer the way Python's isinstance(v, int) sees it: a
// bool is an int.
func intOf(v jsonio.Value) (int64, bool) {
	switch v := v.(type) {
	case jsonio.Int:
		return int64(v), true
	case jsonio.Bool:
		if v {
			return 1, true
		}
		return 0, true
	case jsonio.Number:
		if strings.ContainsAny(string(v), ".eE") {
			return 0, false
		}
		n, err := strconv.ParseInt(string(v), 10, 64)
		if err != nil {
			return math.MaxInt64, true // beyond any version this build knows
		}
		return n, true
	}
	return 0, false
}

// ReadEvents is each event of the file with its 1-based line number. A
// missing ledger has no events. Lines split on "\n" only, because a task may
// legitimately hold U+2028. With tolerateTornTail a last line that has no
// newline yet is skipped as an append in progress; the readers that take no
// lock use it.
func ReadEvents(path string, tolerateTornTail bool) ([]Located, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if detail := jsonio.UTF8Error(data); detail != "" {
		return nil, &serr.SlicerError{Code: "corrupt", Message: fmt.Sprintf("%s: not valid UTF-8: %s", path, detail)}
	}
	lines := strings.Split(string(data), "\n")
	if tolerateTornTail {
		lines[len(lines)-1] = "" // after a final newline this is already empty
	}
	var events []Located
	for i, line := range lines {
		number := i + 1
		if pytext.Strip(line) == "" {
			continue
		}
		value, err := jsonio.Decode([]byte(line))
		if err != nil {
			return nil, corrupt(path, number, fmt.Sprintf("not valid JSON (%v)", err))
		}
		event, err := checkEvent(path, number, value)
		if err != nil {
			return nil, err
		}
		events = append(events, Located{Line: number, Event: event})
	}
	return events, nil
}

// checkEvent is value as a ledger event, or the corrupt refusal that names
// file and line.
func checkEvent(path string, number int, value jsonio.Value) (Event, error) {
	event, isObject := value.(jsonio.Object)
	var version int64
	var isInt bool
	if isObject {
		v, _ := get(event, "v")
		version, isInt = intOf(v)
	}
	if !isObject || !isInt {
		return nil, corrupt(path, number, "not a relay-run event (an object with a version `v`)")
	}
	if version > Version {
		return nil, &serr.SlicerError{Code: "schema_too_new", Message: fmt.Sprintf(
			"%s:%d: written by a newer slicer (schema %d; this build knows %d). Upgrade slicer to open this project.",
			path, number, version, Version)}
	}
	k, isString := func() (string, bool) { v, _ := get(event, "event"); s, ok := v.(jsonio.String); return string(s), ok }()
	keys, known := required[k]
	if !isString || !known {
		v, ok := get(event, "event")
		return nil, corrupt(path, number, fmt.Sprintf("unknown event %s", pyRepr(v, ok)))
	}
	var missing []string
	for _, key := range keys {
		if _, ok := get(event, key); !ok {
			missing = append(missing, key)
		}
	}
	if len(missing) > 0 {
		return nil, corrupt(path, number, fmt.Sprintf("%s event lacks %s", k, strings.Join(missing, ", ")))
	}
	for _, key := range keys {
		v, _ := get(event, key)
		if key == "items" {
			list, ok := v.(jsonio.Array)
			for _, item := range list {
				if _, isStr := item.(jsonio.String); !isStr {
					ok = false
				}
			}
			if !ok {
				return nil, corrupt(path, number, "begin event items is not a list of strings")
			}
		} else if _, ok := v.(jsonio.String); !ok {
			return nil, corrupt(path, number, fmt.Sprintf("%s event %s is not a string", k, key))
		}
	}
	if k == "step" {
		for _, key := range []string{"waiting_on", "reason", "verdict"} {
			if v, ok := get(event, key); ok {
				if _, isStr := v.(jsonio.String); !isStr {
					return nil, corrupt(path, number, fmt.Sprintf("step event %s is not a string", key))
				}
			}
		}
		if !ValidStepID(str(event, "step")) {
			return nil, corrupt(path, number, fmt.Sprintf(
				"step id %s is neither a number nor a checkout prefix and a number", pytext.Repr(str(event, "step"))))
		}
	}
	return event, nil
}

// pyRepr is Python's repr() of a JSON value, as far as an error message needs.
func pyRepr(v jsonio.Value, ok bool) string {
	if s, isStr := v.(jsonio.String); ok && isStr {
		return pytext.Repr(string(s))
	}
	if !ok {
		return "None"
	}
	return pyStr(v, ok)
}

// rank orders events at the same second: a begin, then an event that creates a
// step (it names a role and an agent), then the rest. A phase update of a step
// cannot be overwritten by the creation it follows when the two sit in
// different files.
func rank(e Event) int {
	switch {
	case kind(e) == "begin":
		return 0
	case kind(e) == "step" && str(e, "role") != "" && str(e, "agent") != "":
		return 1
	}
	return 2
}

// ValidEvent reports whether the event would fold: a real timestamp and a
// phase or outcome that exists. It judges only what one event shows; whether
// its parent step exists is the fold's to say.
func ValidEvent(e Event) bool {
	if _, ok := ParseStamp(str(e, "at")); !ok {
		return false
	}
	switch kind(e) {
	case "step":
		return slices.Contains(Phases, str(e, "phase"))
	case "end":
		return slices.Contains(Outcomes, str(e, "outcome"))
	}
	return true
}

type foldItem struct {
	index, number int
	path          string
	event         Event
	sound         bool
	at            string
}

// Fold is the runs the events of these files describe, with State as of now.
//
// Events are ordered by time, then rank (begin, step creation, other events).
// Within a time and rank, file order then line decide, pulling a step's parent
// creation and its ancestors ahead of it when needed. No event is placed
// before its own run's begin, so a clock that stepped back cannot orphan a
// step. An event identical to one already folded is dropped: a copy of a run's
// events in a second file changes nothing.
//
// The first strict files must be sound: a bad event in one is corrupt, naming
// file and line. A bad event in a later file is skipped, so a sibling's
// damaged local ledger cannot blank the board; that includes events of a run
// no file begins.
func Fold(sources []Source, now time.Time, strict int) ([]*Run, error) {
	var items []foldItem
	for index, src := range sources {
		for _, l := range src.Events {
			at := str(l.Event, "at")
			if _, ok := ParseStamp(at); !ok {
				if index < strict {
					return nil, corrupt(src.Path, l.Line, fmt.Sprintf("bad timestamp %s", pytext.Repr(at)))
				}
				continue
			}
			items = append(items, foldItem{index: index, number: l.Line, path: src.Path, event: l.Event, sound: index < strict, at: at})
		}
	}
	began := map[string]string{}
	for _, it := range items {
		if kind(it.event) == "begin" {
			run := str(it.event, "run")
			if prev, ok := began[run]; !ok || it.at < prev {
				began[run] = it.at
			}
		}
	}
	for i := range items {
		if kind(items[i].event) != "begin" {
			if b, ok := began[str(items[i].event, "run")]; ok && b > items[i].at {
				items[i].at = b
			}
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.at != b.at {
			return a.at < b.at
		}
		if ra, rb := rank(a.event), rank(b.event); ra != rb {
			return ra < rb
		}
		if a.index != b.index {
			return a.index < b.index
		}
		return a.number < b.number
	})

	var ordered []foldItem
	for start := 0; start < len(items); {
		end := start + 1
		for end < len(items) && items[end].at == items[start].at && rank(items[end].event) == rank(items[start].event) {
			end++
		}
		group := items[start:end]
		start = end
		if rank(group[0].event) != 1 {
			ordered = append(ordered, group...)
			continue
		}
		type stepKey struct{ run, step string }
		creations := map[stepKey]int{}
		for position, it := range group {
			k := stepKey{str(it.event, "run"), str(it.event, "step")}
			if _, ok := creations[k]; !ok {
				creations[k] = position
			}
		}
		placed := map[int]bool{}
		for position := range group {
			var chain []foldItem
			for !placed[position] {
				placed[position] = true // also stops cycles; apply still rejects missing parents
				chain = append(chain, group[position])
				ev := group[position].event
				parent, ok := creations[stepKey{str(ev, "run"), str(ev, "parent")}]
				if !ok {
					break
				}
				position = parent
			}
			slices.Reverse(chain)
			ordered = append(ordered, chain...)
		}
	}

	runs := map[string]*Run{}
	var runOrder []string
	seen := map[string]bool{}
	for _, it := range ordered {
		key := eventKey(it.event)
		if seen[key] {
			continue
		}
		if err := apply(runs, &runOrder, it.path, it.number, it.event); err != nil {
			if it.sound {
				return nil, err
			}
			continue
		}
		seen[key] = true
	}
	out := make([]*Run, 0, len(runOrder))
	for _, id := range runOrder {
		runs[id].State = stateOf(runs[id], now)
		out = append(out, runs[id])
	}
	return out, nil
}

func (r *Run) step(id string) *Step {
	for _, s := range r.Steps {
		if s.ID == id {
			return s
		}
	}
	return nil
}

// apply folds one event into runs; corrupt when it cannot be part of them.
func apply(runs map[string]*Run, order *[]string, path string, number int, e Event) error {
	k, at, id := kind(e), str(e, "at"), str(e, "run")
	if k == "begin" {
		if _, ok := runs[id]; ok {
			return corrupt(path, number, fmt.Sprintf("run %s begins twice", id))
		}
		v, _ := get(e, "items")
		var items []string
		for _, item := range v.(jsonio.Array) {
			items = append(items, pyStr(item, true))
		}
		runs[id] = &Run{ID: id, Items: items, Worktree: str(e, "worktree"), BegunAt: at, UpdatedAt: at}
		*order = append(*order, id)
		return nil
	}
	run := runs[id]
	if run == nil {
		return corrupt(path, number, fmt.Sprintf("%s event for run %s, which never began", k, id))
	}
	if k == "end" {
		if _, err := Choice("outcome", str(e, "outcome"), Outcomes); err != nil {
			return corrupt(path, number, err.Error())
		}
		run.UpdatedAt, run.Outcome, run.EndedAt = at, str(e, "outcome"), at
		return nil
	}
	phase := str(e, "phase")
	if _, err := Choice("phase", phase, Phases); err != nil {
		return corrupt(path, number, err.Error())
	}
	step := run.step(str(e, "step"))
	if step == nil {
		parent := str(e, "parent")
		if parent != "" && run.step(parent) == nil {
			return corrupt(path, number, fmt.Sprintf("step %s names parent %s, not in the run", str(e, "step"), parent))
		}
		step = &Step{ID: str(e, "step"), Phase: phase, Parent: parent, BegunAt: at, UpdatedAt: at}
		run.Steps = append(run.Steps, step)
	}
	run.UpdatedAt, step.UpdatedAt = at, at
	beforePhase, beforeOn := step.Phase, step.WaitingOn
	step.Phase, step.WaitingOn = phase, ""
	step.Reason = ""
	if phase == "fail" {
		step.Reason = str(e, "reason")
	}
	// Only a `done` event closes a gate round with a verdict; a later event of the step ends it.
	step.Verdict = ""
	if v := str(e, "verdict"); phase == "done" && slices.Contains(Verdicts, v) {
		step.Verdict = v
	}
	if on := str(e, "waiting_on"); phase == "start" && on != "" {
		step.Phase, step.WaitingOn = "wait", on
	}
	// A wait takes the stamp of the event that began it: a repeat of the same
	// wait keeps that stamp, a change of what it waits on starts a new one, and
	// an event that is not a wait ends it.
	if !step.Waiting() {
		step.WaitingSince = ""
	} else if step.Phase != beforePhase || step.WaitingOn != beforeOn {
		step.WaitingSince = at
	}
	step.History = append(step.History, HistoryEntry{At: at, Phase: step.Phase, WaitingOn: step.WaitingOn})
	for _, name := range fieldNames {
		if v := str(e, name); v != "" { // an update names only what changes
			step.setField(name, v)
		}
	}
	// A `question` or `answer` that is malformed is skipped, not refused: the
	// event is still a heartbeat, and one odd line must not blank the board of
	// every slicer that reads the ledger.
	if v, ok := get(e, "question"); ok {
		if q, ok := v.(jsonio.Object); ok && isQuestion(q) {
			step.Questions = append(step.Questions, questionFromEvent(q, at))
		}
	}
	if v, ok := get(e, "answer"); ok {
		if a, ok := v.(jsonio.Object); ok && isAnswer(a) {
			run.answer(a, at)
		}
	}
	return nil
}

func (s *Step) setField(name, v string) {
	switch name {
	case "role":
		s.Role = v
	case "agent":
		s.Agent = v
	case "vendor":
		s.Vendor = v
	case "model":
		s.Model = v
	case "reasoning":
		s.Reasoning = v
	case "task":
		s.Task = v
	}
}

// isQuestion reports whether a `question` object has what a reader needs: a
// string id, a string title and a list of options.
func isQuestion(q jsonio.Object) bool {
	id, _ := get(q, "id")
	title, _ := get(q, "title")
	options, _ := get(q, "options")
	_, idOK := id.(jsonio.String)
	_, titleOK := title.(jsonio.String)
	_, optionsOK := options.(jsonio.Array)
	return idOK && titleOK && optionsOK
}

func isAnswer(a jsonio.Object) bool {
	v, _ := get(a, "question")
	_, ok := v.(jsonio.String)
	return ok
}

// questionFromEvent is the question a `question` object asks. Only what
// isQuestion checks is required; a member a newer slicer adds is ignored, one
// it lacks is empty.
func questionFromEvent(q jsonio.Object, at string) *Question {
	out := &Question{AskedAt: at}
	out.ID = str(q, "id")
	out.Title = str(q, "title")
	options, _ := get(q, "options")
	for _, o := range options.(jsonio.Array) {
		if obj, ok := o.(jsonio.Object); ok {
			l, lok := get(obj, "label")
			s, sok := get(obj, "summary")
			out.Options = append(out.Options, Option{Label: pyStr(l, lok), Summary: pyStr(s, sok)})
		}
	}
	rec, rok := get(q, "recommend")
	out.Recommend = pyStr(rec, rok)
	blocker, bok := get(q, "blocker")
	out.Blocker = pyTruthy(blocker, bok)
	key, kok := get(q, "key")
	out.Key = pyStr(key, kok)
	reasoning, rsok := get(q, "reasoning")
	out.Reasoning = pyStr(reasoning, rsok)
	return out
}

// FindQuestion is the step and the question with this id, whichever step it
// was asked on.
func (r *Run) FindQuestion(id string) (*Step, *Question) {
	for _, s := range r.Steps {
		for _, q := range s.Questions {
			if q.ID == id {
				return s, q
			}
		}
	}
	return nil, nil
}

// answer records an answer on its question. One that names no question of the
// run, or one already answered, changes nothing: the first answer stands, and
// an answer the fold cannot place is not worth refusing a ledger that every
// other slicer reads.
func (r *Run) answer(a jsonio.Object, at string) {
	_, q := r.FindQuestion(str(a, "question"))
	if q == nil || q.Answered {
		return
	}
	field := func(name string) string { v, ok := get(a, name); return pyStr(v, ok) }
	q.AnsweredAt, q.Answered = at, true
	q.Answer = Response{Option: field("option"), Text: field("text"), Why: field("why"), By: field("by")}
}

// stateOf is active, stale or ended as of now. A run that waits on someone else
// is active however long that takes.
func stateOf(r *Run, now time.Time) string {
	switch {
	case r.Outcome != "":
		return "ended"
	case r.Waiting():
		return "active"
	case now.Sub(mustStamp(r.UpdatedAt)) > StaleAfter:
		return "stale"
	}
	return "active"
}

// Waiting reports whether the step is waiting on someone else, so its run is
// not stale. It is the one place that says so: a later kind of wait joins here
// and every reader follows.
func (s *Step) Waiting() bool { return s.Phase == "wait" }

// Question is the latest question asked on the step, open or answered, or nil.
func (s *Step) Question() *Question {
	if len(s.Questions) == 0 {
		return nil
	}
	return s.Questions[len(s.Questions)-1]
}

// Waiting reports whether a step of the run waits on someone else and the run
// has not ended.
func (r *Run) Waiting() bool {
	if r.Outcome != "" {
		return false
	}
	for _, s := range r.Steps {
		if s.Waiting() {
			return true
		}
	}
	return false
}

// Clock is the time a duration inside the run is measured to: now while the run
// is open, the stamp of its last event once it has ended, so a wait left open
// by `end` stops growing.
func (r *Run) Clock(now time.Time) time.Time {
	if r.Outcome != "" {
		return mustStamp(r.UpdatedAt)
	}
	return now
}

// InLane reports whether the step is drawn in the lane: nothing spawned it, or
// the orchestrator did. A step that any other role spawned is that role's
// subagent, counted under its parent and not a lane step of its own.
func (r *Run) InLane(s *Step) bool {
	if s.Parent == "" {
		return true
	}
	parent := r.step(s.Parent)
	return parent != nil && parent.Role == "orchestrator"
}

// UnfinishedSteps are the steps neither done nor failed: the ones running and
// the ones waiting.
func (r *Run) UnfinishedSteps() []*Step {
	var out []*Step
	for _, s := range r.Steps {
		if s.Phase == "start" || s.Phase == "wait" {
			out = append(out, s)
		}
	}
	return out
}

// localLedgerPaths are the checkout-local ledgers to read besides the shared
// one: this checkout's, then each sibling worktree's. None outside the
// shared-ledger layout, where the local file is the ledger.
func localLedgerPaths(root string, siblings bool) []string {
	if _, ok := CommonLedgerPath(root); !ok {
		return nil
	}
	checkouts := []string{root}
	if siblings {
		checkouts = append(checkouts, vcs.SiblingWorktrees(root)...)
	}
	paths := make([]string, len(checkouts))
	for i, c := range checkouts {
		paths[i] = LegacyLedgerPath(c)
	}
	return paths
}

// readLocal is a local ledger's events, or none when it cannot be read:
// another checkout's damaged or unreadable file is skipped, not fatal. A
// skipped file is added to damaged.
func readLocal(path string, damaged *[]string) []Located {
	events, err := ReadEvents(path, true)
	if err != nil {
		if damaged != nil {
			*damaged = append(*damaged, path)
		}
		return nil
	}
	return events
}

// LoadAll is the runs in every ledger root reads, folded together.
//
// The ledger root writes to must be sound (corrupt otherwise, with file and
// line), and writers read it strictly, so a torn last line stops them. A
// reader that holds no lock passes tolerateTornTail, because it may poll while
// an event is being appended. In a git repo the checkout-local ledgers join it:
// events a sandboxed role wrote there, and those an older slicer wrote in every
// worktree.
func LoadAll(root string, now time.Time, siblings, tolerateTornTail bool) ([]*Run, error) {
	shared := LedgerPath(root)
	events, err := ReadEvents(shared, tolerateTornTail)
	if err != nil {
		return nil, err
	}
	sources := []Source{{Path: shared, Events: events}}
	for _, path := range localLedgerPaths(root, siblings) {
		sources = append(sources, Source{Path: path, Events: readLocal(path, nil)})
	}
	return Fold(sources, orNow(now), 1)
}

// LocalRunEvents is one run's events from the checkout-local ledgers, this
// checkout's file first, with its begin ahead of the rest; the local files
// that could not be read; and how many of the run's events were left out as not
// valid (ValidEvent), which the strict shared ledger must not be given.
func LocalRunEvents(root, runID string) ([]Event, []string, int) {
	var damaged []string
	var found []Event
	for _, path := range localLedgerPaths(root, true) {
		for _, l := range readLocal(path, &damaged) {
			if str(l.Event, "run") == runID {
				found = append(found, l.Event)
			}
		}
	}
	var events []Event
	for _, e := range found {
		if ValidEvent(e) {
			events = append(events, e)
		}
	}
	sort.SliceStable(events, func(i, j int) bool { return kind(events[i]) == "begin" && kind(events[j]) != "begin" })
	return events, damaged, len(found) - len(events)
}

// ListRuns is every run on this machine's checkouts of the project, oldest
// first. The TUI board and `relay-run list` both call it. It reads the ledger
// root writes to, which must be readable (corrupt otherwise). In a git repo
// that is the shared one, so the runs of every worktree, removed ones
// included, are already in it. The checkout-local .slicer/relay-runs.jsonl of
// this checkout and, with siblings, of each sibling worktree is folded in as
// well, for the steps a sandboxed role could only write there and for runs an
// older slicer recorded there. A local file that is not readable is skipped,
// so another worktree's damaged file cannot blank the board. A run in more than
// one file is one run. active keeps only runs that are neither ended nor stale.
func ListRuns(root string, now time.Time, siblings, active bool) ([]*Run, error) {
	runs, err := LoadAll(root, now, siblings, true)
	if err != nil {
		return nil, err
	}
	if active {
		runs = slices.DeleteFunc(runs, func(r *Run) bool { return r.State != "active" })
	}
	sort.SliceStable(runs, func(i, j int) bool {
		if runs[i].BegunAt != runs[j].BegunAt {
			return runs[i].BegunAt < runs[j].BegunAt
		}
		return runs[i].ID < runs[j].ID
	})
	return runs, nil
}
