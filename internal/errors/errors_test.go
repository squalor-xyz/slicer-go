package errors

import (
	"reflect"
	"strings"
	"testing"
)

func TestError_StateCodes_ExitThree(t *testing.T) {
	for _, code := range []string{"corrupt", "locked", "io", "config", "schema_too_new"} {
		t.Run(code, func(t *testing.T) {
			if got := (&SlicerError{Code: code}).ExitCode(); got != 3 {
				t.Fatalf("ExitCode(%s) = %d, want 3", code, got)
			}
		})
	}
}

// TestError_OtherCodes tests Implement steps 1 and 2.
func TestError_OtherCodes(t *testing.T) {
	want := strings.Fields("already_exists bad_config_value bad_id bad_promote_source bad_prompt bad_ref bad_role_field bad_run_field bad_template blank_key blank_title case_collision changelog_category changelog_entry changelog_entry_exists changelog_import changelog_missing changelog_no_heading changelog_off changelog_unreleased_not_empty config contract_mismatch corrupt discovered_from_self editor_aborted error external field_in_promote_source id_taken_elsewhere invalid_branch io legacy_format locked merge_conflict merge_in_progress newline_in_field no_project no_relay_roles no_slice no_such_item no_such_record no_such_section not_git not_merged outline parent_nested parent_self question_answered question_open render run_active run_ended schema_too_new slivers_open stale_revision state unknown_prompt unknown_question unknown_role_row unknown_role_rule unknown_run unknown_template unspecified usage wrong_command")
	if got := KnownCodes(); !reflect.DeepEqual(got, want) {
		t.Fatalf("KnownCodes = %v, want %v", got, want)
	}
	for _, code := range want {
		if code == "corrupt" || code == "locked" || code == "io" || code == "config" || code == "schema_too_new" {
			continue
		}
		t.Run(code, func(t *testing.T) {
			if got := (&SlicerError{Code: code}).ExitCode(); got != 2 {
				t.Fatalf("ExitCode(%s) = %d, want 2", code, got)
			}
		})
	}
}

func TestError_MessageAndExitStatuses(t *testing.T) {
	e := &SlicerError{Code: "io", Message: "cannot read", File: "input.json", Line: 4}
	if got := e.Error(); got != "cannot read" {
		t.Fatalf("Error = %q", got)
	}
	if got := []int{OK, CheckFailed, Usage, Internal}; !reflect.DeepEqual(got, []int{0, 1, 2, 3}) {
		t.Fatalf("exit statuses = %v", got)
	}
	var success *SlicerError
	if got := success.ExitCode(); got != 0 {
		t.Fatalf("success exit = %d", got)
	}
}
