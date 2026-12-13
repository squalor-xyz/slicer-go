package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
)

// Status is one entry of the statuses map: the key a user types and the
// label that renders.
type Status struct{ Key, Label string }

// SyncTarget is one derived line in a document slicer does not otherwise own.
type SyncTarget struct {
	Name, Path, Match, Template string
	Count                       int
}

func (t SyncTarget) toDict() jsonio.Object {
	return jsonio.Object{
		{Key: "name", Value: jsonio.String(t.Name)},
		{Key: "path", Value: jsonio.String(t.Path)},
		{Key: "match", Value: jsonio.String(t.Match)},
		{Key: "count", Value: jsonio.Int(t.Count)},
		{Key: "template", Value: jsonio.String(t.Template)},
	}
}

// Config is the typed form of .slicer/config.json. Statuses keep their file
// order. SatisfiesDependencies is nil and RelayContract is nil while their
// keys are absent. Later is kept as the file holds it.
type Config struct {
	Version                    int
	NoteKinds                  []string
	HandoffRequiresNoteKind    string
	IDPrefix                   string
	IDWidth                    int
	Statuses                   []Status
	OpenStatus                 string
	DoneStatus                 string
	RetiredStatus              string
	ParkedStatus               string
	StartedStatus              string
	ReviewStatus               string
	ReviewingStatus            string
	Sections                   []string
	RequiredSections           []string
	Boundary                   string
	DoneDir                    string
	RetiredDir                 string
	ExcludeFlags               []string
	HoldFlags                  []string
	FilesSection               string
	OverlapIgnore              []string
	NextFormat                 string
	NextEmpty                  string
	Later                      jsonio.Value
	SyncTargets                []SyncTarget
	GitCheck                   bool
	RenderDriverCheck          bool
	CommitRender               bool
	ClaimOwner                 string
	ImplementFinish            string
	SatisfiesDependencies      []string
	IssuesRepo                 string
	CheckCommand               string
	TUIColumns                 []string
	RelayContract              *int
	ChangelogPath              string
	ChangelogEntriesDir        string
	ChangelogUnreleasedHeading string
	ChangelogCategories        []string
	ChangelogRequireEntry      bool
	ScopeWords                 []string

	// nulls holds the keys among retired_status, started_status, boundary,
	// done_dir and retired_dir that the file set to null. Python carries
	// such a None through and writes it back as null; the typed field is ""
	// (for a role, off).
	nulls map[string]bool
}

// readNullable reads a string key Python passes through as None when null:
// def when absent, "" (recorded in nulls) when null.
func (c *Config) readNullable(d jsonio.Object, key, def string, dst *string) error {
	v, ok := member(d, key)
	if ok && isNull(v) {
		if c.nulls == nil {
			c.nulls = map[string]bool{}
		}
		c.nulls[key] = true
		*dst = ""
		return nil
	}
	s, err := stringField(d, key, def, nil)
	*dst = s
	return err
}

// nullable returns value for ToDict, or null when the file held null.
func (c *Config) nullable(key, value string) jsonio.Value {
	if c.nulls[key] {
		return jsonio.Null{}
	}
	return jsonio.String(value)
}

// configError is Python's ConfigError: code config.
func configError(format string, args ...any) *serr.SlicerError {
	return &serr.SlicerError{Code: "config", Message: fmt.Sprintf(format, args...)}
}

// usableError is a value of a type the config cannot use, where Python
// raises TypeError or ValueError rather than ConfigError. Load reports it as
// "not a usable config", with the path.
type usableError struct{ msg string }

func (e *usableError) Error() string { return e.msg }

func notUsable(format string, args ...any) error {
	return &usableError{msg: fmt.Sprintf(format, args...)}
}

// FromDict builds a config from a decoded config.json, as Python
// Config.from_dict does: absent keys take their defaults, the historical
// back-fills apply, unknown keys are ignored, and the result is validated.
// Every failure is code config.
func FromDict(d jsonio.Object) (*Config, error) {
	cfg, err := fromDict(d)
	if err != nil {
		var u *usableError
		if errors.As(err, &u) {
			return nil, configError("not a usable config: %s", u.msg)
		}
		return nil, err
	}
	return cfg, nil
}

