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
	alertTime = time.Date(2026, 12, 7, 16, 0, 0, 0, time.UTC)
	monitor   = db.Monitor{ID: 3, Name: "NAS", Type: db.TypeHTTP, Target: "https://nas.lan"}
)

func TestPayloadFor(t *testing.T) {
	expires := alertTime.Add(5*24*time.Hour + time.Hour)
	withCert := monitor
	withCert.CertExpiresAt, withCert.CertLastAlertDays = &expires, 7
	latency := int64(12)

	cases := []struct {
		name string
		e    check.Event
		want string
	}{
		{"down", check.Event{
			Kind: check.EventDown, Monitor: monitor, DownSince: alertTime,
			Heartbeat: db.Heartbeat{Time: alertTime, Status: db.StatusDown, Message: "connection refused"},
		}, `{"event":"monitor.down","time":"2026-12-07T16:00:00Z",` +
			`"monitor":{"id":3,"name":"NAS","type":"http","target":"https://nas.lan"},` +
			`"status":"down","message":"connection refused","latency_ms":null,` +
			`"cert_expires_at":null,"days_left":null,"down_since":"2026-12-07T16:00:00Z","down_duration_s":null}`},
		{"up after 3 minutes, HTTPS", check.Event{
			Kind: check.EventUp, Monitor: withCert, DownSince: alertTime,
			Heartbeat: db.Heartbeat{Time: alertTime.Add(3 * time.Minute), Status: db.StatusUp, LatencyMs: &latency, Message: "200 OK"},
		}, `{"event":"monitor.up","time":"2026-12-07T16:03:00Z",` +
			`"monitor":{"id":3,"name":"NAS","type":"http","target":"https://nas.lan"},` +
			`"status":"up","message":"200 OK","latency_ms":12,` +
			`"cert_expires_at":"2026-12-12T17:00:00Z","days_left":5,"down_since":"2026-12-07T16:00:00Z","down_duration_s":180}`},
		{"cert expiring", check.Event{
			Kind: check.EventCertExpiring, Monitor: withCert,
			Heartbeat: db.Heartbeat{Time: alertTime, Status: db.StatusUp, LatencyMs: &latency, Message: "200 OK"},
		}, `{"event":"cert.expiring","time":"2026-12-07T16:00:00Z",` +
			`"monitor":{"id":3,"name":"NAS","type":"http","target":"https://nas.lan"},` +
			`"status":"up","message":"certificate expires 2026-12-12","latency_ms":12,` +
			`"cert_expires_at":"2026-12-12T17:00:00Z","days_left":5,"down_since":null,"down_duration_s":null}`},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got, err := json.Marshal(payloadFor(test.e))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != test.want {
				t.Errorf("got\n%s\nwant\n%s", got, test.want)
			}
		})
	}
}

type receivedRequest struct {
	header http.Header
	body   []byte
}

func fakeWebhook(t *testing.T, codes ...int) (string, <-chan receivedRequest) {
	t.Helper()
	got := make(chan receivedRequest, 10)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, _ := io.ReadAll(request.Body)
		got <- receivedRequest{header: request.Header, body: body}
		writer.WriteHeader(codes[min(int(calls.Add(1))-1, len(codes)-1)])
	}))
	t.Cleanup(server.Close)
	return server.URL, got
}

func newSender(t *testing.T) (*Sender, *db.DB) {
	t.Helper()
	database, err := db.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sender := New(database, Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), UserAgent: "we-up/test"})
	sender.retryDelays = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	sender.Start(context.Background())
	t.Cleanup(func() {
		sender.Stop()
		database.Close()
	})
	return sender, database
}

func addWebhook(t *testing.T, database *db.DB, url, secret string, active bool) {
	t.Helper()
	if _, err := database.CreateWebhook(context.Background(), db.Webhook{Name: "hook", URL: url, Secret: secret, Active: active}); err != nil {
		t.Fatal(err)
	}
}

func waitRequest(t *testing.T, got <-chan receivedRequest) receivedRequest {
	t.Helper()
	select {
	case received := <-got:
		return received
	case <-time.After(5 * time.Second):
		t.Fatal("no webhook request")
		return receivedRequest{}
	}
}

func expectNoRequest(t *testing.T, got <-chan receivedRequest) {
	t.Helper()
	select {
	case received := <-got:
		t.Fatalf("unexpected request: %s", received.body)
	case <-time.After(50 * time.Millisecond):
	}
}

var downEvent = check.Event{
	Kind: check.EventDown, Monitor: monitor, DownSince: alertTime,
	Heartbeat: db.Heartbeat{Time: alertTime, Status: db.StatusDown, Message: "connection refused"},
}

func TestNotifyPostsToActiveWebhooks(t *testing.T) {
	sender, database := newSender(t)
	signedURL, signed := fakeWebhook(t, http.StatusOK)
	plainURL, plain := fakeWebhook(t, http.StatusNoContent)
	pausedURL, paused := fakeWebhook(t, http.StatusOK)
	addWebhook(t, database, signedURL, "s3cret", true)
	addWebhook(t, database, plainURL, "", true)
	addWebhook(t, database, pausedURL, "", false)

	sender.Notify(downEvent)

	received := waitRequest(t, signed)
	if received.header.Get("Content-Type") != "application/json" || received.header.Get("User-Agent") != "we-up/test" {
		t.Errorf("headers = %v", received.header)
	}
	if got, want := received.header.Get("X-WeUp-Signature"), sign("s3cret", received.body); got != want {
		t.Errorf("signature = %q, want %q", got, want)
	}
	if !strings.Contains(string(received.body), `"event":"monitor.down"`) {
		t.Errorf("body = %s", received.body)
	}

	if request := waitRequest(t, plain); request.header.Get("X-WeUp-Signature") != "" {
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
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			sender, database := newSender(t)
			url, got := fakeWebhook(t, test.codes...)
			addWebhook(t, database, url, "", true)

			sender.Notify(downEvent)
			for range test.wantCalls {
				waitRequest(t, got)
			}
			expectNoRequest(t, got)
		})
	}
}

func TestSignature(t *testing.T) {
	// printf '{"event":"test"}' | openssl dgst -sha256 -hmac s3cret
	want := "sha256=b4986cc3ab143f0e2e18cac20b164f7e843afdfb9651b1697f70e55a38617a30"
	if got := sign("s3cret", []byte(`{"event":"test"}`)); got != want {
		t.Errorf("sign = %s, want %s", got, want)
	}
}

func TestTest(t *testing.T) {
	sender, _ := newSender(t)
	okURL, got := fakeWebhook(t, http.StatusOK)
	if err := sender.Test(context.Background(), db.Webhook{URL: okURL}); err != nil {
		t.Fatal(err)
	}
	if received := waitRequest(t, got); !strings.Contains(string(received.body), `"event":"test"`) {
		t.Errorf("body = %s", received.body)
	}

	badURL, _ := fakeWebhook(t, http.StatusNotFound)
	err := sender.Test(context.Background(), db.Webhook{URL: badURL})
	if err == nil || err.Error() != "webhook answered 404 Not Found" {
		t.Fatalf("err = %v", err)
	}
}
