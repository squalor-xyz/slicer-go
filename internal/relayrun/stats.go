package relayrun

import (
	"slices"
	"sort"
	"time"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
)

// The roles a lane is counted in: the roles that implement, review and gate a
// slice.
var roundRoles = []string{"implementer", "reviewer", "gate"}

// modelCounts are the counts one run gives a `by_model` row, in the order
// measure keeps them.
const (
	cSteps = iota
	cDone
	cFail
	cGatePass
	cGateFail
	cFirstPass
	cFixRounds
	cCounts
)

type modelKey struct{ role, vendor, model string }

// measurement is one ended run's numbers, by the rules in
// docs/commands.md#relay-run-stats-measurement-rules.
type measurement struct {
	implementerRounds, fixRounds       int
	gateRounds, gateFails, withVerdict int
	wallSeconds                        int
	roleSeconds                        map[string][]int
	hasWait                            bool
	waitSeconds                        int
	waitBy                             map[string]int
	models                             map[modelKey]*[cCounts]int
}

func epoch(text string) int { return int(mustStamp(text).Unix()) }

// median is the lower median, so it is a number the ledger observed; nil for no
// values.
func median(values []int) *int {
	if len(values) == 0 {
		return nil
	}
	s := slices.Clone(values)
	sort.Ints(s)
	m := s[(len(s)-1)/2]
	return &m
}

func maxOf(values []int) *int {
	if len(values) == 0 {
		return nil
	}
	m := slices.Max(values)
	return &m
}

func sum(values []int) int {
	total := 0
	for _, v := range values {
		total += v
	}
	return total
}

// unionSeconds is the seconds covered by the spans together: overlaps count
// once.
func unionSeconds(spans [][2]int) int {
	s := slices.Clone(spans)
	slices.SortFunc(s, func(a, b [2]int) int {
		if a[0] != b[0] {
			return a[0] - b[0]
		}
		return a[1] - b[1]
	})
	total, reach, started := 0, 0, false
	for _, sp := range s {
		begin, stop := sp[0], sp[1]
		switch {
		case !started || begin > reach:
			total += stop - begin
			reach, started = stop, true
		case stop > reach:
			total += stop - reach
			reach = stop
		}
	}
	return total
}

// orderedRoles are the roles the ledger names, in LedgerRoleNames order, then
// any other role sorted.
func orderedRoles(present map[string]bool) []string {
	var known, other []string
	for _, name := range LedgerRoleNames {
		if present[name] {
			known = append(known, name)
		}
	}
	for name := range present {
		if !slices.Contains(LedgerRoleNames, name) {
			other = append(other, name)
		}
	}
	sort.Strings(other)
	return append(known, other...)
}

type span struct {
	phase, waitingOn string
	from, to         int
}

// spans are, for each event of the step, an interval that runs to the next
// event of the step, and the last one to the end of the run.
func spans(run *Run, step *Step) []span {
	var out []span
	for i, h := range step.History {
		begin := epoch(h.At)
		stop := begin
		switch {
		case i+1 < len(step.History):
			stop = epoch(step.History[i+1].At)
		case run.EndedAt != "":
			stop = epoch(run.EndedAt)
		}
		out = append(out, span{h.Phase, h.WaitingOn, begin, max(begin, stop)})
	}
	return out
}

