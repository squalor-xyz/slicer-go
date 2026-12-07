package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/roles"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// relayProject holds promoted slices S01.. for titles, with the example role
// matrix.
func relayProject(t *testing.T, titles ...string) string {
	t.Helper()
	root := newProject(t, titles...)
	for n := range titles {
		promote(t, root, "S0"+strconv.Itoa(n+1))
	}
	if _, _, err := ops.RolesInit(load(t, root), false, false); err != nil {
		t.Fatal(err)
	}
	return root
}

func promote(t *testing.T, root, id string) {
	t.Helper()
	if _, err := ops.Promote(load(t, root), id, ops.PromoteOptions{}); err != nil {
		t.Fatal(err)
	}
}

// openWide fits the role matrix's table rows.
func openWide(t *testing.T, root string) *Model {
	t.Helper()
	return openSized(t, root, 500, 100)
}

// body is the nonblank lines between the heading and the status line of a view
// without shortcuts.
func body(m *Model) []string {
	var out []string
	for _, l := range lines(m)[1 : m.height-2] {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

func wantBody(t *testing.T, m *Model, want ...string) {
	t.Helper()
	if got := body(m); !slices.Equal(got, want) {
		t.Errorf("body = %q, want %q:\n%s", got, want, screen(m))
	}
}

func heading(m *Model) string { return lines(m)[0] }

// feedbackLine is the screen's message line in a view without shortcuts.
func feedbackLine(m *Model) string { return lines(m)[m.height-1] }

// recommended is what `slicer relay-roles recommend` prints for the item.
func recommended(t *testing.T, root, id string, wellSpecified, split bool) []string {
	t.Helper()
	matrix, err := store.ReadRoles(root)
	if err != nil {
		t.Fatal(err)
	}
	picks, err := roles.Resolve(matrix, item(t, root, id), wellSpecified, split, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, p := range picks {
		out = append(out, roles.RecommendLines(p)...)
	}
	return out
}

// answer types one reply to a yes/no prompt.
func answer(m *Model, reply string) {
	typed(m, reply)
	press(m, "enter")
}

// files is every file under root with its bytes.
func files(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		out[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func wantUnchanged(t *testing.T, root string, before map[string]string) {
	t.Helper()
	after := files(t, root)
	for path, data := range after {
		if old, ok := before[path]; !ok || old != data {
			t.Errorf("%s changed", path)
		}
	}
	if len(after) != len(before) {
		t.Errorf("%d files, was %d", len(after), len(before))
	}
}

// markedRow is the queue line of id if it carries the mark.
func markedRow(m *Model, id string) bool {
	return slices.ContainsFunc(lines(m), func(l string) bool {
		return strings.Contains(l, "[x]") && strings.Contains(l, id)
	})
}

// mark selects each id through the jump prompt and toggles its mark.
func mark(m *Model, ids ...string) {
	for _, id := range ids {
		jumpTo(m, id)
		press(m, "m")
	}
}

func jumpTo(m *Model, id string) {
	press(m, "g")
	typed(m, id)
	press(m, "enter")
}

func TestMarks_Toggle_ShowsInTheNumberColumnForTheSession(t *testing.T) {
	root := relayProject(t, "First", "Second")
	m := open(t, root)
	column := strings.Index(line(m, "S01  "), "S01")
	press(m, "m")
	if !markedRow(m, "S01") {
		t.Fatalf("S01 is not marked:\n%s", screen(m))
	}
	for _, id := range []string{"S01", "S02"} {
		if at := strings.Index(line(m, id+"  "), id); at != column {
			t.Errorf("%s starts in column %d, want %d", id, at, column)
		}
	}
	// A write reloads the state; the mark stays.
	press(m, "r")
	if !markedRow(m, "S01") {
		t.Errorf("the mark did not survive a reload:\n%s", screen(m))
	}
	press(m, "m")
	wantNoScreen(t, m, "[x]")
	press(m, "m")
	wantNoScreen(t, open(t, root), "[x]")
}

func TestMarks_VanishedItem_LosesItsMark(t *testing.T) {
	root := relayProject(t, "First", "Second")
	m := open(t, root)
	mark(m, "S02")
	if !markedRow(m, "S02") {
		t.Fatalf("S02 is not marked:\n%s", screen(m))
	}
	// A checkout that drops the item, then one that brings it back.
	st := load(t, root)
	gone := st.Index.Items[1]
	st.Index.Items = st.Index.Items[:1]
	if err := st.SaveIndex(); err != nil {
		t.Fatal(err)
	}
	press(m, "r", "k")
	st = load(t, root)
	st.Index.Items = append(st.Index.Items, gone)
	if err := st.SaveIndex(); err != nil {
		t.Fatal(err)
	}
	press(m, "r")
	wantScreen(t, m, "S02")
	wantNoScreen(t, m, "[x]")
}

func TestMarks_ProseRow_IsRefused(t *testing.T) {
	root := example(t)
	m := open(t, root)
	press(m, "j", "j", "j")
	press(m, "m")
	wantScreen(t, m, "Info: "+proseRefusal)
	wantNoScreen(t, m, "[x]")
}

func TestRelayRequest_RangeNeedsAdjacentMarks(t *testing.T) {
	for _, c := range []struct {
		marked []string
		want   string
	}{
		{[]string{"S03", "S01", "S02"}, "run S01..S03 as slice relays"},
		{[]string{"S03", "S01"}, "run S01, S03 as slice relays"},
		{nil, "run S01 as slice relays"},
	} {
		root := relayProject(t, "First", "Second", "Third")
		m := openWide(t, root)
		mark(m, c.marked...)
		jumpTo(m, "S01")
		before := files(t, root)
		press(m, "Q")
		if got := heading(m); got != "Relay request: Esc cancels" {
			t.Errorf("heading = %q", got)
		}
		targets := slices.Clone(c.marked)
		slices.Sort(targets)
		if targets == nil {
			targets = []string{"S01"}
		}
		want := []string{c.want}
		for _, id := range targets {
			wantScreen(t, m, id+" well-specified (yes/no, Enter accepts, Esc cancels): ")
			answer(m, "yes")
			wantScreen(t, m, id+" split (yes/no, Enter accepts, Esc cancels): ")
			answer(m, "no")
			want = append(append(want, id), recommended(t, root, id, true, false)...)
		}
		wantBody(t, m, want...)
		if got := heading(m); got != "Relay request: j/k scroll, Q, q or Esc close" {
			t.Errorf("heading = %q", got)
		}
		press(m, "Q")
		wantScreen(t, m, "> Queue")
		wantUnchanged(t, root, before)
	}
}

func TestRelayRequest_Order_IsTheRankedQueueNotTheView(t *testing.T) {
	root := relayProject(t, "First", "Second", "Third")
	set(t, root, "S03", ops.Field{Key: "importance", Value: 3})
	m := openWide(t, root)
	press(m, "o", "space", "enter") // the view sorted the other way
	mark(m, "S01", "S03")
	press(m, "Q")
	wantBody(t, m, "run S03, S01 as slice relays")

	// S03 and S01 are neighbours in the ranked queue, not in the stored order;
	// S02 and S03 the other way round. Neither is a range.
	press(m, "esc")
	mark(m, "S01", "S02")
	press(m, "Q")
	wantBody(t, m, "run S03, S02 as slice relays")
}

func TestRelayRequest_FinishedGap_PreventsARange(t *testing.T) {
	root := relayProject(t, "First", "Second", "Third")
	set(t, root, "S02", status("done"))
	m := openWide(t, root)
	mark(m, "S01", "S03")
	press(m, "/")
	typed(m, "First")
	press(m, "enter", "Q")
	// The hidden mark on S03 is requested too.
	wantBody(t, m, "run S01, S03 as slice relays")
}

func TestRelayRequest_FinishedItems_AreLeftOutAndNamed(t *testing.T) {
	root := relayProject(t, "First", "Second", "Third")
	m := openWide(t, root)
	mark(m, "S01", "S03")
	set(t, root, "S03", status("done"))
	press(m, "r")
	jumpTo(m, "S01")
	press(m, "Q")
	wantBody(t, m, "run S01 as slice relays")
	if got := feedbackLine(m); !strings.HasSuffix(got, "(yes/no, Enter accepts, Esc cancels): ") {
		t.Errorf("prompt line = %q", got)
	}
	wantScreen(t, m, "Info: left out: S03 (done)")
	press(m, "esc")
	wantNoScreen(t, m, "left out")

	// The mark stays, and reopening the item brings it back.
	set(t, root, "S03", status("open"))
	press(m, "r")
	press(m, "Q")
	wantBody(t, m, "run S01, S03 as slice relays")
	press(m, "esc")

	// With only finished marks the selected item is requested, and a finished
	// selection leaves nothing.
	set(t, root, "S01", status("done"))
	set(t, root, "S03", status("done"))
	press(m, "r")
	jumpTo(m, "S02")
	press(m, "Q")
	wantBody(t, m, "run S02 as slice relays")
	wantScreen(t, m, "Info: left out: S01 (done), S03 (done)")
	press(m, "esc")
	press(m, "c")
	jumpTo(m, "S01")
	press(m, "Q")
	wantScreen(t, m, "> Queue", "Info: nothing to request; left out: S01 (done), S03 (done)")
}

func TestRelayRequest_ManyLeftOut_NamesThree(t *testing.T) {
	root := relayProject(t, "One", "Two", "Three", "Four", "Five")
	m := openWide(t, root)
	mark(m, "S01", "S02", "S03", "S04")
	for _, id := range []string{"S01", "S02", "S03", "S04"} {
		set(t, root, id, status("done"))
	}
	press(m, "r")
	jumpTo(m, "S05")
	press(m, "Q")
	wantScreen(t, m, "Info: left out: S01 (done), S02 (done), S03 (done), and 1 more")
}

func TestRelayRequest_Refusals(t *testing.T) {
	root := relayProject(t, "First")
	addItem(t, root, "Unpromoted", ops.AddOptions{})
	if err := ops.EditProse(load(t, root), "preamble", "Context"); err != nil {
		t.Fatal(err)
	}
	m := openWide(t, root)
	jumpTo(m, "S02")
	press(m, "Q")
	wantScreen(t, m, "> Queue", "Info: S02: promote first (press n)")
	press(m, "j")
	press(m, "Q")
	wantScreen(t, m, "> Queue", "Info: "+proseRefusal)

	bare := newProject(t, "First")
	promote(t, bare, "S01")
	m = openWide(t, bare)
	press(m, "Q")
	wantScreen(t, m, "> Queue", "Error: "+load(t, bare).RolesPath()+" does not exist; run `slicer relay-roles init`")
}

func TestRelayRoles_Overlay_ShowsTheMatrix(t *testing.T) {
	root := relayProject(t, "First")
	m := openWide(t, root)
	before := files(t, root)
	press(m, "R")
	if got := heading(m); got != "Relay roles: Enter recommends, j/k scroll, R, q or Esc close" {
		t.Errorf("heading = %q", got)
	}
	matrix, err := store.ReadRoles(root)
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, l := range strings.Split(roles.RenderMarkdown(matrix, 1), "\n") {
		if l != "" {
			want = append(want, l)
		}
	}
	wantBody(t, m, want...)
	for _, key := range []string{"R", "q", "esc"} {
		press(m, key)
		wantScreen(t, m, "> Queue")
		wantNoScreen(t, m, "cancelled")
		press(m, "R")
	}
	wantUnchanged(t, root, before)
}

func TestRelayRoles_Recommend_ShowsTheCliLines(t *testing.T) {
	for _, c := range []struct {
		well, split         string
		wellSpecified, part bool
	}{{"YES", "no", true, false}, {"no", " yes ", false, true}} {
		root := relayProject(t, "First")
		m := openWide(t, root)
		before := files(t, root)
		press(m, "R", "enter")
		wantScreen(t, m, "S01 well-specified (yes/no, Enter accepts, Esc cancels): ")
		answer(m, c.well)
		answer(m, c.split)
		want := recommended(t, root, "S01", c.wellSpecified, c.part)
		if !strings.HasPrefix(want[0], "implementer  ") {
			t.Fatalf("recommend starts %q", want[0])
		}
		wantBody(t, m, want...)
		// Enter asks again.
		press(m, "enter")
		wantScreen(t, m, "S01 well-specified (yes/no")
		press(m, "esc")
		wantScreen(t, m, "> Queue", "Info: cancelled")
		wantUnchanged(t, root, before)
	}
}

func TestRelayRoles_BadAnswerAndBrokenMatrix_AllowRetry(t *testing.T) {
	root := relayProject(t, "First")
	m := openWide(t, root)
	press(m, "R", "enter")
	typed(m, "maybx")
	press(m, "backspace")
	m.Update(tea.PasteMsg{Content: "e"})
	press(m, "enter")
	wantScreen(t, m, "Error: well-specified must be yes or no, not 'maybe'",
		"S01 well-specified (yes/no, Enter accepts, Esc cancels): maybe")
	for range "maybe" {
		press(m, "backspace")
	}
	answer(m, "yes")
	path := load(t, root).RolesPath()
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	answer(m, "no")
	wantScreen(t, m, "Error: ", "S01 well-specified (yes/no, Enter accepts, Esc cancels): ")
	if err := os.WriteFile(path, good, 0o644); err != nil {
		t.Fatal(err)
	}
	answer(m, "yes")
	answer(m, "no")
	wantBody(t, m, recommended(t, root, "S01", true, false)...)
	wantNoScreen(t, m, "Error: ")
}

func TestRelayRoles_Refusals_AndScrolling(t *testing.T) {
	root := newProject(t, "First")
	m := openWide(t, root)
	press(m, "R")
	wantScreen(t, m, "> Queue", "Error: "+load(t, root).RolesPath()+" does not exist; run `slicer relay-roles init`")

	root = relayProject(t, "First")
	if err := ops.EditProse(load(t, root), "preamble", "Context"); err != nil {
		t.Fatal(err)
	}
	m = openSized(t, root, 100, 10)
	press(m, "j", "R")
	wantScreen(t, m, "> Queue", "Info: "+proseRefusal)
	press(m, "k", "R")
	wantScreen(t, m, "# Relay roles")
	press(m, "j", "down")
	wantNoScreen(t, m, "# Relay roles")
	press(m, "up", "k", "k")
	wantScreen(t, m, "# Relay roles")
	for range 200 {
		press(m, "j")
	}
	// The last line stays on screen, and one step back moves at once.
	last := body(m)
	if len(last) < 2 {
		t.Fatalf("scrolled past the end:\n%s", screen(m))
	}
	press(m, "k")
	if got := body(m); slices.Equal(got, last) {
		t.Errorf("k after the end did not move:\n%s", screen(m))
	}
}
