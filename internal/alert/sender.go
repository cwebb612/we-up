// Package alert posts webhook alerts for scheduler events.
package alert

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/cwebb612/we-up/internal/check"
	"github.com/cwebb612/we-up/internal/db"
)

// Options configures a Sender.
type Options struct {
	Logger    *slog.Logger
	UserAgent string // e.g. "we-up/v1.0.0"
}

// Sender posts alerts to every active webhook. Notify only queues the work,
// so a slow webhook never delays checks. The queue is in memory: alerts
// still queued at shutdown are lost (PLAN.md section 3, "Alerts").
type Sender struct {
	db          *db.DB
	log         *slog.Logger
	userAgent   string
	client      *http.Client
	retryDelays []time.Duration // waits before each retry; tests shorten them
	queue       chan delivery

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// delivery is one payload for one webhook.
type delivery struct {
	webhook db.Webhook
	body    []byte
	event   string
}

const (
	workers      = 2
	queueSize    = 100
	postTimeout  = 10 * time.Second
	maxBodyShown = 200 // bytes of an error response kept for the log
)

// New returns a Sender. Call Start before the first Notify.
func New(database *db.DB, opts Options) *Sender {
	s := &Sender{
		db:          database,
		log:         opts.Logger,
		userAgent:   opts.UserAgent,
		client:      &http.Client{Timeout: postTimeout},
		retryDelays: []time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute},
		queue:       make(chan delivery, queueSize),
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	return s
}

// Start starts the workers. They stop when ctx ends or Stop is called.
func (s *Sender) Start(ctx context.Context) {
	s.ctx, s.cancel = context.WithCancel(ctx)
	for range workers {
		s.wg.Go(s.work)
	}
}

// Stop stops the workers and waits for them. Queued alerts are dropped.
func (s *Sender) Stop() {
	if s.cancel != nil {
		s.cancel()
	}
	s.wg.Wait()
}

// Notify queues an alert for every active webhook. It is the scheduler's
// OnEvent: it returns at once and never blocks a check.
func (s *Sender) Notify(e check.Event) {
	p := payloadFor(e)
	body, err := json.Marshal(p)
	if err != nil {
		s.log.Error("encode alert", "err", err)
		return
	}
	hooks, err := s.db.ListWebhooks(s.ctx)
	if err != nil {
		s.log.Error("load webhooks for alert", "event", p.Event, "err", err)
		return
	}
	for _, wh := range hooks {
		if !wh.Active {
			continue
		}
		select {
		case s.queue <- delivery{webhook: wh, body: body, event: p.Event}:
		default:
			s.log.Error("alert queue full; alert dropped", "webhook", wh.Name, "event", p.Event)
		}
	}
}

// Test sends a test alert to wh once, now, and returns the result.
// Inactive webhooks can be tested too.
func (s *Sender) Test(ctx context.Context, wh db.Webhook) error {
	body, err := json.Marshal(testPayload(time.Now()))
	if err != nil {
		return err
	}
	return s.post(ctx, wh, body)
}

func (s *Sender) work() {
	for {
		select {
		case <-s.ctx.Done():
			return
		case d := <-s.queue:
			s.deliver(d)
		}
	}
}

// deliver posts d, retrying after each of retryDelays, then logs a failure.
func (s *Sender) deliver(d delivery) {
	for attempt := 0; ; attempt++ {
		err := s.post(s.ctx, d.webhook, d.body)
		if err == nil {
			s.log.Info("alert sent", "webhook", d.webhook.Name, "event", d.event)
			return
		}
		if attempt == len(s.retryDelays) || s.ctx.Err() != nil {
			s.log.Error("alert failed", "webhook", d.webhook.Name, "event", d.event, "attempts", attempt+1, "err", err)
			return
		}
		s.log.Warn("alert failed; will retry", "webhook", d.webhook.Name, "event", d.event, "in", s.retryDelays[attempt], "err", err)
		if !sleep(s.ctx, s.retryDelays[attempt]) {
			return
		}
	}
}

// post sends body to wh once. Any 2xx answer is success.
func (s *Sender) post(ctx context.Context, wh db.Webhook, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, wh.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", s.userAgent)
	if wh.Secret != "" {
		req.Header.Set("X-WeUp-Signature", sign(wh.Secret, body))
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		text, _ := io.ReadAll(io.LimitReader(resp.Body, maxBodyShown))
		if text = bytes.TrimSpace(text); len(text) > 0 {
			return fmt.Errorf("webhook answered %s: %s", resp.Status, text)
		}
		return fmt.Errorf("webhook answered %s", resp.Status)
	}
	return nil
}

// sign returns the X-WeUp-Signature value for body: "sha256=" and the hex
// HMAC-SHA256 of the body with the webhook's secret. Receivers compute the
// same value to check that the alert came from We Up.
func sign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// sleep waits for d or until ctx ends. It returns false if ctx ended.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
