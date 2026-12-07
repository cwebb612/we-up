package check

import (
	"context"
	"net"
	"time"

	"github.com/cwebb612/we-up/internal/db"
)

type tcpChecker struct{}

func (tcpChecker) Check(ctx context.Context, monitor db.Monitor) Result {
	var dialer net.Dialer
	start := time.Now()
	conn, err := dialer.DialContext(ctx, "tcp", monitor.Target)
	if err != nil {
		return Result{Message: err.Error()}
	}
	latency := time.Since(start)
	conn.Close()
	return Result{OK: true, Latency: latency, Message: "connected"}
}
