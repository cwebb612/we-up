package check

import (
	"context"
	"time"

	"github.com/cwebb612/we-up/internal/db"
)

type Result struct {
	OK            bool
	Latency       time.Duration
	Message       string
	CertExpiresAt *time.Time
}

type Checker interface {
	Check(ctx context.Context, monitor db.Monitor) Result
}

func defaultCheckers(userAgent string) map[string]Checker {
	return map[string]Checker{
		db.TypeHTTP: newHTTPChecker(userAgent),
		db.TypeTCP:  tcpChecker{},
		db.TypePing: pingChecker{},
	}
}
