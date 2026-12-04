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
)

func TestDrift_MissingFlag_Reported(t *testing.T) {
	// Python has a global flag and a command that the Go stub lacks.
	py := newSurface()
	py.addCommand("__top__", []string{"--root", "--version"})
	py.addCommand("next", []string{"--json"})

	got := diff(py, buildGoSurface())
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

	goS := buildGoSurface()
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

	goS := buildGoSurface()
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

	// Same surface: both have __top__ with --version.
	for path, flags := range goS.commands {
		py.addCommand(path, flags)
	}
	for name, val := range goS.versions {
		py.addVersion(name, val)
	}

	matches := diff(py, goS)
	if len(matches) != 0 {
		t.Fatalf("expected no drift, got: %v", matches)
	}
}

// TestDrift_BuildGoSurface tests that the stub Go surface has the expected --version flag.
func TestDrift_BuildGoSurface(t *testing.T) {
	goS := buildGoSurface()
	flags := goS.commands["__top__"]
	if len(flags) == 0 {
		t.Fatal("expected --version flag in Go surface")
	}
	found := false
	for _, f := range flags {
		if f == "--version" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected --version in top-level flags, got: %v", flags)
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

	goS := buildGoSurface()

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
// command without options and a nested subparser whose dest is not "command".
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
	want := "missing command: bare\n" +
		"missing command: next\n" +
		"missing command: relay-roles\n" +
		"missing command: relay-roles/recommend\n" +
		"missing flag: __top__ --root\n"
	if stdout.String() != want {
		t.Fatalf("stdout = %q; want %q", stdout.String(), want)
	}
}
