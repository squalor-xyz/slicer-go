package ops

import (
	"errors"
	"math/big"
	"sort"
	"strconv"
	"strings"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/github"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// The `issues-pull` mutation of Python ops.py: one roadmap row per open
// GitHub issue.

// Pulled is one issue of a pull and the row it maps to. Number is the issue
// number in decimal; Title is the row's own title when the row already
// existed, else the issue's. ID is empty for a row a dry run would file.
type Pulled struct {
	Number, Title, Key, ID string
	Existing               bool
}

// IssueKey is the filing key issues-pull gives the row for one GitHub issue.
func IssueKey(repo, number string) string { return "github:" + repo + "#" + number }

func externalErr(format string, args ...any) error { return stateErr("external", format, args...) }

// pyRepr is Python's repr() of a value json.loads made: how the messages name
// what gh printed.
func pyRepr(v jsonio.Value) string {
	switch x := v.(type) {
	case nil, jsonio.Null:
		return "None"
	case jsonio.String:
		return pytext.Repr(string(x))
	case jsonio.Bool:
		if x {
			return "True"
		}
		return "False"
	case jsonio.Int:
		return strconv.FormatInt(int64(x), 10)
	case jsonio.Float, jsonio.Number:
		b, err := jsonio.Encode(x)
		if err != nil {
			return "?"
		}
		switch s := strings.TrimSuffix(string(b), "\n"); s {
		case "NaN":
			return "nan"
		case "Infinity":
			return "inf"
		case "-Infinity":
			return "-inf"
		default:
			return s
		}
	case jsonio.Array:
		parts := make([]string, len(x))
		for n, e := range x {
			parts[n] = pyRepr(e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case jsonio.Object:
		parts := make([]string, len(x))
		for n, m := range x {
			parts[n] = pytext.Repr(m.Key) + ": " + pyRepr(m.Value)
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return "?"
}

// positiveInt is the integer a number value holds when it is a JSON integer
// (not a boolean, not a float) of at least 1.
func positiveInt(v jsonio.Value) (*big.Int, bool) {
	var text string
	switch x := v.(type) {
	case jsonio.Number:
		text = string(x)
	case jsonio.Int:
		text = strconv.FormatInt(int64(x), 10)
	default:
		return nil, false
	}
	if strings.ContainsAny(text, ".eE") {
		return nil, false
	}
	n, ok := new(big.Int).SetString(text, 10)
	return n, ok && n.Sign() > 0
}

// PullIssues files one open row per issue whose key is new and reuses the
// rest in any status. Every issue is checked before anything is added, so a
// bad one refuses the whole pull. With write false nothing is added and a new
// row has no ID. Rows land unscored and with no release target, in ascending
// issue number, and findings is the issue URL; the issue body never reaches
// this function.
func PullIssues(st *store.State, repo string, issues []github.Issue, write bool) ([]Pulled, error) {
	type checked struct {
		number     *big.Int
		title, url string
	}
	seen := map[string]bool{}
	var rows []checked
	for _, issue := range issues {
		number, ok := positiveInt(issue.Number)
		if !ok {
			return nil, externalErr("gh listed an issue whose number %s is not a positive integer; nothing was filed", pyRepr(issue.Number))
		}
		text := number.String()
		if seen[text] {
			return nil, externalErr("gh listed issue #%s twice; nothing was filed", text)
		}
		seen[text] = true
		url, isText := issue.URL.(jsonio.String)
		if !isText || string(url) != "https://github.com/"+repo+"/issues/"+text {
			return nil, externalErr("issue #%s has URL %s, not an issue URL on %s; nothing was filed", text, pyRepr(issue.URL), repo)
		}
		title, isText := issue.Title.(jsonio.String)
		if !isText {
			return nil, externalErr("issue #%s has a title that is not text; nothing was filed", text)
		}
		stripped := pytext.Strip(string(title))
		if err := rejectBadText([]Field{{"title", stripped}, {"findings", string(url)}}); err != nil {
			var se *serr.SlicerError
			if errors.As(err, &se) {
				return nil, stateErr(se.Code, "issue #%s: %s; nothing was filed", text, se.Message)
			}
			return nil, err
		}
		rows = append(rows, checked{number, stripped, string(url)})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].number.Cmp(rows[j].number) < 0 })
	pulled := make([]Pulled, 0, len(rows))
	for _, row := range rows {
		text := row.number.String()
		key := IssueKey(repo, text)
		p := Pulled{Number: text, Title: row.title, Key: key}
		if existing := KeyedItem(st, key); existing != nil {
			p.Existing, p.ID, p.Title = true, existing.ID, existing.Title
		} else if write {
			noPass := ""
			added, err := Add(st, row.title, AddOptions{Key: &key, Findings: row.url, PassKey: &noPass})
			if err != nil {
				return nil, err
			}
			p.ID = added.ID
		}
		pulled = append(pulled, p)
	}
	return pulled, nil
}
