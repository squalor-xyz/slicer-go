package ops

import (
	"crypto/rand"
	"fmt"
	"slices"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/config"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/queries"
	"github.com/squalor-xyz/slicer-go/internal/store"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
)

// The lifecycle mutations of Python ops.py: start, release, handoff, reject,
// park, unpark and done, and the git checks and commands of land. Each takes
// the ids a command names, looks every one up before anything changes (a
// repeated id counts once), and saves the index once with one history line
// per item that changed. An item a command leaves as it was is returned but
// not recorded.

// change is one history line a lifecycle mutation records.
type change struct{ item, action, from, to, note string }

// lifecycleItems looks up every id, in order, each once.
func lifecycleItems(st *store.State, ids []string) ([]*model.Item, error) {
	var items []*model.Item
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		it, err := requireItem(st.Index, id)
		if err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	return items, nil
}

// refuse is code with the problems joined and "Nothing was changed.".
func refuse(code string, problems []string) error {
	return stateErr(code, "%s. Nothing was changed.", strings.Join(problems, "; "))
}

// commit saves the index and records changes, by actor when it is not "".
// With no changes it saves nothing.
func commit(st *store.State, changes []change, by string) error {
	if len(changes) == 0 {
		return nil
	}
	if err := st.SaveIndex(); err != nil {
		return err
	}
	for _, c := range changes {
		if err := Record(st, c.item, c.action, c.from, c.to, c.note, by); err != nil {
			return err
		}
	}
	return nil
}

// moveTo sets an item's status and moves its slice file to that status's
// folder.
func moveTo(st *store.State, it *model.Item, status string) error {
	it.Status = status
	return relocateSlice(st, it.ID)
}

func claim(it *model.Item, owner, at string) { it.ClaimOwner, it.ClaimAt = owner, at }

func unclaim(it *model.Item) { it.ClaimOwner, it.ClaimAt = "", "" }

// statusRepr is how a refusal names an item's status: the repr of its label.
func statusRepr(st *store.State, it *model.Item) string {
	return pytext.Repr(st.Config.StatusLabel(it.Status))
}

// noStatusRole refuses, with code state, a command whose status role the
// project does not declare, as Python's "declares no ... status" refusals.
func noStatusRole(value, name, key string) error {
	if value != "" {
		return nil
	}
	return stateErr("state", "this project declares no %s status; set %s in config", name, key)
}

// freshStart reports whether a start from status from to started counts a
// new attempt, as Python's _fresh_implementation_start: never from started,
// review or reviewing, nor when work comes back from parked, done or
// retired.
func freshStart(cfg *config.Config, from string) bool {
	for _, s := range []string{cfg.StartedStatus, cfg.ReviewStatus, cfg.ReviewingStatus, cfg.ParkedStatus,
		cfg.DoneStatus, cfg.RetiredStatus} {
		if s != "" && from == s {
			return false
		}
	}
	return true
}

// Start is `slicer start`: it claims each unclaimed item for the actor and
// keeps an existing claim. A review item moves to reviewing; a started or
// reviewing item keeps its status; any other item moves to started, counting
// a new attempt when freshStart says so. A status change is recorded as
// "status", a claim alone as "claim"; note goes on each history line. A
// project with no started status is refused with code state.
func Start(st *store.State, ids []string, owner, note string) ([]*model.Item, error) {
	cfg := st.Config
	if err := noStatusRole(cfg.StartedStatus, "started", "started_status"); err != nil {
		return nil, err
	}
	items, err := lifecycleItems(st, ids)
	if err != nil {
		return nil, err
	}
	actor, err := Actor(st, owner)
	if err != nil {
		return nil, err
	}
	at := Timestamp()
	var changes []change
	for _, it := range items {
		from := it.Status
		switch {
		case cfg.ReviewStatus != "" && cfg.ReviewingStatus != "" && from == cfg.ReviewStatus:
			if err := moveTo(st, it, cfg.ReviewingStatus); err != nil {
				return nil, err
			}
		case cfg.InWork()[from]:
		default:
			if freshStart(cfg, from) {
				it.Attempts++
			}
			if err := moveTo(st, it, cfg.StartedStatus); err != nil {
				return nil, err
			}
		}
		claimed := it.ClaimOwner == ""
		if claimed {
			claim(it, actor, at)
		}
		switch {
		case it.Status != from:
			changes = append(changes, change{it.ID, "status", from, it.Status, note})
		case claimed:
			changes = append(changes, change{it.ID, "claim", "", actor, note})
		}
	}
	return items, commit(st, changes, actor)
}

