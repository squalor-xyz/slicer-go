package cli

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// The expected text in these tests is what the Python slicer prints for the
// same commands.

// lifecycleProject is a project whose items each have a slice file in the
// folder their status names.
func lifecycleProject(t *testing.T, items ...model.Item) string {
	t.Helper()
	root := trackProject(t, items...)
	for _, it := range items {
		if it.HasSlice {
			writeSlice(t, root, it)
		}
	}
	return root
}

func writeSlice(t *testing.T, root string, it model.Item) {
	t.Helper()
	b, err := jsonio.Encode((&model.Slice{ID: it.ID, Title: it.Title, Lead: []string{}, Notes: []string{},
		Sections: []model.Section{{Heading: "Why", Body: "w"}}}).ToDict())
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(root, store.DirName, store.SlicesDirName)
	if it.Status == "done" {
		folder = filepath.Join(folder, "done")
	}
	writeFile(t, filepath.Join(folder, it.ID+".json"), string(b))
}

func readIndex(t *testing.T, root string) *model.Index {
	t.Helper()
	ix, err := store.ReadIndex(root)
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func started(id string) model.Item {
	return model.Item{ID: id, Title: "T" + id, Status: "started", HasSlice: true, ClaimOwner: "kim",
		ClaimAt: "2026-01-01T00:00:00Z", Importance: 2, Urgency: 2, Attempts: 1}
}

// trackingNotice is the stderr line start prints for the files it wrote.
func trackingNotice(files ...string) string {
	return "slicer: expected tracking changes: " + strings.Join(files, ", ") + "\n"
}

// TestDone_MovesSliceToDoneDir: after `done S01` on a started item,
// .slicer/slices/S01.json is gone, .slicer/slices/done/S01.json exists and the
// index status is done; the claim is cleared and the history names the actor.
func TestDone_MovesSliceToDoneDir(t *testing.T) {
	root := lifecycleProject(t, started("S01"))
	code, out, errOut := run(t, "done", "S01", "--owner", "lee", "--note", "shipped", "--root", root)
	if code != 0 || out != "S01 -> done\n" || errOut != "" {
		t.Fatalf("done = %d, %q, %q", code, out, errOut)
	}
	slices := filepath.Join(root, store.DirName, store.SlicesDirName)
	if exists(filepath.Join(slices, "S01.json")) {
		t.Error(".slicer/slices/S01.json is still there")
	}
	if !exists(filepath.Join(slices, "done", "S01.json")) {
		t.Error(".slicer/slices/done/S01.json does not exist")
	}
	it := readIndex(t, root).Get("S01")
	if it.Status != "done" || it.ClaimOwner != "" {
		t.Errorf("index S01 = status %q, claim %q; want done, no claim", it.Status, it.ClaimOwner)
	}
	if h := history(t, root); !strings.Contains(h,
		`"item": "S01", "action": "status", "from": "started", "to": "done", "note": "shipped", "by": "lee"}`) {
		t.Errorf("history = %s", h)
	}
}

// TestHandoff_MissingReportNote_Refused: with handoff_requires_note_kind set
// and no note of that kind for the current attempt on S01, `handoff S01`
// exits 2 with code state and leaves the index, the slice and log.jsonl
// unchanged. A report note of an earlier attempt does not count.
func TestHandoff_MissingReportNote_Refused(t *testing.T) {
	it := started("S01")
	it.Attempts = 2
	it.NoteRecords = []model.NoteRecord{
		{ID: "n1", Kind: "report", Text: "**2026-01-01** — old", CreatedAt: "2026-01-01T00:00:00Z", Attempt: intp(1)},
		{ID: "n2", Kind: "", Text: "**2026-01-02** — plain", CreatedAt: "2026-01-02T00:00:00Z", Attempt: intp(2)},
	}
	root := lifecycleProject(t, it)
	dir := filepath.Join(root, store.DirName)
	writeFile(t, filepath.Join(dir, store.ConfigName), `{"handoff_requires_note_kind": "report"}`+"\n")
	writeFile(t, filepath.Join(dir, store.LogName), `{"when": "2026-01-01T00:00:00Z", "item": "S01", "action": "add", "from": "", "to": "open", "note": "TS01"}`+"\n")
	index := readFile(t, filepath.Join(dir, store.IndexName))
	slice := readFile(t, filepath.Join(dir, store.SlicesDirName, "S01.json"))
	log := readFile(t, filepath.Join(dir, store.LogName))

	code, out, errOut := run(t, "handoff", "S01", "--owner", "kim", "--json", "--render", "--root", root)
	message := "S01 needs a nonempty 'report' note for current attempt 2; run `slicer note S01 --kind report " +
		"--text \"Describe the verified outcome\" --render`. Nothing was changed."
	if code != 2 || errOut != "slicer: "+message+"\n" {
		t.Errorf("handoff = %d, %q; want 2, %q", code, errOut, message)
	}
	if !strings.Contains(out, `"code": "state"`) {
		t.Errorf("handoff --json = %s; want code state", out)
	}
	if readFile(t, filepath.Join(dir, store.IndexName)) != index {
		t.Error("the refused handoff changed index.json")
	}
	if readFile(t, filepath.Join(dir, store.SlicesDirName, "S01.json")) != slice {
		t.Error("the refused handoff changed the slice")
	}
	if readFile(t, filepath.Join(dir, store.LogName)) != log {
		t.Error("the refused handoff changed log.jsonl")
	}
	if exists(filepath.Join(dir, store.RenderDirName)) {
		t.Error("the refused handoff rendered")
	}

	// A nonempty report note for the current attempt lets it through.
	ix := readIndex(t, root)
	ix.Items[0].NoteRecords = append(ix.Items[0].NoteRecords, model.NoteRecord{ID: "n3", Kind: "report",
		Text: "**2026-01-03** — all green", CreatedAt: "2026-01-03T00:00:00Z", Attempt: intp(2)})
	if _, err := store.WriteIndex(root, ix); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := run(t, "handoff", "S01", "--owner", "kim", "--root", root); code != 0 ||
		out != "S01 -> review, unclaimed\n" {
		t.Errorf("handoff with a report = %d, %q, %q", code, out, errOut)
	}
}

// TestStart_ReportsTrackingRewrites: a start that only claims a started item
// writes that item's file and the history, so it prints the tracking line once
// on stderr, naming those two files and not the header, and stdout stays the
// item's JSON object. Repeating the start changes nothing and prints nothing.
func TestStart_ReportsTrackingRewrites(t *testing.T) {
	it := started("S01")
	it.ClaimOwner, it.ClaimAt = "", ""
	root := lifecycleProject(t, it)
	code, out, errOut := run(t, "start", "S01", "--owner", "lee", "--json", "--lean", "--root", root)
	if want := trackingNotice(".slicer/items/S01.json", ".slicer/log.jsonl"); code != 0 || errOut != want {
		t.Fatalf("start = %d, %q; want 0 and stderr %q", code, errOut, want)
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(out), &obj); err != nil || obj["id"] != "S01" {
		t.Errorf("stdout = %q; want only the JSON object of S01", out)
	}
	if code, _, errOut := run(t, "start", "S01", "--owner", "lee", "--root", root); code != 0 || errOut != "" {
		t.Errorf("repeated start = %d, %q; want no stderr", code, errOut)
	}
}

// TestStart_RenderStrict_ReportsStagedWrites: a start with --render --strict
// holds its writes until they commit, and the notice still names the item file
// and the history that the commit wrote.
func TestStart_RenderStrict_ReportsStagedWrites(t *testing.T) {
	it := started("S01")
	it.ClaimOwner, it.ClaimAt = "", ""
	root := lifecycleProject(t, it)
	code, _, errOut := run(t, "start", "S01", "--owner", "lee", "--render", "--strict", "--root", root)
	if want := trackingNotice(".slicer/items/S01.json", ".slicer/log.jsonl"); code != 0 || errOut != want {
		t.Errorf("start --render --strict = %d, %q; want 0 and stderr %q", code, errOut, want)
	}
}

// TestStart_RenderStrict_NamesSliceMove: a staged start that moves a done
// item's slice file back to the open folder names that file first, then the
// item file and the history that the commit wrote.
func TestStart_RenderStrict_NamesSliceMove(t *testing.T) {
	done := model.Item{ID: "S01", Title: "TS01", Status: "done", HasSlice: true, Importance: 2, Urgency: 2}
	root := lifecycleProject(t, done)
	code, _, errOut := run(t, "start", "S01", "--owner", "lee", "--render", "--strict", "--root", root)
	if want := trackingNotice(".slicer/slices/S01.json", ".slicer/items/S01.json", ".slicer/log.jsonl"); code != 0 || errOut != want {
		t.Errorf("start --render --strict of a done item = %d, %q; want 0 and stderr %q", code, errOut, want)
	}
}

// TestStart_ClaimsAndCountsAttempts: start moves open, later, parked and done
// items to started and claims them; only an open or later item counts a new
// attempt, and a done item's slice moves back to the open folder. A review
// item moves to reviewing. A started item without a claim is claimed; one
// with a claim is left as it is. Several ids print the tracking line once.
func TestStart_ClaimsAndCountsAttempts(t *testing.T) {
	item := func(id, status string) model.Item {
		return model.Item{ID: id, Title: "T" + id, Status: status, HasSlice: true, Importance: 2, Urgency: 2}
	}
	unclaimed := item("S06", "started")
	root := lifecycleProject(t, item("S01", "open"), item("S02", "later"), item("S03", "parked"),
		item("S04", "done"), item("S05", "review"), unclaimed, started("S07"))
	code, out, errOut := run(t, "start", "S01", "S02", "S03", "S04", "S05", "S06", "S07", "S01",
		"--owner", "lee", "--note", "go", "--root", root)
	want := "S01 -> started\nS02 -> started\nS03 -> started\nS04 -> started\nS05 -> reviewing\nS06 -> started\nS07 -> started\n"
	wantNotice := trackingNotice(".slicer/slices/S04.json", ".slicer/items/S01.json", ".slicer/items/S02.json",
		".slicer/items/S03.json", ".slicer/items/S04.json", ".slicer/items/S05.json", ".slicer/items/S06.json",
		".slicer/log.jsonl")
	if code != 0 || out != want || errOut != wantNotice {
		t.Fatalf("start = %d, %q, %q; want %q", code, out, errOut, want)
	}
	ix := readIndex(t, root)
	for id, attempts := range map[string]int{"S01": 1, "S02": 1, "S03": 0, "S04": 0, "S05": 0, "S06": 0, "S07": 1} {
		if got := ix.Get(id).Attempts; got != attempts {
			t.Errorf("%s attempts = %d, want %d", id, got, attempts)
		}
	}
	for _, id := range []string{"S01", "S02", "S03", "S04", "S05", "S06"} {
		if ix.Get(id).ClaimOwner != "lee" {
			t.Errorf("%s claim = %q, want lee", id, ix.Get(id).ClaimOwner)
		}
	}
	if ix.Get("S07").ClaimOwner != "kim" {
		t.Errorf("S07's claim by kim was replaced by %q", ix.Get("S07").ClaimOwner)
	}
	slices := filepath.Join(root, store.DirName, store.SlicesDirName)
	if !exists(filepath.Join(slices, "S04.json")) || exists(filepath.Join(slices, "done", "S04.json")) {
		t.Error("S04's slice did not move back to the open folder")
	}
	h := history(t, root)
	for _, line := range []string{
		`"item": "S01", "action": "status", "from": "open", "to": "started", "note": "go", "by": "lee"}`,
		`"item": "S04", "action": "status", "from": "done", "to": "started", "note": "go", "by": "lee"}`,
		`"item": "S05", "action": "status", "from": "review", "to": "reviewing", "note": "go", "by": "lee"}`,
		`"item": "S06", "action": "claim", "from": "", "to": "lee", "note": "go", "by": "lee"}`,
	} {
		if !strings.Contains(h, line) {
			t.Errorf("history lacks %s:\n%s", line, h)
		}
	}
	if strings.Contains(h, `"item": "S07"`) {
		t.Errorf("a start that changed nothing was recorded:\n%s", h)
	}
	if strings.Count(h, `"item": "S01"`) != 1 {
		t.Errorf("a repeated id was started twice:\n%s", h)
	}
	if code, _, errOut := run(t, "start", "S01", "S99", "--owner", "lee", "--root", root); code != 2 ||
		errOut != "slicer: no such item: S99\n" {
		t.Errorf("start S99 = %d, %q", code, errOut)
	}
}

// TestStart_SiblingClaim_WarnsOnStderr: start still claims locally when a
// sibling worktree or branch names the id, and warns on stderr with every
// such name, sorted, after the tracking line; an id nothing else names gets
// only the tracking line.
func TestStart_SiblingClaim_WarnsOnStderr(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(parent, "main")
	if err := os.MkdirAll(main, 0o777); err != nil {
		t.Fatal(err)
	}
	gitT(t, main, "init", "-q", "-b", "main")
	gitT(t, main, "commit", "-q", "--allow-empty", "-m", "init")
	sibling := filepath.Join(parent, "wt-S01")
	gitT(t, main, "worktree", "add", "-q", "-b", "S01", sibling)
	writeProject(t, main,
		model.Item{ID: "S01", Title: "One", Status: "open", Importance: 2, Urgency: 2},
		model.Item{ID: "S02", Title: "Two", Status: "open", Importance: 2, Urgency: 2})

	code, out, errOut := run(t, "start", "S01", "--owner", "lee", "--root", main)
	want := trackingNotice(".slicer/items/S01.json", ".slicer/log.jsonl") +
		"slicer: S01 is also named by branch S01, worktree " + sibling + "\n"
	if code != 0 || out != "S01 -> started\n" || errOut != want {
		t.Errorf("start S01 = %d, %q, %q; want 0, %q, %q", code, out, errOut, "S01 -> started\n", want)
	}
	if it := readIndex(t, main).Items[0]; it.Status != "started" || it.ClaimOwner != "lee" {
		t.Errorf("S01 = %q claimed by %q; want started claimed by lee", it.Status, it.ClaimOwner)
	}
	if code, out, errOut := run(t, "start", "S02", "--owner", "lee", "--root", main); code != 0 ||
		out != "S02 -> started\n" || errOut != trackingNotice(".slicer/items/S02.json", ".slicer/log.jsonl") {
		t.Errorf("start S02 = %d, %q, %q; want only the tracking line", code, out, errOut)
	}
}

// TestStart_ChangelogStep_WarnsOnStderr: with changelog_path set, start claims
// an item whose slice lacks its own changelog add step, or opts out of the
// entry, and warns on stderr with that one line, once per id. A slice with the
// step writes nothing, and so does a refused start.
func TestStart_ChangelogStep_WarnsOnStderr(t *testing.T) {
	// S142: a start that changes a claim first names the tracking files it wrote.
	const tracking = "slicer: expected tracking changes: .slicer/items/S01.json, .slicer/log.jsonl\n"
	const missing = tracking + "warn: S01 / Implement: no `slicer changelog add S01` line, but changelog_path is set; this project needs " +
		"landed-changed/S01.md, so add that line with the entry text\n"
	const optOut = tracking + "warn: S01 / Why: the spec says it has no changelog entry, but changelog_path is set; this project needs " +
		"landed-changed/S01.md (written by slicer changelog add S01)\n"
	project := func(sections ...model.Section) string {
		root := trackProject(t, model.Item{ID: "S01", Title: "One", Status: "open", HasSlice: true, Importance: 2, Urgency: 2})
		writeFile(t, filepath.Join(root, store.DirName, store.ConfigName), `{"changelog_path": "CHANGELOG.md"}`+"\n")
		b, err := jsonio.Encode((&model.Slice{ID: "S01", Title: "One", Lead: []string{}, Notes: []string{}, Sections: sections}).ToDict())
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(root, store.DirName, store.SlicesDirName, "S01.json"), string(b))
		return root
	}

	root := project(model.Section{Heading: "Implement", Body: "do"})
	code, out, errOut := run(t, "start", "S01", "--owner", "lee", "--root", root)
	if code != 0 || out != "S01 -> started\n" || errOut != missing {
		t.Errorf("start without the step = %d, %q, %q; want 0, the started line, %q", code, out, errOut, missing)
	}
	if it := readIndex(t, root).Get("S01"); it.Status != "started" || it.ClaimOwner != "lee" {
		t.Errorf("S01 = %q claimed by %q; want started, claimed by lee", it.Status, it.ClaimOwner)
	}

	root = project(model.Section{Heading: "Implement", Body: "do"})
	if code, out, errOut := run(t, "start", "S01", "S01", "--owner", "lee", "--root", root); code != 0 ||
		out != "S01 -> started\n" || errOut != missing {
		t.Errorf("start S01 twice = %d, %q, %q; want the warning once", code, out, errOut)
	}

	root = project(model.Section{Heading: "Why", Body: "This slice needs no changelog entry."}, model.Section{Heading: "Implement", Body: "do"})
	if code, _, errOut := run(t, "start", "S01", "--owner", "lee", "--root", root); code != 0 || errOut != optOut {
		t.Errorf("start that opts out = %d, %q; want %q", code, errOut, optOut)
	}

	root = project(model.Section{Heading: "Implement", Body: "- CHANGELOG.md: add a line\nslicer changelog add S01 --text 'x'"})
	if code, out, errOut := run(t, "start", "S01", "--owner", "lee", "--root", root); code != 0 ||
		out != "S01 -> started\n" || errOut != tracking {
		t.Errorf("start with the step = %d, %q, %q; want no warning", code, out, errOut)
	}

	root = project(model.Section{Heading: "Implement", Body: "do"})
	if code, out, errOut := run(t, "start", "S01", "S99", "--owner", "lee", "--root", root); code != 2 ||
		out != "" || errOut != "slicer: no such item: S99\n" {
		t.Errorf("start S01 S99 = %d, %q, %q; want the refusal and no warning", code, out, errOut)
	}

	// A slice the step check cannot read is a warn line: the start has already claimed the item.
	root = project(model.Section{Heading: "Implement", Body: "do"})
	writeFile(t, filepath.Join(root, store.DirName, store.SlicesDirName, "S01.json"), "{bad")
	if code, out, errOut := run(t, "start", "S01", "--owner", "lee", "--root", root); code != 0 ||
		out != "S01 -> started\n" || !strings.HasPrefix(errOut, tracking+"warn: changelog step not checked: ") {
		t.Errorf("start with an unreadable slice = %d, %q, %q; want 0, the started line and a warn line", code, out, errOut)
	}
	if it := readIndex(t, root).Get("S01"); it.Status != "started" || it.ClaimOwner != "lee" {
		t.Errorf("S01 = %q claimed by %q; want started, claimed by lee", it.Status, it.ClaimOwner)
	}
}

