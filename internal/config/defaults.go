package config

import "github.com/squalor-xyz/slicer-go/internal/jsonio"

// SchemaVersion is the config-file schema this build writes and fully
// understands. Load refuses a higher number as schema_too_new.
const SchemaVersion = 5

// RelayContractMax is the largest relay_contract a config may pin.
const RelayContractMax = 9999

// defaultStatuses is the status map `slicer init` writes, key to label.
var defaultStatuses = []Status{
	{Key: "open", Label: "—"},
	{Key: "done", Label: "done"},
	{Key: "parked", Label: "parked"},
	{Key: "later", Label: "later"},
}

var defaultSections = []string{"Why", "Files", "Failing tests", "Implement", "Check", "Git"}

// defaultRequiredSections is also the historical pair a config written
// before required_sections existed keeps.
var defaultRequiredSections = []string{"Implement", "Check"}

// tuiColumns are the cells tui.columns may name, in their default order.
var tuiColumns = []string{"claim", "size", "score"}

// optionalKeys are config keys written only when set, after the others; an
// absent one reads as null.
var optionalKeys = []string{"satisfies_dependencies", "relay_contract", "scope_words", "commit_render"}

func laterGroup(status string, skipFirst bool, prefix string) jsonio.Object {
	return jsonio.Object{
		{Key: "status", Value: jsonio.String(status)},
		{Key: "skip_first", Value: jsonio.Bool(skipFirst)},
		{Key: "prefix", Value: jsonio.String(prefix)},
	}
}

// defaultLater returns a new copy of the default pointers.later object.
func defaultLater() jsonio.Object {
	return jsonio.Object{
		{Key: "group_sep", Value: jsonio.String("; ")},
		{Key: "item_sep", Value: jsonio.String("/")},
		{Key: "groups", Value: jsonio.Array{
			laterGroup("open", true, ""),
			laterGroup("parked", false, "parked "),
			laterGroup("later", false, "later "),
		}},
		{Key: "suffix", Value: jsonio.String("")},
	}
}

// New returns the default config, the one `slicer init` writes.
func New() *Config {
	return &Config{
		Version:                    SchemaVersion,
		NoteKinds:                  []string{},
		IDPrefix:                   "S",
		IDWidth:                    2,
		Statuses:                   append([]Status(nil), defaultStatuses...),
		OpenStatus:                 "open",
		DoneStatus:                 "done",
		RetiredStatus:              "retired",
		ParkedStatus:               "parked",
		StartedStatus:              "started",
		ReviewStatus:               "review",
		ReviewingStatus:            "reviewing",
		Sections:                   append([]string(nil), defaultSections...),
		RequiredSections:           append([]string(nil), defaultRequiredSections...),
		Boundary:                   "**Not in this slice:**",
		DoneDir:                    "done",
		RetiredDir:                 "retired",
		ExcludeFlags:               []string{},
		HoldFlags:                  []string{"needs-owner"},
		OverlapIgnore:              []string{},
		NextFormat:                 "**{{id}}** {{title}}",
		NextEmpty:                  "nothing unmarked",
		Later:                      defaultLater(),
		GitCheck:                   true,
		RenderDriverCheck:          true,
		CommitRender:               true,
		ImplementFinish:            "done",
		TUIColumns:                 append([]string(nil), tuiColumns...),
		ChangelogEntriesDir:        "landed-changed",
		ChangelogUnreleasedHeading: "## [Unreleased]",
		ChangelogCategories:        []string{},
		ScopeWords:                 []string{},
	}
}

// Default returns the schema 5 config in the key order and with the values
// that Python `slicer init` writes to .slicer/config.json. Each call returns
// a new value that the caller may change.
func Default() jsonio.Object {
	return New().ToDict()
}

// TopLevelKeys returns the top-level config keys `slicer config` accepts, in
// the order its unknown-key error lists them: the default keys, then the
// optional ones.
func TopLevelKeys() []string {
	var keys []string
	for _, m := range Default() {
		keys = append(keys, m.Key)
	}
	return append(keys, optionalKeys...)
}
