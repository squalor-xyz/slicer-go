package ops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// TestNoteEdit_ClearsVerification: SetNote clears verified_by and verified_at
// when the text actually changes. A note with one pre-verified record is
// edited through SetNote(load(t, root), "S01", noteID, "new text"); after
// a reload, VerifiedBy and VerifiedAt are empty while ID, Kind, By,
// CreatedAt, Attempt and StaleAfter are unchanged. History has one
// "action": "note" line whose note starts "edit <id>; cleared
// verified_by=human:ann; verified_at=". A second call with the same text
// leaves index.json byte-identical (Python test_note.py:edit clears
// verification).
func TestNoteEdit_ClearsVerification(t *testing.T) {
	t.Setenv("SLICER_CLAIM_OWNER", "test")
	noteID := "note-a1b2c3"
	now := Timestamp()
	note := model.NoteRecord{
		ID:         noteID,
		Kind:       "note",
		Text:       "original text",
		CreatedAt:  now,
		By:         "alice",
		VerifiedBy: "human:ann",
		VerifiedAt: now,
		StaleAfter: "2026-12-31",
		Attempt:    intPtr(0),
	}
	it := item("S01", "Test item")
	it.NoteRecords = []model.NoteRecord{note}
	root := itemsProject(t, []model.Item{it}, nil)
	// First call with different text clears verification.
	if err := SetNote(load(t, root), "S01", noteID, "new text"); err != nil {
		t.Fatal(err)
	}
	reloaded := load(t, root).Index.Get("S01")
	rec := reloaded.NoteRecords[0]
	if rec.VerifiedBy != "" {
		t.Errorf("after SetNote: VerifiedBy %q; want empty", rec.VerifiedBy)
	}
	if rec.VerifiedAt != "" {
		t.Errorf("after SetNote: VerifiedAt %q; want empty", rec.VerifiedAt)
	}
	if rec.ID != noteID {
		t.Errorf("after SetNote: ID %q; want %q", rec.ID, noteID)
	}
	if rec.Kind != "note" {
		t.Errorf("after SetNote: Kind %q; want note", rec.Kind)
	}
	if rec.By != "alice" {
		t.Errorf("after SetNote: By %q; want alice", rec.By)
	}
	if rec.CreatedAt != now {
		t.Errorf("after SetNote: CreatedAt %q; want %q", rec.CreatedAt, now)
	}
	if rec.Attempt == nil || *rec.Attempt != 0 {
		t.Errorf("after SetNote: Attempt %v; want 0", rec.Attempt)
	}
	if rec.StaleAfter != "2026-12-31" {
		t.Errorf("after SetNote: StaleAfter %q; want 2026-12-31", rec.StaleAfter)
	}
	if rec.Text != "new text" {
		t.Errorf("after SetNote: Text %q; want new text", rec.Text)
	}
	log := history(t, root)
	if strings.Count(log, `"action": "note"`) != 1 {
		t.Fatalf("history has no single note line:\n%s", log)
	}
	var noteLine string
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, `"action": "note"`) {
			noteLine = line
			break
		}
	}
	v, err := jsonio.Decode([]byte(noteLine))
	if err != nil {
		t.Fatalf("parse note line: %v", err)
	}
	entry, err := model.LogEntryFromDict(v)
	if err != nil {
		t.Fatalf("LogEntryFromDict: %v", err)
	}
	if !strings.HasPrefix(entry.Note, "edit "+noteID+"; cleared verified_by=human:ann; verified_at=") {
		t.Errorf("note line Note %q; want starts with edit %s; cleared verified_by=human:ann; verified_at=", entry.Note, noteID)
	}
	// Second call with same text is a no-op: index.json byte-identical.
	indexPath := filepath.Join(root, store.DirName, store.IndexName)
	before, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := SetNote(load(t, root), "S01", noteID, "new text"); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(indexPath)
	if string(after) != string(before) {
		t.Errorf("second SetNote with same text changed index.json")
	}
}

