package check

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/cwebb612/we-up/internal/db"
)

const (
	maxRedirects = 5
	maxBodyBytes = 1 << 20 // keyword search reads at most 1 MB
)

// httpChecker sends GET to the monitor's URL. The check passes when the final
// status is 200-399 and, if a keyword is set, the body contains it.
type httpChecker struct {
	userAgent string
	strict    *http.Client // verifies TLS certificates
	insecure  *http.Client // for monitors with "ignore TLS errors"
}

func newHTTPChecker(userAgent string) *httpChecker {
	return &httpChecker{
		userAgent: userAgent,
		strict:    newHTTPClient(false),
		insecure:  newHTTPClient(true),
	}
}

func newHTTPClient(skipVerify bool) *http.Client {
	transport := &http.Transport{
		// A new connection for every check measures the real time to
		// connect and avoids idle sockets for every monitored host.
		DisableKeepAlives: true,
		// Proxies are not supported: checks go straight to the target.
		Proxy: nil,
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: skipVerify, //nolint:gosec // opt-in per monitor
		},
		ForceAttemptHTTP2: true,
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects {
				return fmt.Errorf("stopped after %d redirects", maxRedirects)
			}
			return nil
		},
	}
}

func (c *httpChecker) Check(ctx context.Context, m db.Monitor) Result {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.Target, nil)
	if err != nil {
		return Result{Message: "invalid URL: " + err.Error()}
	}
	req.Header.Set("User-Agent", c.userAgent)

	client := c.strict
	if m.IgnoreTLS {
		client = c.insecure
	}

	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return Result{Message: unwrapURLError(err).Error()}
	}
	defer resp.Body.Close()
	latency := time.Since(start)

	res := Result{Latency: latency, CertExpiresAt: certExpiry(resp)}
	if resp.StatusCode < 200 || resp.StatusCode > 399 {
		res.Message = resp.Status
		return res
	}

	if m.Keyword != "" {
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
		if err != nil {
			return Result{Message: "read body: " + err.Error()}
		}
		if !bytes.Contains(body, []byte(m.Keyword)) {
			res.Message = fmt.Sprintf("%s, but keyword %q not found", resp.Status, m.Keyword)
			return res
		}
	}

	res.OK = true
	res.Message = resp.Status
	return res
}

// certExpiry returns the expiry date of the server's leaf certificate,
// or nil for plain HTTP.
func certExpiry(resp *http.Response) *time.Time {
	if resp.TLS == nil || len(resp.TLS.PeerCertificates) == 0 {
		return nil
	}
	t := resp.TLS.PeerCertificates[0].NotAfter.UTC()
	return &t
}

// unwrapURLError drops the `Get "https://...":` prefix that net/http adds,
// because the monitor already shows the URL.
func unwrapURLError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}
