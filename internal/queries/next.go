package queries

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/config"
	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/graph"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/paths"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/store"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
)

// Blocked is an item that waits on unmet dependencies or open slivers.
type Blocked struct {
	ID        string
	WaitingOn []string
}

// Held is an item a configured hold flag keeps out of selection.
type Held struct {
	ID, Title string
	Flags     []string
}

// Unspecified is an item next skips for its spec: the required headings
// with no text, then the placeholder headings among Missing.
type Unspecified struct {
	ID                    string
	Missing, Placeholders []string
}

// Sibling is one sibling worktree's row for an item: {worktree, owner,
// status}, with the sibling's status key.
type Sibling struct{ Worktree, Owner, Status string }

// Skipped is an eligible item skipped because sibling worktrees have it in
// work.
type Skipped struct {
	ID       string
	Siblings []Sibling
}

// Capped is a fresh implementation pickup at the attempt limit.
type Capped struct {
	ID                    string
	Attempts, MaxAttempts int
}

// Claimed is a custom-queue item another owner holds.
type Claimed struct{ ID, Owner string }

// Skips are why candidates were left out, in the pool's item order.
type Skips struct {
	Blocked          []Blocked
	Held             []Held
	Unspecified      []Unspecified
	Elsewhere        []Skipped
	Capped           []Capped
	ClaimedElsewhere []Claimed
}

// NextResult is the item at the requested offset, or nil, with the skips.
type NextResult struct {
	Item *model.Item
	Skips
}

// BatchResult is up to K items from one filtered pool, plus the skips.
// UnknownFiles lists, under Disjoint, eligible items whose files section
// names no path.
type BatchResult struct {
	Items []*model.Item
	Skips
	UnknownFiles []string
}

// Options narrow and order the pool. A nil pointer is an absent option.
type Options struct {
	// Elsewhere maps item ids to the sibling worktrees that have them in
	// work. The caller supplies it, so the pool needs no git.
	Elsewhere map[string][]Sibling
	// Review draws from the review queue: reviewing before review.
	Review bool
	// Tree keeps items with this tree; Size keeps an exact size.
	Tree, Size *string
	// MaxAttempts skips fresh implementation pickups at this many attempts.
	MaxAttempts *int
	// Flags keep items with a flag matching any pattern; NoFlags drop items
	// with a flag matching any pattern. Patterns are case-sensitive shell
	// patterns.
	Flags, NoFlags []string
	// Queue draws from this custom status instead.
	Queue *string
	// Owner names the queue holder (default: the usual actor); StartTo is a
	// claim's target status, which decides whether the attempt cap applies
	// to the queue.
	Owner   string
	StartTo *string
	// PreferReady moves ready items ahead within their group.
	PreferReady bool
	// Disjoint, for a batch, skips items whose files overlap a chosen one.
	Disjoint bool
}

func usage(format string, a ...any) error {
	return &serr.SlicerError{Code: "usage", Message: fmt.Sprintf(format, a...)}
}

// HeldFlags returns the configured hold flags on it, in item order.
func HeldFlags(cfg *config.Config, it *model.Item) []string {
	out := []string{}
	for _, f := range it.Flags {
		if slices.Contains(cfg.HoldFlags, f) {
			out = append(out, f)
		}
	}
	return out
}

func lifecycleRoles(cfg *config.Config) map[string]bool {
	roles := map[string]bool{}
	for _, s := range []string{cfg.OpenStatus, cfg.StartedStatus, cfg.DoneStatus, cfg.RetiredStatus,
		cfg.ParkedStatus, cfg.ReviewStatus, cfg.ReviewingStatus} {
		if s != "" {
			roles[s] = true
		}
	}
	return roles
}

// CustomQueue checks that key is a status `next --status` may draw from: a
// configured status that is no lifecycle role.
func CustomQueue(cfg *config.Config, key string) error {
	roles := lifecycleRoles(cfg)
	allowed := []string{}
	for _, s := range cfg.Statuses {
		if !roles[s.Key] && !slices.Contains(allowed, s.Key) {
			allowed = append(allowed, s.Key)
		}
	}
	if slices.Contains(allowed, key) {
		return nil
	}
	choices := slices.Clone(allowed)
	if cfg.ReviewStatus != "" {
		choices = append(choices, cfg.ReviewStatus)
	}
	slices.Sort(choices)
	return usage("next --status %s: choose one of %s", pytext.Repr(key), pytext.ReprList(choices))
}