// ClaimInQueue claims an item of the custom queue for the actor in place, or
// moves it to the status to as well when to is not nil, as Python
// claim_in_queue. A claim alone keeps the status and the attempt count; a move
// counts a new attempt when it starts one. An item the actor already holds,
// with nothing to move, is returned and nothing is written. An item outside the
// queue, or claimed by someone else, is refused with code state.
func ClaimInQueue(st *store.State, id, queue string, to *string, owner string) (*model.Item, error) {
	cfg := st.Config
	if err := queries.CustomQueue(cfg, queue); err != nil {
		return nil, err
	}
	if err := queries.CheckStartTo(cfg, to); err != nil {
		return nil, err
	}
	it, err := requireItem(st.Index, id)
	if err != nil {
		return nil, err
	}
	actor, err := Actor(st, owner)
	if err != nil {
		return nil, err
	}
	if it.Status != queue {
		return nil, stateErr("state", "%s is %s, not in %s", it.ID, statusRepr(st, it), pytext.Repr(queue))
	}
	if it.ClaimOwner != "" && it.ClaimOwner != actor {
		return nil, stateErr("state", "%s is claimed by %s", it.ID, it.ClaimOwner)
	}
	var changes []change
	claimed := it.ClaimOwner == ""
	if claimed {
		claim(it, actor, Timestamp())
	}
	switch {
	case to != nil && *to != queue:
		if *to == cfg.StartedStatus && freshStart(cfg, queue) {
			it.Attempts++
		}
		if err := moveTo(st, it, *to); err != nil {
			return nil, err
		}
		changes = append(changes, change{it.ID, "status", queue, *to, ""})
	case claimed:
		changes = append(changes, change{it.ID, "claim", "", actor, ""})
	}
	return it, commit(st, changes, actor)
}

// Release is `slicer release`: it clears each item's claim without changing
// its status, recording whose it was.
func Release(st *store.State, ids []string, owner string) ([]*model.Item, error) {
	items, err := lifecycleItems(st, ids)
	if err != nil {
		return nil, err
	}
	actor, err := Actor(st, owner)
	if err != nil {
		return nil, err
	}
	var changes []change
	for _, it := range items {
		if it.ClaimOwner == "" {
			continue
		}
		changes = append(changes, change{it.ID, "release", it.ClaimOwner, "", ""})
		unclaim(it)
	}
	return items, commit(st, changes, actor)
}

// openSlivers refuses, with code slivers_open, a parent among parents whose
// slivers are not all in a settled status, unless the call (items) names them
// too. verb and fix word the refusal ("marked done", "finish them first with
// `slicer done`").
func openSlivers(st *store.State, items, parents []*model.Item, settled map[string]bool, verb, fix string) error {
	named := map[string]bool{}
	for _, it := range items {
		named[it.ID] = true
	}
	var problems []string
	for _, it := range parents {
		var open, ids []string
		for _, s := range queries.SliversOf(st.Index, it.ID) {
			if settled[s.Status] || named[s.ID] {
				continue
			}
			open = append(open, fmt.Sprintf("%s (%s)", s.ID, s.Status))
			ids = append(ids, s.ID)
		}
		if len(open) > 0 {
			problems = append(problems, fmt.Sprintf("%s cannot be %s while its slivers are unfinished: %s; %s %s`, "+
				"or name them in this call", it.ID, verb, strings.Join(open, ", "), fix, strings.Join(ids, " ")))
		}
	}
	if len(problems) > 0 {
		return refuse("slivers_open", problems)
	}
	return nil
}

// hasReport reports whether it has a note of kind for its current attempt
// whose text is not blank and that was not retracted.
func hasReport(it *model.Item, kind string) bool {
	for _, n := range it.NoteRecords {
		if n.Kind == kind && n.Attempt != nil && *n.Attempt == it.Attempts && !n.Retracted() && pytext.Strip(n.Text) != "" {
			return true
		}
	}
	return false
}

