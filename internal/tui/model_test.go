package tui

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

func TestTui_Reorder_WritesThroughOps(t *testing.T) {
	root := newProject(t, "First", "Second", "Third")
	m := open(t, root)
	before := history(t, root)
	// The initial view hides finished work, so reordering waits for c.
	press(m, "c", "J")

	if got, want := order(t, root), []string{"S02", "S01", "S03"}; !slices.Equal(got, want) {
		t.Fatalf("stored order = %v, want %v", got, want)
	}
	after := history(t, root)
	if len(after) != len(before)+1 {
		t.Fatalf("log grew by %d entries, want 1", len(after)-len(before))
	}
	got := after[len(after)-1]
	if got.Item != "S01" || got.Action != "move" || got.From != "1" || got.To != "2" {
		t.Errorf("log entry = %+v, want S01 move 1 -> 2", got)
	}
}

func TestTui_ReorderKeys_MoveAndReport(t *testing.T) {
	root := newProject(t, "First", "Second", "Third")
	m := open(t, root)
	press(m, "c", "K")
	wantScreen(t, m, "Info: already first")
	press(m, "T")
	wantScreen(t, m, "Info: already first")
	press(m, "j", "j", "J")
	wantScreen(t, m, "Info: already last")
	if got := order(t, root); !slices.Equal(got, []string{"S01", "S02", "S03"}) {
		t.Fatalf("a refused move changed the order: %v", got)
	}
	press(m, "K")
	wantScreen(t, m, "OK: S03 moved up")
	if got := order(t, root); !slices.Equal(got, []string{"S01", "S03", "S02"}) {
		t.Fatalf("after K: %v", got)
	}
	press(m, "T")
	wantScreen(t, m, "OK: S03 moved to top")
	if got := order(t, root); !slices.Equal(got, []string{"S03", "S01", "S02"}) {
		t.Fatalf("after T: %v", got)
	}
	press(m, "J")
	wantScreen(t, m, "OK: S03 moved down")
}

func TestTui_Reorder_RefusedWhileRestricted(t *testing.T) {
	root := newProject(t, "First", "Second")
	m := open(t, root)
	for _, key := range []string{"J", "K", "T", "M"} {
		press(m, key)
		wantScreen(t, m, "reordering disabled while filtered; press c to clear search and filters")
	}
	wantNoScreen(t, m, "Move to position")
	if got := order(t, root); !slices.Equal(got, []string{"S01", "S02"}) {
		t.Errorf("order = %v", got)
	}
}

func TestTui_MoveTo_PromptsForAPosition(t *testing.T) {
	root := newProject(t, "First", "Second", "Third")
	m := open(t, root)
	press(m, "c", "M")
	wantScreen(t, m, "Move to position (Enter accepts, Esc cancels): ")
	typed(m, "x3")
	wantScreen(t, m, "Esc cancels): 3")
	press(m, "enter")
	wantScreen(t, m, "OK: S01 moved to 3")
	if got := order(t, root); !slices.Equal(got, []string{"S02", "S03", "S01"}) {
		t.Fatalf("order = %v", got)
	}
	entries := len(history(t, root))
	press(m, "M", "9", "enter")
	wantScreen(t, m, "Error: position 9 is out of range 1..3")
	press(m, "M", "3", "enter")
	wantScreen(t, m, "Info: already at 3")
	press(m, "M", "enter")
	wantScreen(t, m, "Info: cancelled")
	press(m, "M", "1", "esc")
	wantScreen(t, m, "Info: cancelled")
	press(m, "M", "1", "2", "backspace")
	wantScreen(t, m, "Esc cancels): 1")
	if got := len(history(t, root)); got != entries {
		t.Errorf("a refused move recorded history: %d -> %d", entries, got)
	}
}

// A terminal may send ^H for Backspace and LF for Enter, which arrive as ctrl+h
// and ctrl+j. Every prompt and picker takes them, as Python does.
func TestTui_Keys_CtrlHAndCtrlJActAsBackspaceAndEnter(t *testing.T) {
	root := newProject(t, "First", "Second", "Third")
	if _, err := ops.Promote(load(t, root), "S01", ops.PromoteOptions{}); err != nil {
		t.Fatal(err)
	}
	m := open(t, root)

	press(m, "/")
	typed(m, "ir")
	press(m, "ctrl+h")
	wantScreen(t, m, "Search (Enter accepts, Esc cancels): i")
	wantNoScreen(t, m, "Esc cancels): ir")
	press(m, "ctrl+j")
	wantScreen(t, m, "Info: search applied")

	press(m, "c", "M", "2", "9", "ctrl+h")
	wantScreen(t, m, "Esc cancels): 2")
	wantNoScreen(t, m, "Esc cancels): 29")
	press(m, "ctrl+j")
	wantScreen(t, m, "OK: S01 moved to 2")

	press(m, "s", "h")
	typed(m, "ab")
	press(m, "ctrl+h", "ctrl+j")
	wantScreen(t, m, "OK: S01 handed off for review")
	entries := history(t, root)
	// The started item's claim is cleared, and the log note says so.
	if last := entries[len(entries)-1]; last.Note != "a; claim tester cleared" {
		t.Errorf("handoff note = %q", last.Note)
	}

	press(m, "o", "ctrl+j")
	wantScreen(t, m, "Info: sorted by ranked order, descending")
	press(m, "f", "ctrl+j")
	wantScreen(t, m, "Info: filters applied")
}

func TestTui_InitialView_HidesFinishedWork(t *testing.T) {
	m := open(t, example(t))
	// Ranked order, as `list --rank`: started first, then open by score.
	wantQueue(t, m, "S04", "S02", "S03")
	wantScreen(t, m, "3/4 items  25% done", "sort=ranked order desc", "status=later,open,parked,review,reviewing,started")
	if selected(m) != "S04" {
		t.Errorf("selected = %q", selected(m))
	}
	press(m, "c")
	wantQueue(t, m, "S04", "S02", "S01", "S03")
	wantScreen(t, m, "4/4 items", "all items", "Info: search and filters cleared; showing all items")
}