func fromDict(d jsonio.Object) (*Config, error) {
	c := New()
	var err error
	if v, ok := member(d, "version"); ok {
		if c.Version, ok = pyInt(v); !ok {
			return nil, notUsable("version must be a whole number")
		}
	}
	ident, err := objectField(d, "id")
	if err != nil {
		return nil, err
	}
	// A null prefix is "", which Validate refuses as empty, as Python's
	// `not None` does.
	if v, ok := member(ident, "prefix"); ok && isNull(v) {
		c.IDPrefix = ""
	} else if c.IDPrefix, err = stringField(ident, "prefix", "S", nil); err != nil {
		return nil, err
	}
	if v, ok := member(ident, "width"); ok {
		if c.IDWidth, ok = pyInt(v); !ok {
			return nil, notUsable("id.width must be a whole number")
		}
	}
	pointers, err := objectField(d, "pointers")
	if err != nil {
		return nil, err
	}
	if err := c.readStatuses(d); err != nil {
		return nil, err
	}
	strs := []struct {
		dst  *string
		d    jsonio.Object
		key  string
		def  string
		fail error
	}{
		{&c.HandoffRequiresNoteKind, d, "handoff_requires_note_kind", "", configError("handoff_requires_note_kind must be a string")},
		{&c.OpenStatus, d, "open_status", "open", nil},
		{&c.DoneStatus, d, "done_status", "done", nil},
		{&c.FilesSection, d, "files_section", "", configError("files_section must be a string")},
		{&c.NextFormat, pointers, "next_format", "**{{id}}** {{title}}", nil},
		{&c.NextEmpty, pointers, "next_empty", "nothing unmarked", nil},
		{&c.ClaimOwner, d, "claim_owner", "", configError("claim_owner must be a string")},
		{&c.ImplementFinish, d, "implement_finish", "done", configError("implement_finish must be 'done' or 'handoff'")},
		{&c.IssuesRepo, d, "issues_repo", "", configError("issues_repo must be a string")},
		{&c.CheckCommand, d, "check_command", "", configError("check_command must be a string")},
		{&c.ChangelogPath, d, "changelog_path", "", configError("changelog_path must be a string")},
		{&c.ChangelogEntriesDir, d, "changelog_entries_dir", "landed-changed", configError("changelog_entries_dir must be a string")},
		{&c.ChangelogUnreleasedHeading, d, "changelog_unreleased_heading", "## [Unreleased]", configError("changelog_unreleased_heading must be a string")},
	}
	for _, s := range strs {
		if *s.dst, err = stringField(s.d, s.key, s.def, s.fail); err != nil {
			return nil, err
		}
	}
	for _, s := range []struct {
		dst      *string
		key, def string
	}{
		{&c.Boundary, "boundary", "**Not in this slice:**"},
		{&c.DoneDir, "done_dir", "done"},
		{&c.RetiredDir, "retired_dir", "retired"},
	} {
		if err := c.readNullable(d, s.key, s.def, s.dst); err != nil {
			return nil, err
		}
	}
	lists := []struct {
		dst  *[]string
		key  string
		fail error
	}{
		{&c.NoteKinds, "note_kinds", configError("note_kinds must be a list of nonempty strings")},
		{&c.Sections, "sections", notUsable("sections must be a list of strings")},
		{&c.RequiredSections, "required_sections", configError("required_sections must be a list of section names")},
		{&c.ExcludeFlags, "exclude_flags", notUsable("exclude_flags must be a list of strings")},
		{&c.HoldFlags, "hold_flags", configError("hold_flags must be a list of nonempty strings")},
		{&c.OverlapIgnore, "overlap_ignore", configError("overlap_ignore must be a list of nonempty strings")},
		{&c.ChangelogCategories, "changelog_categories", configError("changelog_categories must be a list of nonempty strings, each on one line with no leading or trailing space")},
		{&c.ScopeWords, "scope_words", configError("scope_words must be a list of nonempty strings")},
	}
	for _, l := range lists {
		if v, ok := member(d, l.key); ok {
			if *l.dst, ok = stringList(v); !ok {
				return nil, l.fail
			}
		}
	}
	if v, ok := member(pointers, "later"); ok {
		c.Later = clone(v)
	}
	if c.SyncTargets, err = readSyncTargets(d); err != nil {
		return nil, err
	}
	if v, ok := member(d, "git_check"); ok {
		c.GitCheck = truthy(v)
	}
	if v, ok := member(d, "render_driver_check"); ok {
		c.RenderDriverCheck = truthy(v)
	}
	if v, ok := member(d, "commit_render"); ok {
		c.CommitRender = truthy(v)
	}
	if v, ok := member(d, "satisfies_dependencies"); ok && !isNull(v) {
		listed, ok := stringList(v)
		if !ok || len(listed) == 0 {
			return nil, configError("satisfies_dependencies must be a nonempty list of status keys")
		}
		c.SatisfiesDependencies = listed
	}
	if v, ok := member(d, "tui"); ok {
		tui, ok := v.(jsonio.Object)
		if !ok {
			return nil, configError("tui must be an object")
		}
		if v, ok := member(tui, "columns"); ok {
			if c.TUIColumns, ok = stringList(v); !ok {
				return nil, configError("tui.columns must be a list of column names; known: %s", strings.Join(tuiColumns, ", "))
			}
		}
	}
	if v, ok := member(d, "relay_contract"); ok && !isNull(v) {
		n, ok := jsonInt(v)
		if !ok {
			return nil, configError("relay_contract must be a whole number from 1 to %d", RelayContractMax)
		}
		c.RelayContract = &n
	}
	if v, ok := member(d, "changelog_require_entry"); ok {
		b, ok := v.(jsonio.Bool)
		if !ok {
			return nil, configError("changelog_require_entry must be true or false")
		}
		c.ChangelogRequireEntry = bool(b)
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return c, nil
}

// readStatuses reads statuses and the status roles, with Python's back-fills
// for configs written before a role existed: a missing retired, started,
// review or reviewing role adds only its own status, review and reviewing
// stay off when another status already renders with their label, and parked
// defaults only when statuses holds it.
func (c *Config) readStatuses(d jsonio.Object) error {
	if v, ok := member(d, "statuses"); ok {
		obj, ok := v.(jsonio.Object)
		if !ok {
			return notUsable("statuses must be an object")
		}
		c.Statuses = make([]Status, 0, len(obj))
		for _, m := range obj {
			label, ok := m.Value.(jsonio.String)
			if !ok {
				return notUsable("statuses must map each status to a string label")
			}
			c.Statuses = append(c.Statuses, Status{Key: m.Key, Label: string(label)})
		}
	}
	add := func(key string) {
		if key != "" && !c.hasStatus(key) {
			c.Statuses = append(c.Statuses, Status{Key: key, Label: key})
		}
	}
	// A null retired_status or started_status is off: no back-fill.
	if err := c.readNullable(d, "retired_status", "retired", &c.RetiredStatus); err != nil {
		return err
	}
	add(c.RetiredStatus)
	parked, present, err := optionalString(d, "parked_status")
	if err != nil {
		return err
	}
	if !present {
		parked = ""
		if c.hasStatus("parked") {
			parked = "parked"
		}
	}
	c.ParkedStatus = parked
	if err := c.readNullable(d, "started_status", "started", &c.StartedStatus); err != nil {
		return err
	}
	add(c.StartedStatus)
	review, present, err := optionalString(d, "review_status")
	if err != nil {
		return err
	}
	if !present {
		review = "review"
		if !c.hasStatus(review) && c.labelUsed(review) {
			review = ""
		}
	}
	c.ReviewStatus = review
	add(review)
	reviewing, present, err := optionalString(d, "reviewing_status")
	if err != nil {
		return err
	}
	if !present {
		reviewing = ""
		if review != "" {
			reviewing = "reviewing"
		}
		if reviewing != "" && !c.hasStatus(reviewing) && c.labelUsed(reviewing) {
			reviewing = ""
		}
	}
	c.ReviewingStatus = reviewing
	add(reviewing)
	return nil
}

func readSyncTargets(d jsonio.Object) ([]SyncTarget, error) {
	sync, err := objectField(d, "sync")
	if err != nil {
		return nil, err
	}
	v, ok := member(sync, "targets")
	if !ok {
		return []SyncTarget{}, nil
	}
	arr, ok := v.(jsonio.Array)
	if !ok {
		return nil, notUsable("sync.targets must be a list")
	}
	targets := make([]SyncTarget, 0, len(arr))
	for _, item := range arr {
		obj, ok := item.(jsonio.Object)
		if !ok {
			return nil, notUsable("a sync target must be an object")
		}
		var t SyncTarget
		for _, f := range []struct {
			key string
			dst *string
		}{{"name", &t.Name}, {"path", &t.Path}, {"match", &t.Match}, {"template", &t.Template}} {
			v, ok := member(obj, f.key)
			if !ok {
				return nil, configError("sync target is missing '%s'", f.key)
			}
			s, ok := v.(jsonio.String)
			if !ok {
				return nil, notUsable("sync target %s must be a string", f.key)
			}
			*f.dst = string(s)
		}
		t.Count = 1
		if v, ok := member(obj, "count"); ok {
			if t.Count, ok = pyInt(v); !ok {
				return nil, notUsable("sync target count must be a whole number")
			}
		}
		targets = append(targets, t)
	}
	return targets, nil
}

// Validate checks the config as Python Config.validate does, in the same
// order, and returns the first problem as code config.
func (c *Config) Validate() error {
	for _, p := range c.OverlapIgnore {
		if strings.TrimSpace(p) == "" {
			return configError("overlap_ignore must be a list of nonempty strings")
		}
	}
	if err := c.validateChangelog(); err != nil {
		return err
	}
	for _, f := range c.HoldFlags {
		if strings.TrimSpace(f) == "" {
			return configError("hold_flags must be a list of nonempty strings")
		}
	}
	for _, w := range c.ScopeWords {
		if strings.TrimSpace(w) == "" {
			return configError("scope_words must be a list of nonempty strings")
		}
	}
	for _, k := range c.NoteKinds {
		if strings.TrimSpace(k) == "" {
			return configError("note_kinds must be a list of nonempty strings")
		}
	}
	h := c.HandoffRequiresNoteKind
	if h != "" && strings.TrimSpace(h) == "" {
		return configError("handoff_requires_note_kind must be empty or a nonempty note kind")
	}
	if h != "" && len(c.NoteKinds) > 0 && !slices.Contains(c.NoteKinds, h) {
		return configError("handoff_requires_note_kind %s is not in note_kinds; add the required kind to the whitelist", repr(h))
	}
	if c.IssuesRepo != "" && !validRepo(c.IssuesRepo) {
		return configError("issues_repo %s is not OWNER/REPO; use letters, digits, '.', '_' or '-' in each part, or leave it empty", repr(c.IssuesRepo))
	}
	seen := map[string]bool{}
	for _, name := range c.TUIColumns {
		if !slices.Contains(tuiColumns, name) {
			return configError("tui.columns names unknown column %s; known: %s", repr(name), strings.Join(tuiColumns, ", "))
		}
		if seen[name] {
			return configError("tui.columns repeats %s", repr(name))
		}
		seen[name] = true
	}
	if c.RelayContract != nil && (*c.RelayContract < 1 || *c.RelayContract > RelayContractMax) {
		return configError("relay_contract must be a whole number from 1 to %d", RelayContractMax)
	}
	if c.SatisfiesDependencies != nil {
		if len(c.SatisfiesDependencies) == 0 {
			return configError("satisfies_dependencies must be a nonempty list of status keys")
		}
		var unknown []string
		for _, s := range c.SatisfiesDependencies {
			if !c.hasStatus(s) && !slices.Contains(unknown, s) {
				unknown = append(unknown, s)
			}
		}
		if len(unknown) > 0 {
			slices.Sort(unknown)
			var keys []string
			for _, s := range c.Statuses {
				keys = append(keys, s.Key)
			}
			slices.Sort(keys)
			return configError("satisfies_dependencies names unknown status %s; known keys: %s", reprList(unknown), reprList(keys))
		}
	}
	if err := c.validateRoles(); err != nil {
		return err
	}
	seen = map[string]bool{}
	for _, name := range c.RequiredSections {
		if !slices.Contains(c.Sections, name) {
			return configError("required_sections entry %s is not in sections; known: %s", repr(name), reprList(c.Sections))
		}
		if seen[name] {
			return configError("required_sections repeats %s", repr(name))
		}
		seen[name] = true
	}
	if c.ImplementFinish != "done" && c.ImplementFinish != "handoff" {
		return configError("implement_finish must be 'done' or 'handoff'")
	}
	if c.ImplementFinish == "handoff" && c.ReviewStatus == "" {
		return configError("implement_finish 'handoff' needs a review_status; an empty review_status disables handoff")
	}
	// Python: len({done_dir, retired_dir, ""}) != 3. A null dir is None,
	// which is neither "" nor any string, and two nulls are equal.
	doneNull, retiredNull := c.nulls["done_dir"], c.nulls["retired_dir"]
	if !doneNull && c.DoneDir == "" || !retiredNull && c.RetiredDir == "" ||
		doneNull == retiredNull && c.DoneDir == c.RetiredDir {
		return configError("done_dir and retired_dir must differ, and neither may be empty")
	}
	labels := map[string]bool{}
	for _, s := range c.Statuses {
		labels[s.Label] = true
	}
	if len(labels) != len(c.Statuses) {
		return configError("two statuses render to the same label; they would be indistinguishable")
	}
	if c.IDPrefix == "" {
		return configError("id.prefix may not be empty")
	}
	// Python checks a sample id, prefix plus max(width, 1) zeros. The sample
	// is capped so a huge width cannot exhaust memory; the zeros never change
	// whether the id is valid.
	if !validID(c.IDPrefix + strings.Repeat("0", min(max(c.IDWidth, 1), 64))) {
		return configError("id.prefix %s would produce ids that are not usable as filenames; use letters, digits, '.', '-' and '_'", repr(c.IDPrefix))
	}
	if c.IDWidth < 1 {
		return configError("id.width must be at least 1, not %d", c.IDWidth)
	}
	if strings.ContainsAny(c.ClaimOwner, "\n\r") {
		return configError("claim_owner must be a single line")
	}
	for _, t := range c.SyncTargets {
		if _, err := syntax.Parse(t.Match, syntax.Perl); err != nil {
			return configError("sync target %s: match %s is not a valid regular expression: %v", repr(t.Name), repr(t.Match), err)
		}
	}
	return nil
}

func (c *Config) validateRoles() error {
	if !c.hasStatus(c.OpenStatus) {
		return configError("open_status %s is not in statuses", repr(c.OpenStatus))
	}
	if !c.hasStatus(c.DoneStatus) {
		return configError("done_status %s is not in statuses", repr(c.DoneStatus))
	}
	for _, role := range []struct{ name, status string }{
		{"retired_status", c.RetiredStatus},
		{"parked_status", c.ParkedStatus},
		{"started_status", c.StartedStatus},
	} {
		if role.status != "" && !c.hasStatus(role.status) {
			return configError("%s %s is not in statuses", role.name, repr(role.status))
		}
	}
	others := []string{c.OpenStatus, c.DoneStatus, c.RetiredStatus, c.ParkedStatus, c.StartedStatus}
	if c.ReviewStatus != "" {
		if !c.hasStatus(c.ReviewStatus) {
			return configError("review_status %s is not in statuses", repr(c.ReviewStatus))
		}
		if slices.Contains(others, c.ReviewStatus) {
			return configError("review_status %s is already another role's status; give review its own status", repr(c.ReviewStatus))
		}
	}
	if c.ReviewingStatus != "" {
		if !c.hasStatus(c.ReviewingStatus) {
			return configError("reviewing_status %s is not in statuses", repr(c.ReviewingStatus))
		}
		if slices.Contains(append(others, c.ReviewStatus), c.ReviewingStatus) {
			return configError("reviewing_status %s is already another role's status; give reviewing its own status", repr(c.ReviewingStatus))
		}
	}
	return nil
}

func (c *Config) validateChangelog() error {
	for _, p := range []struct{ key, value string }{
		{"changelog_path", c.ChangelogPath},
		{"changelog_entries_dir", c.ChangelogEntriesDir},
	} {
		parts := strings.Split(strings.ReplaceAll(p.value, "\\", "/"), "/")
		if strings.HasPrefix(p.value, "/") || strings.HasPrefix(p.value, "\\") ||
			slices.Contains(parts, "..") || hasDriveLetter(p.value) {
			return configError("%s must be a path inside the project, relative to its root", p.key)
		}
	}
	if strings.TrimSpace(c.ChangelogEntriesDir) == "" {
		return configError("changelog_entries_dir may not be empty; it defaults to 'landed-changed'")
	}
	if !validHeading(c.ChangelogUnreleasedHeading) {
		return configError("changelog_unreleased_heading must be one Markdown heading line, such as '## [Unreleased]'")
	}
	seen := map[string]bool{}
	for _, name := range c.ChangelogCategories {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" || trimmed != name || strings.ContainsAny(name, "\n\r") {
			return configError("changelog_categories must be a list of nonempty strings, each on one line with no leading or trailing space")
		}
		seen[name] = true
	}
	if len(seen) != len(c.ChangelogCategories) {
		return configError("changelog_categories repeats a category")
	}
	return nil
}