// measure computes one ended run's numbers. Round order is the order of the
// run's steps, which is creation order, because rounds often share a second.
func measure(run *Run) *measurement {
	var lane, rounds []*Step
	for _, s := range run.Steps {
		if run.InLane(s) {
			lane = append(lane, s)
			if slices.Contains(roundRoles, s.Role) {
				rounds = append(rounds, s)
			}
		}
	}
	m := &measurement{roleSeconds: map[string][]int{}, waitBy: map[string]int{}, models: map[modelKey]*[cCounts]int{}}
	fix := map[string]bool{}
	// The step that finished each implementer round, in round order: a rerun
	// replaces the step it reran, so a round a rerun moved to another model is
	// that model's.
	var finishedBy []*Step
	var previous *Step
	for index, s := range rounds {
		if s.Role != "implementer" {
			continue
		}
		if previous != nil && previous.Phase == "fail" && previous.Reason != "" {
			fix[s.ID] = fix[previous.ID] // a rerun after a vendor limit is the same round
			finishedBy[len(finishedBy)-1] = s
		} else {
			m.implementerRounds++
			other := func(x *Step) bool { return x.Role != "implementer" }
			before := slices.ContainsFunc(rounds[:index], other)
			after := slices.ContainsFunc(rounds[index+1:], other)
			fix[s.ID] = before && after
			if fix[s.ID] {
				m.fixRounds++
			}
			finishedBy = append(finishedBy, s)
		}
		previous = s
	}
	// Each gate step counted as a PASS (false) or a FAIL (true); a rerun is in neither.
	gateFailed := map[string]bool{}
	for index, s := range rounds {
		if s.Role != "gate" {
			continue
		}
		m.gateRounds++
		sentBack := index+1 < len(rounds) && rounds[index+1].Role == "implementer" && fix[rounds[index+1].ID]
		switch {
		case s.Verdict != "":
			m.withVerdict++
			gateFailed[s.ID] = s.Verdict == "fail"
		case s.Phase == "fail":
			if s.Reason == "" { // a vendor or error reason is a rerun, not a FAIL
				gateFailed[s.ID] = true
			}
		default:
			gateFailed[s.ID] = sentBack
		}
		if gateFailed[s.ID] {
			m.gateFails++
		}
	}
	for _, s := range lane {
		key := modelKey{s.Role, s.Vendor, s.Model}
		row := m.models[key]
		if row == nil {
			row = &[cCounts]int{}
			m.models[key] = row
		}
		row[cSteps]++
		if s.Phase == "done" {
			row[cDone]++
		}
		if s.Phase == "fail" {
			row[cFail]++
		}
		if failed, ok := gateFailed[s.ID]; ok {
			if failed {
				row[cGateFail]++
			} else {
				row[cGatePass]++
			}
		}
	}
	for number, s := range finishedBy {
		row := m.models[modelKey{s.Role, s.Vendor, s.Model}]
		if number == 0 && run.Outcome == "pass" && m.fixRounds == 0 {
			row[cFirstPass]++
		}
		if fix[s.ID] {
			row[cFixRounds]++
		}
	}
	for _, s := range lane {
		seconds := 0
		for _, sp := range spans(run, s) {
			if sp.phase == "start" {
				seconds += sp.to - sp.from
			}
		}
		m.roleSeconds[s.Role] = append(m.roleSeconds[s.Role], seconds)
	}
	waits := map[string][][2]int{}
	var everything [][2]int
	for _, s := range run.Steps {
		for _, sp := range spans(run, s) {
			if sp.phase == "wait" {
				waits[sp.waitingOn] = append(waits[sp.waitingOn], [2]int{sp.from, sp.to})
				everything = append(everything, [2]int{sp.from, sp.to})
			}
		}
	}
	m.hasWait = len(everything) > 0
	m.waitSeconds = unionSeconds(everything)
	for kind, list := range waits {
		m.waitBy[kind] = unionSeconds(list)
	}
	m.wallSeconds = max(0, epoch(run.EndedAt)-epoch(run.BegunAt))
	return m
}

// RoleStat is the steps one role ran across the measured runs.
type RoleStat struct {
	Role                string
	Steps, TotalSeconds int
	MedianSeconds       *int
}

// WaitKind is the seconds the measured runs spent waiting on one kind of wait.
type WaitKind struct {
	Kind    string
	Seconds int
}

// PerRunStat is one ended run's numbers.
type PerRunStat struct {
	ID                                        string
	Items                                     []string
	Worktree, Outcome, BegunAt, EndedAt       string
	WallSeconds, ImplementerRounds, FixRounds int
	GateRounds, GateFails, WaitSeconds        int
	RoleSeconds                               []RoleSeconds
}

// RoleSeconds is a role and the seconds its steps ran in one run.
type RoleSeconds struct {
	Role    string
	Seconds int
}