// TestNoteEdit_NoClearWhenNotVerified: SetNote with no prior verification
// writes the note line with empty cleared fields.
func TestNoteEdit_NoClearWhenNotVerified(t *testing.T) {
	t.Setenv("SLICER_CLAIM_OWNER", "test")
	noteID := "note-xxx"
	note := model.NoteRecord{ID: noteID, Kind: "note", Text: "x"}
	it := item("S01", "Test")
	it.NoteRecords = []model.NoteRecord{note}
	root := itemsProject(t, []model.Item{it}, nil)
	if err := SetNote(load(t, root), "S01", noteID, "  leading spaces  "); err != nil {
		t.Fatal(err)
	}
	log := history(t, root)
	var noteLine string
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, `"action": "note"`) {
			noteLine = line
			break
		}
	}
	v, err := jsonio.Decode([]byte(noteLine))
	if err != nil {
		t.Fatalf("parse note line: %v", err)
	}
	entry, err := model.LogEntryFromDict(v)
	if err != nil {
		t.Fatalf("LogEntryFromDict: %v", err)
	}
	wantNote := "edit " + noteID + "; cleared verified_by=; verified_at="
	if entry.Note != wantNote {
		t.Errorf("note line %q; want %q", entry.Note, wantNote)
	}
	// Text stored verbatim, not stripped.
	reloaded := load(t, root).Index.Get("S01")
	rec := reloaded.NoteRecords[0]
	if rec.Text != "  leading spaces  " {
		t.Errorf("Text %q; want '  leading spaces  ' (verbatim)", rec.Text)
	}
}

// TestVerifyNote_UnknownRefused: verifying a missing note-id returns usage.
func TestVerifyNote_UnknownRefused(t *testing.T) {
	t.Setenv("SLICER_CLAIM_OWNER", "test")
	it := item("S01", "Test")
	root := itemsProject(t, []model.Item{it}, nil)
	_, _, err := VerifyNote(load(t, root), "S01", "missing-id", nil, false)
	wantCode(t, err, "usage")
	if !strings.Contains(err.Error(), "has no item note") {
		t.Errorf("message %q does not mention missing note", err.Error())
	}
}

// TestVerifyNote_BlankOwnerRefused: --owner given but blank returns usage.
func TestVerifyNote_BlankOwnerRefused(t *testing.T) {
	t.Setenv("SLICER_CLAIM_OWNER", "test")
	noteID := "note-aaa"
	note := model.NoteRecord{ID: noteID, Kind: "note", Text: "x"}
	it := item("S01", "Test")
	it.NoteRecords = []model.NoteRecord{note}
	root := itemsProject(t, []model.Item{it}, nil)
	blank := ""
	_, _, err := VerifyNote(load(t, root), "S01", noteID, &blank, false)
	wantCode(t, err, "usage")
	if !strings.Contains(err.Error(), "--owner cannot be blank") {
		t.Errorf("message %q; want --owner cannot be blank", err.Error())
	}
}

// TestVerifyNote_AttestWithoutOwnerRefused: attest with no --owner is usage.
func TestVerifyNote_AttestWithoutOwnerRefused(t *testing.T) {
	t.Setenv("SLICER_CLAIM_OWNER", "test")
	noteID := "note-aaa"
	note := model.NoteRecord{ID: noteID, Kind: "note"}
	it := item("S01", "Test")
	it.NoteRecords = []model.NoteRecord{note}
	root := itemsProject(t, []model.Item{it}, nil)
	_, _, err := VerifyNote(load(t, root), "S01", noteID, nil, true)
	wantCode(t, err, "usage")
	if !strings.Contains(err.Error(), "note-attest needs an explicit --owner name") {
		t.Errorf("message %q; want note-attest needs", err.Error())
	}
}