// hasDriveLetter reports whether s starts with a Windows drive, such as C:.
func hasDriveLetter(s string) bool {
	return len(s) >= 2 && s[1] == ':' && (s[0] >= 'A' && s[0] <= 'Z' || s[0] >= 'a' && s[0] <= 'z')
}

// validHeading matches Python re.fullmatch(r"#{1,6} +\S.*", h) on one line.
func validHeading(h string) bool {
	if strings.ContainsAny(h, "\n\r") {
		return false
	}
	i := 0
	for i < len(h) && h[i] == '#' {
		i++
	}
	if i < 1 || i > 6 {
		return false
	}
	j := i
	for j < len(h) && h[j] == ' ' {
		j++
	}
	if j == i || j == len(h) {
		return false
	}
	r, _ := utf8.DecodeRuneInString(h[j:])
	return !unicode.IsSpace(r)
}

func isIDChar(r rune) bool {
	return r < utf8.RuneSelf && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
}

// validID reports whether id is usable as a filename, as Python ids.is_valid
// answers for the samples Validate builds: an ASCII letter or digit first,
// then ASCII letters, digits, '.', '-' and '_', and no "..".
func validID(id string) bool {
	if id == "" || strings.Contains(id, "..") {
		return false
	}
	for i, r := range id {
		if !isIDChar(r) && (i == 0 || !strings.ContainsRune(".-_", r)) {
			return false
		}
	}
	return true
}

