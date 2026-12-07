package check

import (
	"context"
	"testing"
	"time"

	"github.com/cwebb612/we-up/internal/db"
)

func TestCertAlertDays(t *testing.T) {
	cases := []struct {
		daysLeft, alerted, want int
	}{
		{30, 0, 0},
		{14, 0, 0}, // "below 14", not "at 14"
		{13, 0, 14},
		{13, 14, 0}, // already alerted
		{6, 14, 7},
		{6, 7, 0},
		{5, 0, 7}, // 14 and 7 crossed at once: only the smallest alerts
		{0, 7, 1},
		{-3, 0, 1}, // expired
		{-3, 1, 0},
	}
	for _, c := range cases {
		if got := certAlertDays(c.daysLeft, c.alerted); got != c.want {
			t.Errorf("certAlertDays(%d, %d) = %d, want %d", c.daysLeft, c.alerted, got, c.want)
		}
	}
}

func TestDaysLeft(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		expires time.Duration
		want    int
	}{
		{14 * 24 * time.Hour, 14},
		{14*24*time.Hour - time.Second, 13},
		{time.Hour, 0},
		{-time.Hour, 0},
		{-25 * time.Hour, -1},
	}
	for _, c := range cases {
		if got := DaysLeft(now.Add(c.expires), now); got != c.want {
			t.Errorf("DaysLeft(now+%v) = %d, want %d", c.expires, got, c.want)
		}
	}
}

// TestCheckCert follows one HTTPS monitor through a certificate's life:
// each step is one check that reads the given expiry date.
func TestCheckCert(t *testing.T) {
	h := newHarness(t, pass)
	m := h.monitor(t, true)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	days := func(n float64) *time.Time {
		t := now.Add(time.Duration(n * 24 * float64(time.Hour)))
		return &t
	}

	steps := []struct {
		name      string
		expires   *time.Time
		wantAlert int // threshold of the expected cert.expiring event; 0 = none
		wantSaved int // CertAlertDays stored afterwards
	}{
		{"plain HTTP check reads no certificate", nil, 0, 0},
		{"far from expiry", days(30), 0, 0},
		{"below 14 days", days(13), 14, 14},
		{"same certificate again", days(13), 0, 14},
		{"below 7 days", days(6), 7, 7},
		{"renewed", days(90), 0, 0},
		{"new certificate, already short", days(5), 7, 7},
		{"expired", days(-1), 1, 1},
	}
	for _, step := range steps {
		h.sched.checkCert(context.Background(), &m, step.expires, db.Heartbeat{MonitorID: m.ID, Time: now})

		gotAlert := 0
		select {
		case e := <-h.events:
			if e.Kind != EventCertExpiring {
				t.Fatalf("%s: event %v, want cert expiring", step.name, e.Kind)
			}
			gotAlert = e.Monitor.CertAlertDays
		default:
		}
		if gotAlert != step.wantAlert {
			t.Fatalf("%s: alert for %d days, want %d", step.name, gotAlert, step.wantAlert)
		}

		// The database must match, so a restart does not alert again.
		stored, err := h.db.GetMonitor(context.Background(), m.ID)
		if err != nil {
			t.Fatal(err)
		}
		if stored.CertAlertDays != step.wantSaved || m.CertAlertDays != step.wantSaved {
			t.Fatalf("%s: stored %d, in memory %d, want %d", step.name, stored.CertAlertDays, m.CertAlertDays, step.wantSaved)
		}
		if step.expires != nil && !stored.CertExpiresAt.Equal(*step.expires) {
			t.Fatalf("%s: stored expiry %v, want %v", step.name, stored.CertExpiresAt, step.expires)
		}
		m = stored // like a restart: continue from the database
	}
}
