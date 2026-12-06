package cli

import (
	"strings"
	"testing"
)

// TestNoteVerifyAttestRetract_Commands: note-verify, note-attest and
// note-retract change the note's record through internal/ops and print what
// Python's cmd_note_verify and cmd_note_retract print, as text and as JSON; a
// repeated verifier writes, renders and records nothing; refusals are code
// usage with Python's messages.
func TestNoteVerifyAttestRetract_Commands(t *testing.T) {
	root := sliceProject(t)
	mustRun(t, "note", "S01", "--text", "a claim", "--owner", "ann", "--root", root)
	id := readItem(t, root, "S01").NoteRecords[0].ID

	if out := mustRun(t, "note-verify", "S01", "--note-id", id, "--owner", "bob", "--root", root); out != "S01 note "+id+": machine-confirmed\n" {
		t.Errorf("note-verify = %q", out)
	}
	if n := readItem(t, root, "S01").NoteRecords[0]; n.VerifiedBy != "bob" || n.Trust() != "machine-confirmed" {
		t.Errorf("after note-verify: %+v", n)
	}
	before := history(t, root)
	index := readFile(t, root+"/.slicer/index.json")
	if out := mustRun(t, "note-verify", "S01", "--note-id", id, "--owner", "bob", "--root", root); out != "S01 note "+id+": machine-confirmed (unchanged)\n" {
		t.Errorf("repeated note-verify = %q", out)
	}
	if history(t, root) != before || readFile(t, root+"/.slicer/index.json") != index {
		t.Error("a repeated verifier wrote state")
	}
	// A no-op does not render (nor, so, run the --check gate), as Python's
	// _no_change.
	code, out, errOut := run(t, "note-verify", "S01", "--note-id", id, "--owner", "bob", "--render", "--root", root)
	if code != 0 || out != "S01 note "+id+": machine-confirmed (unchanged)\n" || errOut != "" {
		t.Errorf("repeated note-verify --render = %d, %q, %q; want no render line", code, out, errOut)
	}
	json := mustRun(t, "note-verify", "S01", "--note-id", id, "--owner", "bob", "--json", "--root", root)
	if !strings.HasPrefix(json, "{\n  \"id\": \"S01\",\n  \"note_record\": {\n    \"id\": \""+id+"\",") ||
		!strings.HasSuffix(json, "\"trust\": \"machine-confirmed\"\n}\n") || !strings.Contains(json, "\"verified_by\": \"bob\"") {
		t.Errorf("note-verify --json = %q", json)
	}

	if out := mustRun(t, "note-attest", "S01", "--note-id", id, "--owner", "cy", "--root", root); out != "S01 note "+id+": human-reviewed\n" {
		t.Errorf("note-attest = %q", out)
	}
	if n := readItem(t, root, "S01").NoteRecords[0]; n.VerifiedBy != "human:cy" || n.Trust() != "human-reviewed" {
		t.Errorf("after note-attest: %+v", n)
	}
	if want := `"action": "note-attest", "from": "bob", "to": "human:cy", "note": "` + id + `", "by": "human:cy"}`; !strings.Contains(history(t, root), want) {
		t.Errorf("history lacks %s:\n%s", want, history(t, root))
	}

	if out := mustRun(t, "note-retract", "S01", "--note-id", id, "--reason", "wrong", "--owner", "dee", "--root", root); out != "S01 note "+id+": retracted by dee\n" {
		t.Errorf("note-retract = %q", out)
	}
	if n := readItem(t, root, "S01").NoteRecords[0]; n.RetractedBy != "dee" || n.RetractedReason != "wrong" || !n.Retracted() {
		t.Errorf("after note-retract: %+v", n)
	}
	if want := `"action": "note-retract", "from": "", "to": "", "note": "` + id + `", "by": "dee"}`; !strings.Contains(history(t, root), want) {
		t.Errorf("history lacks %s:\n%s", want, history(t, root))
	}
	mustRun(t, "note", "S01", "--text", "another", "--owner", "ann", "--root", root)
	id2 := readItem(t, root, "S01").NoteRecords[1].ID
	json = mustRun(t, "note-retract", "S01", "--note-id", id2, "--reason", "r", "--owner", "dee", "--json", "--root", root)
	if !strings.HasPrefix(json, "{\n  \"id\": \"S01\",\n  \"note_record\": {\n    \"id\": \""+id2+"\",") ||
		!strings.HasSuffix(json, "\"retracted_reason\": \"r\",\n    \"trust\": \"unverified\"\n  }\n}\n") {
		t.Errorf("note-retract --json = %q", json)
	}

	for _, c := range []struct {
		args    []string
		message string
	}{
		{[]string{"note-verify", "S01", "--note-id", "missing", "--owner", "bob"}, `S01 has no item note 'missing'; use show --json to find its ID`},
		{[]string{"note-verify", "S01", "--note-id", id, "--owner", "human:bob"}, "note actor must be a nonempty, one-line name without the reserved human: prefix"},
		{[]string{"note-verify", "S01", "--note-id", id, "--owner", " "}, "--owner cannot be blank"},
		{[]string{"note-retract", "S01", "--note-id", id, "--reason", "a\nb", "--owner", "dee"}, "--reason must be one nonblank line saying why the note is wrong"},
		// Already retracted is checked before the owner's name is.
		{[]string{"note-retract", "S01", "--note-id", id, "--reason", "again", "--owner", "human:x"}, "S01 note '" + id + "' was already retracted by dee at "},
	} {
		code, out, _ := run(t, append(c.args, "--json", "--root", root)...)
		if code != 2 || errorCode(t, out) != "usage" || !strings.Contains(out, c.message) {
			t.Errorf("%v = %d, %q; want usage %q", c.args, code, out, c.message)
		}
	}
}
