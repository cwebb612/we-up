package alert

import (
	"time"

	"github.com/cwebb612/we-up/internal/check"
	"github.com/cwebb612/we-up/internal/db"
)

// Payload is the JSON body of every webhook POST (PLAN.md section 6).
// Fields that do not apply to an event are null.
type Payload struct {
	Event         string      `json:"event"` // monitor.down, monitor.up, cert.expiring, or test
	Time          time.Time   `json:"time"`
	Monitor       *MonitorRef `json:"monitor"` // null for test
	Status        *db.Status  `json:"status"`  // null for test
	Message       string      `json:"message"`
	LatencyMs     *int64      `json:"latency_ms"`
	CertExpiresAt *time.Time  `json:"cert_expires_at"` // HTTPS monitors only
	DaysLeft      *int        `json:"days_left"`       // HTTPS monitors only
	DownSince     *time.Time  `json:"down_since"`      // monitor.down and monitor.up
	DownDurationS *int64      `json:"down_duration_s"` // monitor.up
}

// MonitorRef names the monitor an alert is about.
type MonitorRef struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Type   string `json:"type"`
	Target string `json:"target"`
}

// payloadFor turns a scheduler event into a webhook payload.
func payloadFor(e check.Event) Payload {
	m, hb := e.Monitor, e.Heartbeat
	p := Payload{
		Time:          hb.Time,
		Monitor:       &MonitorRef{ID: m.ID, Name: m.Name, Type: m.Type, Target: m.Target},
		Status:        &hb.Status,
		Message:       hb.Message,
		LatencyMs:     hb.LatencyMs,
		CertExpiresAt: m.CertExpiresAt,
	}
	if m.CertExpiresAt != nil {
		days := check.DaysLeft(*m.CertExpiresAt, hb.Time)
		p.DaysLeft = &days
	}

	switch e.Kind {
	case check.EventDown:
		p.Event = "monitor.down"
		p.DownSince = &e.DownSince
	case check.EventUp:
		p.Event = "monitor.up"
		p.DownSince = &e.DownSince
		d := int64(hb.Time.Sub(e.DownSince) / time.Second)
		p.DownDurationS = &d
	case check.EventCertExpiring:
		p.Event = "cert.expiring"
		p.Message = "certificate expires " + m.CertExpiresAt.Format(time.DateOnly)
	}
	return p
}

// testPayload is what POST /webhooks/{id}/test sends.
func testPayload(now time.Time) Payload {
	return Payload{Event: "test", Time: now.UTC().Truncate(time.Second), Message: "Test alert from We Up"}
}
