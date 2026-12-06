package ops

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/github"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

const pullRepo = "octo/widgets"

func issueURL(n int) string { return "https://github.com/octo/widgets/issues/" + strconv.Itoa(n) }

func itoa(n int) string { return strconv.Itoa(n) }

func ghIssue(number int, title string) github.Issue {
	return github.Issue{Number: jsonio.Number(itoa(number)), Title: jsonio.String(title), URL: jsonio.String(issueURL(number))}
}

func pullProject(t *testing.T, items ...model.Item) (string, *store.State) {
	t.Helper()
	root := itemsProject(t, items, nil)
	return root, load(t, root)
}

func TestIssueKey(t *testing.T) {
	if got := IssueKey(pullRepo, "7"); got != "github:octo/widgets#7" {
		t.Fatalf("IssueKey = %q", got)
	}
}

func TestPullIssues_DryRun_ReportsNewRowsInNumberOrderAndWritesNothing(t *testing.T) {
	root, st := pullProject(t)
	before := snapshot(t, root)
	pulled, err := PullIssues(st, pullRepo, []github.Issue{ghIssue(2, "Two"), ghIssue(1, "One")}, false)
	if err != nil {
		t.Fatal(err)
	}
	got := []Pulled{}
	got = append(got, pulled...)
	want := []Pulled{
		{Number: "1", Title: "One", Key: "github:octo/widgets#1"},
		{Number: "2", Title: "Two", Key: "github:octo/widgets#2"},
	}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("pulled = %#v; want %#v", got, want)
	}
	if c := changed(before, snapshot(t, root)); len(c) != 0 {
		t.Fatalf("a dry run changed %v", c)
	}
	if len(st.Index.Items) != 0 {
		t.Fatalf("a dry run added %d row(s) in memory", len(st.Index.Items))
	}
}

