// Package github is the only place slicer runs `gh`, to open one issue or to
// list open ones (Python github.py).
//
// `slicer feedback-report` copies local feedback entries to GitHub, and
// `slicer issues-pull` reads open issues back as roadmap rows. `gh` is an
// optional external binary, not a dependency: a missing or failing `gh` is
// code `external`, never an internal error. Like internal/vcs, the argv is
// checked against two exact forms before anything runs, and nothing goes
// through a shell, so text from the feedback log cannot become a flag or a
// command.
package github

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
)

// Result is what one gh run printed, decoded as Python's text mode does:
// invalid UTF-8 becomes U+FFFD and "\r\n" and "\r" read as "\n".
type Result struct {
	Stdout, Stderr string
	Code           int
}

// Issue is one open issue as gh listed it. Only the shape is checked here:
// the three keys are present. ops.PullIssues checks each value.
type Issue struct {
	Number, Title, URL jsonio.Value
}

// ErrMissing is what a Runner returns when gh is not installed or not on
// PATH. Run turns it into code external.
var ErrMissing = errors.New("gh: executable not found")

// Runner runs gh with argv (the arguments after "gh") and returns what it
// printed. A non-zero exit is a Result, not an error. Run calls it only with
// an argv that passed the allowlist. Tests replace it; nothing else assigns
// it.
var Runner = execGh

func execGh(argv []string) (Result, error) {
	cmd := exec.Command("gh", argv...)
	// Python's subprocess.run inherits stdin, and gh may wait on a login prompt.
	cmd.Stdin = os.Stdin
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	res := Result{Stdout: decode(stdout.Bytes()), Stderr: decode(stderr.Bytes())}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			res.Code = exit.ExitCode()
			return res, nil
		}
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			return Result{}, ErrMissing
		}
		return Result{}, err
	}
	return res, nil
}

// decode is subprocess's text mode with errors="replace": each invalid byte
// reads as U+FFFD and line endings are universal.
func decode(b []byte) string {
	return jsonio.UniversalNewlines(string([]rune(string(b))))
}

// part is one OWNER or REPO. Python's `$` also matches before a final
// newline, so a part may end in one.
var part = regexp.MustCompile(`\A[A-Za-z0-9_.-]+\n?\z`)

// ValidRepo reports whether value is OWNER/REPO with no path tricks in either
// part.
func ValidRepo(value string) bool {
	parts := strings.Split(value, "/")
	if len(parts) != 2 || strings.Contains(value, "..") {
		return false
	}
	return part.MatchString(parts[0]) && part.MatchString(parts[1])
}

// RequireRepo returns value's refusal, code usage, unless it is OWNER/REPO.
func RequireRepo(value string) error {
	if !ValidRepo(value) {
		return &serr.SlicerError{Code: "usage", Message: fmt.Sprintf(
			"%s is not OWNER/REPO; use letters, digits, '.', '_' or '-' in each part", pytext.Repr(value))}
	}
	return nil
}

// The two argv forms; "" marks a value.
var (
	// `gh issue create --repo OWNER/REPO --title TITLE --body-file PATH`.
	createForm = []string{"issue", "create", "--repo", "", "--title", "", "--body-file", ""}
	// `gh issue list --repo OWNER/REPO --state open --limit N --json number,title,url`.
	// The body is never asked for: an issue body is untrusted text.
	listForm = []string{"issue", "list", "--repo", "", "--state", "open", "--limit", "", "--json", "number,title,url"}
)

func matches(argv, form []string) bool {
	if len(argv) != len(form) {
		return false
	}
	for i, want := range form {
		if want != "" && argv[i] != want {
			return false
		}
	}
	return true
}

func isASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// check refuses an argv that is not one of the two forms. Each value must
// stay a value: a leading '-' could read as another flag.
func check(argv []string) error {
	allowed := false
	switch {
	case matches(argv, createForm):
		allowed = ValidRepo(argv[3]) && !strings.HasPrefix(argv[5], "-") && !strings.HasPrefix(argv[7], "-")
	case matches(argv, listForm):
		allowed = ValidRepo(argv[3]) && isASCIIDigits(argv[7])
	}
	if !allowed {
		return &serr.SlicerError{Code: "state", Message: fmt.Sprintf(
			"gh %s is not permitted; slicer only runs `gh issue create` and `gh issue list`",
			pytext.Repr(strings.Join(argv, " ")))}
	}
	return nil
}