func TestTui_Rows_ShowColumnsAndProse(t *testing.T) {
	root := example(t)
	set(t, root, "S02", ops.Field{Key: "size", Value: "M"})
	set(t, root, "S04", ops.Field{Key: "depends_on", Value: []string{"S02"}})
	addItem(t, root, "Another one", ops.AddOptions{})
	if _, err := ops.Start(load(t, root), []string{"S05"}, "Ada Lovelace", ""); err != nil {
		t.Fatal(err)
	}
	m := openSized(t, root, 200, 30)
	// number, blocked mark, id, status label, claim, size, score, title
	wantScreen(t, m,
		"3! S04   started * ",
		"S05   started Ada Lov… ",
		"S02   —       -        M  P:",
		"─ roadmap prose ────",
		"preamble                 1  Project context",
	)
	// The queue shows the short title.
	if row := line(m, "S02   —"); !strings.Contains(row, "Find things") {
		t.Errorf("row lacks the short title: %q", row)
	}
}

func TestTui_Rows_ListEmptyProseBlocks(t *testing.T) {
	m := open(t, newProject(t, "Only"))
	wantScreen(t, m, "preamble", "goals", "non_goals", "epilogue")
}

func TestTui_Rows_DropClaimAndSizeInANarrowPane(t *testing.T) {
	root := example(t)
	set(t, root, "S02", ops.Field{Key: "size", Value: "XL"})
	wide := openSized(t, root, 110, 30)
	if row := line(wide, "S02   —"); !strings.Contains(row, "-     XL P:") {
		t.Errorf("wide row = %q", row)
	}
	narrow := openSized(t, root, 80, 30)
	row := line(narrow, "S02   —")
	if strings.Contains(row, "XL") || !strings.Contains(row, "—       P:") || !strings.Contains(row, "Find things") {
		t.Errorf("narrow row = %q", row)
	}
}

func TestTui_Move_SelectsAndFocuses(t *testing.T) {
	m := open(t, example(t))
	press(m, "j")
	if selected(m) != "S02" {
		t.Errorf("j selected %q", selected(m))
	}
	press(m, "down")
	if selected(m) != "S03" {
		t.Errorf("down selected %q", selected(m))
	}
	press(m, "k")
	press(m, "up")
	if selected(m) != "S04" {
		t.Errorf("up selected %q", selected(m))
	}
	press(m, "k")
	if selected(m) != "S04" {
		t.Errorf("k above the first row selected %q", selected(m))
	}
	// Down past the items reaches the prose rows, not the separator.
	press(m, "j", "j", "j")
	if got := line(m, "preamble  "); !strings.HasPrefix(got, "> ") {
		t.Errorf("prose row = %q", got)
	}
	wantScreen(t, m, "Project context")
}

func TestTui_Search_IsLiveLiteralAndCancels(t *testing.T) {
	m := open(t, example(t))
	press(m, "j", "/")
	wantScreen(t, m, "Search (Enter accepts, Esc cancels): ")
	typed(m, "FIND")
	wantQueue(t, m, "S02")
	wantScreen(t, m, "search='FIND'")
	press(m, "esc")
	wantQueue(t, m, "S04", "S02", "S03")
	wantScreen(t, m, "Info: cancelled")
	if selected(m) != "S02" {
		t.Errorf("Esc restored %q", selected(m))
	}
	press(m, "/")
	typed(m, ".*")
	wantQueue(t, m)
	wantScreen(t, m, "No matching items", "0/4 items", "preamble")
	press(m, "backspace", "backspace")
	typed(m, "work")
	press(m, "enter")
	wantQueue(t, m, "S04", "S03")
	wantScreen(t, m, "Info: search applied")
}

func TestTui_Jump_RevealsAHiddenItem(t *testing.T) {
	m := open(t, example(t))
	press(m, "g")
	wantScreen(t, m, "Jump to ID (Enter accepts, Esc cancels): ")
	typed(m, " s03 ")
	press(m, "enter")
	if selected(m) != "S03" {
		t.Fatalf("selected = %q", selected(m))
	}
	wantScreen(t, m, "Info: selected S03", "3/4 items")
	press(m, "g")
	typed(m, "S01")
	press(m, "enter")
	if selected(m) != "S01" {
		t.Fatalf("selected = %q", selected(m))
	}
	wantScreen(t, m, "Info: selected S01; search and filters cleared to reveal item", "4/4 items")
	press(m, "g")
	typed(m, "S99")
	press(m, "enter")
	wantScreen(t, m, "Error: unknown item ID: S99")
}

func TestTui_Sort_PickerChoosesFieldAndDirection(t *testing.T) {
	root := example(t)
	m := open(t, root)
	before := len(history(t, root))
	press(m, "o")
	wantScreen(t, m, "Sort: j/k choose field, Space flips direction, Enter applies, Esc cancels",
		"> ranked order     desc")
	for _, label := range []string{"ID", "title", "status", "size", "importance", "urgency", "effective score", "effort"} {
		wantScreen(t, m, "  "+label)
	}
	wantNoScreen(t, m, "Tab panes")
	press(m, "j")
	wantScreen(t, m, "> ID               desc")
	press(m, "space")
	wantScreen(t, m, "> ID               asc")
	press(m, "enter")
	wantQueue(t, m, "S02", "S03", "S04")
	wantScreen(t, m, "sort=ID asc", "Info: sorted by ID, ascending")
	press(m, "c")
	wantQueue(t, m, "S01", "S02", "S03", "S04")
	press(m, "o", "j", "esc")
	wantScreen(t, m, "Info: sort unchanged", "sort=ID asc")
	if got := len(history(t, root)); got != before {
		t.Errorf("sorting wrote history")
	}
	// Reordering moves in the stored order, whatever the view shows.
	press(m, "g")
	typed(m, "S01")
	press(m, "enter", "J")
	if got := order(t, root); !slices.Equal(got, []string{"S02", "S01", "S03", "S04"}) {
		t.Errorf("order = %v", got)
	}
}