// ModelStat is the counts of one role, vendor and model across the measured
// runs.
type ModelStat struct {
	Role, Vendor, Model                         string
	Steps, Done, Fail, GatePass, GateFail, Runs int
	FirstPass, FixRounds                        int
}

// Stats is what `relay-run stats` prints.
type Stats struct {
	// Since is the stamp runs are counted from, "" for all of them.
	Since                                    string
	Total, Pass, Fail, Stopped, Unended      int
	Measured                                 int
	WallMedian, WallMax                      *int
	FixTotal, FixRunsWithAny, FixRunsWithTwo int
	GateRounds, GateFails                    int
	GateWithVerdict, GateByProxy             int
	Roles                                    []RoleStat
	WaitRuns, WaitTotal                      int
	WaitMedian, WaitMax                      *int
	WaitBy                                   []WaitKind
	PerRun                                   []PerRunStat
	ByModel                                  []ModelStat
}

// ComputeStats measures the ended runs that began at or after since (all of them
// when nil). Pure: no clock, so a ledger always gives the same bytes.
//
// A run is measured when it has ended and has an implementer step in its lane
// (Run.InLane). Every rule is derived from ledger events alone and stated in
// docs/commands.md#relay-run-stats-measurement-rules: no round kind is
// recorded, so a fix round is an implementer round between a review or gate and
// a later one; a gate verdict is recorded only since s408, so older gates count
// as failed when a fix round follows them; waits are recorded only since s404.
func ComputeStats(runs []*Run, since *time.Time) *Stats {
	var kept, ended []*Run
	for _, r := range runs {
		if since == nil || !mustStamp(r.BegunAt).Before(*since) {
			kept = append(kept, r)
		}
	}
	for _, r := range kept {
		if r.Outcome != "" {
			ended = append(ended, r)
		}
	}
	type row struct {
		run *Run
		m   *measurement
	}
	var rows, measured []row
	for _, r := range ended {
		rows = append(rows, row{r, measure(r)})
	}
	for _, r := range rows {
		if slices.ContainsFunc(r.run.Steps, func(s *Step) bool { return s.Role == "implementer" && r.run.InLane(s) }) {
			measured = append(measured, r)
		}
	}
	s := &Stats{Total: len(kept), Unended: len(kept) - len(ended), Measured: len(measured)}
	if since != nil {
		s.Since = Stamp(*since)
	}
	for _, r := range ended {
		switch r.Outcome {
		case "pass":
			s.Pass++
		case "fail":
			s.Fail++
		case "stopped":
			s.Stopped++
		}
	}
	var walls, fixes []int
	byRole := map[string][]int{}
	var waited []*measurement
	kinds := map[string]bool{}
	models := map[modelKey]*[cCounts + 1]int{}
	for _, r := range measured {
		walls = append(walls, r.m.wallSeconds)
		fixes = append(fixes, r.m.fixRounds)
		for role, seconds := range r.m.roleSeconds {
			byRole[role] = append(byRole[role], seconds...)
		}
		if r.m.hasWait {
			waited = append(waited, r.m)
		}
		for kind := range r.m.waitBy {
			kinds[kind] = true
		}
		s.GateRounds += r.m.gateRounds
		s.GateFails += r.m.gateFails
		s.GateWithVerdict += r.m.withVerdict
		s.GateByProxy += r.m.gateRounds - r.m.withVerdict
		for key, counts := range r.m.models {
			total := models[key]
			if total == nil {
				total = &[cCounts + 1]int{}
				models[key] = total
			}
			for i, c := range counts {
				total[i] += c
			}
			total[cCounts]++
		}
	}
	s.WallMedian, s.WallMax = median(walls), maxOf(walls)
	for _, n := range fixes {
		s.FixTotal += n
		if n >= 1 {
			s.FixRunsWithAny++
		}
		if n >= 2 {
			s.FixRunsWithTwo++
		}
	}
	present := map[string]bool{}
	for role := range byRole {
		present[role] = true
	}
	for _, role := range orderedRoles(present) {
		s.Roles = append(s.Roles, RoleStat{Role: role, Steps: len(byRole[role]), TotalSeconds: sum(byRole[role]), MedianSeconds: median(byRole[role])})
	}
	var waits []int
	for _, m := range waited {
		waits = append(waits, m.waitSeconds)
	}
	s.WaitRuns, s.WaitTotal, s.WaitMedian, s.WaitMax = len(waited), sum(waits), median(waits), maxOf(waits)
	order := slices.Clone(WaitingOn)
	sort.Strings(order)
	var extra []string
	for kind := range kinds {
		if !slices.Contains(WaitingOn, kind) {
			extra = append(extra, kind)
		}
	}
	sort.Strings(extra)
	for _, kind := range append(order, extra...) {
		total := 0
		for _, r := range measured {
			total += r.m.waitBy[kind]
		}
		s.WaitBy = append(s.WaitBy, WaitKind{Kind: kind, Seconds: total})
	}
	for _, r := range rows {
		present := map[string]bool{}
		for role := range r.m.roleSeconds {
			present[role] = true
		}
		var perRole []RoleSeconds
		for _, role := range orderedRoles(present) {
			perRole = append(perRole, RoleSeconds{Role: role, Seconds: sum(r.m.roleSeconds[role])})
		}
		s.PerRun = append(s.PerRun, PerRunStat{
			ID: r.run.ID, Items: slices.Clone(r.run.Items), Worktree: r.run.Worktree, Outcome: r.run.Outcome,
			BegunAt: r.run.BegunAt, EndedAt: r.run.EndedAt, WallSeconds: r.m.wallSeconds,
			ImplementerRounds: r.m.implementerRounds, FixRounds: r.m.fixRounds, GateRounds: r.m.gateRounds,
			GateFails: r.m.gateFails, WaitSeconds: r.m.waitSeconds, RoleSeconds: perRole,
		})
	}
	modelRoles := map[string]bool{}
	var keys []modelKey
	for key := range models {
		modelRoles[key.role] = true
		keys = append(keys, key)
	}
	roleOrder := map[string]int{}
	for i, role := range orderedRoles(modelRoles) {
		roleOrder[role] = i
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if roleOrder[a.role] != roleOrder[b.role] {
			return roleOrder[a.role] < roleOrder[b.role]
		}
		if a.vendor != b.vendor {
			return a.vendor < b.vendor
		}
		return a.model < b.model
	})
	for _, key := range keys {
		c := models[key]
		s.ByModel = append(s.ByModel, ModelStat{Role: key.role, Vendor: key.vendor, Model: key.model,
			Steps: c[cSteps], Done: c[cDone], Fail: c[cFail], GatePass: c[cGatePass], GateFail: c[cGateFail],
			Runs: c[cCounts], FirstPass: c[cFirstPass], FixRounds: c[cFixRounds]})
	}
	return s
}

