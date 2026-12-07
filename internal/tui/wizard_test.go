package tui

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// fillItem answers every step of the wizard's current item, keeping the
// defaults after its title.
func fillItem(t *testing.T, root string, m *Model, title string) {
	t.Helper()
	typed(m, title)
	press(m, "enter")
	// The eight other fields, then one step per configured section.
	for range 8 + len(load(t, root).Config.Sections) {
		press(m, "enter")
	}
}

// reviewRow moves the wizard's review cursor to row n; it clamps at both ends.
func reviewRow(m *Model, n int) {
	for range 60 {
		press(m, "k")
	}
	for range n {
		press(m, "j")
	}
}

// saveDraft chooses Save roadmap, the review's last row.
func saveDraft(m *Model) {
	reviewRow(m, 60)
	press(m, "enter")
}

// replace clears the wizard's open field and types value.
func replace(m *Model, value string) {
	for range 40 {
		press(m, "backspace")
	}
	typed(m, value)
}

// TestWizard_InvalidAnswers_StayForCorrection: a refused answer keeps the
// wizard on its step, with the reason.
func TestWizard_InvalidAnswers_StayForCorrection(t *testing.T) {
	m := open(t, newProject(t))
	press(m, "w", "enter", "space", "enter")
	wantScreen(t, m, "Item 1 of 1", "Required; use this title", "An item title is required.")
	replace(m, "First")
	press(m, "enter", "enter", "enter", "enter")
	replace(m, "4")
	press(m, "enter")
	wantScreen(t, m, "Importance must be 1, 2 or 3.", "> 4_")
	replace(m, "1")
	press(m, "enter")
	wantNoScreen(t, m, "must be 1, 2 or 3")
	wantScreen(t, m, "Urgency")
	replace(m, "0")
	press(m, "enter")
	wantScreen(t, m, "Urgency must be 1, 2 or 3.")
	replace(m, "3")
	press(m, "enter", "enter", "enter", "9", "enter")
	wantScreen(t, m, "Effort must be 1, 2 or 3, or blank.", "> 9_")
}

// TestWizard_BackAndReview_KeepAnswers: Shift-Tab steps back across items, a
// row chosen from the review returns to it, and the save checks a field that
// was left unaccepted.
func TestWizard_BackAndReview_KeepAnswers(t *testing.T) {
	root := newProject(t)
	m := open(t, root)
	sections := load(t, root).Config.Sections
	press(m, "w", "enter")
	fillItem(t, root, m, "First")
	press(m, "y", "shift+tab")
	wantScreen(t, m, "Item 1 of 2", sections[len(sections)-1], "e: open $EDITOR")
	press(m, "enter")
	wantScreen(t, m, "Item 2 of 2", "Required; use this title")
	press(m, "shift+tab", "shift+tab")
	wantScreen(t, m, "Item 1 of 2", sections[len(sections)-2])
	for range len(sections) - 1 {
		press(m, "enter")
	}
	fillItem(t, root, m, "Second")
	press(m, "shift+tab")
	wantScreen(t, m, "Item 2 of 2", sections[len(sections)-1])
	press(m, "enter", "n")
	wantScreen(t, m, "> Roadmap heading: (unchanged)", "Item 1 · Title: First", "Item 2 · Title: Second")

	reviewRow(m, 2) // the first item's size
	press(m, "enter", "L", "enter")
	wantScreen(t, m, "Roadmap wizard · Review", "> Item 1 · Size: L")
	press(m, "enter", "shift+tab")
	wantScreen(t, m, "> Item 1 · Size: L")
	press(m, "shift+tab")
	wantScreen(t, m, "Add another item?")
	press(m, "n")
	reviewRow(m, 5) // importance
	press(m, "enter")
	replace(m, "7")
	press(m, "shift+tab")
	saveDraft(m)
	wantScreen(t, m, "Roadmap wizard", "Importance must be 1, 2 or 3.")
	if got := order(t, root); len(got) != 0 {
		t.Errorf("wrote %v", got)
	}
}