// run checks argv, then runs gh. A missing gh is code external.
func run(argv []string) (Result, error) {
	if err := check(argv); err != nil {
		return Result{}, err
	}
	res, err := Runner(argv)
	if errors.Is(err, ErrMissing) {
		return Result{}, &serr.SlicerError{Code: "external", Message: "gh (the GitHub CLI) is not installed or not on PATH; " +
			"install it from https://cli.github.com, run `gh auth login`, then run this again"}
	}
	return res, err
}

func external(format string, args ...any) error {
	return &serr.SlicerError{Code: "external", Message: fmt.Sprintf(format, args...)}
}

// detail is what a failed gh said: stderr, else stdout, stripped.
func detail(res Result) string {
	text := res.Stderr
	if text == "" {
		text = res.Stdout
	}
	if text = pytext.Strip(text); text != "" {
		return text
	}
	return "no output"
}

// CreateIssue opens one issue and returns its number and URL. Every failure
// of gh is code external. The body goes to a temporary file that is removed on
// every path.
func CreateIssue(repo, title, body string) (int, string, error) {
	if err := RequireRepo(repo); err != nil {
		return 0, "", err
	}
	f, err := os.CreateTemp("", "slicer-issue-*.md")
	if err != nil {
		return 0, "", err
	}
	path := f.Name()
	defer os.Remove(path)
	_, werr := f.WriteString(body)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return 0, "", werr
	}
	res, err := run([]string{"issue", "create", "--repo", repo, "--title", title, "--body-file", path})
	if err != nil {
		return 0, "", err
	}
	if res.Code != 0 {
		return 0, "", external("gh issue create exited %d: %s; run `gh auth status` and check that you can open issues on %s",
			res.Code, detail(res), repo)
	}
	found := regexp.MustCompile(`(?i)https://github\.com/` + regexp.QuoteMeta(repo) + `/issues/([0-9]+)`).FindStringSubmatch(res.Stdout)
	if found == nil {
		return 0, "", external("gh issue create succeeded but printed no issue URL for %s (%s); the issue may exist, "+
			"so a later run may file a duplicate", repo, pytext.Repr(pytext.Strip(res.Stdout)))
	}
	number, err := strconv.Atoi(found[1])
	if err != nil {
		return 0, "", external("gh issue create printed an issue number that is too large: %s", found[1])
	}
	return number, found[0], nil
}

// ListOpenIssues returns up to limit open issues as number, title and URL.
// Every failure of gh is code external.
func ListOpenIssues(repo string, limit int) ([]Issue, error) {
	if err := RequireRepo(repo); err != nil {
		return nil, err
	}
	res, err := run([]string{"issue", "list", "--repo", repo, "--state", "open", "--limit", strconv.Itoa(limit),
		"--json", "number,title,url"})
	if err != nil {
		return nil, err
	}
	if res.Code != 0 {
		return nil, external("gh issue list exited %d: %s; run `gh auth status` and check that you can read issues on %s",
			res.Code, detail(res), repo)
	}
	data, err := jsonio.Decode([]byte(res.Stdout))
	if err != nil {
		return nil, external("gh issue list printed output that is not JSON (%v); nothing was filed", err)
	}
	list, ok := data.(jsonio.Array)
	if !ok {
		return nil, shapeError()
	}
	issues := make([]Issue, 0, len(list))
	for _, v := range list {
		obj, ok := v.(jsonio.Object)
		if !ok {
			return nil, shapeError()
		}
		var issue Issue
		have := 0
		for _, m := range obj {
			switch m.Key {
			case "number":
				issue.Number = m.Value
				have++
			case "title":
				issue.Title = m.Value
				have++
			case "url":
				issue.URL = m.Value
				have++
			}
		}
		if have != 3 {
			return nil, shapeError()
		}
		issues = append(issues, issue)
	}
	return issues, nil
}

func shapeError() error {
	return external("gh issue list did not print a list of {number, title, url} objects; nothing was filed")
}
