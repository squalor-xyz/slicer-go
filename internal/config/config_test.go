package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
)

// The Python expectations in this file come from Python slicer 1.23.0 (the
// `slicer` CLI) and from config.py at Python slicer main 45910a45:
//   - testdata/python/init-config.json is .slicer/config.json exactly as
//     `slicer --root DIR init` writes it;
//   - testdata/python/schema2-effective.json is `slicer config --json` for a
//     project whose .slicer/config.json is testdata/python/schema2-config.json;
//   - each quoted message is the one `slicer config` printed, or the f-string
//     in config.py.

func readFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "python", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func decodeObject(t *testing.T, text string) jsonio.Object {
	t.Helper()
	v, err := jsonio.Decode([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	obj, ok := v.(jsonio.Object)
	if !ok {
		t.Fatalf("%s is not an object", text)
	}
	return obj
}

func encode(t *testing.T, v jsonio.Value) string {
	t.Helper()
	b, err := jsonio.Encode(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func wantError(t *testing.T, err error, code, message string) {
	t.Helper()
	var e *serr.SlicerError
	if !errors.As(err, &e) {
		t.Fatalf("error = %v; want *SlicerError %s", err, code)
	}
	if e.Code != code || e.Message != message {
		t.Fatalf("error:\ngot  %s: %s\nwant %s: %s", e.Code, e.Message, code, message)
	}
}

func fromText(t *testing.T, text string) *Config {
	t.Helper()
	cfg, err := FromDict(decodeObject(t, text))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestConfig_CommitRenderDefault(t *testing.T) {
	v, err := Lookup(New().ToDict(), "commit_render")
	if err != nil || v != jsonio.Bool(true) {
		t.Errorf("commit_render = %v, %v; want true", v, err)
	}
}

func TestConfig_CommitRenderTrueNotStored(t *testing.T) {
	raw, err := Set(decodeObject(t, `{"commit_render": false}`), "commit_render", "true")
	if err != nil {
		t.Fatal(err)
	}
	if _, found := member(raw, "commit_render"); found {
		t.Errorf("default key remains stored: %s", encode(t, raw))
	}
}

func TestConfig_CommitRenderFalse(t *testing.T) {
	raw, err := Set(Default(), "commit_render", "false")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := FromDict(raw)
	if err != nil {
		t.Fatal(err)
	}
	v, err := Lookup(cfg.ToDict(), "commit_render")
	if err != nil || v != jsonio.Bool(false) {
		t.Errorf("commit_render = %v, %v; want false", v, err)
	}
}

func TestConfig_Default_MatchesPythonInit(t *testing.T) {
	want := readFile(t, "init-config.json")
	got, err := jsonio.Encode(Default())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("default config differs from Python init:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// Default returns a fresh value each call: changing one must not change the
// next.
func TestConfig_Default_IsFresh(t *testing.T) {
	a := Default()
	for i := range a {
		if a[i].Key == "hold_flags" {
			a[i].Value.(jsonio.Array)[0] = jsonio.String("changed")
		}
	}
	got, err := Lookup(Default(), "hold_flags")
	if err != nil {
		t.Fatal(err)
	}
	arr, ok := got.(jsonio.Array)
	if !ok || len(arr) != 1 || arr[0] != jsonio.String("needs-owner") {
		t.Fatalf("hold_flags = %#v; want [needs-owner]", got)
	}
}

// A schema 2 config loads without writes: retired and started are back-filled
// into statuses, review and reviewing stay off because another status already
// renders as "review", parked stays off because statuses has no parked, and
// the keys newer schemas added take their historical defaults. The effective
// config is byte-identical to Python's, and the loaded version stays 2.
func TestConfig_Schema2_HistoricalDefaults(t *testing.T) {
	cfg, err := FromDict(decodeObject(t, string(readFile(t, "schema2-config.json"))))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := encode(t, cfg.ToDict()), string(readFile(t, "schema2-effective.json")); got != want {
		t.Fatalf("effective config differs from Python:\ngot:\n%s\nwant:\n%s", got, want)
	}
	if cfg.Version != 2 {
		t.Fatalf("Version = %d; want 2", cfg.Version)
	}
	if got := cfg.SatisfyingStatuses(); !reflect.DeepEqual(got, map[string]bool{"done": true}) {
		t.Fatalf("SatisfyingStatuses = %v; want done alone", got)
	}
	if cfg.HandoffRequiresNoteKind != "" || cfg.IssuesRepo != "" {
		t.Fatalf("report requirement %q, issues repo %q; want both empty",
			cfg.HandoffRequiresNoteKind, cfg.IssuesRepo)
	}
}

// Each back-fill adds only its own status, and keeps an explicit empty role.
func TestConfig_FromDict_BackFills(t *testing.T) {
	cases := []struct {
		name, text, statuses      string
		parked, review, reviewing string
	}{
		{"no roles", `{"statuses": {"open": "—", "done": "done"}}`,
			"open done retired started review reviewing", "", "review", "reviewing"},
		{"parked present", `{"statuses": {"open": "—", "done": "done", "parked": "p"}}`,
			"open done parked retired started review reviewing", "parked", "review", "reviewing"},
		{"explicit empty", `{"statuses": {"open": "—", "done": "done"}, "retired_status": "", "started_status": "", "review_status": ""}`,
			"open done", "", "", ""},
		{"reviewing label taken", `{"statuses": {"open": "—", "done": "done", "x": "reviewing"}}`,
			"open done x retired started review", "", "review", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := fromText(t, c.text)
			var keys []string
			for _, s := range cfg.Statuses {
				keys = append(keys, s.Key)
			}
			if got := strings.Join(keys, " "); got != c.statuses {
				t.Fatalf("statuses = %s; want %s", got, c.statuses)
			}
			if cfg.ParkedStatus != c.parked || cfg.ReviewStatus != c.review || cfg.ReviewingStatus != c.reviewing {
				t.Fatalf("parked %q review %q reviewing %q; want %q %q %q", cfg.ParkedStatus,
					cfg.ReviewStatus, cfg.ReviewingStatus, c.parked, c.review, c.reviewing)
			}
		})
	}
}

// from_dict reads git_check and render_driver_check with Python bool(), and
// id.width and a sync target's count with int().
func TestConfig_FromDict_Coercion(t *testing.T) {
	cfg := fromText(t, `{"git_check": 0, "render_driver_check": "no", "id": {"width": "3"},
		"sync": {"targets": [{"name": "plan", "path": "p.md", "match": "^S:.*$", "template": "t", "count": 2.7}]}}`)
	if cfg.GitCheck || !cfg.RenderDriverCheck || cfg.IDWidth != 3 {
		t.Fatalf("git_check %v render_driver_check %v width %d; want false true 3",
			cfg.GitCheck, cfg.RenderDriverCheck, cfg.IDWidth)
	}
	got, err := Lookup(cfg.ToDict(), "sync")
	if err != nil {
		t.Fatal(err)
	}
	want := `{"targets": [{"name": "plan", "path": "p.md", "match": "^S:.*$", "count": 2, "template": "t"}]}`
	if g, w := encode(t, got), encode(t, decodeObject(t, want)); g != w {
		t.Fatalf("sync:\ngot  %s\nwant %s", g, w)
	}
}

// A sync target whose match does not compile is a config error naming it.
func TestConfig_Validate_SyncRegex(t *testing.T) {
	_, err := FromDict(decodeObject(t, `{"sync": {"targets": [{"name": "plan", "path": "p", "match": "(", "template": "t"}]}}`))
	var e *serr.SlicerError
	if !errors.As(err, &e) || e.Code != "config" ||
		!strings.HasPrefix(e.Message, "sync target 'plan': match '(' is not a valid regular expression: ") {
		t.Fatalf("error = %v", err)
	}
}

// Null values Python passes through. testdata/python/nulls-effective.json is
// `slicer config --json` (Python slicer 1.23.0) for a config.json holding
// exactly the four nulls below.
func TestConfig_Nulls_MatchPython(t *testing.T) {
	cfg := fromText(t, `{"retired_status": null, "started_status": null, "boundary": null, "done_dir": null}`)
	if got, want := encode(t, cfg.ToDict()), string(readFile(t, "nulls-effective.json")); got != want {
		t.Fatalf("effective config differs from Python:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// Each null on its own: a null retired_status or started_status turns the
// role off (no back-fill, no status), and a null boundary, done_dir or
// retired_dir loads and is written back as null.
func TestConfig_Nulls_EachKey(t *testing.T) {
	for _, key := range []string{"retired_status", "started_status", "boundary", "done_dir", "retired_dir"} {
		t.Run(key, func(t *testing.T) {
			cfg := fromText(t, `{"`+key+`": null}`)
			got, err := Lookup(cfg.ToDict(), key)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := got.(jsonio.Null); !ok {
				t.Fatalf("%s written as %s; want null", key, encode(t, got))
			}
		})
	}
	retired := fromText(t, `{"retired_status": null}`)
	if retired.RetiredStatus != "" || retired.hasStatus("retired") || retired.FinishedStatuses()["retired"] {
		t.Fatalf("null retired_status: role %q, statuses %v; want off", retired.RetiredStatus, retired.Statuses)
	}
	started := fromText(t, `{"started_status": null}`)
	if started.StartedStatus != "" || started.hasStatus("started") || started.InWork()["started"] {
		t.Fatalf("null started_status: role %q, statuses %v; want off", started.StartedStatus, started.Statuses)
	}
}

// Python compares the dirs as a set with "": two nulls are equal, so both
// null is refused like two equal dirs. An empty string is still refused.
func TestConfig_Nulls_BothDirs(t *testing.T) {
	_, err := FromDict(decodeObject(t, `{"done_dir": null, "retired_dir": null}`))
	wantError(t, err, "config", "done_dir and retired_dir must differ, and neither may be empty")
}

// A null id.prefix fails as an empty one does, as Python `not None` does.
func TestConfig_Nulls_IDPrefix(t *testing.T) {
	_, err := FromDict(decodeObject(t, `{"id": {"prefix": null}}`))
	wantError(t, err, "config", "id.prefix may not be empty")
}

// Optional keys are written only when set; unknown keys are not kept.
func TestConfig_ToDict_OptionalAndUnknownKeys(t *testing.T) {
	cfg := fromText(t, `{"zzz": 1, "satisfies_dependencies": ["done", "review"], "relay_contract": 9}`)
	d := cfg.ToDict()
	n := len(d)
	if n != len(Default())+2 {
		t.Fatalf("%d keys; want %d", n, len(Default())+2)
	}
	if d[n-2].Key != "satisfies_dependencies" || encode(t, d[n-2].Value) != "[\n  \"done\",\n  \"review\"\n]\n" {
		t.Fatalf("second to last = %s %s", d[n-2].Key, encode(t, d[n-2].Value))
	}
	if d[n-1].Key != "relay_contract" || d[n-1].Value != jsonio.Int(9) {
		t.Fatalf("last = %s %#v", d[n-1].Key, d[n-1].Value)
	}
	if _, found := member(d, "zzz"); found {
		t.Fatal("unknown key zzz written")
	}
}

func TestConfig_Validate_Messages(t *testing.T) {
	cases := []struct{ text, message string }{
		{`{"done_status": "nosuch"}`, "done_status 'nosuch' is not in statuses"},
		{`{"open_status": "nosuch"}`, "open_status 'nosuch' is not in statuses"},
		{`{"parked_status": "nosuch"}`, "parked_status 'nosuch' is not in statuses"},
		{`{"review_status": "done"}`, "review_status 'done' is already another role's status; give review its own status"},
		{`{"reviewing_status": "review"}`, "reviewing_status 'review' is already another role's status; give reviewing its own status"},
		{`{"retired_dir": "done"}`, "done_dir and retired_dir must differ, and neither may be empty"},
		{`{"done_dir": ""}`, "done_dir and retired_dir must differ, and neither may be empty"},
		{`{"statuses": {"open": "x", "done": "x"}}`, "two statuses render to the same label; they would be indistinguishable"},
		{`{"id": {"width": 0}}`, "id.width must be at least 1, not 0"},
		{`{"id": {"prefix": ""}}`, "id.prefix may not be empty"},
		{`{"id": {"prefix": "a/"}}`, "id.prefix 'a/' would produce ids that are not usable as filenames; use letters, digits, '.', '-' and '_'"},
		{`{"id": {"prefix": "x.."}}`, "id.prefix 'x..' would produce ids that are not usable as filenames; use letters, digits, '.', '-' and '_'"},
		{`{"issues_repo": "a/b..c"}`, "issues_repo 'a/b..c' is not OWNER/REPO; use letters, digits, '.', '_' or '-' in each part, or leave it empty"},
		{`{"issues_repo": "é/b"}`, "issues_repo 'é/b' is not OWNER/REPO; use letters, digits, '.', '_' or '-' in each part, or leave it empty"},
		{`{"satisfies_dependencies": []}`, "satisfies_dependencies must be a nonempty list of status keys"},
		{`{"satisfies_dependencies": ["zz", "nope", "done"]}`, "satisfies_dependencies names unknown status ['nope', 'zz']; known keys: ['done', 'later', 'open', 'parked', 'retired', 'review', 'reviewing', 'started']"},
		{`{"sections": ["Why"]}`, "required_sections entry 'Implement' is not in sections; known: ['Why']"},
		{`{"required_sections": ["Check", "Check"]}`, "required_sections repeats 'Check'"},
		{`{"required_sections": "Check"}`, "required_sections must be a list of section names"},
		{`{"implement_finish": "later"}`, "implement_finish must be 'done' or 'handoff'"},
		{`{"implement_finish": "handoff", "review_status": ""}`, "implement_finish 'handoff' needs a review_status; an empty review_status disables handoff"},
		{`{"tui": {"columns": ["x"]}}`, "tui.columns names unknown column 'x'; known: claim, size, score"},
		{`{"tui": {"columns": ["size", "size"]}}`, "tui.columns repeats 'size'"},
		{`{"tui": 3}`, "tui must be an object"},
		{`{"relay_contract": 10000}`, "relay_contract must be a whole number from 1 to 9999"},
		{`{"relay_contract": true}`, "relay_contract must be a whole number from 1 to 9999"},
		{`{"hold_flags": [" "]}`, "hold_flags must be a list of nonempty strings"},
		{`{"note_kinds": [""]}`, "note_kinds must be a list of nonempty strings"},
		{`{"overlap_ignore": [""]}`, "overlap_ignore must be a list of nonempty strings"},
		{`{"note_kinds": ["a"], "handoff_requires_note_kind": "b"}`, "handoff_requires_note_kind 'b' is not in note_kinds; add the required kind to the whitelist"},
		{`{"handoff_requires_note_kind": " "}`, "handoff_requires_note_kind must be empty or a nonempty note kind"},
		{`{"claim_owner": 5}`, "claim_owner must be a string"},
		{`{"claim_owner": "a\nb"}`, "claim_owner must be a single line"},
		{`{"changelog_path": "../x"}`, "changelog_path must be a path inside the project, relative to its root"},
		{`{"changelog_entries_dir": "C:x"}`, "changelog_entries_dir must be a path inside the project, relative to its root"},
		{`{"changelog_entries_dir": " "}`, "changelog_entries_dir may not be empty; it defaults to 'landed-changed'"},
		{`{"changelog_unreleased_heading": "####### x"}`, "changelog_unreleased_heading must be one Markdown heading line, such as '## [Unreleased]'"},
		{`{"changelog_categories": [" a"]}`, "changelog_categories must be a list of nonempty strings, each on one line with no leading or trailing space"},
		{`{"changelog_categories": ["a", "a"]}`, "changelog_categories repeats a category"},
		{`{"changelog_require_entry": 1}`, "changelog_require_entry must be true or false"},
		{`{"sync": {"targets": [{"name": "n", "path": "p", "match": "x"}]}}`, "sync target is missing 'template'"},
	}
	for _, c := range cases {
		t.Run(c.text, func(t *testing.T) {
			_, err := FromDict(decodeObject(t, c.text))
			wantError(t, err, "config", c.message)
		})
	}
}

// Python repr quoting: a value holding a single quote is shown in double
// quotes.
func TestConfig_Validate_ReprQuoting(t *testing.T) {
	_, err := FromDict(decodeObject(t, `{"done_status": "it's"}`))
	wantError(t, err, "config", `done_status "it's" is not in statuses`)
}

func TestConfig_Load(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	t.Run("ok", func(t *testing.T) {
		cfg, err := Load(write("ok.json", `{"version": 3, "done_dir": "finished"}`))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Version != 3 || cfg.DoneDir != "finished" {
			t.Fatalf("version %d done_dir %q", cfg.Version, cfg.DoneDir)
		}
	})
	t.Run("missing", func(t *testing.T) {
		p := filepath.Join(dir, "missing.json")
		_, err := Load(p)
		wantError(t, err, "config", p+": not found; run `slicer init` first")
	})
	t.Run("too new", func(t *testing.T) {
		p := write("new.json", `{"version": 6, "statuses": 3}`)
		_, err := Load(p)
		wantError(t, err, "schema_too_new", p+": written by a newer slicer (schema 6; this build knows 5). Upgrade slicer to open this project.")
	})
	t.Run("invalid json", func(t *testing.T) {
		p := write("bad.json", `{`)
		_, err := Load(p)
		var e *serr.SlicerError
		if !errors.As(err, &e) || e.Code != "config" || !strings.HasPrefix(e.Message, p+": invalid JSON: ") {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("not usable", func(t *testing.T) {
		p := write("type.json", `{"statuses": 3}`)
		_, err := Load(p)
		var e *serr.SlicerError
		if !errors.As(err, &e) || e.Code != "config" || !strings.HasPrefix(e.Message, p+": not a usable config: ") {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("invalid", func(t *testing.T) {
		p := write("invalid.json", `{"done_status": "nosuch"}`)
		_, err := Load(p)
		wantError(t, err, "config", "done_status 'nosuch' is not in statuses")
	})
}

func set(ss ...string) map[string]bool {
	m := map[string]bool{}
	for _, s := range ss {
		m[s] = true
	}
	return m
}

func TestConfig_StatusRoles(t *testing.T) {
	def := New()
	listed := fromText(t, `{"satisfies_dependencies": ["review", "done"]}`)
	handoff := fromText(t, `{"implement_finish": "handoff"}`)
	cases := []struct {
		name      string
		got, want map[string]bool
	}{
		{"satisfying default", def.SatisfyingStatuses(), set("done")},
		{"satisfying listed", listed.SatisfyingStatuses(), set("review", "done")},
		{"in work", def.InWork(), set("started", "reviewing")},
		{"finished", def.FinishedStatuses(), set("done", "retired")},
		{"handed off", def.HandedOffStatuses(), set("done", "review", "reviewing", "retired")},
		{"settled done", def.SettledStatuses(), set("done", "retired")},
		{"settled handoff", handoff.SettledStatuses(), set("done", "review", "reviewing", "retired")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if !reflect.DeepEqual(c.got, c.want) {
				t.Fatalf("got %v; want %v", c.got, c.want)
			}
		})
	}
	noRoles := fromText(t, `{"statuses": {"open": "—", "done": "done"}, "retired_status": "", "started_status": "", "review_status": ""}`)
	if got := noRoles.InWork(); len(got) != 0 {
		t.Fatalf("InWork without roles = %v; want empty", got)
	}
	if got := noRoles.FinishedStatuses(); !reflect.DeepEqual(got, set("done")) {
		t.Fatalf("FinishedStatuses without retired = %v; want done", got)
	}
}

// A loaded config holds the back-filled statuses, so the known labels are
// eight, where New (Python Config()) holds the four init writes.
func TestConfig_StatusLabels(t *testing.T) {
	cfg := fromText(t, `{}`)
	if got := cfg.StatusLabel("open"); got != "—" {
		t.Fatalf("StatusLabel(open) = %q", got)
	}
	if got := cfg.StatusLabel("custom"); got != "custom" {
		t.Fatalf("StatusLabel(custom) = %q", got)
	}
	if got, err := cfg.StatusForLabel("—"); err != nil || got != "open" {
		t.Fatalf("StatusForLabel(—) = %q, %v", got, err)
	}
	_, err := cfg.StatusForLabel("nope")
	wantError(t, err, "config", "unknown status 'nope'; known: ['done', 'later', 'parked', 'retired', 'review', 'reviewing', 'started', '—']")
}

func TestConfig_Folder(t *testing.T) {
	cfg := fromText(t, `{"done_dir": "finished", "retired_dir": "gone"}`)
	for status, want := range map[string]string{"done": "finished", "retired": "gone", "open": "", "started": "", "review": ""} {
		if got := cfg.Folder(status); got != want {
			t.Fatalf("Folder(%q) = %q; want %q", status, got, want)
		}
	}
}

// The message and code match Python slicer 1.23.0 `slicer config nosuch`,
// apart from scope_words, which only this slicer has.
const topKeys = "version, note_kinds, handoff_requires_note_kind, id, statuses, " +
	"open_status, done_status, retired_status, parked_status, started_status, " +
	"review_status, reviewing_status, sections, required_sections, boundary, " +
	"done_dir, retired_dir, exclude_flags, hold_flags, files_section, " +
	"overlap_ignore, pointers, sync, git_check, render_driver_check, " +
	"claim_owner, implement_finish, issues_repo, check_command, tui, " +
	"changelog_path, changelog_entries_dir, changelog_unreleased_heading, " +
	"changelog_categories, changelog_require_entry, satisfies_dependencies, " +
	"relay_contract, scope_words, commit_render"

// scope_words defaults to an empty list, is read from the config, refuses a
// blank entry, and is written only when nonempty, after relay_contract.
func TestConfig_ScopeWords(t *testing.T) {
	if got := fromText(t, `{}`).ScopeWords; !reflect.DeepEqual(got, []string{}) {
		t.Errorf("default ScopeWords = %#v; want an empty list", got)
	}
	words := []string{"whole module", "all packages"}
	cfg := fromText(t, `{"relay_contract": 9, "scope_words": ["whole module", "all packages"]}`)
	if !reflect.DeepEqual(cfg.ScopeWords, words) {
		t.Errorf("ScopeWords = %#v; want %q", cfg.ScopeWords, words)
	}
	for _, text := range []string{`{"scope_words": ["a", " "]}`, `{"scope_words": "a"}`} {
		_, err := FromDict(decodeObject(t, text))
		wantError(t, err, "config", "scope_words must be a list of nonempty strings")
	}

	d := cfg.ToDict()
	n := len(d)
	if d[n-2].Key != "relay_contract" || d[n-1].Key != "scope_words" ||
		encode(t, d[n-1].Value) != "[\n  \"whole module\",\n  \"all packages\"\n]\n" {
		t.Errorf("last keys = %s, %s %s", d[n-2].Key, d[n-1].Key, encode(t, d[n-1].Value))
	}
	for _, text := range []string{`{}`, `{"scope_words": []}`} {
		if _, found := member(fromText(t, text).ToDict(), "scope_words"); found {
			t.Errorf("%s: scope_words written though empty", text)
		}
	}
	if v, err := Lookup(Default(), "scope_words"); err != nil || encode(t, v) != "null\n" {
		t.Errorf("Lookup(scope_words) of the default = %v, %v; want null", v, err)
	}
	_, err := Lookup(Default(), "nosuch")
	wantError(t, err, "usage", "'nosuch' is not a config key; the top-level keys are "+topKeys)

	set, err := Set(Default(), "scope_words", `["whole module"]`)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := Lookup(set, "scope_words"); err != nil || encode(t, v) != "[\n  \"whole module\"\n]\n" {
		t.Errorf("Lookup(scope_words) after Set = %v, %v", v, err)
	}
}

func TestConfig_UnknownKey_ErrorListsKeys(t *testing.T) {
	cfg := Default()
	cfg = append(cfg, jsonio.Member{Key: "zzz", Value: jsonio.Int(1)})
	for _, key := range []string{"nosuch", "id.nosuch", "version.x", "zzz"} {
		t.Run("get "+key, func(t *testing.T) {
			_, err := Lookup(cfg, key)
			wantError(t, err, "usage", "'"+key+"' is not a config key; the top-level keys are "+topKeys)
		})
	}
	for _, key := range []string{"nosuch", "id.nosuch", "pointers.later.item_sep", "zzz"} {
		t.Run("set "+key, func(t *testing.T) {
			_, err := Set(cfg, key, "x")
			wantError(t, err, "usage", "'"+key+"' is not a config key that can be set; the top-level keys are "+topKeys)
			_, err = Unset(cfg, key)
			wantError(t, err, "usage", "'"+key+"' is not a config key that can be set; the top-level keys are "+topKeys)
		})
	}
}

// Dotted keys resolve through nested objects, as `slicer config id.width`
// does; a known optional key that is absent reads as null.
func TestConfig_Lookup_DottedAndOptional(t *testing.T) {
	cfg := Default()
	cases := []struct {
		key  string
		want string
	}{
		{"id.width", "2\n"},
		{"id", "{\n  \"prefix\": \"S\",\n  \"width\": 2\n}\n"},
		{"pointers.later.item_sep", "\"/\"\n"},
		{"satisfies_dependencies", "null\n"},
		{"relay_contract", "null\n"},
	}
	for _, c := range cases {
		t.Run(c.key, func(t *testing.T) {
			v, err := Lookup(cfg, c.key)
			if err != nil {
				t.Fatal(err)
			}
			if got := encode(t, v); got != c.want {
				t.Fatalf("Lookup(%q) = %s; want %s", c.key, got, c.want)
			}
		})
	}
}

// Set reads the value as the key's type and refuses one that does not fit,
// with the messages of `slicer config KEY VALUE`.
func TestConfig_Set_TypeErrors(t *testing.T) {
	cases := []struct{ key, value, message string }{
		{"id.width", "abc", "id.width: 'abc' is not a whole number"},
		{"id.width", "2.5", "id.width: '2.5' is not a whole number"},
		{"id.width", " 3", "id.width: ' 3' is not a whole number"},
		{"relay_contract", "abc", "relay_contract: 'abc' is not a whole number"},
		{"git_check", "True", "git_check: 'True' is not true or false"},
		{"render_driver_check", "yes", "render_driver_check: 'yes' is not true or false"},
		{"changelog_require_entry", "yes", "changelog_require_entry: 'yes' is not true or false"},
		{"sections", "[1]", "sections: expected a JSON list of strings"},
		{"satisfies_dependencies", `"done"`, "satisfies_dependencies: expected a JSON list of strings"},
		{"tui.columns", "{}", "tui.columns: expected a JSON list of strings"},
		{"statuses", "[1]", "statuses: expected a JSON object"},
		{"pointers.later", "[1]", "pointers.later: expected a JSON object"},
		{"tui", "[]", "tui: expected a JSON object"},
		{"sync.targets", "[1]", "sync.targets: expected a JSON list of objects"},
	}
	for _, c := range cases {
		t.Run(c.key+" "+c.value, func(t *testing.T) {
			_, err := Set(Default(), c.key, c.value)
			wantError(t, err, "bad_config_value", c.message)
		})
	}
	_, err := Set(Default(), "note_kinds", "a")
	var e *serr.SlicerError
	if !errors.As(err, &e) || e.Code != "bad_config_value" || !strings.HasPrefix(e.Message, "note_kinds: expected JSON (") {
		t.Fatalf("note_kinds a: %v", err)
	}
}

// A value of the right type that makes the config invalid is refused with
// the validation message.
func TestConfig_Set_ValidationErrors(t *testing.T) {
	cases := []struct{ key, value, message string }{
		{"id.width", "0", "id.width: the config would no longer be valid: id.width must be at least 1, not 0"},
		{"relay_contract", "0", "relay_contract: the config would no longer be valid: relay_contract must be a whole number from 1 to 9999"},
		{"done_status", "nosuch", "done_status: the config would no longer be valid: done_status 'nosuch' is not in statuses"},
		{"statuses", "{}", "statuses: the config would no longer be valid: open_status 'open' is not in statuses"},
		{"hold_flags", `[""]`, "hold_flags: the config would no longer be valid: hold_flags must be a list of nonempty strings"},
		{"sections", `["Why"]`, "sections: the config would no longer be valid: required_sections entry 'Implement' is not in sections; known: ['Why']"},
		{"tui.columns", `["x"]`, "tui.columns: the config would no longer be valid: tui.columns names unknown column 'x'; known: claim, size, score"},
		{"issues_repo", "a/b/c", "issues_repo: the config would no longer be valid: issues_repo 'a/b/c' is not OWNER/REPO; use letters, digits, '.', '_' or '-' in each part, or leave it empty"},
	}
	for _, c := range cases {
		t.Run(c.key+" "+c.value, func(t *testing.T) {
			_, err := Set(Default(), c.key, c.value)
			wantError(t, err, "bad_config_value", c.message)
		})
	}
}

func TestConfig_Set_RefusedKeys(t *testing.T) {
	version := "version is the schema number slicer writes; it is not set through `slicer config`"
	prefix := "id.prefix is set with `slicer id-prefix`, which also renames the index and refuses anything but a change of case"
	_, err := Set(Default(), "version", "6")
	wantError(t, err, "usage", version)
	_, err = Unset(Default(), "version")
	wantError(t, err, "usage", version)
	_, err = Set(Default(), "id.prefix", "X")
	wantError(t, err, "usage", prefix)
	_, err = Unset(Default(), "id.prefix")
	wantError(t, err, "usage", prefix)
}

// A write of the whole id object that would change the effective prefix is
// refused, set or unset, with the message Python slicer 1.23.0 gives for
// `slicer config id {}` and `slicer config id --unset` on a project whose
// prefix is T. A write that keeps the prefix goes through.
func TestConfig_IDWrite_KeepsPrefix(t *testing.T) {
	changes := "this write would change id.prefix; set it with `slicer id-prefix`, which also updates the index and refuses anything but a change of case"
	prefixT := decodeObject(t, `{"id": {"prefix": "T", "width": 2}}`)
	_, err := Unset(prefixT, "id")
	wantError(t, err, "usage", changes)
	_, err = Set(prefixT, "id", "{}")
	wantError(t, err, "usage", changes)
	_, err = Set(Default(), "id", `{"prefix": "X", "width": 2}`)
	wantError(t, err, "usage", changes)
	got, err := Unset(decodeObject(t, `{"id": {"prefix": "S", "width": 3}, "boundary": "b"}`), "id")
	if err != nil {
		t.Fatal(err)
	}
	if g, w := encode(t, got), encode(t, decodeObject(t, `{"boundary": "b"}`)); g != w {
		t.Fatalf("Unset(id) with prefix S:\ngot  %s\nwant %s", g, w)
	}
}

// Set patches only that key: the others keep their order and unknown keys
// stay, an existing key keeps its place, and a new key goes at the end.
func TestConfig_Set_Patches(t *testing.T) {
	raw := decodeObject(t, `{"zzz": 1, "id": {"prefix": "S"}, "boundary": "b"}`)
	cases := []struct{ key, value, want string }{
		{"boundary", "5", `{"zzz": 1, "id": {"prefix": "S"}, "boundary": "5"}`},
		{"done_status", "done", `{"zzz": 1, "id": {"prefix": "S"}, "boundary": "b", "done_status": "done"}`},
		{"id.width", "+3", `{"zzz": 1, "id": {"prefix": "S", "width": 3}, "boundary": "b"}`},
		{"tui.columns", `["score"]`, `{"zzz": 1, "id": {"prefix": "S"}, "boundary": "b", "tui": {"columns": ["score"]}}`},
		{"git_check", "false", `{"zzz": 1, "id": {"prefix": "S"}, "boundary": "b", "git_check": false}`},
		{"relay_contract", "9", `{"zzz": 1, "id": {"prefix": "S"}, "boundary": "b", "relay_contract": 9}`},
		{"claim_owner", "[1]", `{"zzz": 1, "id": {"prefix": "S"}, "boundary": "b", "claim_owner": "[1]"}`},
		{"id", `{"width": 3}`, `{"zzz": 1, "id": {"width": 3}, "boundary": "b"}`},
	}
	for _, c := range cases {
		t.Run(c.key, func(t *testing.T) {
			before := encode(t, raw)
			got, err := Set(raw, c.key, c.value)
			if err != nil {
				t.Fatal(err)
			}
			if g, w := encode(t, got), encode(t, decodeObject(t, c.want)); g != w {
				t.Fatalf("got:\n%s\nwant:\n%s", g, w)
			}
			if encode(t, raw) != before {
				t.Fatal("Set changed its input")
			}
		})
	}
}

// Unset removes the key, removes an object left empty, and changes nothing
// for a key the file does not hold.
func TestConfig_Unset(t *testing.T) {
	raw := decodeObject(t, `{"zzz": 1, "id": {"prefix": "S", "width": 3}, "tui": {"columns": []}, "done_status": "done"}`)
	cases := []struct{ key, want string }{
		{"done_status", `{"zzz": 1, "id": {"prefix": "S", "width": 3}, "tui": {"columns": []}}`},
		{"id.width", `{"zzz": 1, "id": {"prefix": "S"}, "tui": {"columns": []}, "done_status": "done"}`},
		{"tui.columns", `{"zzz": 1, "id": {"prefix": "S", "width": 3}, "done_status": "done"}`},
		{"boundary", `{"zzz": 1, "id": {"prefix": "S", "width": 3}, "tui": {"columns": []}, "done_status": "done"}`},
		{"pointers.next_format", `{"zzz": 1, "id": {"prefix": "S", "width": 3}, "tui": {"columns": []}, "done_status": "done"}`},
	}
	for _, c := range cases {
		t.Run(c.key, func(t *testing.T) {
			before := encode(t, raw)
			got, err := Unset(raw, c.key)
			if err != nil {
				t.Fatal(err)
			}
			if g, w := encode(t, got), encode(t, decodeObject(t, c.want)); g != w {
				t.Fatalf("got:\n%s\nwant:\n%s", g, w)
			}
			if encode(t, raw) != before {
				t.Fatal("Unset changed its input")
			}
		})
	}
	// An object the file already held empty stays, as Python leaves it: the
	// unset of a key it does not hold changes nothing.
	empty := decodeObject(t, `{"pointers": {}, "done_status": "done"}`)
	got, err := Unset(empty, "pointers.next_format")
	if err != nil {
		t.Fatal(err)
	}
	if g, w := encode(t, got), encode(t, empty); g != w {
		t.Fatalf("Unset(pointers.next_format) of an empty pointers object:\ngot  %s\nwant %s", g, w)
	}
	invalid := decodeObject(t, `{"statuses": {"open": "—", "finished": "done"}, "done_status": "finished"}`)
	_, err = Unset(invalid, "done_status")
	wantError(t, err, "bad_config_value", "done_status: the config would no longer be valid: done_status 'done' is not in statuses")
}
