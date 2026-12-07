package check

import (
	"context"
	"time"

	"github.com/cwebb612/we-up/internal/db"
)

// certThresholds are the days-left values that send a cert.expiring alert,
// smallest first (PLAN.md section 3, "Certificate expiry").
var certThresholds = []int{1, 7, 14}

// DaysLeft is the number of whole days until expires. It is negative after
// the certificate expired.
func DaysLeft(expires, now time.Time) int {
	return int(expires.Sub(now).Hours() / 24)
}

// certAlertDays returns the threshold to alert for, or 0 for no alert.
// alerted is the last threshold already alerted for this certificate (0 for
// none). When several thresholds are crossed at once, only the smallest
// one alerts.
func certAlertDays(daysLeft, alerted int) int {
	for _, t := range certThresholds {
		if daysLeft < t {
			if alerted == 0 || t < alerted {
				return t
			}
			return 0
		}
	}
	return 0
}

// checkCert stores a changed certificate expiry date and sends a
// cert.expiring event when a threshold is crossed. m is updated in place.
func (s *Scheduler) checkCert(ctx context.Context, m *db.Monitor, expires *time.Time, hb db.Heartbeat) {
	if expires == nil {
		return // not an HTTPS check, or no answer
	}
	old := m.CertExpiresAt
	alerted := m.CertAlertDays
	if old != nil && expires.After(*old) {
		alerted = 0 // a renewed certificate starts over
	}
	alert := certAlertDays(DaysLeft(*expires, hb.Time), alerted)
	if alert != 0 {
		alerted = alert
	}
	if old != nil && old.Equal(*expires) && alerted == m.CertAlertDays {
		return // nothing changed
	}

	// Save before alerting: if the save fails, the next check tries again,
	// and a restart cannot send the same alert twice.
	if err := s.db.SetCert(ctx, m.ID, *expires, alerted); err != nil {
		s.log.Error("save certificate", "monitor", m.Name, "err", err)
		return
	}
	m.CertExpiresAt, m.CertAlertDays = expires, alerted
	if alert != 0 {
		s.log.Warn("certificate expiring", "monitor", m.Name, "expires", expires.Format(time.DateOnly))
		s.onEvent(Event{Kind: EventCertExpiring, Monitor: *m, Heartbeat: hb})
	}
}
