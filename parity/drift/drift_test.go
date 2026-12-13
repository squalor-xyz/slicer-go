package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/config"
	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/roles"
)

// stubSurface is a fixed Go side for the diff tests: only the global
// --version flag.
func stubSurface() surface {
	s := newSurface()
	s.addCommand("__top__", []string{"--version"})
	return s
}

func TestDrift_MissingFlag_Reported(t *testing.T) {
	// Python has a global flag and a command that the Go stub lacks.
	py := newSurface()
	py.addCommand("__top__", []string{"--root", "--version"})
	py.addCommand("next", []string{"--json"})

	got := diff(py, stubSurface())
	want := []string{
		"missing command: next",
		"missing flag: __top__ --root",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("diff = %q; want %q", got, want)
	}
}

func TestDrift_SchemaBump_Reported(t *testing.T) {
	py := newSurface()
	py.addCommand("__top__", []string{"--version"})
	py.addVersion("schema", 12)

	goS := stubSurface()
	goS.addVersion("schema", 11)

	got := diff(py, goS)
	want := []string{"version schema: Python 12, Go 11"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("diff = %q; want %q", got, want)
	}
}

// TestDrift_Labels_Directions checks that "missing" always means in Python
// but not in Go, and "extra" always means in Go but not in Python.
func TestDrift_Labels_Directions(t *testing.T) {
	py := newSurface()
	py.addCommand("__top__", []string{"--version"})
	py.addCommand("both", []string{"--py-only"})
	py.addCommand("py-cmd", nil)
	py.addVersion("py-v", 1)
	py.addCodes([]string{"py-code", "shared"})

	goS := stubSurface()
	goS.addCommand("both", []string{"--go-only"})
	goS.addCommand("go-cmd", nil)
	goS.addVersion("go-v", 1)
	goS.addCodes([]string{"go-code", "shared"})

	got := diff(py, goS)
	want := []string{
		"extra code: go-code",
		"extra command: go-cmd",
		"extra flag: both --go-only",
		"extra version: go-v",
		"missing code: py-code",
		"missing command: py-cmd",
		"missing flag: both --py-only",
		"missing version: py-v",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("diff = %q; want %q", got, want)
	}
}

func TestDrift_NoDrift_Empty(t *testing.T) {
	py := newSurface()
	goS := buildGoSurface()

	// Same surface: Python's is a copy of Go's.
	for path, flags := range goS.commands {
		py.addCommand(path, flags)
	}
	for name, val := range goS.versions {
		py.addVersion(name, val)
	}
	py.addCodes(goS.codes)

	matches := diff(py, goS)
	if len(matches) != 0 {
		t.Fatalf("expected no drift, got: %v", matches)
	}
}

// TestDrift_BuildGoSurface tests that the Go surface is the internal/cli
// command table: global flags, nested commands and aliases.
func TestDrift_BuildGoSurface(t *testing.T) {
	goS := buildGoSurface()
	want := map[string][]string{
		"__top__":               {"--about", "--root", "--version"},
		"relay-roles/recommend": {"--json", "--lean", "--prefer-agent", "--root", "--select", "--split", "--well-specified"},
		"ui":                    {"--root"},
	}
	for path, flags := range want {
		if got := goS.commands[path]; !reflect.DeepEqual(got, flags) {
			t.Errorf("commands[%q] = %q; want %q", path, got, flags)
		}
	}
}

// TestGoSurface_ListsVersionsAndCodes tests that the Go surface carries the
// four schema versions and the error-code catalog from the packages that own
// them, not a copy kept in the harness.
func TestGoSurface_ListsVersionsAndCodes(t *testing.T) {
	goS := buildGoSurface()
	wantVersions := map[string]int{
		"config": config.SchemaVersion,
		"render": render.RenderFormat,
		"roles":  roles.Version,
		"schema": model.SchemaVersion,
	}
	if !reflect.DeepEqual(goS.versions, wantVersions) {
		t.Errorf("versions = %v; want %v", goS.versions, wantVersions)
	}
	want := serr.KnownCodes()
	sort.Strings(want)
	if len(want) == 0 {
		t.Fatal("serr.KnownCodes is empty")
	}
	if !reflect.DeepEqual(goS.codes, want) {
		t.Errorf("codes = %v; want %v", goS.codes, want)
	}
}

// TestDrift_DroppedAlias_ReportedMissing pins that an alias is compared as a
// command of its own: Go keeps tui but lacks its alias ui.
//
// ork:passes-on-base
func TestDrift_DroppedAlias_ReportedMissing(t *testing.T) {
	py := newSurface()
	py.addCommand("__top__", []string{"--version"})
	py.addCommand("tui", []string{"--root"})
	py.addCommand("ui", []string{"--root"})

	goS := stubSurface()
	goS.addCommand("tui", []string{"--root"})

	got := diff(py, goS)
	want := []string{"missing command: ui"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("diff = %q; want %q", got, want)
	}
}