// CheckStartTo checks a claim's target status: any configured status except
// a finished, parked or review one. nil is no target.
func CheckStartTo(cfg *config.Config, target *string) error {
	if target == nil {
		return nil
	}
	to := *target
	barred := map[string]bool{}
	for _, s := range []string{cfg.DoneStatus, cfg.RetiredStatus, cfg.ParkedStatus, cfg.ReviewStatus, cfg.ReviewingStatus} {
		if s != "" {
			barred[s] = true
		}
	}
	allowed := []string{}
	known := false
	for _, s := range cfg.Statuses {
		known = known || s.Key == to
		if !barred[s.Key] && !slices.Contains(allowed, s.Key) {
			allowed = append(allowed, s.Key)
		}
	}
	if !known || barred[to] {
		slices.Sort(allowed)
		return usage("cannot start to %s; choose one of %s", pytext.Repr(to), pytext.ReprList(allowed))
	}
	return nil
}

var backtickSpan = regexp.MustCompile("`[^`\n]+`")

// PlaceholderSections returns the headings whose text is a placeholder: a
// Failing tests section with text and no backticked name. An empty or
// missing section is not a placeholder. A body whose first word is None (any
// case, with trailing . ; : or ,) says no test is added, and is not a
// placeholder (S105).
func PlaceholderSections(sl *model.Slice) []string {
	tests := sl.Section("Failing tests")
	if tests == nil || pytext.Strip(tests.Body) == "" || backtickSpan.MatchString(tests.Body) {
		return []string{}
	}
	if first := pytext.Fields(pytext.Strip(tests.Body))[0]; strings.EqualFold(strings.TrimRight(first, ".;:,"), "none") {
		return []string{}
	}
	return []string{"Failing tests"}
}

// SpecGaps returns what keeps it from counting as specified: the required
// headings with no text, in required_sections order, and the placeholder
// headings. A row with no slice has neither.
func SpecGaps(st *store.State, it *model.Item) (empty, placeholders []string, err error) {
	sl, ok, err := st.Slices.Get(it.ID)
	if err != nil || !ok {
		return []string{}, []string{}, err
	}
	empty = []string{}
	for _, heading := range st.Config.RequiredSections {
		if section := sl.Section(heading); section == nil || pytext.Strip(section.Body) == "" {
			empty = append(empty, heading)
		}
	}
	return empty, PlaceholderSections(sl), nil
}

// ReadyState is it's readiness now: false, true or "stale". The slice is
// read only when a record exists.
func ReadyState(st *store.State, it *model.Item) (any, error) {
	if it.Readiness == nil {
		return false, nil
	}
	sl, _, err := st.Slices.Get(it.ID)
	if err != nil {
		return nil, err
	}
	return model.ReadinessOf(it, sl), nil
}

// ReadyReason is why ReadyState says what it says.
func ReadyReason(st *store.State, it *model.Item) (string, error) {
	if it.Readiness == nil {
		return model.ReadinessReason(it, nil), nil
	}
	sl, _, err := st.Slices.Get(it.ID)
	if err != nil {
		return "", err
	}
	return model.ReadinessReason(it, sl), nil
}

// sizeIs reports whether the item's stored size is the string size; a
// missing size is "".
func sizeIs(it *model.Item, size string) bool {
	switch v := it.Size.(type) {
	case nil:
		return size == ""
	case jsonio.String:
		return string(v) == size
	}
	return false
}

func anyFlagMatches(flags, patterns []string) bool {
	for _, f := range flags {
		for _, p := range patterns {
			if FnmatchCase(f, p) {
				return true
			}
		}
	}
	return false
}

