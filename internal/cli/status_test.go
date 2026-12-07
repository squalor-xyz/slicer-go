package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// The expected bytes are what Python's cli_queue.cmd_status prints for the
// same files: counts order by falling count then key, by_tree_status rows by
// name with their statuses in item order.
func TestStatus_MatchesPythonText(t *testing.T) {
	root := nextProject(t,
		model.Item{ID: "S01", Title: "Started one", ShortTitle: jsonio.String("Started"), Status: "started",
			HasSlice: true, ClaimOwner: "kim", ClaimAt: "2026-01-02T03:04:05Z", Size: jsonio.String("M"),
			Trees: []string{"ui", "core"}, PassKey: "v1", Importance: 2, Urgency: 2},
		model.Item{ID: "S02", Title: "Done two", Status: "done", Size: jsonio.String("S"),
			Trees: []string{"core"}, PassKey: "v2", Importance: 2, Urgency: 2},
		model.Item{ID: "S03", Title: "Open three", Status: "open", DependsOn: []string{"S04"}, Importance: 2, Urgency: 2},
		model.Item{ID: "S04", Title: "Open four", Status: "open", Size: jsonio.String("S"), PassKey: "v2",
			Importance: 2, Urgency: 2},
	)
	path := filepath.Join(root, store.DirName, "slices", "S01.json")
	sl := model.Slice{ID: "S01", Title: "Started one", Sections: []model.Section{
		{Heading: "Implement", Body: "x"}, {Heading: "Check", Body: "y"}}}
	if err := jsonio.WriteJSON(path, sl.ToDict()); err != nil {
		t.Fatal(err)
	}

	expectRun(t, 0, "Next      S01  Started\n"+
		"Progress  4 items (25% done) · — 2 · done 1 · started 1\n"+
		"Blocked\n  S03 waits on S04\n", "", "status", "--root", root)

	want := `{
  "next": {
    "id": "S01",
    "title": "Started one",
    "short_title": "Started",
    "status": "started",
    "has_slice": true,
    "depends_on": [],
    "notes": [],
    "note_records": [],
    "claim": {
      "owner": "kim",
      "at": "2026-01-02T03:04:05Z"
    },
    "fields": {
      "size": "M",
      "flags": [],
      "trees": [
        "ui",
        "core"
      ],
      "trees_literal": false,
      "findings": "",
      "discovered_from": "",
      "parent": "",
      "cites": [],
      "key": "",
      "pass": "v1",
      "release_target": "v1",
      "wave": null,
      "group": "",
      "reason": "",
      "importance": 2,
      "urgency": 2,
      "effort": null,
      "attempts": 0
    },
    "path": "` + strings.ReplaceAll(path, `\`, `\\`) + `"
  },
  "census": {
    "total": 4,
    "completion": {
      "done": 1,
      "total": 4,
      "percent": 25
    },
    "by_status": {
      "open": 2,
      "done": 1,
      "started": 1
    },
    "by_size": {
      "S": 2,
      "M": 1
    },
    "by_tree": {
      "core": 2,
      "ui": 1
    },
    "by_release_target": {
      "v2": 2,
      "v1": 1
    },
    "by_pass": {
      "v2": 2,
      "v1": 1
    },
    "by_tree_status": {
      "core": {
        "started": 1,
        "done": 1
      },
      "ui": {
        "started": 1
      }
    }
  },
  "blocked": [
    {
      "id": "S03",
      "waiting_on": [
        "S04"
      ]
    }
  ]
}
`
	expectRun(t, 0, want, "", "status", "--root", root, "--json")
}

// status skips what sibling worktrees have in work, says why, and lists the
// open items only a sibling has. With nothing left it still exits 0.
func TestStatus_SiblingWork(t *testing.T) {
	root := siblingProject(t)
	expectRun(t, 0, "Next      nothing unmarked\n"+
		"Progress  3 items (33% done) · — 2 · done 1\n"+
		"Blocked   none\n"+
		"skipped S01 (in work in wt:wt-a, wt:wt-b)\n"+
		"skipped S02 (in work in wt:wt-b)\n"+
		"Only in a sibling\n  S10  wt-a  Ten only in a\n  S09  wt-b  Nine only in b\n", "",
		"status", "--root", root)
	expectRun(t, 0, `{"census":{"total":3,"completion":{"done":1,"total":3,"percent":33},"by_status":{"open":2,"done":1}},`+
		`"in_work_elsewhere":[{"id":"S01","worktree":"wt-a","owner":"lee","status":"started"},`+
		`{"id":"S01","worktree":"wt-b","owner":"kim","status":"started"},{"id":"S02","worktree":"wt-b","status":"review"}],`+
		`"only_in_sibling":[{"id":"S10","title":"Ten only in a","worktree":"wt-a","status":"open"},`+
		`{"id":"S09","title":"Nine only in b","worktree":"wt-b","status":"open"}]}`+"\n", "",
		"status", "--root", root, "--json", "--lean")
}

// The percentage is Python's round(): halves go to the even number. An empty
// roadmap is 0% with no tally.
func TestStatus_Percent(t *testing.T) {
	for _, tc := range []struct {
		done, open int
		want       string
	}{
		{0, 0, "Next      nothing unmarked\nProgress  0 items (0% done)\nBlocked   none\n"},
		{1, 7, "Next      S02  t\nProgress  8 items (12% done) · — 7 · done 1\nBlocked   none\n"},
		{3, 5, "Next      S04  t\nProgress  8 items (38% done) · — 5 · done 3\nBlocked   none\n"},
	} {
		var items []model.Item
		for n := range tc.done + tc.open {
			status := "open"
			if n < tc.done {
				status = "done"
			}
			items = append(items, model.Item{ID: "S0" + string(rune('1'+n)), Title: "t", Status: status,
				Importance: 2, Urgency: 2})
		}
		expectRun(t, 0, tc.want, "", "status", "--root", nextProject(t, items...))
	}
}

// by_size counts a stored size as Python's str() of it: null is "None", a
// number its digits, and an empty size is left out, as is an empty tree name.
func TestStatus_CensusSizeValues(t *testing.T) {
	root := nextProject(t,
		model.Item{ID: "S01", Title: "a", Status: "done", Size: jsonio.Null{}, Importance: 2, Urgency: 2},
		model.Item{ID: "S02", Title: "b", Status: "done", Size: jsonio.Number("5"), Importance: 2, Urgency: 2},
		model.Item{ID: "S03", Title: "c", Status: "done", Size: jsonio.String(""), Trees: []string{""},
			Importance: 2, Urgency: 2})
	expectRun(t, 0, `{"census":{"total":3,"completion":{"done":3,"total":3,"percent":100},"by_status":{"done":3},`+
		`"by_size":{"5":1,"None":1}}}`+"\n", "", "status", "--root", root, "--json", "--lean")
}

func TestStatus_Recursive_NotImplemented(t *testing.T) {
	root := nextProject(t)
	expectRun(t, 2, "", "slicer: slicer-go does not implement `slicer status -r` yet\n", "status", "--root", root, "-r")
}
