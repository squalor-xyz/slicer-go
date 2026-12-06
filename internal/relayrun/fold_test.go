package relayrun

import (
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
)

// question is the `question` object of an ask event.
func question(id, title string) Event {
	return Event{
		{Key: "id", Value: jsonio.String(id)},
		{Key: "title", Value: jsonio.String(title)},
		{Key: "options", Value: jsonio.Array{
			jsonio.Object{{Key: "label", Value: jsonio.String("a")}, {Key: "summary", Value: jsonio.String("first")}},
			jsonio.Object{{Key: "label", Value: jsonio.String("b")}, {Key: "summary", Value: jsonio.String("second")}},
		}},
		{Key: "recommend", Value: jsonio.String("a")},
		{Key: "blocker", Value: jsonio.Bool(false)},
		{Key: "key", Value: jsonio.String("")},
		{Key: "reasoning", Value: jsonio.String("")},
	}
}

func linesOf(events ...Event) []Located {
	var out []Located
	for i, e := range events {
		out = append(out, Located{Line: i + 1, Event: e})
	}
	return out
}

// An event seen twice counts once: a copy of a run's events in a second file
// changes nothing. A copy that were folded again would ask the question twice
// and put a second entry into the step's history.
func TestFold_DuplicateEvents_Dropped(t *testing.T) {
	begin := BeginEvent("run-1", minutes(0), []string{"s1"}, "wt")
	create := StepEvent(StepSpec{Run: "run-1", At: minutes(1), Step: "1", Phase: "start", Fields: Fields{Role: "implementer", Agent: "Codex CLI"}})
	ask := StepEvent(StepSpec{Run: "run-1", At: minutes(2), Step: "1", Phase: "start", Question: question("q1", "Which?")})
	shared := Source{Path: "shared.jsonl", Events: linesOf(begin, create, ask)}
	local := Source{Path: "local.jsonl", Events: linesOf(create, ask)}

	runs, err := Fold([]Source{shared, local}, minutes(3), 1)
	if err != nil {
		t.Fatalf("Fold: %v", err)
	}
	if len(runs) != 1 || len(runs[0].Steps) != 1 {
		t.Fatalf("runs = %+v, want one run with one step", runs)
	}
	step := runs[0].Steps[0]
	if len(step.Questions) != 1 {
		t.Errorf("questions = %d, want the question once", len(step.Questions))
	}
	if len(step.History) != 2 {
		t.Errorf("history = %v, want the creation and the ask once each", step.History)
	}
	// The same events in one file give the same fold.
	alone, err := Fold([]Source{shared}, minutes(3), 1)
	if err != nil {
		t.Fatalf("Fold: %v", err)
	}
	if len(alone[0].Steps[0].History) != len(step.History) || alone[0].UpdatedAt != runs[0].UpdatedAt {
		t.Errorf("a duplicate in a second file changed the fold: %+v vs %+v", alone[0], runs[0])
	}
}

// Duplicates are judged by content, not by key order: a Go-written line and a
// Python-written line of the same event are one event.
func TestFold_DuplicateEvents_KeyOrderDoesNotMatter(t *testing.T) {
	begin := BeginEvent("run-1", minutes(0), []string{"s1"}, "wt")
	create := StepEvent(StepSpec{Run: "run-1", At: minutes(1), Step: "1", Phase: "start", Fields: Fields{Role: "gate", Agent: "A"}})
	shuffled := Event{create[len(create)-1], create[0]}
	shuffled = append(shuffled, create[1:len(create)-1]...)
	runs, err := Fold([]Source{{Path: "a", Events: linesOf(begin, create)}, {Path: "b", Events: linesOf(shuffled)}}, minutes(2), 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(runs[0].Steps[0].History); got != 1 {
		t.Errorf("history = %d entries, want 1: the reordered copy is the same event", got)
	}
}
