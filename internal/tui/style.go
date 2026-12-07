package tui

// Terminal capabilities are kept apart from the meaning of the visual cues:
// the rest of the package names roles, and only this file names attributes.

import (
	"strings"
	"unicode"

	"charm.land/lipgloss/v2"

	"github.com/squalor-xyz/slicer-go/internal/config"
)

// minWidth and minHeight are the smallest terminal the view draws in.
const (
	minWidth  = 80
	minHeight = 10
)

// statusRole is the visual role of a status. A blocked item shows as blocked
// only while it is open or started.
func statusRole(status string, blocked bool, cfg *config.Config) string {
	if blocked && (status == cfg.OpenStatus || status == cfg.StartedStatus) {
		return "blocked"
	}
	for _, r := range []struct{ role, status string }{
		{"started", cfg.StartedStatus}, {"started", cfg.ReviewingStatus},
		{"done", cfg.DoneStatus}, {"parked", cfg.ParkedStatus},
		{"review", cfg.ReviewStatus},
	} {
		if r.status != "" && status == r.status {
			return r.role
		}
	}
	return "normal"
}

// palette maps each role to its style. A role it lacks is drawn plain.
type palette struct{ roles map[string]lipgloss.Style }

// newPalette is the colour palette, or the attributes-only one when mono.
func newPalette(mono bool) palette {
	bold := lipgloss.NewStyle().Bold(true)
	roles := map[string]lipgloss.Style{"dim": lipgloss.NewStyle().Faint(true)}
	for _, role := range []string{"heading", "field", "blocked", "priority", "error", "review"} {
		roles[role] = bold
	}
	if mono {
		return palette{roles}
	}
	// The ANSI colours, so the terminal's own theme decides the shades.
	for color, names := range map[string][]string{
		"6": {"heading", "started"},
		"2": {"done", "success"},
		"3": {"parked", "blocked", "priority"},
		"1": {"error"},
		"5": {"review"},
	} {
		for _, role := range names {
			style, ok := roles[role]
			if !ok {
				style = lipgloss.NewStyle()
			}
			roles[role] = style.Foreground(lipgloss.Color(color))
		}
	}
	return palette{roles}
}

func (p palette) render(role, text string) string {
	if style, ok := p.roles[role]; ok && text != "" {
		return style.Render(text)
	}
	return text
}

// selection is the style of a selected row: reverse in the focused pane,
// bold in the other.
func (p palette) selection(focused bool, text string) string {
	if text == "" {
		return ""
	}
	return lipgloss.NewStyle().Bold(true).Reverse(focused).Render(text)
}

// runeCells is the number of terminal cells one character takes.
func runeCells(r rune) int {
	if unicode.In(r, unicode.Mn, unicode.Me) {
		return 0
	}
	return lipgloss.Width(string(r))
}

// cellWidth is the number of terminal cells text takes.
func cellWidth(text string) int {
	n := 0
	for _, r := range text {
		n += runeCells(r)
	}
	return n
}

// clipped cuts text to width cells and replaces controls that could move the
// cursor.
func clipped(text string, width int) string {
	var out strings.Builder
	used := 0
	for _, r := range text {
		if unicode.In(r, unicode.C) || r == '\n' || r == '\r' || r == '\t' {
			r = ' '
		}
		size := runeCells(r)
		if used+size > width {
			break
		}
		if size == 0 && out.Len() == 0 {
			continue
		}
		out.WriteRune(r)
		used += size
	}
	return out.String()
}

// padRight pads text with spaces to width characters, as Python's `<` format
// does.
func padRight(text string, width int) string {
	if n := width - len([]rune(text)); n > 0 {
		return text + strings.Repeat(" ", n)
	}
	return text
}

// padLeft is padRight aligned to the right.
func padLeft(text string, width int) string {
	if n := width - len([]rune(text)); n > 0 {
		return strings.Repeat(" ", n) + text
	}
	return text
}