func TestTui_Sort_ByTitleAndByEffortBlanksLast(t *testing.T) {
	root := example(t)
	set(t, root, "S03", ops.Field{Key: "effort", Value: 1})
	set(t, root, "S02", ops.Field{Key: "effort", Value: 3})
	m := open(t, root)
	press(m, "c", "o", "j", "j", "space", "enter")
	// By the shown title: Current work, Deferred work, Find things, Finished setup.
	wantQueue(t, m, "S04", "S03", "S02", "S01")
	press(m, "o")
	for range 6 {
		press(m, "j")
	}
	wantScreen(t, m, "> effort")
	press(m, "enter")
	wantQueue(t, m, "S03", "S02", "S01", "S04")
	press(m, "o", "space", "enter")
	wantQueue(t, m, "S02", "S03", "S01", "S04")
}

func TestTui_Filter_TogglesAndApplies(t *testing.T) {
	m := open(t, example(t))
	press(m, "f")
	wantScreen(t, m, "Filters: j/k move, Space toggle, Enter apply, Esc cancel",
		"> [ ] status      Any", "[x] status      open", "[ ] status      done")
	wantNoScreen(t, m, "Tab panes")
	press(m, "space", "enter")
	wantQueue(t, m, "S04", "S02", "S01", "S03")
	wantScreen(t, m, "Info: filters applied", "all items")
	press(m, "f")
	for range 12 {
		press(m, "j")
	}
	wantScreen(t, m, "tree        beta")
	press(m, "esc")
	wantScreen(t, m, "Info: filters unchanged")
}

func TestTui_Filter_OrsWithinAGroupAndAndsAcross(t *testing.T) {
	root := example(t)
	set(t, root, "S02", ops.Field{Key: "wave", Value: 10})
	set(t, root, "S04", ops.Field{Key: "wave", Value: 2})
	// Wide enough for a status line holding every filter.
	m := openSized(t, root, 200, 30)
	choose := func(label string) {
		t.Helper()
		press(m, "f")
		for range 60 {
			if strings.HasPrefix(line(m, "> ["), "> [ ] "+label) {
				press(m, "space", "enter")
				return
			}
			press(m, "j")
		}
		t.Fatalf("no filter choice %q", label)
	}
	choose("wave        2")
	wantQueue(t, m, "S04")
	choose("wave        10")
	wantQueue(t, m, "S04", "S02")
	wantScreen(t, m, "wave=10,2")
	choose("tree        beta")
	wantQueue(t, m, "S02")
	choose("urgency     3")
	wantQueue(t, m)
}

func TestTui_Filter_ListsBlankAndNumericWaves(t *testing.T) {
	root := example(t)
	set(t, root, "S02", ops.Field{Key: "wave", Value: 10})
	set(t, root, "S04", ops.Field{Key: "wave", Value: 2})
	m := openSized(t, root, 110, 80)
	press(m, "f")
	var waves []string
	for _, l := range lines(m) {
		if _, value, ok := strings.Cut(l, "] wave"); ok {
			waves = append(waves, strings.TrimSpace(value))
		}
	}
	if want := []string{"Any", "(none)", "2", "10"}; !slices.Equal(waves, want) {
		t.Errorf("wave choices = %v, want %v", waves, want)
	}
}

func TestTui_View_CyclesStatusPresets(t *testing.T) {
	root := example(t)
	set(t, root, "S03", status("review"))
	m := open(t, root)
	press(m, "/")
	typed(m, "work")
	press(m, "enter", "v")
	wantQueue(t, m, "S04")
	wantScreen(t, m, "view=in-work", "search='work'", "Info: view=in-work")
	press(m, "J")
	wantScreen(t, m, "reordering disabled while filtered")
	press(m, "f")
	wantScreen(t, m, "[x] status      started", "[x] status      reviewing", "[ ] status      open")
	press(m, "esc", "v")
	wantQueue(t, m, "S03")
	wantScreen(t, m, "view=review")
	press(m, "v")
	wantQueue(t, m, "S04", "S03")
	wantScreen(t, m, "Info: showing unfinished items")
	wantNoScreen(t, m, "view=")
	press(m, "v", "c")
	wantNoScreen(t, m, "view=")
}

func TestTui_Help_ListsTheKeysAndScrolls(t *testing.T) {
	m := openSized(t, example(t), 100, 60)
	press(m, "?")
	wantScreen(t, m, "Help: j/k scroll, ? or Esc close",
		"j / Down     Move down",
		"Tab          Switch queue/detail pane; history takes focus to scroll",
		"h            Hand the item to review; the note is optional",
		"x            Send a review back to open; a note is required",
		"l            Release the item's claim and keep its status",
		"v            Cycle the unfinished, in-work, and review queues",
		"w            Create roadmap items with the guided wizard",
		"b            Relay board: live slice-relay runs; j/k or arrows scroll, b, q or Esc closes",
		"m            Toggle a session-only mark on the queue item",
		"Q            Compose a relay request for marked items or the selected slice",
		"C            Catalog: j/k choose a record, Space cites or uncites; C, q or Esc closes",
		"R            Relay role matrix; Enter recommends roles for the selected slice",
		"q / Esc      Quit")
	wantNoScreen(t, m, "Tab panes")
	press(m, "d", "?")
	wantNoScreen(t, m, "Help:")
	if item(t, m.root, "S04").Status != "started" {
		t.Error("a key in help reached the normal actions")
	}
	short := openSized(t, m.root, 100, 12)
	press(short, "?", "j")
	wantNoScreen(t, short, "j / Down")
	press(short, "k")
	wantScreen(t, short, "j / Down")
	press(short, "esc")
	wantNoScreen(t, short, "Help:")
}

