package check

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	probing "github.com/prometheus-community/pro-bing"

	"github.com/cwebb612/we-up/internal/db"
)

const (
	pingCount    = 3
	pingInterval = 200 * time.Millisecond
	pingWait     = pingCount*pingInterval + 2*time.Second
)

type pingChecker struct{}

func (pingChecker) Check(ctx context.Context, monitor db.Monitor) Result {
	ip, err := resolveIP(ctx, monitor.Target)
	if err != nil {
		return Result{Message: err.Error()}
	}

	pinger := probing.New("")
	pinger.SetIPAddr(ip)
	// Unprivileged UDP ping: no root needed, but Linux must allow it
	// (net.ipv4.ping_group_range, set in docker-compose.yml).
	pinger.SetPrivileged(false)
	pinger.SetLogger(probing.NoopLogger{})
	pinger.Count = pingCount
	pinger.Interval = pingInterval
	pinger.Timeout = pingWait
	if deadline, ok := ctx.Deadline(); ok {
		pinger.Timeout = min(pingWait, time.Until(deadline))
	}

	if err := pinger.RunWithContext(ctx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return Result{Message: err.Error()}
	}

	stats := pinger.Statistics()
	if stats.PacketsRecv == 0 {
		return Result{Message: fmt.Sprintf("no reply (0/%d)", stats.PacketsSent)}
	}
	return Result{
		OK:      true,
		Latency: stats.AvgRtt,
		Message: fmt.Sprintf("%d/%d replies", stats.PacketsRecv, stats.PacketsSent),
	}
}

func resolveIP(ctx context.Context, host string) (*net.IPAddr, error) {
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	for _, addr := range addrs {
		if addr.IP.To4() != nil {
			return &addr, nil
		}
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("no address for %s", host)
	}
	return &addrs[0], nil
}