// TestWizard_Sections_TakeTheEditor: e on a section step opens the editor on
// the draft's body; a failing editor changes nothing.
func TestWizard_Sections_TakeTheEditor(t *testing.T) {
	root := newProject(t)
	m := open(t, root)
	press(m, "w", "enter", "T", "enter")
	for range 8 {
		press(m, "enter")
	}
	var seen []string
	fakeEditor(t, m, func(initial string) (string, error) {
		seen = append(seen, initial)
		return "Because.\nSecond line.", nil
	})
	press(m, "e")
	wantScreen(t, m, "Because.", "Second line.")
	fakeEditor(t, m, func(initial string) (string, error) {
		seen = append(seen, initial)
		return "", &exec.ExitError{}
	})
	press(m, "e")
	wantScreen(t, m, "Editor failed; section body unchanged. Press e to retry.", "Second line.")
	fakeEditor(t, m, func(string) (string, error) { return "", errors.New("boom") })
	press(m, "e")
	wantScreen(t, m, "Editor failed; body unchanged: boom", "Second line.")
	if !slices.Equal(seen, []string{"", "Because.\nSecond line."}) {
		t.Errorf("editor opened on %q", seen)
	}
	for range len(load(t, root).Config.Sections) {
		press(m, "enter")
	}
	press(m, "n")
	saveDraft(m)
	sl, ok, err := load(t, root).Slices.Get("S01")
	if err != nil || !ok {
		t.Fatalf("slice S01: found %v, %v", ok, err)
	}
	if got := sl.Sections[0].Body; got != "Because.\nSecond line." {
		t.Errorf("first section = %q", got)
	}
}

// TestWizard_Cancel_AsksOnlyAfterAnswers: Esc leaves an untouched wizard at
// once and asks before discarding answers; neither writes.
func TestWizard_Cancel_AsksOnlyAfterAnswers(t *testing.T) {
	root := newProject(t, "Existing")
	m := open(t, root)
	press(m, "w", "esc")
	wantNoScreen(t, m, "Roadmap wizard")
	wantScreen(t, m, "Info: wizard cancelled; nothing saved")
	press(m, "w", "H", "esc")
	wantScreen(t, m, "Discard all wizard answers?")
	press(m, "n")
	wantScreen(t, m, "Roadmap heading (optional)", "> H_")
	press(m, "esc", "esc")
	wantScreen(t, m, "> H_")
	press(m, "esc", "y")
	wantNoScreen(t, m, "Roadmap wizard")
	wantScreen(t, m, "Info: wizard cancelled; nothing saved")
	if got := order(t, root); !slices.Equal(got, []string{"S01"}) {
		t.Errorf("order = %v", got)
	}
}

// TestWizard_Offer_OnAnEmptyRoadmapAtLaunch: an empty roadmap offers the
// wizard, which can be declined; a roadmap with items does not.
func TestWizard_Offer_OnAnEmptyRoadmapAtLaunch(t *testing.T) {
	root := newProject(t)
	// launched is the model Run starts, sized as a terminal would size it.
	launched := func(root string) *Model {
		m, err := launch(root)
		if err != nil {
			t.Fatal(err)
		}
		m.Update(tea.WindowSizeMsg{Width: 110, Height: 30})
		return m
	}
	for _, key := range []string{"n", "b", "esc"} {
		m := launched(root)
		wantScreen(t, m, "Create a roadmap", "This roadmap has no items. Start the guided wizard?")
		press(m, key)
		wantNoScreen(t, m, "Create a roadmap")
		wantScreen(t, m, "No matching items")
	}
	for _, key := range []string{"w", "y", "enter"} {
		m := launched(root)
		press(m, key)
		wantScreen(t, m, "Roadmap wizard", "Roadmap heading (optional)")
	}
	wantNoScreen(t, launched(newProject(t, "Existing")), "Create a roadmap")
}

// TestWizard_Save_PrependsHeadingAndKeepsACommaTitle: the heading is
// prepended to the stored preamble without --force, and a draft title holding
// a comma is one dependency.
func TestWizard_Save_PrependsHeadingAndKeepsACommaTitle(t *testing.T) {
	root := newProject(t)
	if err := ops.EditProse(load(t, root), "preamble", "Stored prose"); err != nil {
		t.Fatal(err)
	}
	m := open(t, root)
	press(m, "w")
	m.Update(tea.PasteMsg{Content: "Plan"})
	press(m, "enter")
	fillItem(t, root, m, "Base, with comma")
	press(m, "y")
	typed(m, "Next")
	press(m, "enter")
	for range 6 {
		press(m, "enter")
	}
	typed(m, "Base, with comma")
	for range 2 + len(load(t, root).Config.Sections) {
		press(m, "enter")
	}
	press(m, "n")
	saveDraft(m)
	wantScreen(t, m, "OK: saved 2 item(s) and slices; rendered roadmap")
	st := load(t, root)
	if st.Index.Preamble != "# Plan\n\nStored prose" {
		t.Errorf("preamble = %q", st.Index.Preamble)
	}
	if got := item(t, root, "S02").DependsOn; !slices.Equal(got, []string{"S01"}) {
		t.Errorf("depends = %v", got)
	}
}

