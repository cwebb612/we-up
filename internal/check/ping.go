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
	// pingWait is how long to wait for replies. It is shorter than the
	// default timeout, so a host that does not answer reports "no reply"
	// instead of a timeout.
	pingWait = pingCount*pingInterval + 2*time.Second
)

// pingChecker sends 3 ICMP echo requests and passes when at least one reply
// arrives. It uses unprivileged ("UDP") ICMP sockets, so it needs no root.
// On Linux the process's group must be inside net.ipv4.ping_group_range.
type pingChecker struct{}

func (pingChecker) Check(ctx context.Context, m db.Monitor) Result {
	// Resolve here with ctx, so a slow DNS server counts against the timeout.
	ip, err := resolveIP(ctx, m.Target)
	if err != nil {
		return Result{Message: err.Error()}
	}

	pinger := probing.New("")
	pinger.SetIPAddr(ip)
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

// resolveIP looks up host and prefers an IPv4 address.
func resolveIP(ctx context.Context, host string) (*net.IPAddr, error) {
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	for _, a := range addrs {
		if a.IP.To4() != nil {
			return &a, nil
		}
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("no address for %s", host)
	}
	return &addrs[0], nil
}
