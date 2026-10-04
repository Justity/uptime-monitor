package checker

import (
	"net/http"
	"time"

	"github.com/Justity/uptime-monitor/internal/monitor"
)

func CheckTarget(m monitor.Monitor) monitor.Result {
	start := time.Now()

	resp, err := http.Get(m.Target) //nolint:gosec // Legacy prototype helper replaced in subsequent commit.
	if err != nil {
		return monitor.Result{
			MonitorID: m.ID,
			Status:    monitor.StatusDown,
			CheckedAt: time.Now().UTC(),
			Latency:   time.Since(start),
			Message:   err.Error(),
		}
	}
	defer resp.Body.Close()

	return monitor.Result{
		MonitorID:  m.ID,
		Status:     monitor.StatusUp,
		CheckedAt:  time.Now().UTC(),
		Latency:    time.Since(start),
		StatusCode: resp.StatusCode,
	}
}
