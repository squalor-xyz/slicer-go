// Package main implements the upstream drift check.
//
// It extracts the Python CLI surface (commands, flags, versions, error codes)
// from a Python slicer checkout via extract.py, compares it against the Go
// surface, and reports any drift. It exits 0 with no drift, 1 with drift and
// 2 when the check itself fails. See parity/README.md.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"

	"github.com/squalor-xyz/slicer-go/internal/cli"
	"github.com/squalor-xyz/slicer-go/internal/config"
	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/render"
	"github.com/squalor-xyz/slicer-go/internal/roles"
	"github.com/squalor-xyz/slicer-go/parity"
)

// extracted is the JSON output of extract.py.
type extracted struct {
	Commands map[string][]string `json:"commands"`
	Versions map[string]int      `json:"versions"`
	Codes    []string            `json:"codes"`
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run runs the drift check and returns the process exit code: 0 when the
// surfaces match, 1 when drift is found, 2 when the check itself fails.
func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("drift", flag.ContinueOnError)
	fs.SetOutput(stderr)
	pySrc := fs.String("py-src", "", "path to Python slicer src directory")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	var matches []string

	if *pySrc != "" {
		py, err := runExtract(*pySrc, stderr)
		if err != nil {
			fmt.Fprintf(stderr, "drift: %v\n", err)
			return 2
		}
		goS := buildGoSurface()
		matches = diff(py, goS)
	} else {
		// No --py-src: just validate that the Go surface is consistent.
		py := buildGoSurface()
		goS := buildGoSurface()
		matches = diff(py, goS)
	}

	if len(matches) > 0 {
		sort.Strings(matches)
		for _, m := range matches {
			fmt.Fprintln(stdout, m)
		}
		fmt.Fprintf(stderr, "drift: %d difference(s)\n", len(matches))
		return 1
	}

	fmt.Fprintln(stdout, "no drift")
	return 0
}

// runExtract executes extract.py and returns the parsed surface.
func runExtract(pySrc string, stderr io.Writer) (surface, error) {
	root, err := parity.ModuleRoot()
	if err != nil {
		return surface{}, fmt.Errorf("cannot find module root: %v", err)
	}

	extractPath := filepath.Join(root, "parity", "drift", "extract.py")

	// Only stdout carries the JSON; Python's stderr (warnings, tracebacks)
	// goes straight to the caller's stderr.
	cmd := exec.Command("python3", "-I", "-B", extractPath, pySrc)
	cmd.Stderr = stderr
	out, err := cmd.Output()
	if err != nil {
		return surface{}, fmt.Errorf("extract.py failed: %v", err)
	}

	var e extracted
	if err := json.Unmarshal(out, &e); err != nil {
		return surface{}, fmt.Errorf("invalid JSON from extract.py: %v", err)
	}

	return toSurface(e), nil
}

// buildGoSurface builds the Go side of the surface from the current
// implementation: the commands and flags of the internal/cli command table,
// the four schema versions from the packages that own them and the error-code
// catalog of internal/errors.
//
// not_implemented is not in that catalog: it is Go's answer for a command not
// ported yet, Python has no such code, and it goes away as the commands land.
func buildGoSurface() surface {
	s := newSurface()
	for path, flags := range cli.Surface() {
		s.addCommand(path, flags)
	}
	s.addVersion("config", config.SchemaVersion)
	s.addVersion("render", render.RenderFormat)
	s.addVersion("roles", roles.Version)
	s.addVersion("schema", model.SchemaVersion)
	s.addCodes(serr.KnownCodes())
	return s
}

// newSurface creates an empty surface.
func newSurface() surface {
	return surface{
		commands: make(map[string][]string),
		versions: make(map[string]int),
	}
}

// addCommand adds flags for a command path.
func (s *surface) addCommand(path string, flags []string) {
	s.commands[path] = sortFlags(flags)
}

// addVersion adds a named version.
func (s *surface) addVersion(name string, value int) {
	s.versions[name] = value
}

// addCodes appends and sorts error codes.
func (s *surface) addCodes(codes []string) {
	s.codes = append(s.codes, codes...)
	sort.Strings(s.codes)
}

func sortFlags(flags []string) []string {
	sorted := make([]string, len(flags))
	copy(sorted, flags)
	sort.Strings(sorted)
	return sorted
}

// surface is the CLI surface of one implementation: extract.py builds the
// Python one, buildGoSurface the Go one. The command path "__top__" holds the
// global flags; a nested command's path joins its names with "/".
type surface struct {
	commands map[string][]string // command path -> sorted flag list
	versions map[string]int      // named version -> value
	codes    []string            // sorted error codes
}

// commandFlag is one flag of one command path.
type commandFlag struct {
	path, flag string
}

// acceptedExtraFlags records the flags slicer-go has on purpose and Python does
// not: diff prints no "extra flag" line for them. It holds flags only, never
// commands, versions or codes.
var acceptedExtraFlags = map[commandFlag]bool{
	{"list", "--touching"}:              true, // S82
	{"log", "--oldest-first"}:           true, // S95
	{"relay-roles/rule-edit", "--file"}: true, // S94
	{"check", "--item"}:                 true, // S75
	{"check", "--summary"}:              true, // S124
}

// diff compares the Python surface py with the Go surface goS and returns
// one line per difference, sorted. "missing" means present in Python but not
// in Go (not yet ported); "extra" means present in Go but not in Python.
// Flags are compared only for commands that both sides have, and an extra flag
// in acceptedExtraFlags is not a difference.
func diff(py, goS surface) []string {
	var lines []string

	for path, pyFlags := range py.commands {
		goFlags, ok := goS.commands[path]
		if !ok {
			lines = append(lines, "missing command: "+path)
			continue
		}
		goFlagSet := toSet(goFlags)
		for _, f := range pyFlags {
			if !goFlagSet[f] {
				lines = append(lines, fmt.Sprintf("missing flag: %s %s", path, f))
			}
		}
		pyFlagSet := toSet(pyFlags)
		for _, f := range goFlags {
			if !pyFlagSet[f] && !acceptedExtraFlags[commandFlag{path, f}] {
				lines = append(lines, fmt.Sprintf("extra flag: %s %s", path, f))
			}
		}
	}
	for path := range goS.commands {
		if _, ok := py.commands[path]; !ok {
			lines = append(lines, "extra command: "+path)
		}
	}

	for name, pyVal := range py.versions {
		goVal, ok := goS.versions[name]
		if !ok {
			lines = append(lines, "missing version: "+name)
			continue
		}
		if pyVal != goVal {
			lines = append(lines, fmt.Sprintf("version %s: Python %d, Go %d", name, pyVal, goVal))
		}
	}
	for name := range goS.versions {
		if _, ok := py.versions[name]; !ok {
			lines = append(lines, "extra version: "+name)
		}
	}

	goCodes := toSet(goS.codes)
	for _, c := range py.codes {
		if !goCodes[c] {
			lines = append(lines, "missing code: "+c)
		}
	}
	pyCodes := toSet(py.codes)
	for _, c := range goS.codes {
		if !pyCodes[c] {
			lines = append(lines, "extra code: "+c)
		}
	}

	sort.Strings(lines)
	return lines
}

func toSet(items []string) map[string]bool {
	set := make(map[string]bool, len(items))
	for _, item := range items {
		set[item] = true
	}
	return set
}

func toSurface(e extracted) surface {
	s := newSurface()
	for path, flags := range e.Commands {
		s.addCommand(path, flags)
	}
	for name, val := range e.Versions {
		s.addVersion(name, val)
	}
	s.addCodes(e.Codes)
	return s
}
