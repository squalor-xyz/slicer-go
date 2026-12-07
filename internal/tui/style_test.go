package tui

import (
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/config"
)

func TestStatusRole_FollowsTheConfiguredRoles(t *testing.T) {
	cfg := load(t, newProject(t)).Config
	for _, tc := range []struct {
		status  string
		blocked bool
		want    string
	}{
		{cfg.OpenStatus, false, "normal"},
		{cfg.OpenStatus, true, "blocked"},
		{cfg.StartedStatus, true, "blocked"},
		{cfg.StartedStatus, false, "started"},
		{cfg.ReviewingStatus, false, "started"},
		{cfg.DoneStatus, true, "done"},
		{cfg.ParkedStatus, false, "parked"},
		{cfg.ReviewStatus, false, "review"},
	} {
		if got := statusRole(tc.status, tc.blocked, cfg); got != tc.want {
			t.Errorf("statusRole(%q, %v) = %q, want %q", tc.status, tc.blocked, got, tc.want)
		}
	}
	if got := statusRole("", false, &config.Config{}); got != "normal" {
		t.Errorf("an unset role matched a blank status: %q", got)
	}
}

func TestPalette_ColourAndMonochrome(t *testing.T) {
	colour := newPalette(false)
	mono := newPalette(true)
	for role, code := range map[string]string{
		"heading": "36", "started": "36", "done": "32", "success": "32",
		"parked": "33", "blocked": "33", "priority": "33", "error": "31", "review": "35",
	} {
		got := colour.render(role, "x")
		if !strings.Contains(got, code+"m") {
			t.Errorf("%s = %q, want colour %s", role, got, code)
		}
		if strings.Contains(mono.render(role, "x"), code+"m") {
			t.Errorf("monochrome %s is coloured: %q", role, mono.render(role, "x"))
		}
	}
	for _, role := range []string{"heading", "field", "blocked", "priority", "error", "review"} {
		if got := mono.render(role, "x"); !strings.HasPrefix(got, "\x1b[1") {
			t.Errorf("monochrome %s = %q, want bold", role, got)
		}
	}
	if got := mono.render("dim", "x"); !strings.HasPrefix(got, "\x1b[2m") {
		t.Errorf("dim = %q", got)
	}
	for _, role := range []string{"normal", "started", "done", "parked", "success", "info"} {
		if got := mono.render(role, "x"); got != "x" {
			t.Errorf("monochrome %s = %q, want plain", role, got)
		}
	}
	for _, p := range []palette{colour, mono} {
		focused, inactive := p.selection(true, "x"), p.selection(false, "x")
		if focused != "\x1b[1;7mx\x1b[m" || inactive != "\x1b[1mx\x1b[m" {
			t.Errorf("selection = %q, %q", focused, inactive)
		}
	}
}

func TestPalette_NoColorEnvironment(t *testing.T) {
	root := example(t)
	t.Setenv("NO_COLOR", "")
	if got := open(t, root).View().Content; !strings.Contains(got, "36m") {
		t.Error("an empty NO_COLOR removed the colour")
	}
	t.Setenv("NO_COLOR", "1")
	got := open(t, root).View().Content
	for _, code := range []string{"31m", "32m", "33m", "35m", "36m"} {
		if strings.Contains(got, code) {
			t.Errorf("NO_COLOR frame has %s", code)
		}
	}
}

func TestClipped_CountsCellsAndReplacesControls(t *testing.T) {
	if got, want := clipped("界界é\t\nabcdef", 8), "界界é  a"; got != want {
		t.Errorf("clipped = %q, want %q", got, want)
	}
	if got := clipped("界界", 3); got != "界" {
		t.Errorf("a wide character was split: %q", got)
	}
	if got := clipped("́a\x1bb", 5); got != "a b" {
		t.Errorf("clipped = %q", got)
	}
	if got := clipped("abc", 0); got != "" {
		t.Errorf("clipped to nothing = %q", got)
	}
}
