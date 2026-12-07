package tui

import (
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/squalor-xyz/slicer-go/internal/config"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/ops"
	"github.com/squalor-xyz/slicer-go/internal/queries"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// newProject initialises a project holding one open item per title.
func newProject(t *testing.T, titles ...string) string {
	t.Helper()
	t.Setenv("SLICER_CLAIM_OWNER", "tester")
	root := t.TempDir()
	if _, err := ops.Init(root, ops.InitOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, title := range titles {
		addItem(t, root, title, ops.AddOptions{})
	}
	return root
}

func addItem(t *testing.T, root, title string, o ops.AddOptions) string {
	t.Helper()
	st := load(t, root)
	o.IDFloor = ops.IDFloor(st)
	it, err := ops.Add(st, title, o)
	if err != nil {
		t.Fatal(err)
	}
	return it.ID
}

// set writes fields of one item through ops.
func set(t *testing.T, root, id string, fields ...ops.Field) {
	t.Helper()
	if _, err := ops.SetFieldsMany(load(t, root), []string{id}, fields, nil, nil); err != nil {
		t.Fatal(err)
	}
}

func status(value string) ops.Field { return ops.Field{Key: "status", Value: value} }

// example is the Python TUI tests' roadmap: S01 done, S02 open, S03 parked
// and S04 started, with a preamble.
func example(t *testing.T) string {
	t.Helper()
	root := newProject(t, "Finished setup", "Search full title", "Deferred work", "Current work")
	set(t, root, "S01", status("done"), ops.Field{Key: "trees", Value: []string{"alpha"}},
		ops.Field{Key: "importance", Value: 3}, ops.Field{Key: "urgency", Value: 1})
	set(t, root, "S02", ops.Field{Key: "trees", Value: []string{"alpha", "beta"}},
		ops.Field{Key: "short_title", Value: "Find things"},
		ops.Field{Key: "importance", Value: 3}, ops.Field{Key: "urgency", Value: 2})
	set(t, root, "S03", status("parked"), ops.Field{Key: "trees", Value: []string{"beta"}},
		ops.Field{Key: "importance", Value: 1}, ops.Field{Key: "urgency", Value: 3})
	set(t, root, "S04", status("started"))
	if err := ops.EditProse(load(t, root), "preamble", "Project context"); err != nil {
		t.Fatal(err)
	}
	return root
}

// configSet changes one config key, as `slicer config set` does.
func configSet(t *testing.T, root, key, value string) {
	t.Helper()
	st := load(t, root)
	raw, err := st.ConfigRaw()
	if err != nil {
		t.Fatal(err)
	}
	if raw, err = config.Set(raw, key, value); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveConfigRaw(raw); err != nil {
		t.Fatal(err)
	}
}

func load(t *testing.T, root string) *store.State {
	t.Helper()
	st, err := store.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func item(t *testing.T, root, id string) *model.Item {
	t.Helper()
	it := load(t, root).Index.Get(id)
	if it == nil {
		t.Fatalf("no item %s", id)
	}
	return it
}

// fixedSiblings stands for the work of one sibling worktree: S02 handed to
// review there, and an item this checkout lacks.
func fixedSiblings(*store.State) (map[string][]queries.Sibling, []queries.SiblingOnly) {
	return map[string][]queries.Sibling{"S02": {{Worktree: "other", Status: "review"}}},
		[]queries.SiblingOnly{{ID: "S09", Title: "Elsewhere only", Worktree: "other", Status: "open"}}
}

// order is the stored queue order on disk.
func order(t *testing.T, root string) []string {
	t.Helper()
	var ids []string
	for _, it := range load(t, root).Index.Items {
		ids = append(ids, it.ID)
	}
	return ids
}

func history(t *testing.T, root string) []model.LogEntry {
	t.Helper()
	entries, err := load(t, root).History()
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

// open is a model on root sized as a terminal would size it.
func open(t *testing.T, root string) *Model {
	t.Helper()
	return openSized(t, root, 110, 30)
}

func openSized(t *testing.T, root string, width, height int) *Model {
	t.Helper()
	m, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	return m
}

// named are the keys that type no text.
var named = map[string]tea.Key{
	"enter":     {Code: tea.KeyEnter},
	"esc":       {Code: tea.KeyEscape},
	"tab":       {Code: tea.KeyTab},
	"shift+tab": {Code: tea.KeyTab, Mod: tea.ModShift},
	"up":        {Code: tea.KeyUp},
	"down":      {Code: tea.KeyDown},
	"backspace": {Code: tea.KeyBackspace},
	"space":     {Code: tea.KeySpace, Text: " "},
	// What a terminal that sends ^H for Backspace or LF for Enter produces.
	"ctrl+h": {Code: 'h', Mod: tea.ModCtrl},
	"ctrl+j": {Code: 'j', Mod: tea.ModCtrl},
}

// press sends each key to the model: a name from named, or one typed
// character. A command the model returns runs at once and its message goes
// back to the model, as the program would; the last such message is returned.
func press(m *Model, keys ...string) tea.Msg {
	var last tea.Msg
	for _, name := range keys {
		key, ok := named[name]
		if !ok {
			key = tea.Key{Code: []rune(name)[0], Text: name}
		}
		_, cmd := m.Update(tea.KeyPressMsg(key))
		last = nil
		if cmd != nil {
			last = cmd()
			m.Update(last)
		}
	}
	return last
}

// typed presses one key per character of text.
func typed(m *Model, text string) {
	for _, r := range text {
		if r == ' ' {
			press(m, "space")
			continue
		}
		press(m, string(r))
	}
}

// fakeEditor replaces the editor process: edit receives the file's initial
// text and returns what the user saved, or the editor's exit error.
func fakeEditor(t *testing.T, m *Model, edit func(initial string) (string, error)) {
	t.Helper()
	t.Setenv("EDITOR", "fake-editor --wait")
	m.exec = func(c *exec.Cmd, done tea.ExecCallback) tea.Cmd {
		return func() tea.Msg {
			if len(c.Args) != 3 || c.Args[0] != "fake-editor" || c.Args[1] != "--wait" {
				t.Errorf("editor arguments = %q", c.Args)
			}
			path := c.Args[len(c.Args)-1]
			initial, err := os.ReadFile(path)
			if err != nil {
				t.Error(err)
			}
			saved, err := edit(strings.TrimSuffix(string(initial), "\n"))
			if err == nil {
				if err := os.WriteFile(path, []byte(saved+"\n"), 0o600); err != nil {
					t.Error(err)
				}
			}
			return done(err)
		}
	}
}

// saves is an editor on which the user replaces the file with text.
func saves(text string) func(string) (string, error) {
	return func(string) (string, error) { return text, nil }
}

var escapes = regexp.MustCompile("\x1b\\[[0-9;:]*m")

// screen is the drawn frame without its colour and weight sequences.
func screen(m *Model) string { return escapes.ReplaceAllString(m.View().Content, "") }

func lines(m *Model) []string { return strings.Split(screen(m), "\n") }

// line is the first drawn line containing text, or "".
func line(m *Model, text string) string {
	for _, l := range lines(m) {
		if strings.Contains(l, text) {
			return l
		}
	}
	return ""
}

var queueID = regexp.MustCompile(`^[> ] +\d+[! ] (\S+)`)

// queue lists the item ids of the queue pane from the top.
func queue(m *Model) []string {
	var ids []string
	for _, l := range lines(m) {
		if found := queueID.FindStringSubmatch(l); found != nil {
			ids = append(ids, found[1])
		}
	}
	return ids
}

// selected is the id on the queue's selected row, or "" when no item is.
func selected(m *Model) string {
	for _, l := range lines(m) {
		if strings.HasPrefix(l, "> ") {
			if found := queueID.FindStringSubmatch(l); found != nil {
				return found[1]
			}
		}
	}
	return ""
}

// wantMarked fails unless a detail pane line holding text carries the cursor.
func wantMarked(t *testing.T, m *Model, text string) {
	t.Helper()
	for _, l := range lines(m) {
		if cells := []rune(l); len(cells) > m.width/2 {
			right := string(cells[m.width/2:])
			if strings.HasPrefix(right, "> ") && strings.Contains(right, text) {
				return
			}
		}
	}
	t.Errorf("no marked detail line holds %q:\n%s", text, screen(m))
}

func wantScreen(t *testing.T, m *Model, texts ...string) {
	t.Helper()
	drawn := screen(m)
	for _, text := range texts {
		if !strings.Contains(drawn, text) {
			t.Errorf("screen lacks %q:\n%s", text, drawn)
		}
	}
}

func wantNoScreen(t *testing.T, m *Model, texts ...string) {
	t.Helper()
	drawn := screen(m)
	for _, text := range texts {
		if strings.Contains(drawn, text) {
			t.Errorf("screen shows %q:\n%s", text, drawn)
		}
	}
}

func wantQueue(t *testing.T, m *Model, ids ...string) {
	t.Helper()
	if got := queue(m); !slices.Equal(got, ids) {
		t.Errorf("queue = %v, want %v:\n%s", got, ids, screen(m))
	}
}
