package check

import "github.com/cwebb612/we-up/internal/db"

// state is a monitor's retry state between checks.
type state struct {
	status    db.Status
	failCount int // failed checks in a row
}

// A new monitor starts as UP with no failures. This keeps the table below
// small: a new monitor behaves exactly like one that was UP.
var initialState = state{status: db.StatusUp}

// EventKind is what an alert is about. Only two status changes alert
// (PENDING never does), plus a certificate that is about to expire.
type EventKind int

const (
	noEvent           EventKind = iota
	EventDown                   // the monitor entered DOWN
	EventUp                     // the monitor went from DOWN to UP
	EventCertExpiring           // the certificate crossed a days-left threshold (cert.go)
)

func (k EventKind) String() string {
	switch k {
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

// next applies the retry rules (PLAN.md section 3) to one check result:
//
//	current  | check passes | check fails
//	---------+--------------+--------------------------------------------
//	UP       | UP           | PENDING (or DOWN if retries = 0)
//	PENDING  | UP           | PENDING, or DOWN when retries are used up
//	DOWN     | UP           | DOWN
//
// With retries = 2, a monitor is DOWN on the 3rd failure in a row.
func next(cur state, ok bool, retries int) (state, EventKind) {
	if ok {
		if cur.status == db.StatusDown {
			return initialState, EventUp
		}
		return initialState, noEvent
	}

	failed := state{status: db.StatusPending, failCount: cur.failCount + 1}
	switch {
	case cur.status == db.StatusDown:
		failed.status = db.StatusDown
		return failed, noEvent
	case failed.failCount > retries:
		failed.status = db.StatusDown
		return failed, EventDown
	default:
		return failed, noEvent
	}
}
