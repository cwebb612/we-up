package check

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cwebb612/we-up/internal/db"
)

func httpMonitor(url string) db.Monitor {
	return db.Monitor{Type: db.TypeHTTP, Target: url, Timeout: 5 * time.Second}
}

func checkHTTP(t *testing.T, m db.Monitor) Result {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), m.Timeout)
	defer cancel()
	return newHTTPChecker("we-up/test").Check(ctx, m)
}

func TestHTTPStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "we-up/test" {
			t.Errorf("User-Agent = %q", r.Header.Get("User-Agent"))
		}
		switch r.URL.Path {
		case "/ok":
			fmt.Fprint(w, "hello world")
		case "/moved": // 3xx without Location counts as up
			w.WriteHeader(http.StatusNotModified)
		case "/broken":
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()

	cases := []struct {
		path string
		ok   bool
		msg  string
	}{
		{"/ok", true, "200 OK"},
		{"/moved", true, "304 Not Modified"},
		{"/broken", false, "503 Service Unavailable"},
	}
	for _, c := range cases {
		res := checkHTTP(t, httpMonitor(srv.URL+c.path))
		if res.OK != c.ok || res.Message != c.msg {
			t.Errorf("%s: got ok=%v %q, want ok=%v %q", c.path, res.OK, res.Message, c.ok, c.msg)
		}
		if res.Latency <= 0 {
			t.Errorf("%s: latency not set", c.path)
		}
		if res.CertExpiresAt != nil {
			t.Errorf("%s: plain HTTP has a cert expiry", c.path)
		}
	}
}

func TestHTTPKeyword(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/big" {
			w.Write([]byte(strings.Repeat("x", maxBodyBytes)))
		}
		fmt.Fprint(w, "status: healthy")
	}))
	defer srv.Close()

	m := httpMonitor(srv.URL)
	m.Keyword = "healthy"
	if res := checkHTTP(t, m); !res.OK {
		t.Errorf("keyword present: %q", res.Message)
	}

	m.Keyword = "Healthy" // case-sensitive, like Uptime Kuma
	if res := checkHTTP(t, m); res.OK || !strings.Contains(res.Message, `keyword "Healthy" not found`) {
		t.Errorf("keyword absent: ok=%v %q", res.OK, res.Message)
	}

	m = httpMonitor(srv.URL + "/big")
	m.Keyword = "healthy" // after the first 1 MB: not read
	if res := checkHTTP(t, m); res.OK {
		t.Error("keyword beyond 1 MB was found; want body limit")
	}
}

func TestHTTPRedirects(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/once":
			http.Redirect(w, r, "/final", http.StatusFound)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/final":
			fmt.Fprint(w, "done")
		}
	}))
	defer srv.Close()

	if res := checkHTTP(t, httpMonitor(srv.URL+"/once")); !res.OK || res.Message != "200 OK" {
		t.Errorf("one redirect: ok=%v %q", res.OK, res.Message)
	}
	res := checkHTTP(t, httpMonitor(srv.URL+"/loop"))
	if res.OK || res.Message != "stopped after 5 redirects" {
		t.Errorf("redirect loop: ok=%v %q", res.OK, res.Message)
	}
}

func TestHTTPTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	wantExpiry := srv.Certificate().NotAfter.UTC()

	m := httpMonitor(srv.URL)
	res := checkHTTP(t, m)
	if res.OK || !strings.Contains(res.Message, "certificate") {
		t.Errorf("self-signed cert: ok=%v %q, want certificate error", res.OK, res.Message)
	}
	if strings.Contains(res.Message, srv.URL) {
		t.Errorf("message repeats the URL: %q", res.Message)
	}

	m.IgnoreTLS = true
	res = checkHTTP(t, m)
	if !res.OK {
		t.Fatalf("ignore TLS: %q", res.Message)
	}
	if res.CertExpiresAt == nil || !res.CertExpiresAt.Equal(wantExpiry) {
		t.Errorf("CertExpiresAt = %v, want %v", res.CertExpiresAt, wantExpiry)
	}
}

func TestHTTPInvalidURL(t *testing.T) {
	if res := checkHTTP(t, httpMonitor("://nope")); res.OK || !strings.HasPrefix(res.Message, "invalid URL") {
		t.Errorf("got ok=%v %q", res.OK, res.Message)
	}
}

func TestTCP(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m := db.Monitor{Type: db.TypeTCP, Target: addr}

	if res := (tcpChecker{}).Check(ctx, m); !res.OK || res.Message != "connected" || res.Latency <= 0 {
		t.Errorf("open port: %+v", res)
	}

	ln.Close()
	if res := (tcpChecker{}).Check(ctx, m); res.OK || !strings.Contains(res.Message, "refused") {
		t.Errorf("closed port: %+v", res)
	}
}

func TestPingLocalhost(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res := (pingChecker{}).Check(ctx, db.Monitor{Type: db.TypePing, Target: "127.0.0.1"})
	if !res.OK && (strings.Contains(res.Message, "permitted") || strings.Contains(res.Message, "permission")) {
		t.Skipf("unprivileged ping is not allowed here: %s", res.Message)
	}
	if !res.OK || res.Message != "3/3 replies" {
		t.Fatalf("ping 127.0.0.1: %+v", res)
	}
}

func TestPingUnknownHost(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res := (pingChecker{}).Check(ctx, db.Monitor{Type: db.TypePing, Target: "no-such-host.invalid"})
	if res.OK || !strings.Contains(res.Message, "no such host") {
		t.Fatalf("got %+v, want DNS error", res)
	}
}
