package alert

import (
	"time"

	"github.com/cwebb612/we-up/internal/check"
	"github.com/cwebb612/we-up/internal/db"
)

type Payload struct {
	Event         string      `json:"event"`
	Time          time.Time   `json:"time"`
	Monitor       *MonitorRef `json:"monitor"`
	Status        *db.Status  `json:"status"`
	Message       string      `json:"message"`
	LatencyMs     *int64      `json:"latency_ms"`
	CertExpiresAt *time.Time  `json:"cert_expires_at"`
	DaysLeft      *int        `json:"days_left"`
	DownSince     *time.Time  `json:"down_since"`
	DownDurationS *int64      `json:"down_duration_s"`
}

type MonitorRef struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Type   string `json:"type"`
	Target string `json:"target"`
}

func payloadFor(event check.Event) Payload {
	monitor, heartbeat := event.Monitor, event.Heartbeat
	payload := Payload{
		Time:          heartbeat.Time,
		Monitor:       &MonitorRef{ID: monitor.ID, Name: monitor.Name, Type: monitor.Type, Target: monitor.Target},
		Status:        &heartbeat.Status,
		Message:       heartbeat.Message,
		LatencyMs:     heartbeat.LatencyMs,
		CertExpiresAt: monitor.CertExpiresAt,
	}
	if monitor.CertExpiresAt != nil {
		payload.DaysLeft = new(check.DaysLeft(*monitor.CertExpiresAt, heartbeat.Time))
	}

	switch event.Kind {
	case check.EventDown:
		payload.Event = "monitor.down"
		payload.DownSince = &event.DownSince
	case check.EventUp:
		payload.Event = "monitor.up"
		payload.DownSince = &event.DownSince
		payload.DownDurationS = new(int64(heartbeat.Time.Sub(event.DownSince) / time.Second))
	case check.EventCertExpiring:
		payload.Event = "cert.expiring"
		payload.Message = "certificate expires " + monitor.CertExpiresAt.Format(time.DateOnly)
	}
	return payload
}

func testPayload(now time.Time) Payload {
	return Payload{Event: "test", Time: now.UTC().Truncate(time.Second), Message: "Test alert from We Up"}
}