// Handoff is `slicer handoff`: it moves started work with a slice to review
// and clears its claim. Review work is accepted too: a claimed review item
// has its claim cleared and is recorded, an unclaimed one is left as it is.
// Work that is not started or in review, is already being reviewed, has no
// slice, or (started only) lacks the handoff_requires_note_kind note for its
// current attempt is refused with code state, all together; a parent that
// would change while its slivers are not handed off is refused with code
// slivers_open. A project with no review status is refused with code state.
func Handoff(st *store.State, ids []string, owner, note string) ([]*model.Item, error) {
	cfg := st.Config
	if err := noStatusRole(cfg.ReviewStatus, "review", "review_status"); err != nil {
		return nil, err
	}
	items, err := lifecycleItems(st, ids)
	if err != nil {
		return nil, err
	}
	actor, err := Actor(st, owner)
	if err != nil {
		return nil, err
	}
	kind := cfg.HandoffRequiresNoteKind
	var problems []string
	for _, it := range items {
		switch {
		case cfg.ReviewingStatus != "" && it.Status == cfg.ReviewingStatus:
			problems = append(problems, fmt.Sprintf("%s is already being reviewed; finish it with `slicer done %s`, "+
				"or send it back with `slicer set %s --status %s`", it.ID, it.ID, it.ID, cfg.StartedStatus))
			continue
		case it.Status != cfg.StartedStatus && it.Status != cfg.ReviewStatus:
			problems = append(problems, fmt.Sprintf("%s is %s, not started; only started work can be handed off "+
				"(run `slicer start %s` first)", it.ID, statusRepr(st, it), it.ID))
			continue
		}
		if !it.HasSlice {
			problems = append(problems, fmt.Sprintf("%s has no slice to review; run `slicer promote %s` first", it.ID, it.ID))
		}
		if it.Status == cfg.StartedStatus && kind != "" && !hasReport(it, kind) {
			problems = append(problems, fmt.Sprintf("%s needs a nonempty %s note for current attempt %d; run "+
				"`slicer note %s --kind %s --text \"Describe the verified outcome\" --render`",
				it.ID, pytext.Repr(kind), it.Attempts, it.ID, pytext.ShlexQuote(kind)))
		}
	}
	if len(problems) > 0 {
		return nil, refuse("state", problems)
	}
	// An unclaimed review item does not change, so it is not checked or recorded.
	var moving []*model.Item
	for _, it := range items {
		if it.Status == cfg.StartedStatus || it.ClaimOwner != "" {
			moving = append(moving, it)
		}
	}
	if err := openSlivers(st, items, moving, cfg.HandedOffStatuses(), "handed off", "hand them off first with `slicer handoff"); err != nil {
		return nil, err
	}
	var changes []change
	for _, it := range moving {
		from := it.Status
		var parts []string
		if note != "" {
			parts = append(parts, note)
		}
		if it.ClaimOwner != "" {
			parts = append(parts, "claim "+it.ClaimOwner+" cleared")
		}
		unclaim(it)
		if err := moveTo(st, it, cfg.ReviewStatus); err != nil {
			return nil, err
		}
		changes = append(changes, change{it.ID, "handoff", from, it.Status, strings.Join(parts, "; ")})
	}
	return items, commit(st, changes, actor)
}

// RejectTargets returns the statuses a review may be sent back to, sorted:
// every configured status but started, review, reviewing, done and retired.
func RejectTargets(st *store.State) []string {
	cfg := st.Config
	barred := []string{cfg.StartedStatus, cfg.ReviewStatus, cfg.ReviewingStatus, cfg.DoneStatus, cfg.RetiredStatus}
	var out []string
	for _, s := range cfg.Statuses {
		if !slices.Contains(barred, s.Key) && !slices.Contains(out, s.Key) {
			out = append(out, s.Key)
		}
	}
	slices.Sort(out)
	return out
}

// uuid4 is a random RFC 4122 version 4 UUID, as Python's uuid.uuid4().
func uuid4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// Reject is `slicer reject`: it sends review or reviewing work back to to
// (the open status when ""), clears the claim and adds the stripped verdict
// as a note for the current attempt, dated by its UTC created_at. A blank verdict or a target outside RejectTargets
// is code usage; work not in review is refused with code state.
func Reject(st *store.State, ids []string, note, to, owner string) ([]*model.Item, error) {
	note = pytext.Strip(note)
	if note == "" {
		return nil, stateErr("usage", "a reject needs a verdict; pass --note")
	}
	cfg := st.Config
	if to == "" {
		to = cfg.OpenStatus
	}
	if targets := RejectTargets(st); !slices.Contains(targets, to) {
		return nil, stateErr("usage", "cannot reject to %s; choose one of %s", pytext.Repr(to), pytext.ReprList(targets))
	}
	items, err := lifecycleItems(st, ids)
	if err != nil {
		return nil, err
	}
	actor, err := Actor(st, owner)
	if err != nil {
		return nil, err
	}
	var problems []string
	for _, it := range items {
		if it.Status != cfg.ReviewStatus && (cfg.ReviewingStatus == "" || it.Status != cfg.ReviewingStatus) {
			problems = append(problems, fmt.Sprintf("%s is %s, not in review; only review work can be rejected",
				it.ID, statusRepr(st, it)))
		}
	}
	if len(problems) > 0 {
		return nil, refuse("state", problems)
	}
	at := Timestamp()
	var changes []change
	for _, it := range items {
		id, err := uuid4()
		if err != nil {
			return nil, err
		}
		attempt := it.Attempts
		it.NoteRecords = append(it.NoteRecords, model.NoteRecord{ID: id, Text: "**" + at[:10] + "** — " + note,
			CreatedAt: at, Attempt: &attempt, By: actor})
		from := it.Status
		unclaim(it)
		if err := moveTo(st, it, to); err != nil {
			return nil, err
		}
		changes = append(changes, change{it.ID, "reject", from, to, note})
	}
	return items, commit(st, changes, actor)
}