// validRepo reports whether s is OWNER/REPO: two nonempty parts of ASCII
// letters, digits, '.', '_' and '-', and no "..".
func validRepo(s string) bool {
	owner, repo, ok := strings.Cut(s, "/")
	if !ok || strings.Contains(s, "..") {
		return false
	}
	for _, part := range []string{owner, repo} {
		if part == "" {
			return false
		}
		for _, r := range part {
			if !isIDChar(r) && !strings.ContainsRune("._-", r) {
				return false
			}
		}
	}
	return true
}

// ToDict returns the config as config.json holds it, in Python's key order,
// with the current schema version. satisfies_dependencies, relay_contract and
// scope_words are written only when set, and commit_render only when false;
// unknown keys of the file are not kept.
func (c *Config) ToDict() jsonio.Object {
	targets := jsonio.Array{}
	for _, t := range c.SyncTargets {
		targets = append(targets, t.toDict())
	}
	statuses := jsonio.Object{}
	for _, s := range c.Statuses {
		statuses = append(statuses, jsonio.Member{Key: s.Key, Value: jsonio.String(s.Label)})
	}
	str := func(s string) jsonio.Value { return jsonio.String(s) }
	out := jsonio.Object{
		{Key: "version", Value: jsonio.Int(SchemaVersion)},
		{Key: "note_kinds", Value: strings2array(c.NoteKinds)},
		{Key: "handoff_requires_note_kind", Value: str(c.HandoffRequiresNoteKind)},
		{Key: "id", Value: jsonio.Object{
			{Key: "prefix", Value: str(c.IDPrefix)},
			{Key: "width", Value: jsonio.Int(c.IDWidth)},
		}},
		{Key: "statuses", Value: statuses},
		{Key: "open_status", Value: str(c.OpenStatus)},
		{Key: "done_status", Value: str(c.DoneStatus)},
		{Key: "retired_status", Value: c.nullable("retired_status", c.RetiredStatus)},
		{Key: "parked_status", Value: str(c.ParkedStatus)},
		{Key: "started_status", Value: c.nullable("started_status", c.StartedStatus)},
		{Key: "review_status", Value: str(c.ReviewStatus)},
		{Key: "reviewing_status", Value: str(c.ReviewingStatus)},
		{Key: "sections", Value: strings2array(c.Sections)},
		{Key: "required_sections", Value: strings2array(c.RequiredSections)},
		{Key: "boundary", Value: c.nullable("boundary", c.Boundary)},
		{Key: "done_dir", Value: c.nullable("done_dir", c.DoneDir)},
		{Key: "retired_dir", Value: c.nullable("retired_dir", c.RetiredDir)},
		{Key: "exclude_flags", Value: strings2array(c.ExcludeFlags)},
		{Key: "hold_flags", Value: strings2array(c.HoldFlags)},
		{Key: "files_section", Value: str(c.FilesSection)},
		{Key: "overlap_ignore", Value: strings2array(c.OverlapIgnore)},
		{Key: "pointers", Value: jsonio.Object{
			{Key: "next_format", Value: str(c.NextFormat)},
			{Key: "next_empty", Value: str(c.NextEmpty)},
			{Key: "later", Value: clone(c.Later)},
		}},
		{Key: "sync", Value: jsonio.Object{{Key: "targets", Value: targets}}},
		{Key: "git_check", Value: jsonio.Bool(c.GitCheck)},
		{Key: "render_driver_check", Value: jsonio.Bool(c.RenderDriverCheck)},
		{Key: "claim_owner", Value: str(c.ClaimOwner)},
		{Key: "implement_finish", Value: str(c.ImplementFinish)},
		{Key: "issues_repo", Value: str(c.IssuesRepo)},
		{Key: "check_command", Value: str(c.CheckCommand)},
		{Key: "tui", Value: jsonio.Object{{Key: "columns", Value: strings2array(c.TUIColumns)}}},
		{Key: "changelog_path", Value: str(c.ChangelogPath)},
		{Key: "changelog_entries_dir", Value: str(c.ChangelogEntriesDir)},
		{Key: "changelog_unreleased_heading", Value: str(c.ChangelogUnreleasedHeading)},
		{Key: "changelog_categories", Value: strings2array(c.ChangelogCategories)},
		{Key: "changelog_require_entry", Value: jsonio.Bool(c.ChangelogRequireEntry)},
	}
	if c.SatisfiesDependencies != nil {
		out = append(out, jsonio.Member{Key: "satisfies_dependencies", Value: strings2array(c.SatisfiesDependencies)})
	}
	if c.RelayContract != nil {
		out = append(out, jsonio.Member{Key: "relay_contract", Value: jsonio.Int(*c.RelayContract)})
	}
	if len(c.ScopeWords) > 0 {
		out = append(out, jsonio.Member{Key: "scope_words", Value: strings2array(c.ScopeWords)})
	}
	if !c.CommitRender {
		out = append(out, jsonio.Member{Key: "commit_render", Value: jsonio.Bool(false)})
	}
	return out
}