// TestVerifyNote_AttestSetsHumanPrefix: attest with --owner sets human: prefix.
func TestVerifyNote_AttestSetsHumanPrefix(t *testing.T) {
	t.Setenv("SLICER_CLAIM_OWNER", "test")
	noteID := "note-aaa"
	note := model.NoteRecord{ID: noteID, Kind: "note", Text: "x", VerifiedBy: "", VerifiedAt: ""}
	it := item("S01", "Test")
	it.NoteRecords = []model.NoteRecord{note}
	root := itemsProject(t, []model.Item{it}, nil)
	owner := "alice"
	rec, changed, err := VerifyNote(load(t, root), "S01", noteID, &owner, true)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Error("expected changed=true")
	}
	if rec.VerifiedBy != "human:alice" {
		t.Errorf("verified_by %q; want human:alice", rec.VerifiedBy)
	}
	if rec.VerifiedAt == "" {
		t.Error("verified_at is empty")
	}
}

// TestVerifyNote_RepeatVerifierNoOp: re-verifying with same verifier returns changed=false.
func TestVerifyNote_RepeatVerifierNoOp(t *testing.T) {
	t.Setenv("SLICER_CLAIM_OWNER", "test")
	noteID := "note-aaa"
	now := Timestamp()
	note := model.NoteRecord{ID: noteID, Kind: "note", Text: "x", VerifiedBy: "test", VerifiedAt: now}
	it := item("S01", "Test")
	it.NoteRecords = []model.NoteRecord{note}
	root := itemsProject(t, []model.Item{it}, nil)
	owner := "test"
	rec, changed, err := VerifyNote(load(t, root), "S01", noteID, &owner, false)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Error("expected changed=false for same verifier")
	}
	if rec.VerifiedBy != "test" {
		t.Errorf("verified_by %q; want test", rec.VerifiedBy)
	}
}

// TestVerifyNote_SuccessfulNonAttestVerify: non-attest verify with owner uses
// noteActor for the actor, and the log line contains the correct action.
func TestVerifyNote_SuccessfulNonAttestVerify(t *testing.T) {
	t.Setenv("SLICER_CLAIM_OWNER", "test")
	noteID := "note-bbb"
	note := model.NoteRecord{ID: noteID, Kind: "note", Text: "x"}
	it := item("S01", "Test")
	it.NoteRecords = []model.NoteRecord{note}
	root := itemsProject(t, []model.Item{it}, nil)
	owner := "bob"
	rec, changed, err := VerifyNote(load(t, root), "S01", noteID, &owner, false)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Error("expected changed=true")
	}
	if rec.VerifiedBy != "bob" {
		t.Errorf("verified_by %q; want bob", rec.VerifiedBy)
	}
	log := history(t, root)
	var logLine string
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, `"action": "note-verify"`) {
			logLine = line
			break
		}
	}
	if logLine == "" {
		t.Fatal("expected a note-verify log line")
	}
	v, err := jsonio.Decode([]byte(logLine))
	if err != nil {
		t.Fatalf("parse log line: %v", err)
	}
	entry, err := model.LogEntryFromDict(v)
	if err != nil {
		t.Fatalf("LogEntryFromDict: %v", err)
	}
	if entry.By != "bob" {
		t.Errorf("log By %q; want bob", entry.By)
	}
}

// TestNoteActor_HumanPrefixRefused: noteActor refuses a human:-prefixed name.
func TestNoteActor_HumanPrefixRefused(t *testing.T) {
	_, err := noteActor("human:bob")
	wantCode(t, err, "usage")
	if !strings.Contains(err.Error(), "human:") {
		t.Errorf("message %q; want contains 'human:'", err.Error())
	}
}

// TestNoteActor_WhitespaceOnlyRefused: noteActor refuses a whitespace-only name.
func TestNoteActor_WhitespaceOnlyRefused(t *testing.T) {
	_, err := noteActor("   ")
	wantCode(t, err, "usage")
	if !strings.Contains(err.Error(), "nonempty") {
		t.Errorf("message %q; want contains 'nonempty'", err.Error())
	}
}

// TestNoteActor_MultiLineRefused: noteActor refuses a multi-line name.
func TestNoteActor_MultiLineRefused(t *testing.T) {
	_, err := noteActor("alice\nbob")
	wantCode(t, err, "usage")
	if !strings.Contains(err.Error(), "one-line") {
		t.Errorf("message %q; want contains 'one-line'", err.Error())
	}
}