// setAside moves each item to status, keeping its claim, and records the
// change without an actor; an item already there is left alone.
func setAside(st *store.State, ids []string, status, note string) ([]*model.Item, error) {
	items, err := lifecycleItems(st, ids)
	if err != nil {
		return nil, err
	}
	var changes []change
	for _, it := range items {
		from := it.Status
		if from == status {
			continue
		}
		if err := moveTo(st, it, status); err != nil {
			return nil, err
		}
		changes = append(changes, change{it.ID, "status", from, status, note})
	}
	return items, commit(st, changes, "")
}

// Park is `slicer park`: it sets each item aside in the parked status. A
// project with no parked status is refused with code state.
func Park(st *store.State, ids []string, note string) ([]*model.Item, error) {
	if err := noStatusRole(st.Config.ParkedStatus, "parked", "parked_status"); err != nil {
		return nil, err
	}
	return setAside(st, ids, st.Config.ParkedStatus, note)
}

// Unpark is `slicer unpark`: it returns each item to the open status.
func Unpark(st *store.State, ids []string, note string) ([]*model.Item, error) {
	return setAside(st, ids, st.Config.OpenStatus, note)
}

// Done is `slicer done`: it marks each item done, clears its claim and moves
// its slice file to the done folder. A parent whose slivers are not all done
// or retired is refused with code slivers_open unless the call names them.
// An item already done is not checked or recorded; a claim it still has is
// cleared and saved. The actor is resolved before the ids are looked up, as
// Python's cmd_done does.
func Done(st *store.State, ids []string, owner, note string) ([]*model.Item, error) {
	actor, err := Actor(st, owner)
	if err != nil {
		return nil, err
	}
	items, err := lifecycleItems(st, ids)
	if err != nil {
		return nil, err
	}
	cfg := st.Config
	var moving []*model.Item
	for _, it := range items {
		if it.Status != cfg.DoneStatus {
			moving = append(moving, it)
		}
	}
	if err := openSlivers(st, items, moving, cfg.FinishedStatuses(), "marked done", "finish them first with `slicer done"); err != nil {
		return nil, err
	}
	cleared := false
	for _, it := range items {
		if it.Status == cfg.DoneStatus && it.ClaimOwner != "" {
			unclaim(it)
			cleared = true
		}
	}
	var changes []change
	for _, it := range moving {
		from := it.Status
		unclaim(it)
		if err := moveTo(st, it, cfg.DoneStatus); err != nil {
			return nil, err
		}
		changes = append(changes, change{it.ID, "status", from, it.Status, note})
	}
	if cleared && len(changes) == 0 {
		return items, st.SaveIndex()
	}
	return items, commit(st, changes, actor)
}

// Landing is what land found about a merged branch: its tip, the sibling
// checkout that has it (or ""), and the git commands left to run.
type Landing struct {
	Branch, Tip, Worktree string
	Commands              []string
}

// CheckLanding is the git side of `slicer land`, before anything changes:
// the project must be in a git repository (code invalid_branch), branch must
// be a local branch other than the checked-out one (invalid_branch), and its
// tip must be merged into HEAD (not_merged). It returns the commands that
// commit the roadmap, remove the branch's worktree and delete the branch; land
// prints them and runs none.
func CheckLanding(st *store.State, id, branch string) (*Landing, error) {
	root := st.Root
	if !vcs.IsRepo(root) {
		return nil, stateErr("invalid_branch", "%s is not a git repository; run land in the repository that merged the slice", root)
	}
	tip, ok := vcs.LocalBranchTip(root, branch)
	if !ok || vcs.IsCurrentBranch(root, branch) {
		return nil, stateErr("invalid_branch", "%s must name a local branch other than the checked-out branch; "+
			"pass the slice's short branch name with --branch", pytext.Repr(branch))
	}
	head, ok := vcs.Resolve(root, "HEAD")
	merged := false
	if ok {
		var err error
		if merged, err = vcs.IsAncestor(root, tip, head); err != nil {
			return nil, err
		}
	}
	if !merged {
		return nil, stateErr("not_merged", "%s is not merged into HEAD; merge it first, then run land again", branch)
	}
	git := "git -C " + pytext.ShlexQuote(root)
	l := &Landing{Branch: branch, Tip: tip, Worktree: vcs.WorktreeOnBranch(root, branch)}
	l.Commands = append(l.Commands, fmt.Sprintf("%s add -A %s && %s commit -m \"%s done\"", git, store.DirName, git, id))
	if l.Worktree != "" {
		l.Commands = append(l.Commands, git+" worktree remove "+pytext.ShlexQuote(l.Worktree))
	}
	l.Commands = append(l.Commands, git+" branch -d "+pytext.ShlexQuote(branch))
	return l, nil
}