func TestTui_Shortcuts_PackWholeHints(t *testing.T) {
	root := example(t)
	for _, tc := range []struct{ width, rows int }{{80, 2}, {160, 1}} {
		m := openSized(t, root, tc.width, 30)
		all := lines(m)
		rows := 0
		for _, l := range all {
			if strings.HasPrefix(l, "Tab panes") || strings.Contains(l, "q quit") && !strings.HasPrefix(l, "Tab panes") {
				rows++
			}
		}
		if rows != tc.rows {
			t.Errorf("width %d: %d shortcut rows, want %d:\n%s", tc.width, rows, tc.rows, screen(m))
		}
		wantScreen(t, m, "h handoff", "v view", "b board", "i detail", "j/k move")
		wantNoScreen(t, m, "x reject", "l release")
	}
}

func TestTui_Quit_FromTheNormalView(t *testing.T) {
	root := example(t)
	for _, key := range []string{"q", "esc"} {
		if _, ok := press(open(t, root), key).(tea.QuitMsg); !ok {
			t.Errorf("%s did not quit", key)
		}
	}
	m := open(t, root)
	press(m, "/")
	if _, ok := press(m, "q").(tea.QuitMsg); ok {
		t.Error("q in a prompt quit")
	}
	wantScreen(t, m, "Esc cancels): q")
}

func TestTui_SmallTerminal_AsksForAResize(t *testing.T) {
	m := open(t, example(t))
	press(m, "j")
	m.Update(tea.WindowSizeMsg{Width: 79, Height: 30})
	wantScreen(t, m, "Resize to at least 80x10", "Session preserved; q quits from the normal view.")
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 9})
	wantScreen(t, m, "Resize to at least 80x10")
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 10})
	if selected(m) != "S02" {
		t.Errorf("selection after resize = %q", selected(m))
	}
	for _, size := range [][2]int{{0, 0}, {1, 1}, {2, 8}, {5, 24}, {24, 100}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		m.View()
	}
}

func TestTui_View_FitsTheTerminal(t *testing.T) {
	root := newProject(t)
	for range 30 {
		addItem(t, root, "A long title that goes on 界界界 and on past every pane edge there is, again and again", ops.AddOptions{})
	}
	m := openSized(t, root, 80, 12)
	if !m.View().AltScreen {
		t.Error("the view does not use the alternate screen")
	}
	for range 25 {
		press(m, "j")
	}
	if selected(m) != "S26" {
		t.Errorf("the selected row scrolled out of view: %q\n%s", selected(m), screen(m))
	}
	got := lines(m)
	if len(got) != 12 {
		t.Errorf("%d lines in a 12-row terminal", len(got))
	}
	for _, l := range got {
		if w := cellWidth(l); w >= 80 {
			t.Errorf("line is %d cells wide: %q", w, l)
		}
	}
}