// TestRelease_ClearsClaim: release clears a claim without changing status and
// records who it was; an unclaimed item is left alone. JSON is one object
// for one id and an array for several.
func TestRelease_ClearsClaim(t *testing.T) {
	root := lifecycleProject(t, started("S01"), model.Item{ID: "S02", Title: "TS02", Status: "open", Importance: 2, Urgency: 2})
	code, out, _ := run(t, "release", "S01", "--owner", "lee", "--root", root)
	if code != 0 || out != "S01 released\n" {
		t.Errorf("release = %d, %q", code, out)
	}
	it := readIndex(t, root).Get("S01")
	if it.Status != "started" || it.ClaimOwner != "" {
		t.Errorf("S01 = %q, claim %q", it.Status, it.ClaimOwner)
	}
	if h := history(t, root); !strings.Contains(h, `"item": "S01", "action": "release", "from": "kim", "to": "", "note": "", "by": "lee"}`) {
		t.Errorf("history = %s", h)
	}
	before := history(t, root)
	code, out, _ = run(t, "release", "S01", "S02", "--owner", "lee", "--json", "--lean", "--root", root)
	if code != 0 || !strings.HasPrefix(out, `[{"id":"S01"`) || history(t, root) != before {
		t.Errorf("release of unclaimed items = %d, %q; history changed: %v", code, out, history(t, root) != before)
	}
}

