package report

import (
	"math"
	"time"

	"github.com/Justity/uptime-monitor/internal/storage"
)

type ErrorBudget struct {
	AllowedDowntime  time.Duration `json:"allowed_downtime"`
	ConsumedDowntime time.Duration `json:"consumed_downtime"`
	RemainingPercent float64       `json:"remaining_percent"`
}

func Uptime(stats storage.Stats) float64 {
	if stats.Total <= 0 {
		return 100.0
	}
	healthy := stats.Up + stats.Degraded
	return float64(healthy) / float64(stats.Total) * 100.0
}

func ComputeErrorBudget(slo, uptime float64, window time.Duration) ErrorBudget {
	if window <= 0 {
		return ErrorBudget{RemainingPercent: 100.0}
	}
	clampedSLO := math.Max(0, math.Min(100, slo))
	clampedUptime := math.Max(0, math.Min(100, uptime))

	allowed := time.Duration(math.Round(float64(window) * (100.0 - clampedSLO) / 100.0))
	consumed := time.Duration(math.Round(float64(window) * (100.0 - clampedUptime) / 100.0))

	var remaining float64
	if allowed == 0 {
		if consumed == 0 {
			remaining = 100.0
		} else {
			remaining = -100.0
		}
	} else {
		remaining = float64(allowed-consumed) / float64(allowed) * 100.0
	}

	return ErrorBudget{
		AllowedDowntime:  allowed,
		ConsumedDowntime: consumed,
		RemainingPercent: math.Round(remaining*100) / 100,
	}
}
