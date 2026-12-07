package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/ops"
)

func addRecord(t *testing.T, root, kind, title string) string {
	t.Helper()
	st := load(t, root)
	r, err := ops.CatalogAdd(st, kind, title, "", ops.IDFloor(st))
	if err != nil {
		t.Fatal(err)
	}
	return r.ID
}

func TestCatalog_ListsByKindActiveThenRetired(t *testing.T) {
	root := newProject(t, "Consumer")
	bounded := addRecord(t, root, "constraint", "Bounded")
	old := addRecord(t, root, "goal", "Old goal")
	current := addRecord(t, root, "goal", "Current goal")
	if _, err := ops.CatalogRetire(load(t, root), old, "replaced", ""); err != nil {
		t.Fatal(err)
	}
	m := open(t, root)
	press(m, "C")
	if got := heading(m); got != "Catalog: j/k or arrows choose, Space cite/uncite, C, q or Esc close" {
		t.Errorf("heading = %q", got)
	}
	wantBody(t, m,
		"Goals",
		"> [ ] "+current+"  Current goal",
		"  [ ] "+old+"  Old goal  retired",
		"Constraints",
		"  [ ] "+bounded+"  Bounded",
	)
	press(m, "j")
	wantScreen(t, m, "> [ ] "+old+"  Old goal  retired")
	press(m, "up")
	wantScreen(t, m, "> [ ] "+current+"  Current goal")
	press(m, "down", "j", "j", "j")
	wantScreen(t, m, "> [ ] "+bounded+"  Bounded")
	press(m, "k", "k", "k", "k")
	wantScreen(t, m, "> [ ] "+current+"  Current goal")
	for _, key := range []string{"C", "q", "esc"} {
		press(m, key)
		wantScreen(t, m, "> Queue")
		press(m, "C")
	}
}

func TestCatalog_LongList_KeepsTheSelectionVisible(t *testing.T) {
	root := newProject(t, "Consumer")
	var ids []string
	for n := range 15 {
		ids = append(ids, addRecord(t, root, "goal", "Goal "+strconv.Itoa(n)))
	}
	m := openSized(t, root, 100, 12)
	press(m, "C")
	for range 14 {
		press(m, "j")
	}
	wantScreen(t, m, "> [ ] "+ids[14]+"  Goal 14")
	for range 14 {
		press(m, "k")
	}
	wantScreen(t, m, "> [ ] "+ids[0]+"  Goal 0")
}

func TestCatalog_Space_CitesThenUncites(t *testing.T) {
	root := newProject(t, "Consumer")
	id := addRecord(t, root, "goal", "Keep it simple")
	// A slice file lists its cites, so citing makes the render stale.
	promote(t, root, "S01")
	m := open(t, root)
	press(m, "r")
	before := len(history(t, root))
	press(m, "C", "space")
	if got := item(t, root, "S01").Cites; !slices.Equal(got, []string{id}) {
		t.Errorf("cites = %v", got)
	}
	wantScreen(t, m, "> [x] "+id+"  Keep it simple", "OK: S01 cited "+id)
	press(m, "space")
	if got := item(t, root, "S01").Cites; len(got) != 0 {
		t.Errorf("cites = %v", got)
	}
	wantScreen(t, m, "> [ ] "+id+"  Keep it simple", "OK: S01 uncited "+id)
	// The render that the first toggle left stale was healed by the second.
	wantScreen(t, m, "regenerated stale render files before this write")
	var actions []string
	for _, e := range history(t, root)[before:] {
		actions = append(actions, e.Item+" "+e.Action)
	}
	if want := []string{"S01 cite", "S01 uncite"}; !slices.Equal(actions, want) {
		t.Errorf("history = %v, want %v", actions, want)
	}
	press(m, "q")
	wantNoScreen(t, m, "cited")
	wantScreen(t, m, "render stale")
}

func TestCatalog_Space_Refusals(t *testing.T) {
	root := newProject(t, "Consumer")
	if err := ops.EditProse(load(t, root), "preamble", "Context"); err != nil {
		t.Fatal(err)
	}
	m := open(t, root)
	press(m, "C")
	wantBody(t, m, "no catalog records")
	press(m, "space")
	wantScreen(t, m, "Info: no catalog records")
	press(m, "esc")

	addRecord(t, root, "goal", "Keep it simple")
	m = open(t, root)
	before := files(t, root)
	press(m, "j", "C", "space")
	wantScreen(t, m, "Info: selected row is not an item")
	wantUnchanged(t, root, before)
}

func TestCatalog_Space_RefusedDuringAMerge(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	root := newProject(t, "Consumer")
	addRecord(t, root, "goal", "Keep it simple")
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	m := open(t, root)
	// A locked write leaves the lock file behind, so make one first.
	press(m, "r")
	head := []byte("0123456789abcdef0123456789abcdef01234567\n")
	if err := os.WriteFile(filepath.Join(root, ".git", "MERGE_HEAD"), head, 0o644); err != nil {
		t.Fatal(err)
	}
	before := files(t, root)
	press(m, "C", "space")
	wantScreen(t, m, "Error: Git merge in progress")
	wantUnchanged(t, root, before)
}