// TestHandoff_ToReview: handoff moves started work to review, clears the
// claim and records it with the note.
func TestHandoff_ToReview(t *testing.T) {
	root := lifecycleProject(t, started("S01"))
	code, out, errOut := run(t, "handoff", "S01", "--owner", "kim", "--note", "ready", "--root", root)
	if code != 0 || out != "S01 -> review, unclaimed\n" || errOut != "" {
		t.Fatalf("handoff = %d, %q, %q", code, out, errOut)
	}
	if it := readIndex(t, root).Get("S01"); it.Status != "review" || it.ClaimOwner != "" {
		t.Errorf("S01 = %q, claim %q", it.Status, it.ClaimOwner)
	}
	if h := history(t, root); !strings.Contains(h,
		`"item": "S01", "action": "handoff", "from": "started", "to": "review", "note": "ready; claim kim cleared", "by": "kim"}`) {
		t.Errorf("history = %s", h)
	}
}

// TestHandoff_Refusals: work that is not started, already being reviewed or
// has no slice is refused together, with code state, and nothing changes.
func TestHandoff_Refusals(t *testing.T) {
	noSlice := started("S01")
	noSlice.HasSlice = false
	reviewing := started("S03")
	reviewing.Status = "reviewing"
	root := lifecycleProject(t, noSlice, model.Item{ID: "S02", Title: "TS02", Status: "open", HasSlice: true, Importance: 2, Urgency: 2}, reviewing)
	index := readFile(t, filepath.Join(root, store.DirName, store.IndexName))
	code, out, errOut := run(t, "handoff", "S01", "S02", "S03", "--owner", "kim", "--json", "--root", root)
	want := "S01 has no slice to review; run `slicer promote S01` first; " +
		"S02 is '—', not started; only started work can be handed off (run `slicer start S02` first); " +
		"S03 is already being reviewed; finish it with `slicer done S03`, or send it back with `slicer set S03 --status started`. " +
		"Nothing was changed."
	if code != 2 || errOut != "slicer: "+want+"\n" || !strings.Contains(out, `"code": "state"`) {
		t.Errorf("handoff = %d, %q, %q; want %q", code, out, errOut, want)
	}
	if readFile(t, filepath.Join(root, store.DirName, store.IndexName)) != index {
		t.Error("a refused handoff changed the index")
	}
}

