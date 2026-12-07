package check

import (
	"context"
	"testing"
	"time"

	"github.com/cwebb612/we-up/internal/db"
)

func TestCertLastAlertDays(t *testing.T) {
	cases := []struct {
		daysLeft, alerted, want int
	}{
		{30, 0, 0},
		{14, 0, 0},
		{13, 0, 14},
		{13, 14, 0},
		{6, 14, 7},
		{6, 7, 0},
		{5, 0, 7},
		{0, 7, 1},
		{-3, 0, 1},
		{-3, 1, 0},
	}
	for _, test := range cases {
		if got := crossedCertThreshold(test.daysLeft, test.alerted); got != test.want {
			t.Errorf("crossedCertThreshold(%d, %d) = %d, want %d", test.daysLeft, test.alerted, got, test.want)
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
	for _, test := range cases {
		if got := DaysLeft(now.Add(test.expires), now); got != test.want {
			t.Errorf("DaysLeft(now+%v) = %d, want %d", test.expires, got, test.want)
		}
	}
}

func TestCheckCert(t *testing.T) {
	env := newHarness(t, pass)
	monitor := env.monitor(t, true)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	days := func(count float64) *time.Time {
		return new(now.Add(time.Duration(count * 24 * float64(time.Hour))))
	}

	steps := []struct {
		name      string
		expires   *time.Time
		wantAlert int
		wantSaved int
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
		env.sched.checkCert(context.Background(), &monitor, step.expires, db.Heartbeat{MonitorID: monitor.ID, Time: now})

		gotAlert := 0
		select {
		case event := <-env.events:
			if event.Kind != EventCertExpiring {
				t.Fatalf("%s: event %v, want cert expiring", step.name, event.Kind)
			}
			gotAlert = event.Monitor.CertLastAlertDays
		default:
		}
		if gotAlert != step.wantAlert {
			t.Fatalf("%s: alert for %d days, want %d", step.name, gotAlert, step.wantAlert)
		}

		stored, err := env.db.GetMonitor(context.Background(), monitor.ID)
		if err != nil {
			t.Fatal(err)
		}
		if stored.CertLastAlertDays != step.wantSaved || monitor.CertLastAlertDays != step.wantSaved {
			t.Fatalf("%s: stored %d, in memory %d, want %d", step.name, stored.CertLastAlertDays, monitor.CertLastAlertDays, step.wantSaved)
		}
		if step.expires != nil && !stored.CertExpiresAt.Equal(*step.expires) {
			t.Fatalf("%s: stored expiry %v, want %v", step.name, stored.CertExpiresAt, step.expires)
		}
		monitor = stored
	}
}
