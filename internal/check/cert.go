package check

import (
	"context"
	"time"

	"github.com/cwebb612/we-up/internal/db"
)

var certThresholds = []int{1, 7, 14}

func DaysLeft(expires, now time.Time) int {
	return int(expires.Sub(now).Hours() / 24)
}

func crossedCertThreshold(daysLeft, alreadyAlerted int) int {
	for _, threshold := range certThresholds {
		if daysLeft < threshold {
			if alreadyAlerted == 0 || threshold < alreadyAlerted {
				return threshold
			}
			return 0
		}
	}
	return 0
}

func (scheduler *Scheduler) checkCert(ctx context.Context, monitor *db.Monitor, expires *time.Time, heartbeat db.Heartbeat) {
	if expires == nil {
		return
	}
	previousExpiry := monitor.CertExpiresAt
	alerted := monitor.CertLastAlertDays
	renewed := previousExpiry != nil && expires.After(*previousExpiry)
	if renewed {
		alerted = 0
	}
	crossed := crossedCertThreshold(DaysLeft(*expires, heartbeat.Time), alerted)
	if crossed != 0 {
		alerted = crossed
	}
	unchanged := previousExpiry != nil && previousExpiry.Equal(*expires) && alerted == monitor.CertLastAlertDays
	if unchanged {
		return
	}

	// Save before alerting, so a restart cannot send the same alert twice.
	if err := scheduler.db.SetCert(ctx, monitor.ID, *expires, alerted); err != nil {
		scheduler.log.Error("save certificate", "monitor", monitor.Name, "err", err)
		return
	}
	monitor.CertExpiresAt, monitor.CertLastAlertDays = expires, alerted
	if crossed != 0 {
		scheduler.log.Warn("certificate expiring", "monitor", monitor.Name, "expires", expires.Format(time.DateOnly))
		scheduler.onEvent(Event{Kind: EventCertExpiring, Monitor: *monitor, Heartbeat: heartbeat})
	}
}