func TestPullIssues_FirstPull_FilesUnscoredOpenRowsInNumberOrder(t *testing.T) {
	earlier := item("S01", "Earlier")
	earlier.PassKey = "v9"
	root, st := pullProject(t, earlier)
	pulled, err := PullIssues(st, pullRepo, []github.Issue{ghIssue(7, "  Seven  "), ghIssue(3, "Three")}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(pulled) != 2 || pulled[0].Number != "3" || pulled[1].Number != "7" || pulled[0].Existing || pulled[1].Existing {
		t.Fatalf("pulled = %#v", pulled)
	}
	reloaded := load(t, root)
	if len(reloaded.Index.Items) != 3 {
		t.Fatalf("%d rows saved; want 3", len(reloaded.Index.Items))
	}
	for n, c := range []struct {
		num   int
		title string
	}{{3, "Three"}, {7, "Seven"}} {
		it := reloaded.Index.Items[n+1]
		if it.Key != IssueKey(pullRepo, itoa(c.num)) || it.Title != c.title || it.Status != reloaded.Config.OpenStatus {
			t.Errorf("row %d = %+v", n+1, it)
		}
		if it.HasSlice || it.Findings != jsonio.String(issueURL(c.num)) {
			t.Errorf("row %d: has_slice %v findings %q", n+1, it.HasSlice, it.Findings)
		}
		if it.Importance != 2 || it.Urgency != 2 || it.Effort != nil || it.PassKey != "" {
			t.Errorf("row %d is scored or in a release target: %+v", n+1, it)
		}
		if pulled[n].ID != it.ID || pulled[n].Title != c.title {
			t.Errorf("pulled[%d] = %#v", n, pulled[n])
		}
	}
}

func TestPullIssues_SecondPull_ReusesByKeyInAnyStatusWithoutRefreshing(t *testing.T) {
	done := item("S01", "Finished")
	done.Key, done.Status = IssueKey(pullRepo, "1"), "done"
	retired := item("S02", "Gone")
	retired.Key, retired.Status = IssueKey(pullRepo, "2"), "retired"
	root, st := pullProject(t, done, retired)
	before := snapshot(t, root)
	pulled, err := PullIssues(st, pullRepo, []github.Issue{ghIssue(1, "Renamed on GitHub"), ghIssue(2, "Two")}, true)
	if err != nil {
		t.Fatal(err)
	}
	if pulled[0] != (Pulled{Number: "1", Title: "Finished", Key: IssueKey(pullRepo, "1"), ID: "S01", Existing: true}) ||
		pulled[1] != (Pulled{Number: "2", Title: "Gone", Key: IssueKey(pullRepo, "2"), ID: "S02", Existing: true}) {
		t.Fatalf("pulled = %#v", pulled)
	}
	if c := changed(before, snapshot(t, root)); len(c) != 0 {
		t.Fatalf("a pull that files nothing changed %v", c)
	}
}

func TestPullIssues_EmptyListFilesNothing(t *testing.T) {
	_, st := pullProject(t)
	pulled, err := PullIssues(st, pullRepo, nil, true)
	if err != nil || len(pulled) != 0 {
		t.Fatalf("pulled = %v, %v", pulled, err)
	}
}

// TestPullIssues_Preflight_OneBadIssueRefusesTheWholePull: every issue is
// checked before anything is added.
func TestPullIssues_Preflight_OneBadIssueRefusesTheWholePull(t *testing.T) {
	bad := func(mod func(*github.Issue)) github.Issue {
		i := ghIssue(5, "x")
		mod(&i)
		return i
	}
	cases := []struct {
		name   string
		issues []github.Issue
		code   string
		named  string
	}{
		{"blank title", []github.Issue{ghIssue(1, "One"), ghIssue(5, "   ")}, "blank_title", "issue #5: a title cannot be blank; nothing was filed"},
		{"newline title", []github.Issue{ghIssue(1, "One"), ghIssue(5, "a\nb")}, "newline_in_field", "issue #5: title cannot contain a newline; nothing was filed"},
		{"zero", []github.Issue{ghIssue(1, "One"), bad(func(i *github.Issue) { i.Number = jsonio.Number("0") })}, "external",
			"gh listed an issue whose number 0 is not a positive integer; nothing was filed"},
		{"negative", []github.Issue{bad(func(i *github.Issue) { i.Number = jsonio.Number("-3") })}, "external", "number -3 "},
		{"text", []github.Issue{bad(func(i *github.Issue) { i.Number = jsonio.String("5") })}, "external", "number '5' "},
		{"true", []github.Issue{bad(func(i *github.Issue) { i.Number = jsonio.Bool(true) })}, "external", "number True "},
		{"float", []github.Issue{bad(func(i *github.Issue) { i.Number = jsonio.Number("5.0") })}, "external", "number 5.0 "},
		{"null", []github.Issue{bad(func(i *github.Issue) { i.Number = jsonio.Null{} })}, "external", "number None "},
		{"other repo", []github.Issue{ghIssue(1, "One"), bad(func(i *github.Issue) { i.URL = jsonio.String("https://github.com/other/place/issues/5") })},
			"external", "issue #5 has URL 'https://github.com/other/place/issues/5', not an issue URL on octo/widgets; nothing was filed"},
		{"other number", []github.Issue{bad(func(i *github.Issue) { i.URL = jsonio.String(issueURL(6)) })}, "external", "issue #5 has URL "},
		{"pull", []github.Issue{bad(func(i *github.Issue) { i.URL = jsonio.String("https://github.com/octo/widgets/pull/5") })}, "external", "issue #5 has URL "},
		{"url not text", []github.Issue{bad(func(i *github.Issue) { i.URL = jsonio.Null{} })}, "external", "issue #5 has URL None, not an issue URL"},
		{"title not text", []github.Issue{bad(func(i *github.Issue) { i.Title = jsonio.Number("7") })}, "external", "issue #5 has a title that is not text; nothing was filed"},
		{"duplicate", []github.Issue{ghIssue(5, "One"), ghIssue(5, "Again")}, "external", "gh listed issue #5 twice; nothing was filed"},
	}
	for _, c := range cases {
		root, st := pullProject(t)
		before := snapshot(t, root)
		_, err := PullIssues(st, pullRepo, c.issues, true)
		var se *serr.SlicerError
		if !errors.As(err, &se) || se.Code != c.code || !strings.Contains(se.Message, c.named) {
			t.Errorf("%s: error = %v; want code %s naming %q", c.name, err, c.code, c.named)
		}
		if ch := changed(before, snapshot(t, root)); len(ch) != 0 || len(st.Index.Items) != 0 {
			t.Errorf("%s: a refused pull changed %v and %d row(s)", c.name, ch, len(st.Index.Items))
		}
	}
}

func TestPullIssues_HugeNumberIsAPositiveInteger(t *testing.T) {
	_, st := pullProject(t)
	n := "123456789012345678901234567890"
	issue := github.Issue{Number: jsonio.Number(n), Title: jsonio.String("Big"),
		URL: jsonio.String("https://github.com/octo/widgets/issues/" + n)}
	pulled, err := PullIssues(st, pullRepo, []github.Issue{issue}, false)
	if err != nil || len(pulled) != 1 || pulled[0].Number != n {
		t.Fatalf("pulled = %#v, %v", pulled, err)
	}
}