// rankedPool is open or started work in next's order, after the narrowing
// and skip rules (Python queries._ranked_pool). Started items precede open
// ones; with Review, reviewing precede review. A blocked item stays out
// unless includeBlocked. With a Queue, the holder's claims come first, then
// unclaimed items, each by effective score; another owner's claim is
// skipped as claimed elsewhere.
func rankedPool(st *store.State, o Options, includeBlocked bool, holder string, capQueue bool) ([]*model.Item, Skips, error) {
	sk := Skips{Blocked: []Blocked{}, Held: []Held{}, Unspecified: []Unspecified{}, Elsewhere: []Skipped{},
		Capped: []Capped{}, ClaimedElsewhere: []Claimed{}}
	if o.MaxAttempts != nil && *o.MaxAttempts < 1 {
		return nil, sk, usage("next --max-attempts must be an integer >= 1")
	}
	for _, p := range append(slices.Clone(o.Flags), o.NoFlags...) {
		if p == "" {
			return nil, sk, usage("next flag patterns cannot be empty")
		}
	}
	cfg, ix := st.Config, st.Index
	active := map[string]bool{}
	switch {
	case o.Queue != nil:
		active[*o.Queue] = true
	case o.Review:
		for _, s := range []string{cfg.ReviewStatus, cfg.ReviewingStatus} {
			if s != "" {
				active[s] = true
			}
		}
	default:
		active[cfg.OpenStatus] = true
		if cfg.StartedStatus != "" {
			active[cfg.StartedStatus] = true
		}
	}
	var started, candidates []*model.Item
	eligible := map[string]bool{}
	known := graph.NewLookup(ix)
	for n := range ix.Items {
		it := &ix.Items[n]
		if !active[it.Status] {
			continue
		}
		if o.Tree != nil && !slices.Contains(it.Trees, *o.Tree) {
			continue
		}
		if o.Size != nil && !sizeIs(it, *o.Size) {
			continue
		}
		if len(o.Flags) > 0 && !anyFlagMatches(it.Flags, o.Flags) {
			continue
		}
		if len(o.NoFlags) > 0 && anyFlagMatches(it.Flags, o.NoFlags) {
			continue
		}
		if holding := HeldFlags(cfg, it); len(holding) > 0 {
			sk.Held = append(sk.Held, Held{ID: it.ID, Title: it.Title, Flags: holding})
			continue
		}
		pending := graph.Pending(ix, known, it, cfg)
		if len(pending) > 0 {
			sk.Blocked = append(sk.Blocked, Blocked{ID: it.ID, WaitingOn: pending})
		}
		empty, placeholders, err := SpecGaps(st, it)
		if err != nil {
			return nil, sk, err
		}
		missing := append(slices.Clone(empty), placeholders...)
		if len(missing) > 0 {
			sk.Unspecified = append(sk.Unspecified, Unspecified{ID: it.ID, Missing: missing, Placeholders: placeholders})
		}
		capApplies := !o.Review
		if o.Queue != nil {
			capApplies = capQueue
		}
		atCap := o.MaxAttempts != nil && capApplies && it.Status != cfg.StartedStatus && it.Attempts >= *o.MaxAttempts
		if atCap {
			sk.Capped = append(sk.Capped, Capped{ID: it.ID, Attempts: it.Attempts, MaxAttempts: *o.MaxAttempts})
		}
		if atCap || len(missing) > 0 || (len(pending) > 0 && !includeBlocked) {
			continue
		}
		if o.Queue != nil && it.ClaimOwner != "" && it.ClaimOwner != holder {
			sk.ClaimedElsewhere = append(sk.ClaimedElsewhere, Claimed{ID: it.ID, Owner: it.ClaimOwner})
			continue
		}
		local := it.ClaimOwner != "" || cfg.InWork()[it.Status]
		if rows, ok := o.Elsewhere[it.ID]; ok && !local {
			// A blocked item is already reported as blocked: neither skip it
			// as elsewhere nor offer it.
			if len(pending) == 0 {
				sk.Elsewhere = append(sk.Elsewhere, Skipped{ID: it.ID, Siblings: rows})
			}
			continue
		}
		if o.Queue != nil {
			if it.ClaimOwner != "" {
				started = append(started, it)
			} else {
				candidates = append(candidates, it)
			}
		}
		eligible[it.ID] = true
	}
	var ranked []*model.Item
	if o.Queue != nil {
		eff := graph.EffectiveScores(ix)
		byScore := func(a, b *model.Item) int { return eff[b.ID] - eff[a.ID] }
		slices.SortStableFunc(started, byScore)
		slices.SortStableFunc(candidates, byScore)
		ranked = append(started, candidates...)
	} else {
		var visible []*model.Item
		for n := range ix.Items {
			if s := ix.Items[n].Status; !(s != "" && (s == cfg.DoneStatus || s == cfg.RetiredStatus)) {
				visible = append(visible, &ix.Items[n])
			}
		}
		// Rank before the eligibility filter: dropping an unspecified or
		// sibling-held row must not move rows with no release target.
		for _, it := range RankedOrder(ix, cfg, visible, true, true) {
			if eligible[it.ID] {
				ranked = append(ranked, it)
			}
		}
	}
	if o.PreferReady {
		group := func(it *model.Item) [3]int {
			if o.Queue != nil {
				if it.ClaimOwner != "" {
					return [3]int{0, 0, 0}
				}
				return [3]int{1, 0, 0}
			}
			return [3]int{Tier(ix, known, cfg, it), PassRank(ix, it), WaveRank(ix, it)}
		}
		var err error
		if ranked, err = readyFirst(st, ranked, group); err != nil {
			return nil, sk, err
		}
	}
	if ranked == nil {
		ranked = []*model.Item{}
	}
	return ranked, sk, nil
}

