// Package check runs the monitors: it checks each target on its interval,
// applies the retry rules, stores heartbeats, and reports status changes.
package check

import (
	"context"
	"time"

	"github.com/cwebb612/we-up/internal/db"
)

// Result is the outcome of one check, before retry rules are applied.
type Result struct {
	OK            bool
	Latency       time.Duration // 0 when there was no answer
	Message       string        // short, human-readable reason
	CertExpiresAt *time.Time    // set by HTTPS checks
}

// Checker checks one monitor type. To add a monitor type, implement Checker
// in a new file and register it in defaultCheckers.
type Checker interface {
	// Check runs one check. ctx ends when the monitor's timeout is reached.
	Check(ctx context.Context, m db.Monitor) Result
}

func defaultCheckers(userAgent string) map[string]Checker {
	return map[string]Checker{
		db.TypeHTTP: newHTTPChecker(userAgent),
		db.TypeTCP:  tcpChecker{},
		db.TypePing: pingChecker{},
	}
}

// fail builds a failed Result from an error. (The scheduler replaces the
// message with "timed out after ..." when the timeout caused the failure.)
func fail(err error) Result {
	return Result{Message: err.Error()}
}