// Load reads and validates a config.json. A missing file, invalid JSON and a
// value of an unusable type are code config with the path; a schema newer
// than SchemaVersion is schema_too_new, checked before anything else;
// a validation problem is code config with its own message.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, configError("%s: not found; run `slicer init` first", path)
		}
		return nil, &serr.SlicerError{Code: "io", Message: fmt.Sprintf("%s: %v", path, err)}
	}
	v, err := jsonio.Decode(data)
	if err != nil {
		return nil, configError("%s: invalid JSON: %v", path, err)
	}
	d, ok := v.(jsonio.Object)
	if !ok {
		return nil, configError("%s: not a usable config: the config is not a JSON object", path)
	}
	if ver, ok := member(d, "version"); ok {
		n, isInt := jsonInt(ver)
		if b, isBool := ver.(jsonio.Bool); isBool {
			n, isInt = 0, true
			if b {
				n = 1
			}
		}
		if isInt && n > SchemaVersion {
			return nil, &serr.SlicerError{Code: "schema_too_new", Message: fmt.Sprintf(
				"%s: written by a newer slicer (schema %d; this build knows %d). Upgrade slicer to open this project.",
				path, n, SchemaVersion)}
		}
	}
	cfg, err := fromDict(d)
	if err != nil {
		var u *usableError
		if errors.As(err, &u) {
			return nil, configError("%s: not a usable config: %s", path, u.msg)
		}
		return nil, err
	}
	return cfg, nil
}

func statusSet(statuses ...string) map[string]bool {
	set := map[string]bool{}
	for _, s := range statuses {
		if s != "" {
			set[s] = true
		}
	}
	return set
}

// InWork returns the statuses that mean someone is on an item: started and
// reviewing, without an empty role.
func (c *Config) InWork() map[string]bool {
	return statusSet(c.StartedStatus, c.ReviewingStatus)
}