// readyFirst reorders ranked so ready items lead inside each group. The
// members of a group keep the slots they hold; only who fills them changes,
// ready first, each side in its old order.
func readyFirst(st *store.State, ranked []*model.Item, group func(*model.Item) [3]int) ([]*model.Item, error) {
	var keys [][3]int
	slots := map[[3]int][]int{}
	for at, it := range ranked {
		g := group(it)
		if _, ok := slots[g]; !ok {
			keys = append(keys, g)
		}
		slots[g] = append(slots[g], at)
	}
	ready := map[*model.Item]bool{}
	for _, it := range ranked {
		state, err := ReadyState(st, it)
		if err != nil {
			return nil, err
		}
		ready[it] = state == true
	}
	out := slices.Clone(ranked)
	for _, g := range keys {
		positions := slots[g]
		members := make([]*model.Item, 0, len(positions))
		for _, at := range positions {
			members = append(members, ranked[at])
		}
		slices.SortStableFunc(members, func(a, b *model.Item) int {
			switch {
			case ready[a] == ready[b]:
				return 0
			case ready[a]:
				return -1
			}
			return 1
		})
		for n, at := range positions {
			out[at] = members[n]
		}
	}
	return out, nil
}

// NextItem returns the eligible item at offset in the shared list order, with
// the skips. Started items precede open ones (with Review: reviewing precede
// review). The offset skips eligible items as they stand, without simulating
// their completion. A blocked item is never returned.
func NextItem(st *store.State, offset int, o Options) (*NextResult, error) {
	if offset < 0 {
		return nil, usage("next offset must be a nonnegative integer")
	}
	holder, capQueue := "", false
	if o.Queue != nil {
		if err := CustomQueue(st.Config, *o.Queue); err != nil {
			return nil, err
		}
		if err := CheckStartTo(st.Config, o.StartTo); err != nil {
			return nil, err
		}
		var err error
		if holder, err = vcs.Identity(st.Root, st.Config.ClaimOwner, o.Owner); err != nil {
			return nil, err
		}
		capQueue = o.StartTo != nil && *o.StartTo == st.Config.StartedStatus
	}
	pool, sk, err := rankedPool(st, o, false, holder, capQueue)
	if err != nil {
		return nil, err
	}
	res := &NextResult{Skips: sk}
	if offset < len(pool) {
		res.Item = pool[offset]
	}
	return res, nil
}

