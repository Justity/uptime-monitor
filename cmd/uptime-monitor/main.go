package main

import (
	"time"

	"github.com/Justity/uptime-monitor/internal/config"
	"github.com/Justity/uptime-monitor/internal/scheduler"
)

func main() {
	cfg, err := config.Load("configs/config.yaml")
	if err != nil {
		panic(err)
	}

	s := scheduler.Scheduler{
		Targets:     cfg.ToMonitors(),
		Interval:    30 * time.Second,
		WorkerCount: cfg.Scheduler.Workers,
	}

	s.Run()
}
