package tui

import (
	"slices"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
)

// binding is one action of the normal view.
type binding struct {
	action string
	key    key.Binding
}

func bind(action, label, description string, keys ...string) binding {
	return binding{action, key.NewBinding(key.WithKeys(keys...), key.WithHelp(label, description))}
}

// bindings drive both the dispatch and the help overlay.
var bindings = []binding{
	bind("down", "j / Down", "Move down", "j", "down"),
	bind("up", "k / Up", "Move up", "k", "up"),
	bind("pane", "Tab", "Switch queue/detail pane; history takes focus to scroll", "tab"),
	bind("search", "/", "Search item IDs and titles; Enter accepts, Esc cancels", "/"),
	bind("filter", "f", "Filter items; Space toggles, Enter applies, Esc cancels", "f"),
	bind("view", "v", "Cycle the unfinished, in-work, and review queues", "v"),
	bind("board", "b", "Relay board: live slice-relay runs; j/k or arrows scroll, b, q or Esc closes", "b"),
	bind("mark", "m", "Toggle a session-only mark on the queue item", "m"),
	bind("request", "Q", "Compose a relay request for marked items or the selected slice", "Q"),
	bind("catalog", "C", "Catalog: j/k choose a record, Space cites or uncites; C, q or Esc closes", "C"),
	bind("roles", "R", "Relay role matrix; Enter recommends roles for the selected slice", "R"),
	bind("sort", "o", "Sort the view; j/k choose a field, Space flips direction, Enter applies", "o"),
	bind("clear", "c", "Clear search and all filters (show done and retired too)", "c"),
	bind("jump", "g", "Jump to ID; reveal hidden items by clearing restrictions", "g"),
	bind("help", "?", "Show help; j/k scroll, ? or Esc closes", "?"),
	bind("detail", "i", "Cycle the detail pane: details, dependencies, history (read-only; Tab then j/k or arrows scroll)", "i"),
	bind("edit", "e", "Edit selected detail field/section/note or prose (empty retracts a note)", "e"),
	bind("add", "a", "Add an item", "a"),
	bind("wizard", "w", "Create roadmap items with the guided wizard", "w"),
	bind("reorder_down", "J", "Reorder down (clear restrictions first)", "J"),
	bind("reorder_up", "K", "Reorder up (clear restrictions first)", "K"),
	bind("reorder_top", "T", "Move to top (clear restrictions first)", "T"),
	bind("move_to", "M", "Move to a position (clear restrictions first)", "M"),
	bind("start", "s", "Start item", "s"),
	bind("done", "d", "Mark item done", "d"),
	bind("handoff", "h", "Hand the item to review; the note is optional", "h"),
	bind("reject", "x", "Send a review back to open; a note is required", "x"),
	bind("release", "l", "Release the item's claim and keep its status", "l"),
	bind("park", "p", "Park item", "p"),
	bind("unpark", "u", "Reopen item", "u"),
	bind("promote", "n", "Promote item to a slice", "n"),
	bind("render", "r", "Render roadmap", "r"),
	bind("quit", "q / Esc", "Quit", "q", "esc"),
}

// keyAction is the action a key press names, or "".
func keyAction(msg tea.KeyPressMsg) string {
	for _, b := range bindings {
		if key.Matches(msg, b.key) {
			return b.action
		}
	}
	return ""
}

func helpLines() []string {
	var out []string
	for _, b := range bindings {
		h := b.key.Help()
		out = append(out, padRight(h.Key, 12)+" "+h.Desc)
	}
	return out
}

// shortcuts are the common actions in display order; their key labels come
// from the bindings.
var shortcuts = []struct {
	actions     []string
	description string
}{
	{[]string{"pane"}, "panes"}, {[]string{"edit"}, "edit"}, {[]string{"add"}, "add"},
	{[]string{"start"}, "start"}, {[]string{"done"}, "done"}, {[]string{"handoff"}, "handoff"},
	{[]string{"search"}, "search"}, {[]string{"filter"}, "filters"}, {[]string{"sort"}, "sort"},
	{[]string{"clear"}, "show all"}, {[]string{"jump"}, "jump"}, {[]string{"down", "up"}, "move"},
	{[]string{"help"}, "help"}, {[]string{"quit"}, "quit"}, {[]string{"view"}, "view"},
	{[]string{"board"}, "board"}, {[]string{"detail"}, "detail"},
}

func keyLabel(action string) string {
	i := slices.IndexFunc(bindings, func(b binding) bool { return b.action == action })
	label, _, _ := strings.Cut(bindings[i].key.Help().Key, " / ")
	return label
}

// shortcutLines packs whole hints into rows narrower than width.
func shortcutLines(width int) []string {
	var out []string
	for _, s := range shortcuts {
		labels := make([]string, len(s.actions))
		for i, action := range s.actions {
			labels[i] = keyLabel(action)
		}
		hint := strings.Join(labels, "/") + " " + s.description
		if n := len(out); n > 0 && cellWidth(out[n-1]+"  "+hint) < width {
			out[n-1] += "  " + hint
		} else {
			out = append(out, hint)
		}
	}
	return out
}
