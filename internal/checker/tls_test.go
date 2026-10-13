package checker

import (
	"context"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Justity/uptime-monitor/internal/monitor"
)

func TestEvaluateCert(t *testing.T) {
	now := time.Date(2026, 10, 13, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name       string
		notAfter   time.Time
		warn       time.Duration
		wantStatus monitor.Status
		wantSubstr string
	}{
		{
			name:       "expired",
			notAfter:   now.Add(-1 * time.Hour),
			warn:       14 * 24 * time.Hour,
			wantStatus: monitor.StatusDown,
			wantSubstr: "certificate expired",
		},
		{
			name:       "exact expiry boundary",
			notAfter:   now,
			warn:       14 * 24 * time.Hour,
			wantStatus: monitor.StatusDown,
			wantSubstr: "certificate expired",
		},
		{
			name:       "within warning days",
			notAfter:   now.Add(5*24*time.Hour + 2*time.Hour),
			warn:       14 * 24 * time.Hour,
			wantStatus: monitor.StatusDegraded,
			wantSubstr: "expires in 5 days",
		},
		{
			name:       "within warning hours",
			notAfter:   now.Add(6 * time.Hour),
			warn:       14 * 24 * time.Hour,
			wantStatus: monitor.StatusDegraded,
			wantSubstr: "expires in 6 hours",
		},
		{
			name:       "healthy",
			notAfter:   now.Add(45 * 24 * time.Hour),
			warn:       14 * 24 * time.Hour,
			wantStatus: monitor.StatusUp,
			wantSubstr: "ok",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			status, msg := evaluateCert(tc.notAfter, now, tc.warn)
			if status != tc.wantStatus {
				t.Fatalf("status = %s, want %s (msg=%q)", status, tc.wantStatus, msg)
			}
			if !strings.Contains(msg, tc.wantSubstr) {
				t.Fatalf("msg = %q, want substring %q", msg, tc.wantSubstr)
			}
		})
	}
}

func TestTLSChecker_HandshakeAndWarning(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer server.Close()

	addr := strings.TrimPrefix(server.URL, "https://")
	pool := x509.NewCertPool()
	pool.AddCert(server.Certificate())

	c := &TLSChecker{
		rootCAs: pool,
		now:     func() time.Time { return time.Now().UTC() },
	}

	okRes := c.Check(context.Background(), monitor.Monitor{
		ID:     "tls-ok",
		Type:   monitor.TypeTLS,
		Target: addr,
		TLS: &monitor.TLSOptions{
			ExpiryWarning: 1 * time.Hour,
		},
	})
	if okRes.Status != monitor.StatusUp || okRes.CertExpiresAt == nil {
		t.Fatalf("expected up with CertExpiresAt, got %+v", okRes)
	}

	warnRes := c.Check(context.Background(), monitor.Monitor{
		ID:     "tls-warn",
		Type:   monitor.TypeTLS,
		Target: addr,
		TLS: &monitor.TLSOptions{
			ExpiryWarning: time.Until(server.Certificate().NotAfter) + 48*time.Hour,
		},
	})
	if warnRes.Status != monitor.StatusDegraded {
		t.Fatalf("expected degraded on expiring cert, got %+v", warnRes)
	}

	badSNI := c.Check(context.Background(), monitor.Monitor{
		ID:     "tls-bad-sni",
		Type:   monitor.TypeTLS,
		Target: addr,
		TLS: &monitor.TLSOptions{
			ServerName: "wrong-host.invalid",
		},
	})
	if badSNI.Status != monitor.StatusDown {
		t.Fatalf("expected down on SNI mismatch, got %+v", badSNI)
	}

	reg := NewRegistry()
	untrusted := reg.Check(context.Background(), monitor.Monitor{
		ID:      "tls-untrusted",
		Type:    monitor.TypeTLS,
		Target:  addr,
		Timeout: 2 * time.Second,
	})
	if untrusted.Status != monitor.StatusDown {
		t.Fatalf("expected system-CA registry check to reject test cert, got %+v", untrusted)
	}
}
