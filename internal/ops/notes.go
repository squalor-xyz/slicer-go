package ops

import (
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/model"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
	"github.com/squalor-xyz/slicer-go/internal/store"
)

// findNote returns the item's note record with the id, or code usage. what
// is how the refusal names the note.
func findNote(st *store.State, id, noteID, what string) (*model.NoteRecord, error) {
	it, err := requireItem(st.Index, id)
	if err != nil {
		return nil, err
	}
	for i := range it.NoteRecords {
		if it.NoteRecords[i].ID == noteID {
			return &it.NoteRecords[i], nil
		}
	}
	return nil, stateErr("usage", "%s has no %s %s; use show --json to find its ID", id, what, pytext.Repr(noteID))
}

// noteOwner is the name a note command acts as: an explicit --owner, which
// must not be blank, or else the actor (SLICER_CLAIM_OWNER and the rest). Either
// way it passes noteActor, so it is one line and never "human:"-prefixed.
func noteOwner(st *store.State, owner *string) (string, error) {
	if owner == nil {
		actor, err := Actor(st, "")
		if err != nil {
			return "", err
		}
		return noteActor(actor)
	}
	if pytext.Strip(*owner) == "" {
		return "", stateErr("usage", "--owner cannot be blank")
	}
	return noteActor(*owner)
}

// verifyPlan checks a note-verify or note-attest and returns the note, the
// verifier it would set and the history action, writing nothing. A blank
// --owner, an unknown note and a missing attest --owner are code usage. A
// verifier is the --owner, or the actor when there is none; with attest it is
// "human:" plus the --owner, which must be given.
func verifyPlan(st *store.State, id, noteID string, owner *string, attest bool) (*model.NoteRecord, string, string, error) {
	rec, err := findNote(st, id, noteID, "item note")
	if err != nil {
		return nil, "", "", err
	}
	if attest && owner == nil {
		return nil, "", "", stateErr("usage", "note-attest needs an explicit --owner name")
	}
	by, err := noteOwner(st, owner)
	if err != nil {
		return nil, "", "", err
	}
	if attest {
		return rec, "human:" + by, "note-attest", nil
	}
	return rec, by, "note-verify", nil
}

// VerifyUnchanged runs VerifyNote's checks without writing and reports
// whether the note is already verified by the verifier the call would set. A
// command uses it to skip the save and render of a no-op, as Python's
// _no_change.
func VerifyUnchanged(st *store.State, id, noteID string, owner *string, attest bool) (*model.NoteRecord, bool, error) {
	rec, verifier, _, err := verifyPlan(st, id, noteID, owner, attest)
	if err != nil {
		return nil, false, err
	}
	return rec, rec.VerifiedBy == verifier, nil
}

// VerifyNote is `slicer note-verify` and, with attest, `slicer note-attest`.
// It sets the note's verified_by and verified_at, and trust follows from the
// verifier on read: a "human:" prefix is human-reviewed, any other name
// machine-confirmed. A note already verified by the same verifier is left as
// it is and returns changed false, writing nothing. Otherwise it records
// "note-verify" (or "note-attest") from the previous verifier to the new one,
// with the note id, by the verifier, so an attestation is by "human:NAME".
func VerifyNote(st *store.State, id, noteID string, owner *string, attest bool) (*model.NoteRecord, bool, error) {
	rec, verifier, action, err := verifyPlan(st, id, noteID, owner, attest)
	if err != nil {
		return nil, false, err
	}
	if rec.VerifiedBy == verifier {
		return rec, false, nil
	}
	prev := rec.VerifiedBy
	rec.VerifiedBy = verifier
	rec.VerifiedAt = Timestamp()
	if err := st.SaveIndex(); err != nil {
		return nil, false, err
	}
	return rec, true, Record(st, id, action, prev, verifier, rec.ID, verifier)
}

// RetractNote is `slicer note-retract`: it marks the note wrong by setting
// retracted_by, retracted_at and retracted_reason. The reason is stripped and
// must be one nonblank line. A blank --owner, an unknown note, a bad reason
// and a note already retracted are code usage, checked in that order; only
// then does the owner (or the actor) pass noteActor. It records
// "note-retract" with the note id, by the owner.
func RetractNote(st *store.State, id, noteID, reason string, owner *string) (*model.NoteRecord, error) {
	rec, err := findNote(st, id, noteID, "item note")
	if err != nil {
		return nil, err
	}
	if owner != nil && pytext.Strip(*owner) == "" {
		return nil, stateErr("usage", "--owner cannot be blank")
	}
	reason = pytext.Strip(reason)
	if reason == "" || strings.ContainsAny(reason, "\n\r") {
		return nil, stateErr("usage", "--reason must be one nonblank line saying why the note is wrong")
	}
	if rec.RetractedAt != "" {
		return nil, stateErr("usage", "%s note %s was already retracted by %s at %s", id, pytext.Repr(noteID), rec.RetractedBy, rec.RetractedAt)
	}
	by, err := noteOwner(st, owner)
	if err != nil {
		return nil, err
	}
	rec.RetractedBy = by
	rec.RetractedAt = Timestamp()
	rec.RetractedReason = reason
	if err := st.SaveIndex(); err != nil {
		return nil, err
	}
	return rec, Record(st, id, "note-retract", "", "", rec.ID, by)
}

// SetNote edits the text of the note by id. The text is kept as given. When it
// is unchanged nothing is written. Otherwise the old verification no longer
// vouches for the new text, so verified_by and verified_at are cleared, and it
// records "note" with "edit ID; cleared verified_by=PREV; verified_at=PREV".
func SetNote(st *store.State, id string, noteID, text string) error {
	rec, err := findNote(st, id, noteID, "note")
	if err != nil {
		return err
	}
	if rec.Text == text {
		return nil
	}
	prevBy := rec.VerifiedBy
	prevAt := rec.VerifiedAt
	rec.Text = text
	rec.VerifiedBy = ""
	rec.VerifiedAt = ""
	if err := st.SaveIndex(); err != nil {
		return err
	}
	note := "edit " + rec.ID + "; cleared verified_by=" + prevBy + "; verified_at=" + prevAt
	return Record(st, id, "note", "", "", note, "")
}
