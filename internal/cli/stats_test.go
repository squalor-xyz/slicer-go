package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// statsProject writes items under a fresh root whose config labels each
// status differently from its key.
func statsProject(t *testing.T, items ...model.Item) string {
	t.Helper()
	root := t.TempDir()
	writeProject(t, root, items...)
	cfg := `{"statuses": {"open": "—", "started": "in progress", "done": "done", "retired": "gone"}}` + "\n"
	if err := os.WriteFile(filepath.Join(root, store.DirName, store.ConfigName), []byte(cfg), 0o666); err != nil {
		t.Fatal(err)
	}
	return root
}

// statsItem is an item with the fields stats counts.
func statsItem(id, status, size, target string, trees ...string) model.Item {
	it := model.Item{ID: id, Title: id, Status: status, PassKey: target, Trees: trees, Importance: 2, Urgency: 2}
	if size != "" {
		it.Size = jsonio.String(size)
	}
	return it
}

// mixedStats has statuses, sizes, trees and release targets whose count
// order, name order and first-seen order all differ.
func mixedStats(t *testing.T) string {
	t.Helper()
	numbered := statsItem("S08", "started", "", "", "web")
	numbered.Size = jsonio.Int(3)
	return statsProject(t,
		statsItem("S01", "open", "M", "v2", "web", "api"),
		statsItem("S02", "retired", "S", "", "api"),
		statsItem("S03", "done", "S", "v1", "api"),
		statsItem("S04", "started", "M", "v2", "web"),
		statsItem("S05", "open", "", "", "web", ""),
		statsItem("S06", "retired", "L", "", "api"),
		statsItem("S07", "open", "M", "", "web"),
		numbered)
}

func TestStats_Counts(t *testing.T) {
	root := mixedStats(t)
	want := `{
  "total": 8,
  "completion": {
    "done": 1,
    "total": 8,
    "percent": 12
  },
  "by_status": {
    "open": 3,
    "retired": 2,
    "started": 2,
    "done": 1
  },
  "by_size": {
    "M": 3,
    "S": 2,
    "3": 1,
    "L": 1
  },
  "by_tree": {
    "web": 5,
    "api": 4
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
    "api": {
      "open": 1,
      "retired": 2,
      "done": 1
    },
    "web": {
      "open": 3,
      "started": 2
    }
  }
}
`
	code, out, errOut := run(t, "stats", "--json", "--root", root)
	if code != 0 || out != want || errOut != "" {
		t.Errorf("stats --json = %d, %s, %q; want %s", code, out, errOut, want)
	}
}

func TestStats_Text(t *testing.T) {
	root := mixedStats(t)
	want := "8 items · 1 done (12%)\n" +
		"status     — 3 · gone 2 · in progress 2 · done 1\n" +
		"size       M 3 · S 2 · 3 1 · L 1\n" +
		"tree       web 5 · api 4\n" +
		"target     v2 2 · v1 1\n" +
		"progress by tree\n" +
		"  api        — 1 · gone 2 · done 1\n" +
		"  web        — 3 · in progress 2\n"
	if code, out, errOut := run(t, "stats", "--root", root); code != 0 || out != want || errOut != "" {
		t.Errorf("stats = %d, %q, %q; want %q", code, out, errOut, want)
	}
}

func TestStats_TreePadding(t *testing.T) {
	root := statsProject(t,
		statsItem("S01", "open", "", "", "étude"),
		statsItem("S02", "open", "", "", "longer-than-ten"))
	want := "2 items · 0 done (0%)\n" +
		"status     — 2\n" +
		"tree       longer-than-ten 1 · étude 1\n" +
		"progress by tree\n" +
		"  longer-than-ten — 1\n" +
		"  étude      — 1\n"
	if code, out, errOut := run(t, "stats", "--root", root); code != 0 || out != want || errOut != "" {
		t.Errorf("stats = %d, %q, %q; want %q", code, out, errOut, want)
	}
}

func TestStats_PercentRoundsHalfToEven(t *testing.T) {
	for _, tc := range []struct {
		done int
		want string
	}{
		{1, "8 items · 1 done (12%)\n"},
		{3, "8 items · 3 done (38%)\n"},
		{7, "8 items · 7 done (88%)\n"},
	} {
		var items []model.Item
		for n := range 8 {
			status := "open"
			if n < tc.done {
				status = "done"
			}
			items = append(items, statsItem("S0"+string(rune('1'+n)), status, "", ""))
		}
		code, out, errOut := run(t, "stats", "--root", statsProject(t, items...))
		if code != 0 || !strings.HasPrefix(out, tc.want) || errOut != "" {
			t.Errorf("%d of 8 done = %d, %q, %q; want first line %q", tc.done, code, out, errOut, tc.want)
		}
	}
}

func TestStats_Empty(t *testing.T) {
	root := statsProject(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "0 items · 0 done (0%)\n"},
		{[]string{"--json"}, `{
  "total": 0,
  "completion": {
    "done": 0,
    "total": 0,
    "percent": 0
  },
  "by_status": {},
  "by_size": {},
  "by_tree": {},
  "by_release_target": {},
  "by_pass": {},
  "by_tree_status": {}
}
`},
		{[]string{"--json", "--lean"}, `{"total":0,"completion":{"done":0,"total":0,"percent":0}}` + "\n"},
	} {
		args := append([]string{"stats", "--root", root}, tc.args...)
		if code, out, errOut := run(t, args...); code != 0 || out != tc.want || errOut != "" {
			t.Errorf("stats %v = %d, %q, %q; want %q", tc.args, code, out, errOut, tc.want)
		}
	}
}

func TestStats_RecursiveNotImplemented(t *testing.T) {
	code, out, errOut := run(t, "stats", "-r", "--json", "--root", statsProject(t))
	if code != 2 || !strings.Contains(out, `"code": "not_implemented"`) ||
		!strings.Contains(errOut, "`slicer stats -r`") {
		t.Errorf("stats -r = %d, %q, %q", code, out, errOut)
	}
}
