package errors

// Exit statuses shared by command handlers. A failed check is a completed
// command reporting drift, rather than a SlicerError.
const (
	OK          = 0
	CheckFailed = 1
	Usage       = 2
	Internal    = 3
)

// SlicerError is a deliberate failure. Code is the stable machine contract;
// Message is human-readable. Command is nil before command parsing succeeds.
// File and Line carry optional source context, outside the JSON envelope.
type SlicerError struct {
	Code    string
	Message string
	Command *string
	File    string
	Line    int
}

func (e *SlicerError) Error() string { return e.Message }

// ExitCode returns success for nil, a hard failure for the five internal
// codes, and usage/validation/nothing for every other deliberate failure.
func (e *SlicerError) ExitCode() int {
	if e == nil {
		return OK
	}
	switch e.Code {
	case "corrupt", "locked", "io", "config", "schema_too_new":
		return Internal
	default:
		return Usage
	}
}

// KnownCodes returns the closed Python SlicerError code catalog, including
// subclass defaults and codes raised outside errors.py. The returned slice is
// independent of subsequent calls. Messages may change; these codes may not
// change meaning. Source: src/slicer, checked 2026-12-04.
func KnownCodes() []string {
	return []string{
		"already_exists",
		"bad_config_value",
		"bad_id",
		"bad_promote_source",
		"bad_prompt",
		"bad_ref",
		"bad_role_field",
		"bad_run_field",
		"bad_template",
		"blank_key",
		"blank_title",
		"case_collision",
		"changelog_category",
		"changelog_entry",
		"changelog_entry_exists",
		"changelog_import",
		"changelog_missing",
		"changelog_no_heading",
		"changelog_off",
		"changelog_unreleased_not_empty",
		"config",
		"contract_mismatch",
		"corrupt",
		"discovered_from_self",
		"editor_aborted",
		"error",
		"external",
		"field_in_promote_source",
		"id_taken_elsewhere",
		"invalid_branch",
		"io",
		"legacy_format",
		"locked",
		"merge_conflict",
		"merge_in_progress",
		"newline_in_field",
		"no_project",
		"no_relay_roles",
		"no_slice",
		"no_such_item",
		"no_such_record",
		"no_such_section",
		"not_git",
		"not_merged",
		"outline",
		"parent_nested",
		"parent_self",
		"question_answered",
		"question_open",
		"render",
		"run_active",
		"run_ended",
		"schema_too_new",
		"slivers_open",
		"stale_revision",
		"state",
		"unknown_prompt",
		"unknown_question",
		"unknown_role_row",
		"unknown_role_rule",
		"unknown_run",
		"unknown_template",
		"unspecified",
		"usage",
		"wrong_command",
	}
}