func TestTui_Detail_ShowsEveryPartOfASlice(t *testing.T) {
	root := example(t)
	if _, err := ops.Promote(load(t, root), "S04", ops.PromoteOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := ops.EditLead(load(t, root), "S04", []string{"The lead paragraph."}); err != nil {
		t.Fatal(err)
	}
	if _, err := ops.EditBoundary(load(t, root), "S04", "Nothing else."); err != nil {
		t.Fatal(err)
	}
	if _, err := ops.AddNote(load(t, root), "S04", "ran the suite", nil, "", ""); err != nil {
		t.Fatal(err)
	}
	m := openSized(t, root, 160, 80)
	wantScreen(t, m,
		"> Queue", "  Details",
		"S04  Current work",
		"status          started",
		"claim           -",
		"title           Current work",
		"size            -",
		"trees           -",
		"depends         -",
		"release target  -",
		"attempts        0",
		"Lead", "The lead paragraph.",
		"Scope boundary", "Nothing else.",
		"## ",
		"Notes", "ran the suite", "+ add a note",
	)
	wantNoScreen(t, m, "(no slice yet")
	drawn := screen(m)
	if strings.Index(drawn, "The lead paragraph.") > strings.Index(drawn, "Scope boundary") {
		t.Error("the lead is below the boundary")
	}
	press(m, "j")
	wantScreen(t, m, "(no slice yet - press n to promote)", "score           ")
}

func TestTui_Pane_TabMovesBetweenEntries(t *testing.T) {
	m := open(t, example(t))
	press(m, "tab")
	wantScreen(t, m, "  Queue", "> Details", "> title           Current work")
	press(m, "j")
	wantScreen(t, m, "> size            -")
	press(m, "k", "k")
	wantScreen(t, m, "> title           Current work")
	press(m, "tab", "j")
	// The unfocused pane keeps its marker on the first entry of the new item.
	wantScreen(t, m, "> Queue", "> title           Search full title")
}

func TestTui_Detail_CyclesDependenciesAndHistory(t *testing.T) {
	root := example(t)
	set(t, root, "S04", ops.Field{Key: "depends_on", Value: []string{"S02"}})
	set(t, root, "S03", ops.Field{Key: "depends_on", Value: []string{"S04"}})
	// Enough history that the pane cannot show all of it.
	for _, note := range []string{"one", "two", "three", "four", "five", "six", "seven", "eight"} {
		if _, err := ops.AddNote(load(t, root), "S04", note, nil, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	m := openSized(t, root, 160, 14)
	press(m, "g")
	typed(m, "S04")
	press(m, "enter", "i")
	wantScreen(t, m, "  Dependencies", "Info: dependencies pane",
		"waits on", "S02 (blocked)", "blocked by", "depended on by", "S03")
	press(m, "e")
	wantScreen(t, m, "the dependencies pane is read-only; press i for details")
	press(m, "tab")
	wantScreen(t, m, "> Queue")
	press(m, "i")
	wantScreen(t, m, "  History", "Info: history pane")
	newest := history(t, root)
	slices.Reverse(newest)
	var first string
	for _, e := range newest {
		if e.Item == "S04" {
			first = e.Text()
			break
		}
	}
	wantScreen(t, m, first)
	press(m, "tab")
	wantScreen(t, m, "> History")
	top := screen(m)
	press(m, "j")
	if screen(m) == top {
		t.Error("j did not scroll the focused history")
	}
	press(m, "k")
	if screen(m) != top {
		t.Error("k did not scroll the history back")
	}
	press(m, "i")
	wantScreen(t, m, "  Details")
	press(m, "j", "j", "j")
	press(m, "i")
	wantScreen(t, m, "that key applies to a slice, not to a prose block", "  Details")
}

func TestTui_History_ReportsAnItemWithNoneAndADamagedLog(t *testing.T) {
	root := example(t)
	log := filepath.Join(root, store.DirName, store.LogName)
	if err := os.WriteFile(log, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	m := open(t, root)
	press(m, "i", "i")
	wantScreen(t, m, "no history for S04")
	if err := os.WriteFile(log, []byte("not json\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	press(m, "k") // any key reads the history again
	wantScreen(t, m, "log.jsonl")
	wantNoScreen(t, m, "no history for S04")
}

func TestTui_Lifecycle_KeysWriteThroughOps(t *testing.T) {
	for _, tc := range []struct{ key, id, before, after, message string }{
		{"s", "S02", "open", "started", "OK: S02 started"},
		{"d", "S02", "open", "done", "OK: S02 done"},
		{"p", "S02", "open", "parked", "OK: S02 parked"},
		{"u", "S03", "parked", "open", "OK: S03 reopened"},
	} {
		root := example(t)
		m := open(t, root)
		press(m, "g")
		typed(m, tc.id)
		press(m, "enter", tc.key)
		if got := item(t, root, tc.id).Status; got != tc.after {
			t.Errorf("%s: status = %s, want %s", tc.key, got, tc.after)
		}
		wantScreen(t, m, tc.message)
		entries := history(t, root)
		last := entries[len(entries)-1]
		if last.Item != tc.id || last.Action != "status" || last.From != tc.before || last.To != tc.after {
			t.Errorf("%s: log entry = %+v", tc.key, last)
		}
	}
}

func TestTui_Done_MovesTheSelectionOn(t *testing.T) {
	m := open(t, example(t))
	press(m, "tab", "j", "tab", "d")
	if selected(m) != "S02" {
		t.Errorf("selected = %q", selected(m))
	}
	wantQueue(t, m, "S02", "S03")
	press(m, "tab")
	wantScreen(t, m, "> title           Search full title")
}

func TestTui_Promote_AndRelease(t *testing.T) {
	root := example(t)
	m := open(t, root)
	press(m, "n")
	wantScreen(t, m, "OK: S04 promoted")
	if !item(t, root, "S04").HasSlice {
		t.Error("S04 has no slice")
	}
	press(m, "n")
	wantScreen(t, m, "Error: ")
	press(m, "l")
	wantScreen(t, m, "Info: S04 has no claim")
	press(m, "j", "s", "l")
	wantScreen(t, m, "OK: S02 released")
	if it := item(t, root, "S02"); it.ClaimOwner != "" || it.Status != "started" {
		t.Errorf("after release: owner %q status %s", it.ClaimOwner, it.Status)
	}
}

func TestTui_Actions_NeedASliceSelected(t *testing.T) {
	root := example(t)
	before := len(history(t, root))
	m := open(t, root)
	press(m, "/")
	typed(m, "zzz")
	press(m, "enter")
	wantNoScreen(t, m, "Error: ")
	// No item matches, so the first prose row is selected.
	for _, key := range []string{"s", "d", "p", "u", "n", "l", "h", "x"} {
		press(m, key)
		wantScreen(t, m, "that key applies to a slice, not to a prose block")
	}
	press(m, "c", "M")
	wantNoScreen(t, m, "Move to position")
	if got := len(history(t, root)); got != before {
		t.Errorf("history grew by %d", got-before)
	}
}

func TestTui_Actions_WithNothingSelected(t *testing.T) {
	root := newProject(t)
	// Prose rows are always listed, so an empty roadmap selects the preamble.
	m := open(t, root)
	press(m, "d")
	wantScreen(t, m, "that key applies to a slice, not to a prose block")
	fakeEditor(t, m, saves("  Brand new  "))
	press(m, "a")
	wantScreen(t, m, "OK: added S01")
	if got := item(t, root, "S01").Title; got != "Brand new" {
		t.Errorf("title = %q", got)
	}
}

func TestTui_Handoff_NoteIsOptional(t *testing.T) {
	root := example(t)
	// A review needs a slice to look at.
	for _, id := range []string{"S02", "S04"} {
		if _, err := ops.Promote(load(t, root), id, ops.PromoteOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	m := open(t, root)
	press(m, "h")
	wantScreen(t, m, "Handoff note, optional (Enter accepts, Esc cancels): ")
	press(m, "esc")
	wantScreen(t, m, "Info: cancelled")
	if item(t, root, "S04").Status != "started" {
		t.Fatal("a cancelled handoff wrote")
	}
	press(m, "h")
	typed(m, "ready now")
	press(m, "enter")
	wantScreen(t, m, "OK: S04 handed off for review")
	if item(t, root, "S04").Status != "review" {
		t.Fatalf("status = %s", item(t, root, "S04").Status)
	}
	entries := history(t, root)
	if last := entries[len(entries)-1]; last.Action != "handoff" || last.Note != "ready now" {
		t.Errorf("log entry = %+v", last)
	}
	press(m, "g")
	typed(m, "S02")
	press(m, "enter", "s", "h", "enter")
	if item(t, root, "S02").Status != "review" {
		t.Errorf("an empty handoff note did not hand off")
	}
}

func TestTui_Reject_NeedsAVerdict(t *testing.T) {
	root := newProject(t, "First")
	if _, err := ops.Promote(load(t, root), "S01", ops.PromoteOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := ops.Start(load(t, root), []string{"S01"}, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := ops.Handoff(load(t, root), []string{"S01"}, "", ""); err != nil {
		t.Fatal(err)
	}
	m := open(t, root)
	press(m, "x")
	wantScreen(t, m, "Reject verdict, required (Enter accepts, Esc cancels): ")
	press(m, "enter")
	wantScreen(t, m, "Info: cancelled")
	press(m, "x")
	typed(m, "tests fail")
	press(m, "enter")
	wantScreen(t, m, "OK: S01 rejected")
	it := item(t, root, "S01")
	if it.Status != "open" || len(it.RenderedNotes()) == 0 || !strings.Contains(strings.Join(it.RenderedNotes(), "\n"), "tests fail") {
		t.Errorf("status %s, notes %q", it.Status, it.RenderedNotes())
	}
}

func TestTui_Edit_NeedsAFocusedEntry(t *testing.T) {
	m := open(t, example(t))
	fakeEditor(t, m, func(string) (string, error) {
		t.Error("the editor ran")
		return "", nil
	})
	press(m, "e")
	wantScreen(t, m, "Info: select a field or section with tab, then press e")
}

func TestTui_Edit_WritesFieldsThroughOps(t *testing.T) {
	root := example(t)
	m := open(t, root)
	var initial string
	fakeEditor(t, m, func(text string) (string, error) {
		initial = text
		return "Renamed work", nil
	})
	press(m, "tab", "e")
	if initial != "Current work" {
		t.Errorf("editor opened with %q", initial)
	}
	if got := item(t, root, "S04").Title; got != "Renamed work" {
		t.Fatalf("title = %q", got)
	}
	wantScreen(t, m, "OK: updated title; press r to render", "title           Renamed work", "render stale")
	fakeEditor(t, m, saves("Renamed work"))
	press(m, "e")
	wantScreen(t, m, "Info: title unchanged")
	fakeEditor(t, m, func(string) (string, error) { return "", errors.New("exit status 1") })
	press(m, "e")
	wantScreen(t, m, "Error: exit status 1")
}

func TestTui_Edit_EveryFieldReachesItsStoredKey(t *testing.T) {
	root := example(t)
	m := openSized(t, root, 160, 60)
	press(m, "tab")
	edits := []struct{ name, value string }{
		{"title", "New title"}, {"size", "L"}, {"trees", "a, b ,, c"}, {"findings", "F1"},
		{"depends", "S02"}, {"importance", "3"}, {"urgency", "1"}, {"effort", "2"},
		{"short title", "Short one"}, {"release target", " v2 "}, {"wave", "4"}, {"flags", "x, y"},
	}
	for i, edit := range edits {
		if i > 0 {
			press(m, "j")
		}
		wantScreen(t, m, "> "+edit.name)
		fakeEditor(t, m, saves(edit.value))
		press(m, "e")
		wantScreen(t, m, "OK: updated "+edit.name)
	}
	it := item(t, root, "S04")
	if it.Title != "New title" || !slices.Equal(it.Trees, []string{"a", "b", "c"}) || it.PassKey != "v2" ||
		!slices.Equal(it.DependsOn, []string{"S02"}) || !slices.Equal(it.Flags, []string{"x", "y"}) ||
		it.Importance != 3 || it.Urgency != 1 || it.Effort == nil || *it.Effort != 2 || it.Wave == nil || *it.Wave != 4 {
		t.Errorf("item = %+v", it)
	}
	// The focused pane has scrolled to the cursor; tab shows it from the top.
	press(m, "tab")
	wantScreen(t, m, "size            L", "findings        F1", "short title     Short one", "trees           a, b, c")
	// The cursor is still on flags; step back to wave and clear it.
	press(m, "tab", "k")
	fakeEditor(t, m, saves("0"))
	press(m, "e")
	wantScreen(t, m, "Error: ")
	fakeEditor(t, m, saves(""))
	press(m, "e")
	if got := item(t, root, "S04").Wave; got != nil {
		t.Errorf("wave = %d, want cleared", *got)
	}
}

func TestTui_Edit_LeadBoundarySectionAndProse(t *testing.T) {
	root := newProject(t, "Only")
	if _, err := ops.Promote(load(t, root), "S01", ops.PromoteOptions{}); err != nil {
		t.Fatal(err)
	}
	sl, ok, err := load(t, root).Slices.Get("S01")
	if err != nil || !ok || len(sl.Sections) == 0 {
		t.Fatalf("no sections: %v %v", ok, err)
	}
	heading := sl.Sections[0].Heading
	m := openSized(t, root, 160, 60)
	press(m, "tab")
	toEntry := func(prefix string) {
		t.Helper()
		for range 40 {
			if strings.Contains(screen(m), "> "+prefix) {
				return
			}
			press(m, "j")
		}
		t.Fatalf("no entry %q:\n%s", prefix, screen(m))
	}
	toEntry("Lead")
	fakeEditor(t, m, saves("one\nstill one\n\n\ntwo\n"))
	press(m, "e")
	toEntry("Scope boundary")
	fakeEditor(t, m, saves("only this"))
	press(m, "e")
	toEntry("## " + heading)
	fakeEditor(t, m, saves("section body"))
	press(m, "e")
	wantScreen(t, m, "OK: updated "+heading+"; press r to render")
	sl, _, err = load(t, root).Slices.Get("S01")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sl.Lead, []string{"one\nstill one", "two"}) || sl.Boundary != "only this" || sl.Sections[0].Body != "section body" {
		t.Errorf("slice = %q / %q / %q", sl.Lead, sl.Boundary, sl.Sections[0].Body)
	}
	press(m, "tab", "j")
	fakeEditor(t, m, saves("New preamble"))
	press(m, "e")
	wantScreen(t, m, "OK: updated preamble; press r to render")
	if got := load(t, root).Index.Preamble; got != "New preamble" {
		t.Errorf("preamble = %q", got)
	}
}

func TestTui_Notes_AddEditAndRetract(t *testing.T) {
	root := newProject(t, "Only")
	m := openSized(t, root, 160, 60)
	press(m, "tab")
	for range 12 {
		press(m, "j")
	}
	wantScreen(t, m, "> + add a note")
	fakeEditor(t, m, saves("  "))
	press(m, "e")
	wantScreen(t, m, "Info: cancelled")
	fakeEditor(t, m, saves("first note"))
	press(m, "e")
	wantScreen(t, m, "OK: added note; press r to render")
	wantMarked(t, m, "first note")
	fakeEditor(t, m, saves("changed note"))
	press(m, "e")
	wantScreen(t, m, "OK: updated note; press r to render")
	wantMarked(t, m, "changed note")
	entries := len(history(t, root))
	fakeEditor(t, m, saves(""))
	press(m, "e")
	wantScreen(t, m, "Retract reason, required (Enter accepts, Esc cancels): ")
	press(m, "enter")
	wantScreen(t, m, "Info: cancelled")
	press(m, "e", "esc")
	if got := len(history(t, root)); got != entries {
		t.Fatalf("a cancelled retraction wrote history")
	}
	press(m, "e")
	typed(m, "wrong")
	press(m, "enter")
	wantScreen(t, m, "OK: note retracted; press r to render")
	it := item(t, root, "S01")
	if len(it.NoteRecords) != 1 || !it.NoteRecords[0].Retracted() {
		t.Fatalf("notes = %+v", it.NoteRecords)
	}
	log := history(t, root)
	if last := log[len(log)-1]; last.Action != "note-retract" {
		t.Errorf("log entry = %+v", last)
	}
	fakeEditor(t, m, saves(""))
	press(m, "e")
	wantScreen(t, m, "Error: note already retracted; nothing changed")
}

func TestTui_Add_CancelsOnAnEmptyTitle(t *testing.T) {
	root := newProject(t, "Only")
	m := open(t, root)
	fakeEditor(t, m, saves("   "))
	press(m, "a")
	wantScreen(t, m, "Info: cancelled")
	fakeEditor(t, m, saves(""))
	press(m, "a")
	wantScreen(t, m, "Info: new item unchanged")
	if got := order(t, root); len(got) != 1 {
		t.Errorf("order = %v", got)
	}
}

func TestTui_Add_DefaultEditorRemovesItsFile(t *testing.T) {
	root := newProject(t, "Only")
	m := open(t, root)
	var path string
	fakeEditor(t, m, saves("Second"))
	inner := m.exec
	m.exec = func(c *exec.Cmd, done tea.ExecCallback) tea.Cmd {
		path = c.Args[len(c.Args)-1]
		return inner(c, done)
	}
	press(m, "a")
	if path == "" || filepath.Ext(path) != ".md" {
		t.Fatalf("editor file = %q", path)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the editor file remains: %v", err)
	}
}

func TestTui_Render_StaleUntilRendered(t *testing.T) {
	root := example(t)
	if _, err := ops.Promote(load(t, root), "S04", ops.PromoteOptions{}); err != nil {
		t.Fatal(err)
	}
	m := open(t, root)
	press(m, "r")
	wantNoScreen(t, m, "render stale")
	press(m, "r")
	wantScreen(t, m, "Info: rendered 0 file(s)")
	press(m, "h", "enter")
	wantScreen(t, m, "render stale")
	press(m, "r")
	wantScreen(t, m, "OK: rendered ")
	wantNoScreen(t, m, "render stale", "rendered 0")
	diff := filepath.Join(root, store.DirName, store.RenderDirName, "ROADMAP.md")
	if err := os.WriteFile(diff, []byte("edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	press(m, "j", "k")
	wantNoScreen(t, m, "render stale")
}

func TestTui_Write_HealsAStaleRenderFirst(t *testing.T) {
	root := newProject(t, "First", "Second")
	m := open(t, root)
	press(m, "r")
	roadmap := filepath.Join(root, store.DirName, store.RenderDirName, "ROADMAP.md")
	if err := os.WriteFile(roadmap, []byte("conflicted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	press(m, "p")
	wantScreen(t, m, "OK: S01 parked; regenerated stale render files before this write: ROADMAP.md")
	data, err := os.ReadFile(roadmap)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) == "conflicted\n" {
		t.Error("the render was not regenerated")
	}
}

// A template with an unknown placeholder makes the heal fail: the write still
// happens and the status line carries a warning.
func TestTui_Write_WarnsWhenTheStaleRenderCannotBeHealed(t *testing.T) {
	root := newProject(t, "First", "Second")
	m := open(t, root)
	press(m, "r", "c")
	template := filepath.Join(root, store.DirName, store.TemplatesDirName, "roadmap.md")
	if err := os.MkdirAll(filepath.Dir(template), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(template, []byte("{{no_such_placeholder}}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	press(m, "J")
	if got := order(t, root); !slices.Equal(got, []string{"S02", "S01"}) {
		t.Fatalf("order = %v; the write must still happen", got)
	}
	wantScreen(t, m, "OK: S01 moved down; could not regenerate the stale render: ")
}

func TestTui_Write_KeepsAConcurrentChange(t *testing.T) {
	root := newProject(t, "First", "Second")
	m := open(t, root)
	// Another process adds an item while the view is open.
	addItem(t, root, "From outside", ops.AddOptions{})
	press(m, "d")
	if got := order(t, root); !slices.Equal(got, []string{"S01", "S02", "S03"}) {
		t.Fatalf("the write dropped an item: %v", got)
	}
	wantQueue(t, m, "S02", "S03")
}

func TestTui_Write_RefusedWhileLocked(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no flock, so the project lock never refuses a writer")
	}
	root := newProject(t, "First")
	m := open(t, root)
	release, err := store.ProjectLock(root, 1)
	if err != nil {
		t.Fatal(err)
	}
	press(m, "d")
	release()
	wantScreen(t, m, "Error: ", "lock")
	if item(t, root, "S01").Status != "open" {
		t.Fatal("wrote while another process held the lock")
	}
	press(m, "d")
	if item(t, root, "S01").Status != "done" {
		t.Fatal("the lock was not released after the refusal")
	}
}

func TestTui_Write_RefusedDuringAMerge(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	root := newProject(t, "First")
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	head := []byte("0123456789abcdef0123456789abcdef01234567\n")
	if err := os.WriteFile(filepath.Join(root, ".git", "MERGE_HEAD"), head, 0o644); err != nil {
		t.Fatal(err)
	}
	m := open(t, root)
	press(m, "d")
	wantScreen(t, m, "Error: Git merge in progress")
	if item(t, root, "S01").Status != "open" {
		t.Error("wrote during a merge")
	}
}

func TestTui_Edit_NonZeroExitChangesNothing(t *testing.T) {
	root := example(t)
	m := open(t, root)
	fakeEditor(t, m, func(string) (string, error) { return "", &exec.ExitError{} })
	press(m, "tab", "e")
	wantScreen(t, m, "Error: editor exited non-zero; nothing changed")
	if got := item(t, root, "S04").Title; got != "Current work" {
		t.Errorf("title = %q", got)
	}
}

func TestTui_Paste_FillsAnOpenPrompt(t *testing.T) {
	m := open(t, example(t))
	press(m, "/")
	m.Update(tea.PasteMsg{Content: "Fi\nnd"})
	wantQueue(t, m, "S02")
	wantScreen(t, m, "Esc cancels): Find")
	press(m, "esc", "c", "M")
	m.Update(tea.PasteMsg{Content: " 2x "})
	if got := line(m, "Move to position"); !strings.HasSuffix(got, "): 2") {
		t.Errorf("prompt = %q", got)
	}
}

func TestTui_Quit_CtrlCInAPrompt(t *testing.T) {
	m := open(t, example(t))
	press(m, "/")
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatal("ctrl+c did nothing")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Error("ctrl+c did not quit")
	}
}

func TestTui_Prompt_KeepsTheEndOfALongInput(t *testing.T) {
	m := open(t, example(t))
	press(m, "/")
	typed(m, strings.Repeat("a", 120)+"END")
	got := line(m, "END")
	if !strings.HasSuffix(got, "aaEND") || cellWidth(got) != 109 {
		t.Errorf("prompt is %d cells: %q", cellWidth(got), got)
	}
}

func TestTui_Detail_SaysWhyASliceCannotBeRead(t *testing.T) {
	root := newProject(t, "Only")
	if _, err := ops.Promote(load(t, root), "S01", ops.PromoteOptions{}); err != nil {
		t.Fatal(err)
	}
	path, err := load(t, root).SlicePath("S01")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("not json\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := openSized(t, root, 160, 60)
	wantScreen(t, m, "S01.json", "Notes")
	wantNoScreen(t, m, "(no slice yet")
}

func TestTui_Columns_FollowTheConfig(t *testing.T) {
	root := example(t)
	set(t, root, "S02", ops.Field{Key: "size", Value: "XL"})
	configSet(t, root, "tui.columns", `["score", "size"]`)
	m := open(t, root)
	if row := line(m, "S02   —"); !strings.Contains(row, "—       P:32 XL Find things") {
		t.Errorf("row = %q", row)
	}
}

func TestTui_View_NeedsAnInWorkOrReviewStatus(t *testing.T) {
	m := open(t, example(t))
	m.st.Config.StartedStatus, m.st.Config.ReviewingStatus, m.st.Config.ReviewStatus = "", "", ""
	press(m, "v")
	wantScreen(t, m, "Info: no in-work or review status is configured")
	wantNoScreen(t, m, "view=")
}

func TestTui_View_ColoursRowsSelectionAndFeedback(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	m := open(t, example(t))
	colour := newPalette(false)
	// drawn is the first line holding text, with its sequences.
	drawn := func(text string) string {
		for _, l := range strings.Split(m.View().Content, "\n") {
			if strings.Contains(escapes.ReplaceAllString(l, ""), text) {
				return l
			}
		}
		return ""
	}
	if l := drawn("S04   started"); !strings.HasPrefix(l, "\x1b[1;7m> ") {
		t.Errorf("focused selection = %q", l)
	}
	if l := drawn("S02   —"); !strings.Contains(l, colour.render("priority", "P:32")) {
		t.Errorf("high priority score = %q", l)
	}
	press(m, "j")
	if l := drawn("S04   started"); !strings.HasPrefix(l, "\x1b[36m") {
		t.Errorf("started row = %q", l)
	}
	press(m, "tab")
	if l := drawn("S02   —"); !strings.HasPrefix(l, "\x1b[1m> ") {
		t.Errorf("unfocused selection = %q", l)
	}
	press(m, "tab", "d")
	if l := drawn("OK: S02 done"); l != colour.render("success", "OK: S02 done") {
		t.Errorf("success feedback = %q", l)
	}
	press(m, "g")
	typed(m, "S99")
	press(m, "enter")
	if l := drawn("Error: "); l != colour.render("error", "Error: unknown item ID: S99") {
		t.Errorf("error feedback = %q", l)
	}
}

func TestTui_Scroll_KeepsTheCursorInView(t *testing.T) {
	root := example(t)
	m := openSized(t, root, 110, 14)
	press(m, "tab")
	for range 11 {
		press(m, "j")
	}
	wantScreen(t, m, "> flags")

	short := openSized(t, root, 110, 10)
	press(short, "o")
	for range 8 {
		press(short, "j")
	}
	wantScreen(t, short, "> effort")
	press(short, "esc", "f")
	for range 40 {
		press(short, "j")
	}
	wantScreen(t, short, "> [ ] flag")

	// Rows after the last selectable one still scroll into view.
	below := openSized(t, root, 110, 14)
	below.siblings = fixedSiblings
	below.refresh()
	wantNoScreen(t, below, "Elsewhere only")
	for range 20 {
		press(below, "j")
	}
	wantScreen(t, below, "Elsewhere only")
	for range 20 {
		press(below, "k")
	}
	if selected(below) != "S04" {
		t.Errorf("scrolling back selected %q", selected(below))
	}
}

func TestTui_Siblings_ShowWorkFromOtherWorktrees(t *testing.T) {
	m := open(t, example(t))
	m.siblings = fixedSiblings
	m.refresh()
	wantScreen(t, m, "─ only in a sibling ───", "S09  other  Elsewhere only", "wt:other")
	press(m, "j")
	if selected(m) != "S02" {
		t.Fatalf("selected = %q", selected(m))
	}
	wantScreen(t, m, "S02   review")
	for range 20 {
		press(m, "j")
	}
	wantScreen(t, m, "Elsewhere only")
	press(m, "/")
	typed(m, "zzz")
	wantScreen(t, m, "Elsewhere only")
}
