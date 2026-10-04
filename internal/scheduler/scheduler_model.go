package scheduler

import (
	"time"

	"github.com/Justity/uptime-monitor/internal/monitor"
)

type Scheduler struct {
	Targets     []monitor.Monitor
	Interval    time.Duration
	WorkerCount int
}
