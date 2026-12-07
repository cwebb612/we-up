package check

import (
	"testing"

	"github.com/cwebb612/we-up/internal/db"
)

func TestNext(t *testing.T) {
	var (
		fresh   = state{}
		up      = state{status: db.StatusUp, known: true}
		pending = func(n int) state { return state{status: db.StatusPending, failCount: n, known: true} }
		down    = func(n int) state { return state{status: db.StatusDown, failCount: n, known: true} }
	)

	cases := []struct {
		name    string
		cur     state
		ok      bool
		retries int
		want    state
		event   EventKind
	}{
		{"new monitor passes", fresh, true, 2, up, noEvent},
		{"new monitor fails", fresh, false, 2, pending(1), noEvent},
		{"new monitor fails, no retries", fresh, false, 0, down(1), EventDown},
		{"up passes", up, true, 2, up, noEvent},
		{"up fails", up, false, 2, pending(1), noEvent},
		{"up fails, no retries", up, false, 0, down(1), EventDown},
		{"pending passes (no alert: no down was sent)", pending(2), true, 2, up, noEvent},
		{"pending fails, retries left", pending(1), false, 2, pending(2), noEvent},
		{"pending fails, retries used up", pending(2), false, 2, down(3), EventDown},
		{"down fails", down(3), false, 2, down(4), noEvent},
		{"down passes", down(3), true, 2, up, EventUp},
	}
	for _, c := range cases {
		got, event := next(c.cur, c.ok, c.retries)
		if got != c.want || event != c.event {
			t.Errorf("%s: got %+v %v, want %+v %v", c.name, got, event, c.want, c.event)
		}
	}
}

func TestRetriesTwoMeansDownOnThirdFailure(t *testing.T) {
	st := state{status: db.StatusUp, known: true}
	var events []EventKind
	for range 3 {
		var ev EventKind
		st, ev = next(st, false, 2)
		events = append(events, ev)
	}
	if st.status != db.StatusDown || events[0] != noEvent || events[1] != noEvent || events[2] != EventDown {
		t.Fatalf("after 3 failures: %+v, events %v", st, events)
	}
}
