package ops

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// reloadSlice reads id's slice back from disk.
func reloadSlice(t *testing.T, root, id string) *model.Slice {
	t.Helper()
	sl, ok, err := load(t, root).Slices.Get(id)
	if err != nil || !ok {
		t.Fatalf("slice %s: ok %v, err %v", id, ok, err)
	}
	return sl
}

// TestEdit_Boundary_NotDuplicatedInSection: after promote --boundary, each
// edit --section H --text and --append on every configured section leaves
// the boundary unchanged, and no section body holds the marker (Python
// test_boundary.py:22).
func TestEdit_Boundary_NotDuplicatedInSection(t *testing.T) {
	root := itemsProject(t, []model.Item{item("S01", "Example")}, nil)
	st := load(t, root)
	marker := st.Config.Boundary
	boundary := marker + " other work."
	if _, err := Promote(st, "S01", PromoteOptions{Boundary: &boundary}); err != nil {
		t.Fatal(err)
	}
	if got := reloadSlice(t, root, "S01").Boundary; got != boundary {
		t.Fatalf("after promote: boundary %q; want %q", got, boundary)
	}
	for _, heading := range st.Config.Sections {
		for _, edit := range []struct {
			text   string
			append bool
		}{{"replacement", false}, {"addition", true}} {
			if _, err := EditSection(load(t, root), "S01", heading, edit.text, edit.append); err != nil {
				t.Fatalf("edit %s (append %v): %v", heading, edit.append, err)
			}
			if got := reloadSlice(t, root, "S01").Boundary; got != boundary {
				t.Fatalf("after edit %s (append %v): boundary %q; want %q", heading, edit.append, got, boundary)
			}
		}
	}
	sl := reloadSlice(t, root, "S01")
	for _, section := range sl.Sections {
		if strings.Contains(section.Body, marker) {
			t.Errorf("section %s holds the marker: %q", section.Heading, section.Body)
		}
		if section.Body != "replacement\n\naddition" {
			t.Errorf("section %s body %q; want %q", section.Heading, section.Body, "replacement\n\naddition")
		}
	}
	if len(sl.Sections) != len(st.Config.Sections) {
		t.Errorf("%d sections; want the %d configured", len(sl.Sections), len(st.Config.Sections))
	}
}

// TestPromoteKeepsFencedHashLine: a column-0 # line inside a fence in a source
// section is kept, so the stored body is the source body unchanged.
func TestPromoteKeepsFencedHashLine(t *testing.T) {
	root := itemsProject(t, []model.Item{item("S01", "Example")}, nil)
	body := "Run:\n\n```sh\n  ready_reason\n# ready_reason: a note\n\n```"
	source := "## Example\n\n### Check\n" + body + "\n"
	if _, err := Promote(load(t, root), "S01", PromoteOptions{Source: &source}); err != nil {
		t.Fatal(err)
	}
	for _, s := range reloadSlice(t, root, "S01").Sections {
		if s.Heading == "Check" {
			if s.Body != body {
				t.Errorf("Check body %q; want %q", s.Body, body)
			}
			return
		}
	}
	t.Error("no Check section")
}

// TestDecide_ClearsHoldFlags: with hold_flags ["needs-owner", "design"],
// decide adds one decision note and keeps only the flags that are not hold
// flags, on the item and its slice. An item with no hold flag is refused
// with code usage and gets no note (Python test_decide.py:33-54).
func TestDecide_ClearsHoldFlags(t *testing.T) {
	t.Setenv("SLICER_CLAIM_OWNER", "owner")
	held := item("S01", "Held")
	held.Flags = []string{"needs-owner", "keep", "design"}
	free := item("S02", "Free")
	free.Flags = []string{"keep"}
	root := itemsProject(t, []model.Item{held, free}, nil)
	config := filepath.Join(root, store.DirName, store.ConfigName)
	if err := os.WriteFile(config, []byte(`{"hold_flags": ["needs-owner", "design"]}`+"\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	if _, err := Promote(load(t, root), "S01", PromoteOptions{}); err != nil {
		t.Fatal(err)
	}

	if _, err := Decide(load(t, root), "S01", "  Use the smaller interface.\n"); err != nil {
		t.Fatal(err)
	}
	st := load(t, root)
	it := st.Index.Get("S01")
	if !slices.Equal(it.Flags, []string{"keep"}) {
		t.Errorf("item flags %q; want [keep]", it.Flags)
	}
	if len(it.NoteRecords) != 1 {
		t.Fatalf("%d notes; want 1", len(it.NoteRecords))
	}
	n := it.NoteRecords[0]
	if n.Kind != "decision" || !strings.HasSuffix(n.Text, "** — Use the smaller interface.") || n.By != "owner" {
		t.Errorf("note kind %q text %q by %q; want a decision note by owner", n.Kind, n.Text, n.By)
	}
	if got := reloadSlice(t, root, "S01").Flags; !slices.Equal(got, []string{"keep"}) {
		t.Errorf("slice flags %q; want [keep]", got)
	}
	if log := history(t, root); strings.Count(log, `"action": "decide"`) != 1 {
		t.Errorf("history has no single decide line:\n%s", log)
	}

	indexPath := filepath.Join(root, store.DirName, store.IndexName)
	before, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Decide(load(t, root), "S02", "Answer")
	wantCode(t, err, "usage")
	if !strings.Contains(err.Error(), "'needs-owner', 'design'") {
		t.Errorf("message %q does not name the hold flags", err.Error())
	}
	if notes := load(t, root).Index.Get("S02").NoteRecords; len(notes) != 0 {
		t.Errorf("refused decide added notes: %+v", notes)
	}
	if after, _ := os.ReadFile(indexPath); string(after) != string(before) {
		t.Errorf("refused decide changed index.json")
	}
}