// NextBatch returns up to count items from the next pool, each dependency
// before its dependents. The pool includes blocked items; each pick is the
// first item not yet chosen whose unmet dependencies are all chosen. An item
// left out only because the batch is full is not reported as blocked; one
// still waiting on something outside the batch is, with the dependencies the
// batch did not take. With Disjoint, an item whose counted files overlap a
// chosen item's is skipped, an item whose files section names no path is
// skipped and listed in UnknownFiles, and chosen dependencies still block.
func NextBatch(st *store.State, count int, o Options) (*BatchResult, error) {
	if count < 1 {
		return nil, usage("next --batch must be an integer >= 1")
	}
	cfg := st.Config
	var topLevel []string
	if o.Disjoint {
		if err := RequireFilesSection(cfg, "next --batch --disjoint"); err != nil {
			return nil, err
		}
		var err error
		if topLevel, err = TopLevel(st.Root); err != nil {
			return nil, err
		}
	}
	o.Review, o.Queue = false, nil
	pool, sk, err := rankedPool(st, o, true, "", false)
	if err != nil {
		return nil, err
	}
	chosen := []*model.Item{}
	chosenIDs := map[string]bool{}
	taken := map[string]bool{}
	unknown := []string{}
	known := graph.NewLookup(st.Index)
	for len(chosen) < count {
		var pick *model.Item
		for _, it := range pool {
			if chosenIDs[it.ID] {
				continue
			}
			unmet := false
			for _, dep := range graph.Pending(st.Index, known, it, cfg) {
				if o.Disjoint || !chosenIDs[dep] {
					unmet = true
				}
			}
			if unmet {
				continue
			}
			if o.Disjoint {
				named, err := ItemPaths(st, it.ID, topLevel)
				if err != nil {
					return nil, err
				}
				if len(named) == 0 {
					if !slices.Contains(unknown, it.ID) {
						unknown = append(unknown, it.ID)
					}
					continue
				}
				if slices.ContainsFunc(CountedPaths(cfg, named), func(p string) bool { return taken[p] }) {
					continue
				}
			}
			pick = it
			break
		}
		if pick == nil {
			break
		}
		chosen = append(chosen, pick)
		chosenIDs[pick.ID] = true
		if o.Disjoint {
			named, err := ItemPaths(st, pick.ID, topLevel)
			if err != nil {
				return nil, err
			}
			for _, p := range CountedPaths(cfg, named) {
				taken[p] = true
			}
		}
	}
	blocked := []Blocked{}
	for _, b := range sk.Blocked {
		if chosenIDs[b.ID] {
			continue
		}
		unmet := []string{}
		for _, dep := range b.WaitingOn {
			if o.Disjoint || !chosenIDs[dep] {
				unmet = append(unmet, dep)
			}
		}
		if len(unmet) > 0 {
			blocked = append(blocked, Blocked{ID: b.ID, WaitingOn: unmet})
		}
	}
	sk.Blocked = blocked
	sk.ClaimedElsewhere = []Claimed{}
	return &BatchResult{Items: chosen, Skips: sk, UnknownFiles: unknown}, nil
}

// RequireFilesSection fails with code usage when files_section is unset.
func RequireFilesSection(cfg *config.Config, what string) error {
	if cfg.FilesSection == "" {
		return usage("%s needs files_section: name the section that lists an item's files with "+
			"`slicer config files_section NAME`", what)
	}
	return nil
}

// TopLevel returns the names in the project root, which ItemPaths reads
// paths against.
func TopLevel(root string) ([]string, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names, nil
}

// ItemPaths returns the paths in an item's files_section, none when it has
// no slice or no such section.
func ItemPaths(st *store.State, id string, topLevel []string) ([]string, error) {
	sl, ok, err := st.Slices.Get(id)
	if err != nil || !ok {
		return []string{}, err
	}
	section := sl.Section(st.Config.FilesSection)
	if section == nil {
		return []string{}, nil
	}
	return paths.Extract(section.Body, topLevel), nil
}

// CountedPaths returns the paths that can overlap: those not in
// overlap_ignore.
func CountedPaths(cfg *config.Config, named []string) []string {
	out := []string{}
	for _, p := range named {
		if !slices.Contains(cfg.OverlapIgnore, p) {
			out = append(out, p)
		}
	}
	return out
}

