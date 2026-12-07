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
	maxBodyBytes = 1 << 20
)

type httpChecker struct {
	userAgent string
	strict    *http.Client
	insecure  *http.Client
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
		// A new connection per check, so latency includes connecting and a
		// server that stopped accepting connections is noticed.
		DisableKeepAlives: true,
		// Check the target directly, even when HTTP_PROXY is set.
		Proxy:             nil,
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: skipVerify},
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

func (checker *httpChecker) Check(ctx context.Context, monitor db.Monitor) Result {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, monitor.Target, nil)
	if err != nil {
		return Result{Message: "invalid URL: " + err.Error()}
	}
	request.Header.Set("User-Agent", checker.userAgent)

	client := checker.strict
	if monitor.IgnoreTLS {
		client = checker.insecure
	}

	start := time.Now()
	response, err := client.Do(request)
	if err != nil {
		return Result{Message: unwrapURLError(err).Error()}
	}
	defer response.Body.Close()

	result := Result{Latency: time.Since(start), CertExpiresAt: certExpiry(response), Message: response.Status}
	if response.StatusCode < 200 || response.StatusCode > 399 {
		return result
	}
	if monitor.Keyword != "" {
		body, err := io.ReadAll(io.LimitReader(response.Body, maxBodyBytes))
		if err != nil {
			return Result{Message: "read body: " + err.Error()}
		}
		if !bytes.Contains(body, []byte(monitor.Keyword)) {
			result.Message = fmt.Sprintf("%s, but keyword %q not found", response.Status, monitor.Keyword)
			return result
		}
	}
	result.OK = true
	return result
}

func certExpiry(response *http.Response) *time.Time {
	if response.TLS == nil || len(response.TLS.PeerCertificates) == 0 {
		return nil
	}
	return new(response.TLS.PeerCertificates[0].NotAfter.UTC())
}

func unwrapURLError(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err
	}
	return err
}