// TestDrift_AcceptedExtraFlags checks that only an allowlisted pair of command
// and flag is dropped: an unlisted extra and a missing flag on the same command
// still print, and so does an allowlisted flag name on another command.
func TestDrift_AcceptedExtraFlags(t *testing.T) {
	cases := []struct {
		path, flag string
		accepted   bool
	}{
		{"list", "--touching", true},
		{"log", "--oldest-first", true},
		{"relay-roles/rule-edit", "--file", true},
		{"check", "--item", true},
		{"check", "--summary", true},
		{"log", "--touching", false},
	}
	for _, tc := range cases {
		py := newSurface()
		py.addCommand(tc.path, []string{"--py-only"})
		goS := newSurface()
		goS.addCommand(tc.path, []string{tc.flag, "--unlisted"})

		want := []string{"extra flag: " + tc.path + " --unlisted"}
		if !tc.accepted {
			want = append(want, "extra flag: "+tc.path+" "+tc.flag)
		}
		want = append(want, "missing flag: "+tc.path+" --py-only")
		sort.Strings(want)

		if got := diff(py, goS); !reflect.DeepEqual(got, want) {
			t.Errorf("%s %s: diff = %q; want %q", tc.path, tc.flag, got, want)
		}
	}
}

// TestDrift_SortedOutput tests that diff output is sorted.
func TestDrift_SortedOutput(t *testing.T) {
	py := newSurface()
	py.addCommand("zebra", []string{"--flag"})
	py.addCommand("alpha", []string{"--other"})
	py.addVersion("zzz", 99)
	py.addVersion("aaa", 1)
	py.addCodes([]string{"zzz", "aaa"})

	goS := stubSurface()

	matches := diff(py, goS)
	if len(matches) == 0 {
		t.Fatal("expected drift lines")
	}
	sorted := make([]string, len(matches))
	copy(sorted, matches)
	sort.Strings(sorted)
	if fmt.Sprintf("%v", matches) != fmt.Sprintf("%v", sorted) {
		t.Fatalf("output not sorted: %v vs sorted %v", matches, sorted)
	}
}

// fixtureCLI is a small stand-in for slicer.cli_parser: a global flag, a
// command without options, a nested subparser whose dest is not "command" and
// a command with an alias.
const fixtureCLI = `import argparse


def build_parser():
    parser = argparse.ArgumentParser(prog="slicer")
    parser.add_argument("--root")
    parser.add_argument("--version", action="version", version="slicer 1.0")
    sub = parser.add_subparsers(dest="command")
    nxt = sub.add_parser("next")
    nxt.add_argument("--json", action="store_true")
    sub.add_parser("bare")
    roles = sub.add_parser("relay-roles")
    roles_sub = roles.add_subparsers(dest="relay_roles_command")
    rec = roles_sub.add_parser("recommend")
    rec.add_argument("--json", action="store_true")
    tui = sub.add_parser("tui", aliases=["ui"])
    tui.add_argument("--root")
    return parser
`

// fixtureErrors has SlicerError, a direct and a transitive subclass with a
// code attribute, an unrelated class and INTERNAL_CODES as a frozenset. The
// transitive subclass comes first, so one pass over the classes misses it.
const fixtureErrors = `INTERNAL_CODES = frozenset({"internal_only"})


class DeepError(OutlineError):
    code = "deep"


class SlicerError(Exception):
    code = "error"


class OutlineError(SlicerError):
    code = "outline"


class Unrelated(Exception):
    code = "not_a_code"
`

const fixtureOps = `def fail():
    raise SlicerError("bad", code="literal_code")
`

// requirePython3 skips t when python3 is not on PATH.
func requirePython3(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("drift: python3 not found: " + err.Error())
	}
}