// SatisfyingStatuses returns the statuses a dependency may be in for its
// dependents to proceed: satisfies_dependencies when set, which is
// authoritative, otherwise done_status alone.
func (c *Config) SatisfyingStatuses() map[string]bool {
	if c.SatisfiesDependencies == nil {
		return map[string]bool{c.DoneStatus: true}
	}
	set := map[string]bool{}
	for _, s := range c.SatisfiesDependencies {
		set[s] = true
	}
	return set
}

// HandedOffStatuses returns the statuses in which a sliver no longer holds
// its parent's handoff: the satisfying statuses plus review, reviewing, done
// and retired.
func (c *Config) HandedOffStatuses() map[string]bool {
	set := c.SatisfyingStatuses()
	for s := range statusSet(c.ReviewStatus, c.ReviewingStatus, c.DoneStatus, c.RetiredStatus) {
		set[s] = true
	}
	delete(set, "")
	return set
}

// SettledStatuses returns the statuses in which a sliver no longer holds its
// parent in next and readiness: the finished statuses when implement_finish
// is done, otherwise the handed-off statuses.
func (c *Config) SettledStatuses() map[string]bool {
	if c.ImplementFinish == "done" {
		return c.FinishedStatuses()
	}
	return c.HandedOffStatuses()
}

// FinishedStatuses returns done and retired, without an empty role.
func (c *Config) FinishedStatuses() map[string]bool {
	return statusSet(c.DoneStatus, c.RetiredStatus)
}

// Folder returns the slices/ subdirectory a slice in status lives in:
// done_dir for done_status, retired_dir for retired_status, and "" for every
// other status, whose slice stays in slices/.
func (c *Config) Folder(status string) string {
	switch {
	case status == "":
		return ""
	case status == c.DoneStatus:
		return c.DoneDir
	case status == c.RetiredStatus:
		return c.RetiredDir
	}
	return ""
}

// StatusLabel returns the label status renders as, or status itself when
// statuses does not list it.
func (c *Config) StatusLabel(status string) string {
	for _, s := range c.Statuses {
		if s.Key == status {
			return s.Label
		}
	}
	return status
}

// StatusForLabel returns the first status that renders as label.
func (c *Config) StatusForLabel(label string) (string, error) {
	var labels []string
	for _, s := range c.Statuses {
		if s.Label == label {
			return s.Key, nil
		}
		labels = append(labels, s.Label)
	}
	slices.Sort(labels)
	return "", configError("unknown status %s; known: %s", repr(label), reprList(labels))
}

func (c *Config) hasStatus(key string) bool {
	for _, s := range c.Statuses {
		if s.Key == key {
			return true
		}
	}
	return false
}

func (c *Config) labelUsed(label string) bool {
	for _, s := range c.Statuses {
		if s.Label == label {
			return true
		}
	}
	return false
}

// Dotted keys.

// nestedKeys are the objects whose members `slicer config` sets one by one.
// Other objects, such as statuses and pointers.later, are set whole.
var nestedKeys = []string{"id", "pointers", "sync", "tui"}

type valueKind int

const (
	kindString valueKind = iota
	kindInt
	kindBool
	kindStrings
	kindObject
	kindObjects
)

var keyKinds = map[string]valueKind{
	"id.width":                kindInt,
	"relay_contract":          kindInt,
	"git_check":               kindBool,
	"render_driver_check":     kindBool,
	"commit_render":           kindBool,
	"changelog_require_entry": kindBool,
	"note_kinds":              kindStrings,
	"sections":                kindStrings,
	"required_sections":       kindStrings,
	"exclude_flags":           kindStrings,
	"hold_flags":              kindStrings,
	"overlap_ignore":          kindStrings,
	"changelog_categories":    kindStrings,
	"satisfies_dependencies":  kindStrings,
	"scope_words":             kindStrings,
	"tui.columns":             kindStrings,
	"id":                      kindObject,
	"statuses":                kindObject,
	"pointers":                kindObject,
	"pointers.later":          kindObject,
	"sync":                    kindObject,
	"tui":                     kindObject,
	"sync.targets":            kindObjects,
}

const (
	versionNotSet = "version is the schema number slicer writes; it is not set through `slicer config`"
	prefixNotSet  = "id.prefix is set with `slicer id-prefix`, which also renames the index and refuses anything but a change of case"
	// prefixChanges refuses a write of the whole id object that would change
	// the effective prefix.
	prefixChanges = "this write would change id.prefix; set it with `slicer id-prefix`, which also updates the index and refuses anything but a change of case"
)

func usage(msg string) error { return &serr.SlicerError{Code: "usage", Message: msg} }

func badValue(format string, args ...any) error {
	return &serr.SlicerError{Code: "bad_config_value", Message: fmt.Sprintf(format, args...)}
}

// Lookup returns the value of key in cfg, as `slicer config KEY` reads it
// from the effective config (Config.ToDict). A dotted key such as id.width
// walks nested objects. The first segment must be one of TopLevelKeys, so an
// unknown key kept in cfg is not readable; a top-level key in that list that
// cfg lacks, such as the optional satisfies_dependencies, reads as null. Any
// other key fails with code usage and a message that lists the top-level
// keys.
func Lookup(cfg jsonio.Object, key string) (jsonio.Value, error) {
	parts := strings.Split(key, ".")
	if !slices.Contains(TopLevelKeys(), parts[0]) {
		return nil, unknownKey(key, "")
	}
	var v jsonio.Value = cfg
	for i, part := range parts {
		obj, ok := v.(jsonio.Object)
		if !ok {
			return nil, unknownKey(key, "")
		}
		next, found := member(obj, part)
		if !found {
			if i == 0 && len(parts) == 1 && key == "commit_render" {
				return jsonio.Bool(true), nil
			}
			if i == 0 && len(parts) == 1 {
				return jsonio.Null{}, nil
			}
			return nil, unknownKey(key, "")
		}
		v = next
	}
	return v, nil
}