// TestRetractNote_Successful: a valid retraction sets retracted_by,
// retracted_at, retracted_reason and writes a note-retract log line.
func TestRetractNote_Successful(t *testing.T) {
	t.Setenv("SLICER_CLAIM_OWNER", "test")
	noteID := "note-ccc"
	note := model.NoteRecord{ID: noteID, Kind: "note", Text: "x"}
	it := item("S01", "Test")
	it.NoteRecords = []model.NoteRecord{note}
	root := itemsProject(t, []model.Item{it}, nil)
	rec, err := RetractNote(load(t, root), "S01", noteID, "found duplicate", nil)
	if err != nil {
		t.Fatal(err)
	}
	if rec.RetractedBy != "test" {
		t.Errorf("retracted_by %q; want test", rec.RetractedBy)
	}
	if rec.RetractedAt == "" {
		t.Error("retracted_at is empty")
	}
	if rec.RetractedReason != "found duplicate" {
		t.Errorf("retracted_reason %q; want found duplicate", rec.RetractedReason)
	}
	log := history(t, root)
	var logLine string
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, `"action": "note-retract"`) {
			logLine = line
			break
		}
	}
	if logLine == "" {
		t.Fatal("expected a note-retract log line")
	}
	v, err := jsonio.Decode([]byte(logLine))
	if err != nil {
		t.Fatalf("parse log line: %v", err)
	}
	entry, err := model.LogEntryFromDict(v)
	if err != nil {
		t.Fatalf("LogEntryFromDict: %v", err)
	}
	if entry.By != "test" {
		t.Errorf("log By %q; want test", entry.By)
	}
}

// TestRetractNote_UnknownRefused: retracting a missing note-id returns usage.
func TestRetractNote_UnknownRefused(t *testing.T) {
	t.Setenv("SLICER_CLAIM_OWNER", "test")
	it := item("S01", "Test")
	root := itemsProject(t, []model.Item{it}, nil)
	_, err := RetractNote(load(t, root), "S01", "missing-id", "wrong", nil)
	wantCode(t, err, "usage")
}

// TestRetractNote_AlreadyRetractedRefused: a second retract is refused.
func TestRetractNote_AlreadyRetractedRefused(t *testing.T) {
	t.Setenv("SLICER_CLAIM_OWNER", "test")
	noteID := "note-aaa"
	note := model.NoteRecord{
		ID:              noteID,
		Kind:            "note",
		Text:            "x",
		RetractedBy:     "bob",
		RetractedAt:     "2026-12-05T01:00:00Z",
		RetractedReason: "wrong",
	}
	it := item("S01", "Test")
	it.NoteRecords = []model.NoteRecord{note}
	root := itemsProject(t, []model.Item{it}, nil)
	_, err := RetractNote(load(t, root), "S01", noteID, "another reason", nil)
	wantCode(t, err, "usage")
	if !strings.Contains(err.Error(), "was already retracted") {
		t.Errorf("message %q; want was already retracted", err.Error())
	}
}

// TestRetractNote_BlankReasonRefused: blank or multi-line reason is refused.
func TestRetractNote_BlankReasonRefused(t *testing.T) {
	t.Setenv("SLICER_CLAIM_OWNER", "test")
	note := model.NoteRecord{ID: "note-aaa", Kind: "note", Text: "x"}
	it := item("S01", "Test")
	it.NoteRecords = []model.NoteRecord{note}
	root := itemsProject(t, []model.Item{it}, nil)
	_, err := RetractNote(load(t, root), "S01", "note-aaa", "", nil)
	wantCode(t, err, "usage")
	if !strings.Contains(err.Error(), "must be one nonblank line") {
		t.Errorf("message %q; want nonblank line", err.Error())
	}
	// Multi-line
	_, err = RetractNote(load(t, root), "S01", "note-aaa", "line1\nline2", nil)
	wantCode(t, err, "usage")
	if !strings.Contains(err.Error(), "must be one nonblank line") {
		t.Errorf("message %q; want nonblank line", err.Error())
	}
}