func optInt(p *int) jsonio.Value {
	if p == nil {
		return jsonio.Null{}
	}
	return jsonio.Int(*p)
}

func strArray(items []string) jsonio.Array {
	out := jsonio.Array{}
	for _, s := range items {
		out = append(out, jsonio.String(s))
	}
	return out
}

func member(key string, v jsonio.Value) jsonio.Member { return jsonio.Member{Key: key, Value: v} }

// ToDict is the stats as the JSON object `relay-run stats --json` prints.
func (s *Stats) ToDict() jsonio.Object {
	var since jsonio.Value = jsonio.Null{}
	if s.Since != "" {
		since = jsonio.String(s.Since)
	}
	roles := jsonio.Object{}
	for _, r := range s.Roles {
		roles = append(roles, member(r.Role, jsonio.Object{
			member("steps", jsonio.Int(r.Steps)), member("total_seconds", jsonio.Int(r.TotalSeconds)),
			member("median_seconds", optInt(r.MedianSeconds)),
		}))
	}
	waitBy := jsonio.Object{}
	for _, w := range s.WaitBy {
		waitBy = append(waitBy, member(w.Kind, jsonio.Int(w.Seconds)))
	}
	perRun := jsonio.Array{}
	for _, r := range s.PerRun {
		roleSeconds := jsonio.Object{}
		for _, rs := range r.RoleSeconds {
			roleSeconds = append(roleSeconds, member(rs.Role, jsonio.Int(rs.Seconds)))
		}
		perRun = append(perRun, jsonio.Object{
			member("id", jsonio.String(r.ID)), member("items", strArray(r.Items)), member("worktree", jsonio.String(r.Worktree)),
			member("outcome", jsonio.String(r.Outcome)), member("begun_at", jsonio.String(r.BegunAt)),
			member("ended_at", jsonio.String(r.EndedAt)), member("wall_seconds", jsonio.Int(r.WallSeconds)),
			member("implementer_rounds", jsonio.Int(r.ImplementerRounds)), member("fix_rounds", jsonio.Int(r.FixRounds)),
			member("gate_rounds", jsonio.Int(r.GateRounds)), member("gate_fails", jsonio.Int(r.GateFails)),
			member("wait_seconds", jsonio.Int(r.WaitSeconds)), member("role_seconds", roleSeconds),
		})
	}
	byModel := jsonio.Array{}
	for _, m := range s.ByModel {
		byModel = append(byModel, jsonio.Object{
			member("role", jsonio.String(m.Role)), member("vendor", jsonio.String(m.Vendor)), member("model", jsonio.String(m.Model)),
			member("steps", jsonio.Int(m.Steps)), member("done", jsonio.Int(m.Done)), member("fail", jsonio.Int(m.Fail)),
			member("gate_pass", jsonio.Int(m.GatePass)), member("gate_fail", jsonio.Int(m.GateFail)),
			member("runs", jsonio.Int(m.Runs)), member("first_pass", jsonio.Int(m.FirstPass)),
			member("fix_rounds", jsonio.Int(m.FixRounds)),
		})
	}
	return jsonio.Object{
		member("since", since),
		member("runs", jsonio.Object{
			member("total", jsonio.Int(s.Total)), member("pass", jsonio.Int(s.Pass)), member("fail", jsonio.Int(s.Fail)),
			member("stopped", jsonio.Int(s.Stopped)), member("unended", jsonio.Int(s.Unended)),
		}),
		member("measured", jsonio.Int(s.Measured)),
		member("wall_seconds", jsonio.Object{member("median", optInt(s.WallMedian)), member("max", optInt(s.WallMax))}),
		member("fix_rounds", jsonio.Object{
			member("total", jsonio.Int(s.FixTotal)), member("runs_with_any", jsonio.Int(s.FixRunsWithAny)),
			member("runs_with_two_or_more", jsonio.Int(s.FixRunsWithTwo)),
		}),
		member("gates", jsonio.Object{
			member("rounds", jsonio.Int(s.GateRounds)), member("fails", jsonio.Int(s.GateFails)),
			member("with_verdict", jsonio.Int(s.GateWithVerdict)), member("by_proxy", jsonio.Int(s.GateByProxy)),
		}),
		member("roles", roles),
		member("owner_wait", jsonio.Object{
			member("runs_with_wait", jsonio.Int(s.WaitRuns)), member("total_seconds", jsonio.Int(s.WaitTotal)),
			member("median_seconds", optInt(s.WaitMedian)), member("max_seconds", optInt(s.WaitMax)),
			member("by_waiting_on", waitBy),
		}),
		member("per_run", perRun),
		member("by_model", byModel),
	}
}