// TestSlivers_OpenRefused: a parent cannot be marked done or handed off while
// a sliver is unfinished, unless the call names it (code slivers_open).
func TestSlivers_OpenRefused(t *testing.T) {
	sliver := func(id string) model.Item {
		return model.Item{ID: id, Title: "T" + id, Status: "open", Parent: "S01", Importance: 2, Urgency: 2}
	}
	root := lifecycleProject(t, started("S01"), sliver("S02"), sliver("S03"))
	code, out, errOut := run(t, "done", "S01", "--owner", "kim", "--json", "--root", root)
	want := "S01 cannot be marked done while its slivers are unfinished: S02 (open), S03 (open); " +
		"finish them first with `slicer done S02 S03`, or name them in this call. Nothing was changed."
	if code != 2 || errOut != "slicer: "+want+"\n" || !strings.Contains(out, `"code": "slivers_open"`) {
		t.Errorf("done = %d, %q, %q", code, out, errOut)
	}
	code, _, errOut = run(t, "handoff", "S01", "--owner", "kim", "--root", root)
	want = "S01 cannot be handed off while its slivers are unfinished: S02 (open), S03 (open); " +
		"hand them off first with `slicer handoff S02 S03`, or name them in this call. Nothing was changed."
	if code != 2 || errOut != "slicer: "+want+"\n" {
		t.Errorf("handoff = %d, %q", code, errOut)
	}
	if code, out, errOut := run(t, "done", "S01", "S02", "S03", "--owner", "kim", "--root", root); code != 0 ||
		out != "S01 -> done\nS02 -> done\nS03 -> done\n" {
		t.Errorf("done with slivers named = %d, %q, %q", code, out, errOut)
	}
}