// TestVerifyNote_TrustFollowsVerifier: trust is computed from verified_by on
// read: a plain verifier is machine-confirmed, an attestation human-reviewed,
// and the log line carries the previous and new verifier.
func TestVerifyNote_TrustFollowsVerifier(t *testing.T) {
	t.Setenv("SLICER_CLAIM_OWNER", "test")
	it := item("S01", "Test")
	it.NoteRecords = []model.NoteRecord{{ID: "n1", Kind: "note", Text: "x"}}
	root := itemsProject(t, []model.Item{it}, nil)
	owner := "bob"
	if _, _, err := VerifyNote(load(t, root), "S01", "n1", &owner, false); err != nil {
		t.Fatal(err)
	}
	rec := load(t, root).Index.Get("S01").NoteRecords[0]
	if got := rec.Trust(); got != "machine-confirmed" {
		t.Errorf("trust after verify %q; want machine-confirmed", got)
	}
	if _, changed, err := VerifyNote(load(t, root), "S01", "n1", &owner, true); err != nil || !changed {
		t.Fatalf("attest: changed %v, err %v", changed, err)
	}
	rec = load(t, root).Index.Get("S01").NoteRecords[0]
	if got := rec.Trust(); got != "human-reviewed" {
		t.Errorf("trust after attest %q; want human-reviewed", got)
	}
	log := history(t, root)
	if !strings.Contains(log, `"action": "note-attest", "from": "bob", "to": "human:bob", "note": "n1", "by": "human:bob"`) {
		t.Errorf("no note-attest line from bob to human:bob, by human:bob:\n%s", log)
	}
}

// TestVerifyNote_HumanOwnerRefused: a verifier named "human:" is refused, so
// only note-attest can claim human review; and without --owner the actor is
// used under the same rule.
func TestVerifyNote_HumanOwnerRefused(t *testing.T) {
	t.Setenv("SLICER_CLAIM_OWNER", "human:eve")
	it := item("S01", "Test")
	it.NoteRecords = []model.NoteRecord{{ID: "n1", Kind: "note", Text: "x"}}
	root := itemsProject(t, []model.Item{it}, nil)
	owner := "human:bob"
	_, _, err := VerifyNote(load(t, root), "S01", "n1", &owner, false)
	wantCode(t, err, "usage")
	_, _, err = VerifyNote(load(t, root), "S01", "n1", &owner, true)
	wantCode(t, err, "usage")
	_, _, err = VerifyNote(load(t, root), "S01", "n1", nil, false)
	wantCode(t, err, "usage")
	_, err = RetractNote(load(t, root), "S01", "n1", "wrong", nil)
	wantCode(t, err, "usage")
	if rec := load(t, root).Index.Get("S01").NoteRecords[0]; rec.VerifiedBy != "" || rec.RetractedAt != "" {
		t.Errorf("a refused call changed the note: %+v", rec)
	}
}

// TestRetractNote_StripsReason: the reason is stored stripped, and a blank
// --owner is refused before anything is written.
func TestRetractNote_StripsReason(t *testing.T) {
	t.Setenv("SLICER_CLAIM_OWNER", "test")
	it := item("S01", "Test")
	it.NoteRecords = []model.NoteRecord{{ID: "n1", Kind: "note", Text: "x"}}
	root := itemsProject(t, []model.Item{it}, nil)
	blank := " "
	_, err := RetractNote(load(t, root), "S01", "n1", "wrong", &blank)
	wantCode(t, err, "usage")
	if _, err := RetractNote(load(t, root), "S01", "n1", "  wrong  ", nil); err != nil {
		t.Fatal(err)
	}
	if got := load(t, root).Index.Get("S01").NoteRecords[0].RetractedReason; got != "wrong" {
		t.Errorf("retracted_reason %q; want wrong", got)
	}
}

func intPtr(i int) *int { return &i }
