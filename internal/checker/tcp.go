package checker

import (
	"context"
	"net"
	"time"

	"github.com/Justity/uptime-monitor/internal/monitor"
)

type TCPChecker struct {
	dialer net.Dialer
	now    func() time.Time
}

func NewTCPChecker() *TCPChecker {
	return &TCPChecker{
		now: func() time.Time { return time.Now().UTC() },
	}
}

func (c *TCPChecker) Check(ctx context.Context, m monitor.Monitor) monitor.Result {
	start := time.Now()
	conn, err := c.dialer.DialContext(ctx, "tcp", m.Target)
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
	_ = conn.Close()

	return monitor.Result{
		MonitorID: m.ID,
		Status:    monitor.StatusUp,
		CheckedAt: now,
		Latency:   latency,
		Message:   "ok",
	}
}
