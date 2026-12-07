package cli

import "testing"

// TestTuiCommand_ReportsAMissingProject: tui and its alias ui reach the TUI,
// which reports a directory holding no project, as every command does, before
// it takes the terminal.
func TestTuiCommand_ReportsAMissingProject(t *testing.T) {
	dir := t.TempDir()
	wantCode, _, wantErr := run(t, "plan-parallel", "--root", dir)
	if wantErr == "" {
		t.Fatal("plan-parallel accepted a directory holding no project")
	}
	for _, name := range []string{"tui", "ui"} {
		code, out, errOut := run(t, name, "--root", dir)
		if code != wantCode || out != "" || errOut != wantErr {
			t.Errorf("%s = %d, %q, %q; want %d, %q", name, code, out, errOut, wantCode, wantErr)
		}
	}
}
