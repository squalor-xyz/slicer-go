package paths

import (
	"reflect"
	"testing"
)

// body names paths, line anchors, prose and URLs in backticks, as a slice's
// Files section does.
const body = "- `internal/store/store.go`, `internal/store/store.go:12-20`\n" +
	"- `./NEWS.md`, `README.md`, `go.mod`, `docs/`, `cmd/slicer`, `internal/x`\n" +
	"- `go test ./...` and ` parity/README.md:~3 `\n" +
	"- `internal/a.go:L12`, `https://example.com/a.html`, `/`, `./`\n" +
	"- `ünï/fïle.md`, `src/a.go:12:30`, `a/b.1x`, `internal/a.go:L12`\n" +
	"- `internal/*.go`, `a/b.go:5,7`, `S01`\n"

var topLevel = []string{"README.md", "cmd"}

// TestPaths_Extract_SliceBodyPaths covers paths.py extract: backticked paths
// in first-appearance order, each once, line anchors dropped, a leading ./
// marking a path outright, root names admitting bare files and directories.
func TestPaths_Extract_SliceBodyPaths(t *testing.T) {
	got := Extract(body, topLevel)
	want := []string{"internal/store/store.go", "NEWS.md", "README.md", "docs/", "cmd/slicer", "parity/README.md", "ünï/fïle.md"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Extract = %q\nwant      %q", got, want)
	}
	if got := Extract(body, nil); reflect.DeepEqual(got, want) {
		t.Fatalf("Extract without root names admitted root-only names: %q", got)
	}
	if got := Extract("no spans here", nil); len(got) != 0 {
		t.Fatalf("Extract without spans = %q, want none", got)
	}
}

// TestPaths_BadAnchors_ReportsDroppedPaths covers paths.py bad_anchors: a span
// whose anchor makes Extract drop its path, reported once with that path; a
// URL is not reported.
func TestPaths_BadAnchors_ReportsDroppedPaths(t *testing.T) {
	got := BadAnchors(body, topLevel)
	want := []Anchor{{"internal/a.go:L12", "internal/a.go"}, {"src/a.go:12:30", "src/a.go"}, {"a/b.go:5,7", "a/b.go"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("BadAnchors = %q\nwant         %q", got, want)
	}
}

// TestAnchoredSpans: each backticked span naming a path with a :N or :N-M
// anchor comes back in order; anything else is skipped.
func TestAnchoredSpans(t *testing.T) {
	line := "see `a/b.go:12`, ` ./c.go:3-9 `, `README.md:5-5` and `a/b.go:12` again, bare a/n.go:1"
	got := AnchoredSpans(line, topLevel)
	want := []AnchoredSpan{{"a/b.go", 12, 12}, {"c.go", 3, 9}, {"README.md", 5, 5}, {"a/b.go", 12, 12}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("AnchoredSpans = %v\nwant           %v", got, want)
	}
	for _, span := range []string{
		"`a/b.go`", "`a/b.go:~3`", "`a/b.go:5,7`", "`a/b.go:12:30`", "`a/b.go:4-`",
		"`https://example.com/a.html:12`", "`a/b.go:9-3`", "`S01:3`",
		"`a/b.go:99999999999999999999`", "`a/b.go:1-99999999999999999999`",
	} {
		if got := AnchoredSpans("cites "+span, topLevel); len(got) != 0 {
			t.Errorf("AnchoredSpans(%s) = %v; want none", span, got)
		}
	}
}

// TestPaths_PathToken_Rules covers paths.py path_token on single words.
func TestPaths_PathToken_Rules(t *testing.T) {
	for _, tc := range []struct {
		word string
		top  []string
		want string
		ok   bool
	}{
		{"  ./x  ", nil, "x", true},
		{"a/b.go:~4-9", nil, "a/b.go", true},
		{"a/b.go:4-", nil, "", false},
		{"a/b", nil, "", false},
		{"a/b", []string{"a"}, "a/b", true},
		{"a", []string{"a"}, "", false},
		{"a.md", []string{"a.md"}, "a.md", true},
		{"a.md", nil, "", false},
		{"a/", nil, "a/", true},
		{"//", nil, "", false},
		{"a/b.go ", nil, "a/b.go", true},
		{"a/b.go\x1f", nil, "a/b.go", true},
		{"a/b.go:٣", nil, "a/b.go", true},
		{"a/x_1@2+3-4.go", nil, "a/x_1@2+3-4.go", true},
		{"a/b'c.go", nil, "", false},
		{"a/.go", nil, "a/.go", true},
		{"a/b.go:12:30", nil, "", false},
	} {
		got, ok := PathToken(tc.word, tc.top)
		if got != tc.want || ok != tc.ok {
			t.Errorf("PathToken(%q, %q) = %q, %v; want %q, %v", tc.word, tc.top, got, ok, tc.want, tc.ok)
		}
	}
}