// Run's to_dict members live with the run, below.

// ToDict is the run as the JSON object the commands print.
func (r *Run) ToDict() jsonio.Object {
	steps := jsonio.Array{}
	for _, s := range r.Steps {
		steps = append(steps, s.ToDict())
	}
	return jsonio.Object{
		member("id", jsonio.String(r.ID)), member("items", strArray(r.Items)), member("worktree", jsonio.String(r.Worktree)),
		member("begun_at", jsonio.String(r.BegunAt)), member("updated_at", jsonio.String(r.UpdatedAt)),
		member("state", jsonio.String(r.State)), member("outcome", jsonio.String(r.Outcome)),
		member("counts", r.Counts().ToDict()), member("steps", steps),
	}
}

// Tally is a run's step counts.
type Tally struct {
	Steps, Running, Waiting, Subagents int
	// Roles counts the lane steps per role, in the order the roles first
	// appear.
	Roles []RoleCount
}

// RoleCount is how many lane steps a role has.
type RoleCount struct {
	Role  string
	Count int
}

// Counts is the run's step tallies: steps, running, waiting, subagents and the
// lane steps per role.
func (r *Run) Counts() Tally {
	t := Tally{Steps: len(r.Steps)}
	for _, s := range r.Steps {
		if r.InLane(s) { // a subagent is counted under `subagents`, not under its role
			i := slices.IndexFunc(t.Roles, func(c RoleCount) bool { return c.Role == s.Role })
			if i < 0 {
				t.Roles = append(t.Roles, RoleCount{Role: s.Role})
				i = len(t.Roles) - 1
			}
			t.Roles[i].Count++
		}
		if s.Parent != "" {
			t.Subagents++
		}
		if r.Outcome == "" { // an ended run runs nothing, whatever phase its last events left its steps in
			if s.Phase == "start" {
				t.Running++
			}
			if s.Waiting() {
				t.Waiting++
			}
		}
	}
	return t
}

