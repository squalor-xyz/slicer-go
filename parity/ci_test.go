package parity

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// driftJob returns the text of the drift-check job in the CI workflow: from
// its "  drift-check:" line to the next job key or the end of the file.
func driftJob(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	start := strings.Index(text, "\n  drift-check:\n")
	if start < 0 {
		t.Fatal("ci.yml has no drift-check job")
	}
	job := text[start+1:]
	// A next job key sits at two spaces of indent.
	lines := strings.Split(job, "\n")
	for i, line := range lines[1:] {
		if len(line) > 2 && strings.HasPrefix(line, "  ") && line[2] != ' ' && line[2] != '#' {
			return strings.Join(lines[:i+1], "\n")
		}
	}
	return job
}

// The drift job is required: it runs on every push and pull request, and a
// difference from Python main fails it.
func TestCI_DriftJob_IsRequired(t *testing.T) {
	job := driftJob(t)
	if strings.Contains(job, "continue-on-error") {
		t.Error("drift-check must not set continue-on-error: a difference must fail the job")
	}
	if strings.Contains(job, "\n    if:") {
		t.Error("drift-check must not be conditional: it runs on every push and pull request")
	}
	if !strings.Contains(job, "go run ./parity/drift --py-src") {
		t.Error("drift-check must run the drift check")
	}
}

// The job runs the parity suite against the same Python checkout, so a
// scenario difference fails it too.
func TestCI_DriftJob_RunsParitySuite(t *testing.T) {
	job := driftJob(t)
	if !strings.Contains(job, "SLICER_PY_SRC: python-src/src") && !strings.Contains(job, "SLICER_PY_SRC=python-src/src") {
		t.Error("drift-check must set SLICER_PY_SRC to the Python checkout's src")
	}
	if !strings.Contains(job, "go test ./parity/") {
		t.Error("drift-check must run go test ./parity/")
	}
}

// The Python version is pinned: the jsonio decode details and other wording
// the parity scenarios compare change between CPython releases.
func TestCI_DriftJob_PinsPython(t *testing.T) {
	job := driftJob(t)
	if !strings.Contains(job, "actions/setup-python@") {
		t.Error("drift-check must install Python with actions/setup-python")
	}
	if !strings.Contains(job, "python-version: '3.12'") {
		t.Error("drift-check must pin python-version: '3.12'")
	}
}