// TestWizard_Save_HistoryFailureClosesTheDraft: once the index is saved the
// draft is closed, so the same items are not added twice.
func TestWizard_Save_HistoryFailureClosesTheDraft(t *testing.T) {
	root := newProject(t)
	m := open(t, root)
	press(m, "w", "enter")
	fillItem(t, root, m, "Saved anyway")
	press(m, "n")
	// A directory where log.jsonl belongs makes the append fail.
	if err := os.Mkdir(filepath.Join(root, store.DirName, store.LogName), 0o777); err != nil {
		t.Fatal(err)
	}
	saveDraft(m)
	wantNoScreen(t, m, "Roadmap wizard")
	wantScreen(t, m, "Error: saved 1 item(s) and slices; items saved, but history could not be written")
	if got := order(t, root); !slices.Equal(got, []string{"S01"}) {
		t.Errorf("order = %v", got)
	}
}

// TestWizard_RefusedSave_RechecksTheRender: a refused save still regenerates a
// stale render under its lock, so the status line stops calling it stale.
func TestWizard_RefusedSave_RechecksTheRender(t *testing.T) {
	root := newProject(t, "Existing")
	press(open(t, root), "r")
	roadmap := filepath.Join(root, store.DirName, store.RenderDirName, "ROADMAP.md")
	if err := os.WriteFile(roadmap, []byte("conflicted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := open(t, root)
	wantScreen(t, m, "render stale")
	press(m, "w", "enter")
	fillItem(t, root, m, "Existing")
	press(m, "n")
	saveDraft(m)
	wantScreen(t, m, "Roadmap wizard", "already exists as S01")
	data, err := os.ReadFile(roadmap)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) == "conflicted\n" {
		t.Fatal("the render was not regenerated")
	}
	press(m, "esc", "y")
	wantScreen(t, m, "Info: wizard cancelled; nothing saved")
	wantNoScreen(t, m, "render stale")
}

// TestWizard_SmallTerminal_IgnoresKeys: with the draft off screen, neither a
// key nor a paste changes it, whichever side of the terminal is too small.
func TestWizard_SmallTerminal_IgnoresKeys(t *testing.T) {
	m := open(t, newProject(t))
	press(m, "w", "H")
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 8})
	wantScreen(t, m, "Resize to at least 80x10")
	press(m, "x", "esc", "y", "enter")
	for _, size := range []tea.WindowSizeMsg{{Width: 60, Height: 8}, {Width: 60, Height: 30}, {Width: 110, Height: 8}} {
		m.Update(size)
		m.Update(tea.PasteMsg{Content: "hidden"})
	}
	m.Update(tea.WindowSizeMsg{Width: 110, Height: 30})
	wantScreen(t, m, "Roadmap heading (optional)", "> H_")
}

// TestWizard_FinalSave_LocksAndReloads: the final save takes the project lock
// without waiting and applies to the state on disk, not the one the wizard
// opened with. A refusal keeps the draft and writes nothing.
func TestWizard_FinalSave_LocksAndReloads(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no flock, so the project lock never refuses a writer")
	}
	root := newProject(t, "Existing")
	m := open(t, root)
	// A search that would hide the new item: the save shows it all the same.
	press(m, "/")
	typed(m, "Existing")
	press(m, "enter", "w", "enter")
	fillItem(t, root, m, "New work")
	press(m, "n")
	wantScreen(t, m, "Roadmap wizard · Review", "Item 1 · Title: New work")
	// Another writer adds the same title after the wizard opened.
	addItem(t, root, "New work", ops.AddOptions{})

	release, err := store.ProjectLock(root, 1)
	if err != nil {
		t.Fatal(err)
	}
	saveDraft(m)
	release()
	wantScreen(t, m, "Roadmap wizard", "another slicer is writing this project")
	if got := order(t, root); !slices.Equal(got, []string{"S01", "S02"}) {
		t.Fatalf("wrote while another process held the lock: %v", got)
	}

	press(m, "enter")
	wantScreen(t, m, "Roadmap wizard", "already exists as S02")
	if got := order(t, root); !slices.Equal(got, []string{"S01", "S02"}) {
		t.Fatalf("wrote a refused draft: %v", got)
	}

	reviewRow(m, 1)
	press(m, "enter", "2", "enter")
	wantScreen(t, m, "Item 1 · Title: New work2")
	saveDraft(m)
	wantNoScreen(t, m, "Roadmap wizard", "render stale")
	wantScreen(t, m, "OK: saved 1 item(s) and slices; rendered roadmap")
	if got := order(t, root); !slices.Equal(got, []string{"S01", "S02", "S03"}) {
		t.Fatalf("order = %v", got)
	}
	if it := item(t, root, "S03"); it.Title != "New work2" || !it.HasSlice {
		t.Errorf("saved %q, has slice %v", it.Title, it.HasSlice)
	}
	if _, ok, err := load(t, root).Slices.Get("S03"); err != nil || !ok {
		t.Errorf("slice S03: found %v, %v", ok, err)
	}
	if got := selected(m); got != "S03" {
		t.Errorf("selected = %q, want the saved item", got)
	}
}