func unknownKey(key, what string) error {
	return usage(fmt.Sprintf("%s is not a config key%s; the top-level keys are %s",
		repr(key), what, strings.Join(TopLevelKeys(), ", ")))
}

// settable checks that key is one `slicer config KEY VALUE` and --unset
// accept: a top-level key or one member of id, pointers, sync or tui, but
// neither version nor id.prefix.
func settable(key string) error {
	switch key {
	case "version":
		return usage(versionNotSet)
	case "id.prefix":
		return usage(prefixNotSet)
	}
	parent, sub, dotted := strings.Cut(key, ".")
	if !dotted && slices.Contains(TopLevelKeys(), key) {
		return nil
	}
	if dotted && slices.Contains(nestedKeys, parent) {
		if def, _ := member(Default(), parent); def != nil {
			if _, ok := member(def.(jsonio.Object), sub); ok {
				return nil
			}
		}
	}
	return unknownKey(key, " that can be set")
}

// parseValue reads text as the type of key: a whole number, true or false,
// JSON for a list or an object, and any other key's text literally.
func parseValue(key, text string) (jsonio.Value, error) {
	switch kind := keyKinds[key]; kind {
	case kindInt:
		if !isWholeNumber(text) {
			return nil, badValue("%s: %s is not a whole number", key, repr(text))
		}
		n, err := strconv.Atoi(text)
		if err != nil {
			return nil, badValue("%s: %s is not a whole number", key, repr(text))
		}
		return jsonio.Int(n), nil
	case kindBool:
		switch text {
		case "true":
			return jsonio.Bool(true), nil
		case "false":
			return jsonio.Bool(false), nil
		}
		return nil, badValue("%s: %s is not true or false", key, repr(text))
	case kindStrings, kindObject, kindObjects:
		v, err := jsonio.Decode([]byte(text))
		if err != nil {
			return nil, badValue("%s: expected JSON (%v)", key, err)
		}
		switch kind {
		case kindStrings:
			if _, ok := stringList(v); !ok {
				return nil, badValue("%s: expected a JSON list of strings", key)
			}
		case kindObject:
			if _, ok := v.(jsonio.Object); !ok {
				return nil, badValue("%s: expected a JSON object", key)
			}
		case kindObjects:
			arr, ok := v.(jsonio.Array)
			for _, item := range arr {
				if _, isObj := item.(jsonio.Object); !isObj {
					ok = false
				}
			}
			if !ok {
				return nil, badValue("%s: expected a JSON list of objects", key)
			}
		}
		return v, nil
	}
	return jsonio.String(text), nil
}

// isWholeNumber matches an optional sign and ASCII digits, nothing else.
func isWholeNumber(s string) bool {
	if strings.HasPrefix(s, "+") || strings.HasPrefix(s, "-") {
		s = s[1:]
	}
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// Set returns a copy of raw, the config.json object, with key set to value
// as `slicer config KEY VALUE` writes it. Only that key changes: the other
// keys, unknown ones included, keep their order; an existing key keeps its
// place and a new key goes at the end. value is read as the key's type. A
// key that cannot be set is code usage; a value that does not fit the key's
// type, or a result that would not load, is bad_config_value. Set does not
// check the index: refusing a change of id.width once items exist is the
// caller's job.
func Set(raw jsonio.Object, key, value string) (jsonio.Object, error) {
	if err := settable(key); err != nil {
		return nil, err
	}
	v, err := parseValue(key, value)
	if err != nil {
		return nil, err
	}
	if key == "id" && idPrefix(v) != idPrefix(member1(raw, "id")) {
		return nil, usage(prefixChanges)
	}
	out := clone(raw).(jsonio.Object)
	if parent, sub, dotted := strings.Cut(key, "."); dotted {
		obj, ok := member1(out, parent).(jsonio.Object)
		if !ok {
			obj = jsonio.Object{}
		}
		setMember(&obj, sub, v)
		setMember(&out, parent, obj)
	} else if key == "commit_render" && v == jsonio.Bool(true) {
		out = deleteMember(out, key)
	} else {
		setMember(&out, key, v)
	}
	return out, checkLoads(key, out)
}

// Unset returns a copy of raw without key, so its default applies again, as
// `slicer config KEY --unset` writes it. A key the file does not hold
// changes nothing, and an object this call left empty is removed; one the
// file already held empty stays. The key rules and the check that the
// result loads are Set's; unsetting the whole id object is refused when it
// would change the prefix back to the default.
func Unset(raw jsonio.Object, key string) (jsonio.Object, error) {
	if err := settable(key); err != nil {
		return nil, err
	}
	if key == "id" && idPrefix(nil) != idPrefix(member1(raw, "id")) {
		return nil, usage(prefixChanges)
	}
	out := clone(raw).(jsonio.Object)
	if parent, sub, dotted := strings.Cut(key, "."); dotted {
		if obj, ok := member1(out, parent).(jsonio.Object); ok {
			if _, held := member(obj, sub); !held {
				return out, checkLoads(key, out)
			}
			obj = deleteMember(obj, sub)
			if len(obj) == 0 {
				out = deleteMember(out, parent)
			} else {
				setMember(&out, parent, obj)
			}
		}
	} else {
		out = deleteMember(out, key)
	}
	return out, checkLoads(key, out)
}

func checkLoads(key string, d jsonio.Object) error {
	if _, err := fromDict(d); err != nil {
		return badValue("%s: the config would no longer be valid: %s", key, errorMessage(err))
	}
	return nil
}

func errorMessage(err error) string {
	var e *serr.SlicerError
	if errors.As(err, &e) {
		return e.Message
	}
	return err.Error()
}

// idPrefix returns the prefix an id object gives: its prefix member, or the
// default S when it has none.
func idPrefix(v jsonio.Value) string {
	obj, _ := v.(jsonio.Object)
	if s, ok := member1(obj, "prefix").(jsonio.String); ok {
		return string(s)
	}
	return "S"
}

// JSON helpers.

func member(obj jsonio.Object, key string) (jsonio.Value, bool) {
	for _, m := range obj {
		if m.Key == key {
			return m.Value, true
		}
	}
	return nil, false
}

// member1 returns the value of key, or nil.
func member1(obj jsonio.Object, key string) jsonio.Value {
	v, _ := member(obj, key)
	return v
}

func setMember(obj *jsonio.Object, key string, v jsonio.Value) {
	for i := range *obj {
		if (*obj)[i].Key == key {
			(*obj)[i].Value = v
			return
		}
	}
	*obj = append(*obj, jsonio.Member{Key: key, Value: v})
}

func deleteMember(obj jsonio.Object, key string) jsonio.Object {
	return slices.DeleteFunc(obj, func(m jsonio.Member) bool { return m.Key == key })
}

func clone(v jsonio.Value) jsonio.Value {
	switch x := v.(type) {
	case jsonio.Object:
		out := make(jsonio.Object, len(x))
		for i, m := range x {
			out[i] = jsonio.Member{Key: m.Key, Value: clone(m.Value)}
		}
		return out
	case jsonio.Array:
		out := make(jsonio.Array, len(x))
		for i, item := range x {
			out[i] = clone(item)
		}
		return out
	}
	return v
}

func isNull(v jsonio.Value) bool {
	_, ok := v.(jsonio.Null)
	return ok
}

// objectField returns the object under key, or an empty one when absent.
func objectField(d jsonio.Object, key string) (jsonio.Object, error) {
	v, ok := member(d, key)
	if !ok {
		return jsonio.Object{}, nil
	}
	obj, ok := v.(jsonio.Object)
	if !ok {
		return nil, notUsable("%s must be an object", key)
	}
	return obj, nil
}

// stringField returns the string under key, def when absent, and fail (or a
// not-usable error when fail is nil) for any other type.
func stringField(d jsonio.Object, key, def string, fail error) (string, error) {
	v, ok := member(d, key)
	if !ok {
		return def, nil
	}
	s, ok := v.(jsonio.String)
	if !ok {
		if fail != nil {
			return "", fail
		}
		return "", notUsable("%s must be a string", key)
	}
	return string(s), nil
}

// optionalString returns the string under key; an absent key or null is
// not present.
func optionalString(d jsonio.Object, key string) (string, bool, error) {
	v, ok := member(d, key)
	if !ok || isNull(v) {
		return "", false, nil
	}
	s, ok := v.(jsonio.String)
	if !ok {
		return "", false, notUsable("%s must be a string", key)
	}
	return string(s), true, nil
}

func stringList(v jsonio.Value) ([]string, bool) {
	arr, ok := v.(jsonio.Array)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		s, ok := item.(jsonio.String)
		if !ok {
			return nil, false
		}
		out = append(out, string(s))
	}
	return out, true
}