// ToDict is the tally as the `counts` object of a run.
func (t Tally) ToDict() jsonio.Object {
	roles := jsonio.Object{}
	for _, c := range t.Roles {
		roles = append(roles, member(c.Role, jsonio.Int(c.Count)))
	}
	return jsonio.Object{
		member("steps", jsonio.Int(t.Steps)), member("running", jsonio.Int(t.Running)),
		member("waiting", jsonio.Int(t.Waiting)), member("subagents", jsonio.Int(t.Subagents)),
		member("roles", roles),
	}
}

func (q *Question) ToDict() jsonio.Object {
	options := jsonio.Array{}
	for _, o := range q.Options {
		options = append(options, jsonio.Object{member("label", jsonio.String(o.Label)), member("summary", jsonio.String(o.Summary))})
	}
	var answer jsonio.Value = jsonio.Null{}
	if q.Answered {
		answer = jsonio.Object{
			member("option", jsonio.String(q.Answer.Option)), member("text", jsonio.String(q.Answer.Text)),
			member("why", jsonio.String(q.Answer.Why)), member("by", jsonio.String(q.Answer.By)),
		}
	}
	return jsonio.Object{
		member("id", jsonio.String(q.ID)), member("title", jsonio.String(q.Title)), member("options", options),
		member("recommend", jsonio.String(q.Recommend)), member("blocker", jsonio.Bool(q.Blocker)),
		member("key", jsonio.String(q.Key)), member("reasoning", jsonio.String(q.Reasoning)),
		member("asked_at", jsonio.String(q.AskedAt)), member("answered_at", jsonio.String(q.AnsweredAt)),
		member("answer", answer),
	}
}

func (s *Step) ToDict() jsonio.Object {
	var question jsonio.Value = jsonio.Null{}
	if q := s.Question(); q != nil {
		question = q.ToDict()
	}
	questions := jsonio.Array{}
	for _, q := range s.Questions {
		questions = append(questions, q.ToDict())
	}
	return jsonio.Object{
		member("id", jsonio.String(s.ID)), member("role", jsonio.String(s.Role)), member("agent", jsonio.String(s.Agent)),
		member("vendor", jsonio.String(s.Vendor)), member("model", jsonio.String(s.Model)),
		member("reasoning", jsonio.String(s.Reasoning)), member("phase", jsonio.String(s.Phase)),
		member("waiting_on", jsonio.String(s.WaitingOn)), member("waiting_since", jsonio.String(s.WaitingSince)),
		member("task", jsonio.String(s.Task)), member("parent", jsonio.String(s.Parent)),
		member("begun_at", jsonio.String(s.BegunAt)), member("updated_at", jsonio.String(s.UpdatedAt)),
		member("question", question), member("questions", questions),
		member("reason", jsonio.String(s.Reason)), member("verdict", jsonio.String(s.Verdict)),
	}
}