// TestReject_SendsBack: reject moves review work back with a verdict note
// for the current attempt and clears the claim; --to names another queue.
func TestReject_SendsBack(t *testing.T) {
	reviewing := started("S01")
	reviewing.Status = "reviewing"
	root := lifecycleProject(t, reviewing, model.Item{ID: "S02", Title: "TS02", Status: "review", HasSlice: true, Importance: 2, Urgency: 2})
	code, out, errOut := run(t, "reject", "S01", "--note", "VERDICT: FAIL", "--owner", "rev", "--root", root)
	if code != 0 || out != "S01 -> —, unclaimed\n" || errOut != "" {
		t.Fatalf("reject = %d, %q, %q", code, out, errOut)
	}
	it := readIndex(t, root).Get("S01")
	if it.Status != "open" || it.ClaimOwner != "" || len(it.NoteRecords) != 1 {
		t.Fatalf("S01 = %+v", it)
	}
	n := it.NoteRecords[0]
	if !strings.HasSuffix(n.Text, " — VERDICT: FAIL") || !strings.HasPrefix(n.Text, "**") || n.By != "rev" ||
		n.Attempt == nil || *n.Attempt != 1 || n.Kind != "" || len(n.ID) != 36 || n.CreatedAt == "" {
		t.Errorf("note = %+v", n)
	}
	if h := history(t, root); !strings.Contains(h,
		`"item": "S01", "action": "reject", "from": "reviewing", "to": "open", "note": "VERDICT: FAIL", "by": "rev"}`) {
		t.Errorf("history = %s", h)
	}
	if code, out, _ := run(t, "reject", "S02", "--note", "later", "--to", "parked", "--owner", "rev", "--root", root); code != 0 ||
		out != "S02 -> parked, unclaimed\n" {
		t.Errorf("reject --to parked = %d, %q", code, out)
	}
	if code, _, errOut := run(t, "reject", "S02", "--note", "x", "--to", "done", "--root", root); code != 2 ||
		errOut != "slicer: cannot reject to 'done'; choose one of ['later', 'open', 'parked']\n" {
		t.Errorf("reject --to done = %d, %q", code, errOut)
	}
	if code, _, errOut := run(t, "reject", "S02", "--note", " ", "--root", root); code != 2 ||
		errOut != "slicer: a reject needs a verdict; pass --note\n" {
		t.Errorf("reject without a verdict = %d, %q", code, errOut)
	}
	if code, _, errOut := run(t, "reject", "S01", "--note", "x", "--root", root); code != 2 ||
		errOut != "slicer: S01 is '—', not in review; only review work can be rejected. Nothing was changed.\n" {
		t.Errorf("reject of open work = %d, %q", code, errOut)
	}
}

// TestPark_Unpark: park sets an item aside and keeps its claim; unpark
// returns it to open. A no-op changes and records nothing.
func TestPark_Unpark(t *testing.T) {
	root := lifecycleProject(t, started("S01"))
	if code, out, _ := run(t, "park", "S01", "--note", "later", "--root", root); code != 0 || out != "S01 -> parked\n" {
		t.Errorf("park = %d, %q", code, out)
	}
	if it := readIndex(t, root).Get("S01"); it.Status != "parked" || it.ClaimOwner != "kim" {
		t.Errorf("parked S01 = %q, claim %q", it.Status, it.ClaimOwner)
	}
	if h := history(t, root); !strings.Contains(h, `"item": "S01", "action": "status", "from": "started", "to": "parked", "note": "later"}`) {
		t.Errorf("history = %s", h)
	}
	before := history(t, root)
	run(t, "park", "S01", "--root", root)
	if history(t, root) != before {
		t.Error("parking a parked item was recorded")
	}
	if code, out, _ := run(t, "unpark", "S01", "--root", root); code != 0 || out != "S01 -> —\n" {
		t.Errorf("unpark = %d, %q", code, out)
	}
	if h := history(t, root); !strings.Contains(h, `"item": "S01", "action": "status", "from": "parked", "to": "open", "note": ""}`) {
		t.Errorf("history = %s", h)
	}
}