// FilesSectionWarning explains a configured files_section that no item's
// slice has, or returns "".
func FilesSectionWarning(st *store.State) (string, error) {
	heading := st.Config.FilesSection
	if heading == "" {
		return "", nil
	}
	for n := range st.Index.Items {
		sl, ok, err := st.Slices.Get(st.Index.Items[n].ID)
		if err != nil {
			return "", err
		}
		if ok && sl.Section(heading) != nil {
			return "", nil
		}
	}
	return fmt.Sprintf("no item has the configured files_section %s; "+
		"run `slicer config files_section NAME` to name the files heading", pytext.Repr(heading)), nil
}

// FnmatchCase reports whether name matches the shell pattern, case-sensitively,
// as Python fnmatch.fnmatchcase does: * matches anything, / included.
func FnmatchCase(name, pattern string) bool {
	re, err := regexp.Compile(translate(pattern))
	return err == nil && re.MatchString(name)
}

// translate is Python fnmatch.translate for Go's regexp syntax.
func translate(pattern string) string {
	pat := []rune(pattern)
	n := len(pat)
	var b strings.Builder
	b.WriteString(`\A(?s:`)
	for i := 0; i < n; {
		c := pat[i]
		i++
		switch c {
		case '*':
			b.WriteString(`.*`)
			for i < n && pat[i] == '*' {
				i++
			}
		case '?':
			b.WriteString(`.`)
		case '[':
			j := i
			if j < n && pat[j] == '!' {
				j++
			}
			if j < n && pat[j] == ']' {
				j++
			}
			for j < n && pat[j] != ']' {
				j++
			}
			if j >= n {
				b.WriteString(`\[`)
				continue
			}
			stuff := classBody(pat, i, j)
			i = j + 1
			switch {
			case stuff == "":
				b.WriteString(`[^\x00-\x{10FFFF}]`)
			case stuff == "!":
				b.WriteString(`.`)
			default:
				if stuff[0] == '!' {
					stuff = "^" + stuff[1:]
				} else if stuff[0] == '^' || stuff[0] == '[' {
					stuff = `\` + stuff
				}
				b.WriteString("[" + stuff + "]")
			}
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString(`)\z`)
	return b.String()
}

// classBody is the body of the bracket expression pat[i:j], with Python's
// handling of ranges: an empty (reversed) range is dropped, and backslashes
// and hyphens outside ranges are literal.
func classBody(pat []rune, i, j int) string {
	esc := func(s []rune) string {
		out := strings.ReplaceAll(string(s), `\`, `\\`)
		out = strings.ReplaceAll(out, "-", `\-`)
		for _, ch := range []string{"&", "~", "|", "[", "]"} {
			out = strings.ReplaceAll(out, ch, `\`+ch)
		}
		return out
	}
	if !slices.Contains(pat[i:j], '-') {
		s := strings.ReplaceAll(string(pat[i:j]), `\`, `\\`)
		for _, ch := range []string{"&", "~", "|", "[", "]"} {
			s = strings.ReplaceAll(s, ch, `\`+ch)
		}
		return s
	}
	var chunks [][]rune
	k := i + 1
	if pat[i] == '!' {
		k = i + 2
	}
	for {
		at := -1
		for m := k; m < j; m++ {
			if pat[m] == '-' {
				at = m
				break
			}
		}
		if at < 0 {
			break
		}
		chunks = append(chunks, slices.Clone(pat[i:at]))
		i = at + 1
		k = at + 3
	}
	if chunk := pat[i:j]; len(chunk) > 0 {
		chunks = append(chunks, slices.Clone(chunk))
	} else {
		chunks[len(chunks)-1] = append(chunks[len(chunks)-1], '-')
	}
	for m := len(chunks) - 1; m > 0; m-- {
		prev, cur := chunks[m-1], chunks[m]
		if prev[len(prev)-1] > cur[0] {
			chunks[m-1] = append(slices.Clone(prev[:len(prev)-1]), cur[1:]...)
			chunks = slices.Delete(chunks, m, m+1)
		}
	}
	parts := make([]string, len(chunks))
	for m, c := range chunks {
		parts[m] = esc(c)
	}
	return strings.Join(parts, "-")
}
