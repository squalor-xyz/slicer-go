package ops

import (
	"testing"
	"time"
)

// TestReject_NoteDateIsUTC: a reject note is dated by its UTC created_at, as
// Python's created_at[:10], not by the local date.
func TestReject_NoteDateIsUTC(t *testing.T) {
	defer func(saved func() time.Time) { now = saved }(now)
	// 23:30 on the 5th at UTC-5 is 04:30 on the 6th in UTC.
	now = func() time.Time { return time.Date(2026, 12, 5, 23, 30, 0, 0, time.FixedZone("X", -5*3600)) }
	st := load(t, project(t))
	st.Index.Get("S01").Status = "review"
	items, err := Reject(st, []string{"S01"}, "bad", "", "rev")
	if err != nil {
		t.Fatal(err)
	}
	n := items[0].NoteRecords[len(items[0].NoteRecords)-1]
	if n.CreatedAt != "2026-12-06T04:30:00Z" || n.Text != "**2026-12-06** — bad" {
		t.Errorf("note = %q at %q; want %q at %q", n.Text, n.CreatedAt, "**2026-12-06** — bad", "2026-12-06T04:30:00Z")
	}
}
