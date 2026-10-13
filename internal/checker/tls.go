package checker

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"time"

	"github.com/Justity/uptime-monitor/internal/monitor"
)

type TLSChecker struct {
	rootCAs *x509.CertPool
	now     func() time.Time
}

func NewTLSChecker() *TLSChecker {
	return &TLSChecker{
		now: func() time.Time { return time.Now().UTC() },
	}
}

func (c *TLSChecker) Check(ctx context.Context, m monitor.Monitor) monitor.Result {
	host, _, err := net.SplitHostPort(m.Target)
	if err != nil {
		return monitor.Result{
			MonitorID: m.ID,
			Status:    monitor.StatusDown,
			CheckedAt: c.now(),
			Message:   fmt.Sprintf("invalid tls target %q: %v", m.Target, err),
		}
	}

	warnWindow := defaultCertWarnWindow
	serverName := host
	if m.TLS != nil {
		if m.TLS.ExpiryWarning > 0 {
			warnWindow = m.TLS.ExpiryWarning
		}
		if m.TLS.ServerName != "" {
			serverName = m.TLS.ServerName
		}
	}

	dialer := &tls.Dialer{
		Config: &tls.Config{
			ServerName: serverName,
			RootCAs:    c.rootCAs,
			MinVersion: tls.VersionTLS12,
		},
	}

	start := time.Now()
	conn, err := dialer.DialContext(ctx, "tcp", m.Target)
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
	defer conn.Close()

	tlsConn, ok := conn.(*tls.Conn)
	if !ok {
		return monitor.Result{
			MonitorID: m.ID,
			Status:    monitor.StatusDown,
			CheckedAt: now,
			Latency:   latency,
			Message:   "unexpected non-TLS connection",
		}
	}

	certs := tlsConn.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return monitor.Result{
			MonitorID: m.ID,
			Status:    monitor.StatusDown,
			CheckedAt: now,
			Latency:   latency,
			Message:   "peer presented no TLS certificates",
		}
	}

	exp := certs[0].NotAfter.UTC()
	status, msg := evaluateCert(exp, now, warnWindow)

	return monitor.Result{
		MonitorID:     m.ID,
		Status:        status,
		CheckedAt:     now,
		Latency:       latency,
		Message:       msg,
		CertExpiresAt: &exp,
	}
}
