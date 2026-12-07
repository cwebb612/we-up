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

type Options struct {
	Logger    *slog.Logger
	UserAgent string
}

type Sender struct {
	db          *db.DB
	log         *slog.Logger
	userAgent   string
	client      *http.Client
	retryDelays []time.Duration
	queue       chan delivery

	ctx     context.Context
	cancel  context.CancelFunc
	workers sync.WaitGroup
}

type delivery struct {
	webhook db.Webhook
	body    []byte
	event   string
}

const (
	workerCount       = 2
	queueSize         = 100
	postTimeout       = 10 * time.Second
	maxErrorBodyBytes = 200
)

func New(database *db.DB, options Options) *Sender {
	sender := &Sender{
		db:          database,
		log:         options.Logger,
		userAgent:   options.UserAgent,
		client:      &http.Client{Timeout: postTimeout},
		retryDelays: []time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute},
		queue:       make(chan delivery, queueSize),
	}
	if sender.log == nil {
		sender.log = slog.Default()
	}
	return sender
}

func (sender *Sender) Start(ctx context.Context) {
	sender.ctx, sender.cancel = context.WithCancel(ctx)
	for range workerCount {
		sender.workers.Go(sender.work)
	}
}

func (sender *Sender) Stop() {
	if sender.cancel != nil {
		sender.cancel()
	}
	sender.workers.Wait()
}

func (sender *Sender) Notify(event check.Event) {
	payload := payloadFor(event)
	body, err := json.Marshal(payload)
	if err != nil {
		sender.log.Error("encode alert", "err", err)
		return
	}
	webhooks, err := sender.db.ListWebhooks(sender.ctx)
	if err != nil {
		sender.log.Error("load webhooks for alert", "event", payload.Event, "err", err)
		return
	}
	for _, webhook := range webhooks {
		if !webhook.Active {
			continue
		}
		select {
		case sender.queue <- delivery{webhook: webhook, body: body, event: payload.Event}:
		default:
			sender.log.Error("alert queue full; alert dropped", "webhook", webhook.Name, "event", payload.Event)
		}
	}
}

func (sender *Sender) Test(ctx context.Context, webhook db.Webhook) error {
	body, err := json.Marshal(testPayload(time.Now()))
	if err != nil {
		return err
	}
	return sender.post(ctx, webhook, body)
}

func (sender *Sender) work() {
	for {
		select {
		case <-sender.ctx.Done():
			return
		case job := <-sender.queue:
			sender.deliver(job)
		}
	}
}

func (sender *Sender) deliver(job delivery) {
	for attempt := 0; ; attempt++ {
		err := sender.post(sender.ctx, job.webhook, job.body)
		if err == nil {
			sender.log.Info("alert sent", "webhook", job.webhook.Name, "event", job.event)
			return
		}
		if attempt == len(sender.retryDelays) || sender.ctx.Err() != nil {
			sender.log.Error("alert failed", "webhook", job.webhook.Name, "event", job.event, "attempts", attempt+1, "err", err)
			return
		}
		sender.log.Warn("alert failed; will retry", "webhook", job.webhook.Name, "event", job.event, "in", sender.retryDelays[attempt], "err", err)
		select {
		case <-sender.ctx.Done():
			return
		case <-time.After(sender.retryDelays[attempt]):
		}
	}
}

func (sender *Sender) post(ctx context.Context, webhook db.Webhook, body []byte) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, webhook.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", sender.userAgent)
	if webhook.Secret != "" {
		request.Header.Set("X-WeUp-Signature", sign(webhook.Secret, body))
	}

	response, err := sender.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		text, _ := io.ReadAll(io.LimitReader(response.Body, maxErrorBodyBytes))
		if text = bytes.TrimSpace(text); len(text) > 0 {
			return fmt.Errorf("webhook answered %s: %s", response.Status, text)
		}
		return fmt.Errorf("webhook answered %s", response.Status)
	}
	return nil
}

func sign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}