// TestStart_KeepsExistingClaim: start claims only an unclaimed item. A
// parked item claimed by kim moves to started and stays kim's; a claimed
// review item moves to reviewing and stays kim's. Both record the status
// change by the actor, and the tracking line is printed.
func TestStart_KeepsExistingClaim(t *testing.T) {
	parked := started("S01")
	parked.Status = "parked"
	review := started("S02")
	review.Status = "review"
	root := lifecycleProject(t, parked, review)
	code, out, errOut := run(t, "start", "S01", "S02", "--owner", "lee", "--note", "go", "--root", root)
	if code != 0 || out != "S01 -> started\nS02 -> reviewing\n" ||
		errOut != trackingNotice(".slicer/items/S01.json", ".slicer/items/S02.json", ".slicer/log.jsonl") {
		t.Fatalf("start = %d, %q, %q", code, out, errOut)
	}
	ix := readIndex(t, root)
	for id, status := range map[string]string{"S01": "started", "S02": "reviewing"} {
		if it := ix.Get(id); it.Status != status || it.ClaimOwner != "kim" {
			t.Errorf("%s = %q claimed by %q; want %s claimed by kim", id, it.Status, it.ClaimOwner, status)
		}
	}
	h := history(t, root)
	for _, line := range []string{
		`"item": "S01", "action": "status", "from": "parked", "to": "started", "note": "go", "by": "lee"}`,
		`"item": "S02", "action": "status", "from": "review", "to": "reviewing", "note": "go", "by": "lee"}`,
	} {
		if !strings.Contains(h, line) {
			t.Errorf("history lacks %s:\n%s", line, h)
		}
	}
}

// TestStart_FromReview_NoReviewingStatus_CountsNoAttempt: in a project with
// no reviewing status, start moves a review item to started without
// counting a new attempt, as Python's _fresh_implementation_start.
func TestStart_FromReview_NoReviewingStatus_CountsNoAttempt(t *testing.T) {
	review := started("S01")
	review.Status = "review"
	review.ClaimOwner, review.ClaimAt = "", ""
	root := lifecycleProject(t, review)
	writeFile(t, filepath.Join(root, store.DirName, store.ConfigName), `{"reviewing_status": ""}`+"\n")
	code, out, errOut := run(t, "start", "S01", "--owner", "lee", "--root", root)
	if code != 0 || out != "S01 -> started\n" || errOut != trackingNotice(".slicer/items/S01.json", ".slicer/log.jsonl") {
		t.Fatalf("start = %d, %q, %q", code, out, errOut)
	}
	if it := readIndex(t, root).Get("S01"); it.Status != "started" || it.Attempts != 1 || it.ClaimOwner != "lee" {
		t.Errorf("S01 = %q, attempts %d, claim %q; want started, 1, lee", it.Status, it.Attempts, it.ClaimOwner)
	}
}

// TestHandoff_ReviewWork: handoff accepts review work. An unclaimed review
// item is left as it is and recorded nothing, even with an open sliver; a
// claimed one has its claim cleared and is recorded.
func TestHandoff_ReviewWork(t *testing.T) {
	unclaimed := started("S01")
	unclaimed.Status = "review"
	unclaimed.ClaimOwner, unclaimed.ClaimAt = "", ""
	claimed := started("S03")
	claimed.Status = "review"
	sliver := model.Item{ID: "S02", Title: "TS02", Status: "open", Parent: "S01", Importance: 2, Urgency: 2}
	root := lifecycleProject(t, unclaimed, sliver, claimed)

	code, out, errOut := run(t, "handoff", "S01", "--owner", "lee", "--root", root)
	if code != 0 || out != "S01 -> review, unclaimed\n" || errOut != "" {
		t.Errorf("handoff of unclaimed review work = %d, %q, %q", code, out, errOut)
	}
	if h := history(t, root); h != "" {
		t.Errorf("a handoff that changed nothing was recorded:\n%s", h)
	}

	code, out, errOut = run(t, "handoff", "S03", "--owner", "lee", "--note", "n", "--root", root)
	if code != 0 || out != "S03 -> review, unclaimed\n" || errOut != "" {
		t.Errorf("handoff of claimed review work = %d, %q, %q", code, out, errOut)
	}
	if it := readIndex(t, root).Get("S03"); it.Status != "review" || it.ClaimOwner != "" {
		t.Errorf("S03 = %q, claim %q; want review, no claim", it.Status, it.ClaimOwner)
	}
	if h := history(t, root); !strings.Contains(h,
		`"item": "S03", "action": "handoff", "from": "review", "to": "review", "note": "n; claim kim cleared", "by": "lee"}`) {
		t.Errorf("history = %s", h)
	}
}

// TestHandoff_NoSliceAndNoReport_BothProblems: a started item with no slice
// and no report note gets both problems, the slice one first. A review item
// with no slice gets only the slice problem: the report note is required of
// started work only.
func TestHandoff_NoSliceAndNoReport_BothProblems(t *testing.T) {
	it := started("S01")
	it.HasSlice = false
	review := started("S02")
	review.Status, review.HasSlice = "review", false
	root := lifecycleProject(t, it, review)
	writeFile(t, filepath.Join(root, store.DirName, store.ConfigName), `{"handoff_requires_note_kind": "report"}`+"\n")
	code, _, errOut := run(t, "handoff", "S01", "S02", "--owner", "lee", "--root", root)
	want := "slicer: S01 has no slice to review; run `slicer promote S01` first; S01 needs a nonempty 'report' note " +
		"for current attempt 1; run `slicer note S01 --kind report --text \"Describe the verified outcome\" --render`; " +
		"S02 has no slice to review; run `slicer promote S02` first. Nothing was changed.\n"
	if code != 2 || errOut != want {
		t.Errorf("handoff = %d, %q; want 2, %q", code, errOut, want)
	}
}

