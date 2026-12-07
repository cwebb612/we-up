package alert

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cwebb612/we-up/internal/check"
	"github.com/cwebb612/we-up/internal/db"
)

var (
	t0      = time.Date(2026, 12, 7, 16, 0, 0, 0, time.UTC)
	monitor = db.Monitor{ID: 3, Name: "NAS", Type: db.TypeHTTP, Target: "https://nas.lan"}
)

func TestPayloadFor(t *testing.T) {
	expires := t0.Add(5*24*time.Hour + time.Hour)
	withCert := monitor
	withCert.CertExpiresAt, withCert.CertAlertDays = &expires, 7
	latency := int64(12)

	cases := []struct {
		name string
		e    check.Event
		want string // the JSON body
	}{
		{"down", check.Event{
			Kind: check.EventDown, Monitor: monitor, DownSince: t0,
			Heartbeat: db.Heartbeat{Time: t0, Status: db.StatusDown, Message: "connection refused"},
		}, `{"event":"monitor.down","time":"2026-12-07T16:00:00Z",` +
			`"monitor":{"id":3,"name":"NAS","type":"http","target":"https://nas.lan"},` +
			`"status":"down","message":"connection refused","latency_ms":null,` +
			`"cert_expires_at":null,"days_left":null,"down_since":"2026-12-07T16:00:00Z","down_duration_s":null}`},
		{"up after 3 minutes, HTTPS", check.Event{
			Kind: check.EventUp, Monitor: withCert, DownSince: t0,
			Heartbeat: db.Heartbeat{Time: t0.Add(3 * time.Minute), Status: db.StatusUp, LatencyMs: &latency, Message: "200 OK"},
		}, `{"event":"monitor.up","time":"2026-12-07T16:03:00Z",` +
			`"monitor":{"id":3,"name":"NAS","type":"http","target":"https://nas.lan"},` +
			`"status":"up","message":"200 OK","latency_ms":12,` +
			`"cert_expires_at":"2026-12-12T17:00:00Z","days_left":5,"down_since":"2026-12-07T16:00:00Z","down_duration_s":180}`},
		{"cert expiring", check.Event{
			Kind: check.EventCertExpiring, Monitor: withCert,
			Heartbeat: db.Heartbeat{Time: t0, Status: db.StatusUp, LatencyMs: &latency, Message: "200 OK"},
		}, `{"event":"cert.expiring","time":"2026-12-07T16:00:00Z",` +
			`"monitor":{"id":3,"name":"NAS","type":"http","target":"https://nas.lan"},` +
			`"status":"up","message":"certificate expires 2026-12-12","latency_ms":12,` +
			`"cert_expires_at":"2026-12-12T17:00:00Z","days_left":5,"down_since":null,"down_duration_s":null}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := json.Marshal(payloadFor(c.e))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != c.want {
				t.Errorf("got\n%s\nwant\n%s", got, c.want)
			}
		})
	}
}

// request is what a fake webhook received.
type request struct {
	header http.Header
	body   []byte
}

// fakeWebhook starts a server that answers with the given status codes in
// order (then repeats the last one) and reports each request on the channel.
func fakeWebhook(t *testing.T, codes ...int) (string, <-chan request) {
	t.Helper()
	got := make(chan request, 10)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- request{header: r.Header, body: body}
		w.WriteHeader(codes[min(int(calls.Add(1))-1, len(codes)-1)])
	}))
	t.Cleanup(srv.Close)
	return srv.URL, got
}

func newSender(t *testing.T) (*Sender, *db.DB) {
	t.Helper()
	d, err := db.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := New(d, Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), UserAgent: "we-up/test"})
	s.retryDelays = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	s.Start(context.Background())
	t.Cleanup(func() {
		s.Stop()
		d.Close()
	})
	return s, d
}

func addWebhook(t *testing.T, d *db.DB, url, secret string, active bool) {
	t.Helper()
	if _, err := d.CreateWebhook(context.Background(), db.Webhook{Name: "hook", URL: url, Secret: secret, Active: active}); err != nil {
		t.Fatal(err)
	}
}

func waitRequest(t *testing.T, got <-chan request) request {
	t.Helper()
	select {
	case r := <-got:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("no webhook request")
		return request{}
	}
}

func expectNoRequest(t *testing.T, got <-chan request) {
	t.Helper()
	select {
	case r := <-got:
		t.Fatalf("unexpected request: %s", r.body)
	case <-time.After(50 * time.Millisecond):
	}
}

var downEvent = check.Event{
	Kind: check.EventDown, Monitor: monitor, DownSince: t0,
	Heartbeat: db.Heartbeat{Time: t0, Status: db.StatusDown, Message: "connection refused"},
}

func TestNotifyPostsToActiveWebhooks(t *testing.T) {
	s, d := newSender(t)
	signedURL, signed := fakeWebhook(t, http.StatusOK)
	plainURL, plain := fakeWebhook(t, http.StatusNoContent)
	pausedURL, paused := fakeWebhook(t, http.StatusOK)
	addWebhook(t, d, signedURL, "s3cret", true)
	addWebhook(t, d, plainURL, "", true)
	addWebhook(t, d, pausedURL, "", false)

	s.Notify(downEvent)

	r := waitRequest(t, signed)
	if r.header.Get("Content-Type") != "application/json" || r.header.Get("User-Agent") != "we-up/test" {
		t.Errorf("headers = %v", r.header)
	}
	if got, want := r.header.Get("X-WeUp-Signature"), sign("s3cret", r.body); got != want {
		t.Errorf("signature = %q, want %q", got, want)
	}
	if !strings.Contains(string(r.body), `"event":"monitor.down"`) {
		t.Errorf("body = %s", r.body)
	}

	if r := waitRequest(t, plain); r.header.Get("X-WeUp-Signature") != "" {
		t.Error("a webhook without a secret got a signature")
	}
	expectNoRequest(t, paused)
}

func TestDeliveryRetries(t *testing.T) {
	cases := []struct {
		name      string
		codes     []int
		wantCalls int
	}{
		{"succeeds on the third try", []int{500, 502, 200}, 3},
		{"gives up after 3 retries", []int{500}, 4},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, d := newSender(t)
			url, got := fakeWebhook(t, c.codes...)
			addWebhook(t, d, url, "", true)

			s.Notify(downEvent)
			for range c.wantCalls {
				waitRequest(t, got)
			}
			expectNoRequest(t, got)
		})
	}
}

func TestSignature(t *testing.T) {
	// Computed with: printf '{"event":"test"}' | openssl dgst -sha256 -hmac s3cret
	want := "sha256=b4986cc3ab143f0e2e18cac20b164f7e843afdfb9651b1697f70e55a38617a30"
	if got := sign("s3cret", []byte(`{"event":"test"}`)); got != want {
		t.Errorf("sign = %s, want %s", got, want)
	}
}

func TestTest(t *testing.T) {
	s, _ := newSender(t)
	okURL, got := fakeWebhook(t, http.StatusOK)
	if err := s.Test(context.Background(), db.Webhook{URL: okURL}); err != nil {
		t.Fatal(err)
	}
	if r := waitRequest(t, got); !strings.Contains(string(r.body), `"event":"test"`) {
		t.Errorf("body = %s", r.body)
	}

	badURL, _ := fakeWebhook(t, http.StatusNotFound)
	err := s.Test(context.Background(), db.Webhook{URL: badURL})
	if err == nil || err.Error() != "webhook answered 404 Not Found" {
		t.Fatalf("err = %v", err)
	}
}
