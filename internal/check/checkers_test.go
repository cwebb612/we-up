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

func checkHTTP(t *testing.T, monitor db.Monitor) Result {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), monitor.Timeout)
	defer cancel()
	return newHTTPChecker("we-up/test").Check(ctx, monitor)
}

func TestHTTPStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("User-Agent") != "we-up/test" {
			t.Errorf("User-Agent = %q", request.Header.Get("User-Agent"))
		}
		switch request.URL.Path {
		case "/ok":
			fmt.Fprint(writer, "hello world")
		case "/moved":
			writer.WriteHeader(http.StatusNotModified)
		case "/broken":
			writer.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()

	cases := []struct {
		path string
		ok   bool
		msg  string
	}{
		{"/ok", true, "200 OK"},
		{"/moved", true, "304 Not Modified"},
		{"/broken", false, "503 Service Unavailable"},
	}
	for _, test := range cases {
		result := checkHTTP(t, httpMonitor(server.URL+test.path))
		if result.OK != test.ok || result.Message != test.msg {
			t.Errorf("%s: got ok=%v %q, want ok=%v %q", test.path, result.OK, result.Message, test.ok, test.msg)
		}
		if result.Latency <= 0 {
			t.Errorf("%s: latency not set", test.path)
		}
		if result.CertExpiresAt != nil {
			t.Errorf("%s: plain HTTP has a cert expiry", test.path)
		}
	}
}

func TestHTTPKeyword(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/big" {
			writer.Write([]byte(strings.Repeat("x", maxBodyBytes)))
		}
		fmt.Fprint(writer, "status: healthy")
	}))
	defer server.Close()

	monitor := httpMonitor(server.URL)
	monitor.Keyword = "healthy"
	if result := checkHTTP(t, monitor); !result.OK {
		t.Errorf("keyword present: %q", result.Message)
	}

	monitor.Keyword = "Healthy"
	if result := checkHTTP(t, monitor); result.OK || !strings.Contains(result.Message, `keyword "Healthy" not found`) {
		t.Errorf("keyword absent: ok=%v %q", result.OK, result.Message)
	}

	monitor = httpMonitor(server.URL + "/big")
	monitor.Keyword = "healthy"
	if result := checkHTTP(t, monitor); result.OK {
		t.Error("keyword beyond 1 MB was found; want body limit")
	}
}

func TestHTTPRedirects(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/once":
			http.Redirect(writer, request, "/final", http.StatusFound)
		case "/loop":
			http.Redirect(writer, request, "/loop", http.StatusFound)
		case "/final":
			fmt.Fprint(writer, "done")
		}
	}))
	defer server.Close()

	if result := checkHTTP(t, httpMonitor(server.URL+"/once")); !result.OK || result.Message != "200 OK" {
		t.Errorf("one redirect: ok=%v %q", result.OK, result.Message)
	}
	result := checkHTTP(t, httpMonitor(server.URL+"/loop"))
	if result.OK || result.Message != "stopped after 5 redirects" {
		t.Errorf("redirect loop: ok=%v %q", result.OK, result.Message)
	}
}

func TestHTTPTLS(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {}))
	defer server.Close()
	wantExpiry := server.Certificate().NotAfter.UTC()

	monitor := httpMonitor(server.URL)
	result := checkHTTP(t, monitor)
	if result.OK || !strings.Contains(result.Message, "certificate") {
		t.Errorf("self-signed cert: ok=%v %q, want certificate error", result.OK, result.Message)
	}
	if strings.Contains(result.Message, server.URL) {
		t.Errorf("message repeats the URL: %q", result.Message)
	}

	monitor.IgnoreTLS = true
	result = checkHTTP(t, monitor)
	if !result.OK {
		t.Fatalf("ignore TLS: %q", result.Message)
	}
	if result.CertExpiresAt == nil || !result.CertExpiresAt.Equal(wantExpiry) {
		t.Errorf("CertExpiresAt = %v, want %v", result.CertExpiresAt, wantExpiry)
	}
}

func TestHTTPInvalidURL(t *testing.T) {
	if result := checkHTTP(t, httpMonitor("://nope")); result.OK || !strings.HasPrefix(result.Message, "invalid URL") {
		t.Errorf("got ok=%v %q", result.OK, result.Message)
	}
}

func TestTCP(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	monitor := db.Monitor{Type: db.TypeTCP, Target: addr}

	if result := (tcpChecker{}).Check(ctx, monitor); !result.OK || result.Message != "connected" || result.Latency <= 0 {
		t.Errorf("open port: %+v", result)
	}

	listener.Close()
	if result := (tcpChecker{}).Check(ctx, monitor); result.OK || !strings.Contains(result.Message, "refused") {
		t.Errorf("closed port: %+v", result)
	}
}

func TestPingLocalhost(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result := (pingChecker{}).Check(ctx, db.Monitor{Type: db.TypePing, Target: "127.0.0.1"})
	if !result.OK && (strings.Contains(result.Message, "permitted") || strings.Contains(result.Message, "permission")) {
		t.Skipf("unprivileged ping is not allowed here: %s", result.Message)
	}
	if !result.OK || result.Message != "3/3 replies" {
		t.Fatalf("ping 127.0.0.1: %+v", result)
	}
}

func TestPingUnknownHost(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result := (pingChecker{}).Check(ctx, db.Monitor{Type: db.TypePing, Target: "no-such-host.invalid"})
	if result.OK || !strings.Contains(result.Message, "no such host") {
		t.Fatalf("got %+v, want DNS error", result)
	}
}