func strings2array(ss []string) jsonio.Array {
	out := make(jsonio.Array, 0, len(ss))
	for _, s := range ss {
		out = append(out, jsonio.String(s))
	}
	return out
}

// jsonInt returns v when it is a JSON integer, as Python isinstance(v, int)
// is for a value json.loads made, without bool.
func jsonInt(v jsonio.Value) (int, bool) {
	switch x := v.(type) {
	case jsonio.Int:
		return int(x), true
	case jsonio.Number:
		if strings.ContainsAny(string(x), ".eE") {
			return 0, false
		}
		n, err := strconv.Atoi(string(x))
		return n, err == nil
	}
	return 0, false
}

// pyInt converts v as Python int() does for the values JSON holds: an
// integer, a finite number truncated toward zero, a bool, or a string of an
// optionally signed integer with surrounding spaces.
func pyInt(v jsonio.Value) (int, bool) {
	if n, ok := jsonInt(v); ok {
		return n, true
	}
	var f float64
	switch x := v.(type) {
	case jsonio.Bool:
		if x {
			return 1, true
		}
		return 0, true
	case jsonio.String:
		n, err := strconv.Atoi(strings.TrimSpace(string(x)))
		return n, err == nil
	case jsonio.Float:
		f = float64(x)
	case jsonio.Number:
		var err error
		if f, err = strconv.ParseFloat(string(x), 64); err != nil {
			return 0, false
		}
	default:
		return 0, false
	}
	if f != f || f > 1e18 || f < -1e18 {
		return 0, false
	}
	return int(f), true
}

// truthy is Python bool() of a JSON value.
func truthy(v jsonio.Value) bool {
	switch x := v.(type) {
	case jsonio.Bool:
		return bool(x)
	case jsonio.Null:
		return false
	case jsonio.Int:
		return x != 0
	case jsonio.Float:
		return x != 0
	case jsonio.Number:
		f, err := strconv.ParseFloat(string(x), 64)
		return err != nil || f != 0
	case jsonio.String:
		return x != ""
	case jsonio.Array:
		return len(x) > 0
	case jsonio.Object:
		return len(x) > 0
	}
	return true
}

// repr returns s as Python repr() writes a str.
func repr(s string) string {
	quote := byte('\'')
	if strings.Contains(s, "'") && !strings.Contains(s, "\"") {
		quote = '"'
	}
	b := []byte{quote}
	for _, r := range s {
		switch {
		case r == '\\':
			b = append(b, `\\`...)
		case r == rune(quote):
			b = append(b, '\\', quote)
		case r == '\t':
			b = append(b, `\t`...)
		case r == '\n':
			b = append(b, `\n`...)
		case r == '\r':
			b = append(b, `\r`...)
		case unicode.IsPrint(r):
			b = utf8.AppendRune(b, r)
		case r < 0x100:
			b = fmt.Appendf(b, `\x%02x`, r)
		case r < 0x10000:
			b = fmt.Appendf(b, `\u%04x`, r)
		default:
			b = fmt.Appendf(b, `\U%08x`, r)
		}
	}
	return string(append(b, quote))
}

// reprList returns ss as Python repr() writes a list of str.
func reprList(ss []string) string {
	parts := make([]string, len(ss))
	for i, s := range ss {
		parts[i] = repr(s)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}
