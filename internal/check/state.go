package check

import "github.com/cwebb612/we-up/internal/db"

type state struct {
	status    db.Status
	failCount int
}

var initialState = state{status: db.StatusUp}

type EventKind int

const (
	noEvent EventKind = iota
	EventDown
	EventUp
	EventCertExpiring
)

func (kind EventKind) String() string {
	switch kind {
	case EventDown:
		return "down"
	case EventUp:
		return "up"
	case EventCertExpiring:
		return "cert expiring"
	default:
		return "none"
	}
}

func next(current state, passed bool, retries int) (state, EventKind) {
	if passed {
		if current.status == db.StatusDown {
			return initialState, EventUp
		}
		return initialState, noEvent
	}

	failed := state{status: db.StatusPending, failCount: current.failCount + 1}
	switch {
	case current.status == db.StatusDown:
		failed.status = db.StatusDown
		return failed, noEvent
	case failed.failCount > retries:
		failed.status = db.StatusDown
		return failed, EventDown
	default:
		return failed, noEvent
	}
}