// TestDone_AlreadyDone: done on an item already done exits 0 without
// checking its slivers or recording anything, and clears a claim it still
// has.
func TestDone_AlreadyDone(t *testing.T) {
	parent := started("S01")
	parent.Status = "done"
	sliver := model.Item{ID: "S02", Title: "TS02", Status: "open", Parent: "S01", Importance: 2, Urgency: 2}
	root := lifecycleProject(t, parent, sliver)
	code, out, errOut := run(t, "done", "S01", "--owner", "lee", "--root", root)
	if code != 0 || out != "S01 -> done\n" || errOut != "" {
		t.Errorf("done on a done parent = %d, %q, %q", code, out, errOut)
	}
	if it := readIndex(t, root).Get("S01"); it.Status != "done" || it.ClaimOwner != "" {
		t.Errorf("S01 = %q, claim %q; want done, no claim", it.Status, it.ClaimOwner)
	}
	if h := history(t, root); h != "" {
		t.Errorf("done on a done item was recorded:\n%s", h)
	}
}

// TestReject_StripsVerdict: the verdict is stripped in the note and the
// history line.
func TestReject_StripsVerdict(t *testing.T) {
	reviewing := started("S01")
	reviewing.Status = "reviewing"
	root := lifecycleProject(t, reviewing)
	if code, out, errOut := run(t, "reject", "S01", "--note", "  bad  ", "--owner", "rev", "--root", root); code != 0 ||
		out != "S01 -> —, unclaimed\n" {
		t.Fatalf("reject = %d, %q, %q", code, out, errOut)
	}
	n := readIndex(t, root).Get("S01").NoteRecords[0]
	if want := "**" + n.CreatedAt[:10] + "** — bad"; n.Text != want {
		t.Errorf("note = %q; want %q", n.Text, want)
	}
	if h := history(t, root); !strings.Contains(h, `"action": "reject", "from": "reviewing", "to": "open", "note": "bad", "by": "rev"}`) {
		t.Errorf("history = %s", h)
	}
}

// TestLifecycle_NoStatusRole_Refused: park, start and handoff refuse with
// code state, before looking up the ids, when the project declares no
// parked, started or review status, and change nothing.
func TestLifecycle_NoStatusRole_Refused(t *testing.T) {
	for _, tc := range []struct{ command, key, name string }{
		{"park", "parked_status", "parked"},
		{"start", "started_status", "started"},
		{"handoff", "review_status", "review"},
	} {
		root := lifecycleProject(t, started("S01"))
		dir := filepath.Join(root, store.DirName)
		writeFile(t, filepath.Join(dir, store.ConfigName), `{"`+tc.key+`": ""}`+"\n")
		index := readFile(t, filepath.Join(dir, store.IndexName))
		message := "this project declares no " + tc.name + " status; set " + tc.key + " in config"
		for _, id := range []string{"S01", "S99"} {
			args := []string{tc.command, id, "--json", "--root", root}
			if tc.command != "park" {
				args = append(args, "--owner", "lee")
			}
			code, out, errOut := run(t, args...)
			if code != 2 || errOut != "slicer: "+message+"\n" || !strings.Contains(out, `"code": "state"`) {
				t.Errorf("%s %s = %d, %q, %q; want 2, code state, %q", tc.command, id, code, out, errOut, message)
			}
		}
		if readFile(t, filepath.Join(dir, store.IndexName)) != index || history(t, root) != "" {
			t.Errorf("a refused %s changed the index or the history", tc.command)
		}
	}
}

// TestDone_RenderIsRenderFirst: done --render always renders before it saves,
// as --render --strict does elsewhere: a render failure saves nothing.
func TestDone_RenderIsRenderFirst(t *testing.T) {
	root := lifecycleProject(t, started("S01"))
	writeFile(t, filepath.Join(root, store.DirName, store.TemplatesDirName, "roadmap.md"), "{{nope}}\n")
	code, out, errOut := run(t, "done", "S01", "--owner", "kim", "--render", "--root", root)
	if code != 2 || out != "" || errOut != "slicer: template uses {{nope}}, which is not a known placeholder\n" {
		t.Errorf("done --render = %d, %q, %q", code, out, errOut)
	}
	if readIndex(t, root).Get("S01").Status != "started" {
		t.Error("a failed done --render saved the change")
	}
}

// TestNextStart_ClaimsThePick: next --start starts the item next picks and
// prints it as started.
func TestNextStart_ClaimsThePick(t *testing.T) {
	root := nextProject(t, model.Item{ID: "S01", Title: "One", Status: "open", Importance: 3, Urgency: 3})
	code, out, errOut := run(t, "next", "--start", "--owner", "lee", "--root", root)
	if code != 0 || out != "S01  One\n     score 33 · started\n" || errOut != "" {
		t.Errorf("next --start = %d, %q, %q", code, out, errOut)
	}
	if it := readIndex(t, root).Get("S01"); it.Status != "started" || it.ClaimOwner != "lee" || it.Attempts != 1 {
		t.Errorf("S01 = %+v", it)
	}
	// A batch starts every item it picks.
	root = nextProject(t, model.Item{ID: "S01", Title: "One", Status: "open", Importance: 3, Urgency: 3},
		model.Item{ID: "S02", Title: "Two", Status: "open", Importance: 2, Urgency: 2})
	if code, _, errOut := run(t, "next", "--start", "--batch", "2", "--owner", "lee", "--root", root); code != 0 {
		t.Fatalf("next --start --batch 2 = %d, %q", code, errOut)
	}
	for _, id := range []string{"S01", "S02"} {
		if it := readIndex(t, root).Get(id); it.Status != "started" || it.ClaimOwner != "lee" {
			t.Errorf("batch %s = %q, claim %q", id, it.Status, it.ClaimOwner)
		}
	}
}

