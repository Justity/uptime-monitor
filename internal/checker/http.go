package checker

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Justity/uptime-monitor/internal/monitor"
)

const (
	maxBodyReadBytes      = 1 << 20 // 1 MiB
	maxBodyDrainBytes     = 64 << 10
	defaultCertWarnWindow = 336 * time.Hour
)

type HTTPChecker struct {
	followClient           *http.Client
	noFollowClient         *http.Client
	insecureFollowClient   *http.Client
	insecureNoFollowClient *http.Client
	now                    func() time.Time
}

func NewHTTPChecker() *HTTPChecker {
	baseTransport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		baseTransport = &http.Transport{}
	}

	secureTransport := baseTransport.Clone()
	insecureTransport := baseTransport.Clone()
	if insecureTransport.TLSClientConfig == nil {
		insecureTransport.TLSClientConfig = &tls.Config{}
	} else {
		insecureTransport.TLSClientConfig = insecureTransport.TLSClientConfig.Clone()
	}
	// #nosec G402
	insecureTransport.TLSClientConfig.InsecureSkipVerify = true

	stopRedirect := func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	limitRedirects := func(_ *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}

	return &HTTPChecker{
		followClient: &http.Client{
			Transport:     secureTransport,
			CheckRedirect: limitRedirects,
		},
		noFollowClient: &http.Client{
			Transport:     secureTransport,
			CheckRedirect: stopRedirect,
		},
		insecureFollowClient: &http.Client{
			Transport:     insecureTransport,
			CheckRedirect: limitRedirects,
		},
		insecureNoFollowClient: &http.Client{
			Transport:     insecureTransport,
			CheckRedirect: stopRedirect,
		},
		now: func() time.Time { return time.Now().UTC() },
	}
}

func (c *HTTPChecker) Check(ctx context.Context, m monitor.Monitor) monitor.Result {
	opts := monitor.HTTPOptions{
		Method:            http.MethodGet,
		FollowRedirects:   true,
		CertExpiryWarning: defaultCertWarnWindow,
	}
	if m.HTTP != nil {
		opts = *m.HTTP
		if opts.Method == "" {
			opts.Method = http.MethodGet
		}
	}

	var bodyReader io.Reader
	if opts.Body != "" {
		bodyReader = strings.NewReader(opts.Body)
	}

	req, err := http.NewRequestWithContext(ctx, opts.Method, m.Target, bodyReader)
	if err != nil {
		return monitor.Result{
			MonitorID: m.ID,
			Status:    monitor.StatusDown,
			CheckedAt: c.now(),
			Message:   fmt.Sprintf("build request: %v", err),
		}
	}

	hasUA := false
	for k, v := range opts.Headers {
		req.Header.Set(k, v)
		if strings.EqualFold(k, "User-Agent") {
			hasUA = true
		}
	}
	if !hasUA {
		req.Header.Set("User-Agent", "Uptime-Guard/1.0")
	}

	client := c.pickClient(opts.InsecureSkipVerify, opts.FollowRedirects)

	start := time.Now()
	resp, err := client.Do(req) // #nosec G107,G704
	latency := time.Since(start)
	now := c.now()

	if err != nil {
		return monitor.Result{
			MonitorID: m.ID,
			Status:    monitor.StatusDown,
			CheckedAt: now,
			Latency:   latency,
			Message:   err.Error(),
		}
	}

	bodyBytes, readErr := readAndCloseBody(resp.Body, opts.BodyContains != "")

	var certExpiresAt *time.Time
	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		exp := resp.TLS.PeerCertificates[0].NotAfter.UTC()
		certExpiresAt = &exp
	}

	if !matchesExpectedStatus(resp.StatusCode, opts.ExpectedStatus) {
		return monitor.Result{
			MonitorID:     m.ID,
			Status:        monitor.StatusDown,
			CheckedAt:     now,
			Latency:       latency,
			StatusCode:    resp.StatusCode,
			Message:       fmt.Sprintf("unexpected status %d", resp.StatusCode),
			CertExpiresAt: certExpiresAt,
		}
	}

	if opts.BodyContains != "" {
		if readErr != nil {
			return monitor.Result{
				MonitorID:     m.ID,
				Status:        monitor.StatusDown,
				CheckedAt:     now,
				Latency:       latency,
				StatusCode:    resp.StatusCode,
				Message:       fmt.Sprintf("read response body: %v", readErr),
				CertExpiresAt: certExpiresAt,
			}
		}
		if !strings.Contains(string(bodyBytes), opts.BodyContains) {
			return monitor.Result{
				MonitorID:     m.ID,
				Status:        monitor.StatusDown,
				CheckedAt:     now,
				Latency:       latency,
				StatusCode:    resp.StatusCode,
				Message:       fmt.Sprintf("response body missing %q", opts.BodyContains),
				CertExpiresAt: certExpiresAt,
			}
		}
	}

	if certExpiresAt != nil {
		if status, msg := evaluateCert(*certExpiresAt, now, opts.CertExpiryWarning); status != monitor.StatusUp {
			return monitor.Result{
				MonitorID:     m.ID,
				Status:        status,
				CheckedAt:     now,
				Latency:       latency,
				StatusCode:    resp.StatusCode,
				Message:       msg,
				CertExpiresAt: certExpiresAt,
			}
		}
	}

	if opts.LatencyThreshold > 0 && latency > opts.LatencyThreshold {
		return monitor.Result{
			MonitorID:     m.ID,
			Status:        monitor.StatusDegraded,
			CheckedAt:     now,
			Latency:       latency,
			StatusCode:    resp.StatusCode,
			Message:       fmt.Sprintf("latency %s exceeded threshold %s", latency.Round(time.Millisecond), opts.LatencyThreshold),
			CertExpiresAt: certExpiresAt,
		}
	}

	return monitor.Result{
		MonitorID:     m.ID,
		Status:        monitor.StatusUp,
		CheckedAt:     now,
		Latency:       latency,
		StatusCode:    resp.StatusCode,
		Message:       "ok",
		CertExpiresAt: certExpiresAt,
	}
}

func (c *HTTPChecker) pickClient(insecure, follow bool) *http.Client {
	switch {
	case insecure && follow:
		return c.insecureFollowClient
	case insecure && !follow:
		return c.insecureNoFollowClient
	case !insecure && follow:
		return c.followClient
	default:
		return c.noFollowClient
	}
}

func readAndCloseBody(body io.ReadCloser, capture bool) ([]byte, error) {
	defer body.Close()
	if capture {
		return io.ReadAll(io.LimitReader(body, maxBodyReadBytes))
	}
	_, err := io.Copy(io.Discard, io.LimitReader(body, maxBodyDrainBytes))
	return nil, err
}

func matchesExpectedStatus(code int, expected []int) bool {
	if len(expected) == 0 {
		return code >= 200 && code <= 399
	}
	return slices.Contains(expected, code)
}

func evaluateCert(notAfter, now time.Time, warn time.Duration) (monitor.Status, string) {
	if !notAfter.After(now) {
		return monitor.StatusDown, fmt.Sprintf("certificate expired on %s", notAfter.UTC().Format(time.RFC3339))
	}
	remaining := notAfter.Sub(now)
	if warn > 0 && remaining <= warn {
		days := int(remaining / (24 * time.Hour))
		if days >= 1 {
			return monitor.StatusDegraded, fmt.Sprintf("certificate expires in %d days", days)
		}
		hours := max(1, int(remaining/time.Hour))
		return monitor.StatusDegraded, fmt.Sprintf("certificate expires in %d hours", hours)
	}
	return monitor.StatusUp, "ok"
}