// writeFixture writes a fake slicer package under a new src directory and
// returns that directory. files maps a name under slicer/ to its content.
func writeFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	src := t.TempDir()
	pkg := filepath.Join(src, "slicer")
	if err := os.Mkdir(pkg, 0o755); err != nil {
		t.Fatal(err)
	}
	all := map[string]string{"__init__.py": ""}
	for name, content := range files {
		all[name] = content
	}
	for name, content := range all {
		if err := os.WriteFile(filepath.Join(pkg, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return src
}

// extractFixture runs extract.py over the standard fixture package.
func extractFixture(t *testing.T) surface {
	t.Helper()
	requirePython3(t)
	src := writeFixture(t, map[string]string{
		"cli_parser.py": fixtureCLI,
		"errors.py":     fixtureErrors,
		"ops.py":        fixtureOps,
		"model.py":      "SCHEMA_VERSION = 7\n",
	})
	var stderr bytes.Buffer
	s, err := runExtract(src, &stderr)
	if err != nil {
		t.Fatalf("runExtract: %v; stderr: %s", err, stderr.String())
	}
	return s
}

func hasCode(s surface, code string) bool {
	for _, c := range s.codes {
		if c == code {
			return true
		}
	}
	return false
}

func TestExtract_NestedSubcommands(t *testing.T) {
	s := extractFixture(t)
	if got, ok := s.commands["relay-roles/recommend"]; !ok || !reflect.DeepEqual(got, []string{"--json"}) {
		t.Fatalf("relay-roles/recommend = %q (present %v); want [--json]; commands: %v", got, ok, s.commands)
	}
	if _, ok := s.commands["relay-roles"]; !ok {
		t.Fatalf("relay-roles not extracted; commands: %v", s.commands)
	}
	if got, ok := s.commands["bare"]; !ok || len(got) != 0 {
		t.Fatalf("bare = %q (present %v); want present with no flags; commands: %v", got, ok, s.commands)
	}
}

// TestExtract_Alias_OwnPath pins that extract.py reports an alias as its own
// command path, with the flags of the command it names.
//
// ork:passes-on-base
func TestExtract_Alias_OwnPath(t *testing.T) {
	s := extractFixture(t)
	want := []string{"--root"}
	for _, path := range []string{"tui", "ui"} {
		if got := s.commands[path]; !reflect.DeepEqual(got, want) {
			t.Errorf("commands[%q] = %q; want %q; commands: %v", path, got, want, s.commands)
		}
	}
}

func TestExtract_TopLevelFlags(t *testing.T) {
	s := extractFixture(t)
	want := []string{"--root", "--version"}
	if got := s.commands["__top__"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("__top__ = %q; want %q; commands: %v", got, want, s.commands)
	}
}

func TestExtract_ErrorClassCodes(t *testing.T) {
	s := extractFixture(t)
	for _, code := range []string{"error", "outline", "deep"} {
		if !hasCode(s, code) {
			t.Errorf("class code %q not extracted; codes: %v", code, s.codes)
		}
	}
	if hasCode(s, "not_a_code") {
		t.Errorf("code of a non-SlicerError class extracted; codes: %v", s.codes)
	}
}

func TestExtract_InternalCodes(t *testing.T) {
	s := extractFixture(t)
	if !hasCode(s, "internal_only") {
		t.Fatalf("INTERNAL_CODES member not extracted; codes: %v", s.codes)
	}
}

// TestExtract_CodeLiterals guards code= literal collection, which the
// round-1 extractor already did.
//
// ork:passes-on-base
func TestExtract_CodeLiterals(t *testing.T) {
	s := extractFixture(t)
	if !hasCode(s, "literal_code") {
		t.Fatalf("code= literal not extracted; codes: %v", s.codes)
	}
	if s.versions["schema"] != 7 {
		t.Fatalf("versions = %v; want schema 7", s.versions)
	}
}

func TestRunExtract_StderrKeptOutOfJSON(t *testing.T) {
	requirePython3(t)
	src := writeFixture(t, map[string]string{
		"cli_parser.py": "import sys\nsys.stderr.write(\"warning: deprecated\\n\")\n" + fixtureCLI,
	})
	var stderr bytes.Buffer
	s, err := runExtract(src, &stderr)
	if err != nil {
		t.Fatalf("runExtract: %v", err)
	}
	if !strings.Contains(stderr.String(), "warning: deprecated") {
		t.Fatalf("Python stderr not passed through; stderr: %q", stderr.String())
	}
	if _, ok := s.commands["next"]; !ok {
		t.Fatalf("commands not extracted: %v", s.commands)
	}
}

func TestRun_ExtractFailure_Exit2(t *testing.T) {
	requirePython3(t)
	src := writeFixture(t, map[string]string{
		"cli_parser.py": "raise RuntimeError(\"boom\")\n",
	})
	var stdout, stderr bytes.Buffer
	code := run([]string{"--py-src", src}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("exit = %d; want 2; stderr: %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "RuntimeError: boom") {
		t.Fatalf("traceback not shown; stderr: %q", stderr.String())
	}
}

func TestRun_Drift_Exit1(t *testing.T) {
	requirePython3(t)
	src := writeFixture(t, map[string]string{"cli_parser.py": fixtureCLI})
	var stdout, stderr bytes.Buffer
	code := run([]string{"--py-src", src}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("exit = %d; want 1; stderr: %s", code, stderr.String())
	}
	// The fixture's commands against the real Go table: a command only the
	// fixture has, flags only Go has, and a command only Go has.
	for _, line := range []string{
		"missing command: bare\n",
		"extra flag: __top__ --about\n",
		"extra flag: next --lean\n",
		"extra command: show\n",
	} {
		if !strings.Contains(stdout.String(), line) {
			t.Errorf("stdout lacks %q; stdout: %q", line, stdout.String())
		}
	}
	if strings.Contains(stdout.String(), "missing flag: __top__ --root") ||
		strings.Contains(stdout.String(), "missing command: relay-roles/recommend") {
		t.Errorf("stdout reports a flag or command Go has; stdout: %q", stdout.String())
	}
}