// landProject is a git repository whose main checkout holds the roadmap, with
// branch feat checked out in a sibling worktree and merged (no new commits),
// and branch ahead holding a commit main lacks. It returns the main root and
// the worktree.
func landProject(t *testing.T, items ...model.Item) (string, string) {
	t.Helper()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(parent, "main")
	wt := filepath.Join(parent, "wt-feat")
	if err := os.MkdirAll(main, 0o777); err != nil {
		t.Fatal(err)
	}
	gitT(t, main, "init", "-q", "-b", "main")
	gitT(t, main, "commit", "-q", "--allow-empty", "-m", "init")
	gitT(t, main, "worktree", "add", "-q", "-b", "feat", wt)
	gitT(t, main, "branch", "ahead")
	gitT(t, main, "commit", "-q", "--allow-empty", "-m", "main moves on")
	gitT(t, main, "checkout", "-q", "ahead")
	gitT(t, main, "commit", "-q", "--allow-empty", "-m", "ahead work")
	gitT(t, main, "checkout", "-q", "main")
	writeProject(t, main, items...)
	for _, name := range render.TemplateNames {
		writeFile(t, filepath.Join(main, store.DirName, store.TemplatesDirName, name), render.Default(name))
	}
	for _, it := range items {
		if it.HasSlice {
			writeSlice(t, main, it)
		}
	}
	return main, wt
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return string(out)
}

// TestLand_PrintsGitCommands: land marks a merged slice done, renders, and
// prints the git commands left to run without running them: the branch, its
// worktree and HEAD are untouched.
func TestLand_PrintsGitCommands(t *testing.T) {
	main, wt := landProject(t, started("S01"))
	head := gitOut(t, main, "rev-parse", "HEAD")
	code, out, errOut := run(t, "land", "S01", "--branch", "feat", "--note", "landed", "--owner", "kim", "--root", main)
	qm, qwt := pytext.ShlexQuote(main), pytext.ShlexQuote(wt)
	want := "S01 -> done\nrendered 3 file(s)\ngit commands left to run:\n" +
		"git -C " + qm + " add -A .slicer && git -C " + qm + " commit -m \"S01 done\"\n" +
		"git -C " + qm + " worktree remove " + qwt + "\n" +
		"git -C " + qm + " branch -d feat\n"
	if code != 0 || out != want || errOut != "" {
		t.Fatalf("land = %d\n%s\n%q; want\n%s", code, out, errOut, want)
	}
	if !exists(filepath.Join(main, store.DirName, store.SlicesDirName, "done", "S01.json")) {
		t.Error("land did not move the slice to the done folder")
	}
	if gitOut(t, main, "rev-parse", "HEAD") != head {
		t.Error("land committed")
	}
	if !exists(wt) || !strings.Contains(gitOut(t, main, "branch", "--list", "feat"), "feat") {
		t.Error("land removed the worktree or the branch")
	}
	if h := history(t, main); !strings.Contains(h, `"from": "started", "to": "done", "note": "landed", "by": "kim"}`) {
		t.Errorf("history = %s", h)
	}
}

// TestLand_Refusals: land refuses a branch that is not merged (not_merged), the
// checked-out or an unknown branch, and a project outside git (invalid_branch),
// before anything changes.
func TestLand_Refusals(t *testing.T) {
	main, _ := landProject(t, started("S01"))
	index := readFile(t, filepath.Join(main, store.DirName, store.IndexName))
	for _, tc := range []struct{ branch, code, message string }{
		{"ahead", "not_merged", "ahead is not merged into HEAD; merge it first, then run land again"},
		{"main", "invalid_branch", "'main' must name a local branch other than the checked-out branch; pass the slice's short branch name with --branch"},
		{"nope", "invalid_branch", "'nope' must name a local branch other than the checked-out branch; pass the slice's short branch name with --branch"},
	} {
		code, out, errOut := run(t, "land", "S01", "--branch", tc.branch, "--note", "x", "--owner", "kim", "--json", "--root", main)
		if code != 2 || errOut != "slicer: "+tc.message+"\n" || !strings.Contains(out, `"code": "`+tc.code+`"`) {
			t.Errorf("land --branch %s = %d, %q, %q", tc.branch, code, out, errOut)
		}
	}
	if readFile(t, filepath.Join(main, store.DirName, store.IndexName)) != index {
		t.Error("a refused land changed the index")
	}
	plain := lifecycleProject(t, started("S01"))
	code, _, errOut := run(t, "land", "S01", "--branch", "feat", "--note", "x", "--root", plain)
	if resolved, err := filepath.EvalSymlinks(plain); err == nil {
		plain = resolved
	}
	if code != 2 || errOut != "slicer: "+plain+" is not a git repository; run land in the repository that merged the slice\n" {
		t.Errorf("land outside git = %d, %q", code, errOut)
	}
}

// TestDoneLand_ActorBeforeChecks: done and land resolve the actor before
// anything else, as Python's cmd_done and cmd_land do: a bad --owner wins over
// an unknown id and over land's git checks, and nothing changes.
func TestDoneLand_ActorBeforeChecks(t *testing.T) {
	root := lifecycleProject(t, started("S01"))
	index := readFile(t, filepath.Join(root, store.DirName, store.IndexName))
	for _, args := range [][]string{
		{"done", "S99", "--owner", "a\nb"},
		{"land", "S01", "--branch", "feat", "--note", "n", "--owner", "a\nb"},
	} {
		code, out, errOut := run(t, append(args, "--root", root)...)
		if code != 2 || out != "" || errOut != "slicer: --owner must be one line\n" {
			t.Errorf("%s = %d, %q, %q; want 2 and the --owner error", args[0], code, out, errOut)
		}
	}
	if readFile(t, filepath.Join(root, store.DirName, store.IndexName)) != index || history(t, root) != "" {
		t.Error("a refused done or land changed the index or the history")
	}
}
