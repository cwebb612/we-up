package check

import (
	"testing"

	"github.com/cwebb612/we-up/internal/db"
)

func TestNext(t *testing.T) {
	var (
		up      = initialState
		pending = func(count int) state { return state{status: db.StatusPending, failCount: count} }
		down    = func(count int) state { return state{status: db.StatusDown, failCount: count} }
	)

	cases := []struct {
		name    string
		current state
		passed  bool
		retries int
		want    state
		event   EventKind
	}{
		{"up passes", up, true, 2, up, noEvent},
		{"up fails", up, false, 2, pending(1), noEvent},
		{"up fails, no retries", up, false, 0, down(1), EventDown},
		{"pending passes (no alert: no down was sent)", pending(2), true, 2, up, noEvent},
		{"pending fails, retries left", pending(1), false, 2, pending(2), noEvent},
		{"pending fails, retries used up", pending(2), false, 2, down(3), EventDown},
		{"down fails", down(3), false, 2, down(4), noEvent},
		{"down passes", down(3), true, 2, up, EventUp},
	}
	for _, test := range cases {
		got, event := next(test.current, test.passed, test.retries)
		if got != test.want || event != test.event {
			t.Errorf("%s: got %+v %v, want %+v %v", test.name, got, event, test.want, test.event)
		}
	}
}

func TestRetriesTwoMeansDownOnThirdFailure(t *testing.T) {
	current := initialState
	var events []EventKind
	for range 3 {
		var kind EventKind
		current, kind = next(current, false, 2)
		events = append(events, kind)
	}
	if current.status != db.StatusDown || events[0] != noEvent || events[1] != noEvent || events[2] != EventDown {
		t.Fatalf("after 3 failures: %+v, events %v", current, events)
	}
}
