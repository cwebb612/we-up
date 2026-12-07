package check

import "github.com/cwebb612/we-up/internal/db"

// state is a monitor's retry state between checks.
type state struct {
	status    db.Status
	failCount int  // failed checks in a row
	known     bool // false for a new monitor with no heartbeats yet
}

// EventKind says how a monitor's status changed. Only these two changes
// send alerts; PENDING never does.
type EventKind int

const (
	noEvent   EventKind = iota
	EventDown           // the monitor entered DOWN
	EventUp             // the monitor went from DOWN to UP
)

func (k EventKind) String() string {
	switch k {
	case EventDown:
		return "down"
	case EventUp:
		return "up"
	default:
		return "none"
	}
}

// next applies the retry rules (PLAN.md section 3) to one check result:
//
//	current  | check passes | check fails
//	---------+--------------+--------------------------------------------
//	(new)    | UP           | PENDING (or DOWN if retries = 0)
//	UP       | UP           | PENDING (or DOWN if retries = 0)
//	PENDING  | UP           | PENDING, or DOWN when retries are used up
//	DOWN     | UP           | DOWN
//
// With retries = 2, a monitor is DOWN on the 3rd failure in a row.
func next(cur state, ok bool, retries int) (state, EventKind) {
	wasDown := cur.known && cur.status == db.StatusDown

	if ok {
		up := state{status: db.StatusUp, known: true}
		if wasDown {
			return up, EventUp
		}
		return up, noEvent
	}

	failed := state{failCount: cur.failCount + 1, known: true}
	switch {
	case wasDown:
		failed.status = db.StatusDown
		return failed, noEvent
	case failed.failCount > retries:
		failed.status = db.StatusDown
		return failed, EventDown
	default:
		failed.status = db.StatusPending
		return failed, noEvent
	}
}
