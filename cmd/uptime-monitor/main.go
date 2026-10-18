package main

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/Justity/uptime-monitor/internal/checker"
	"github.com/Justity/uptime-monitor/internal/config"
	"github.com/Justity/uptime-monitor/internal/monitor"
	"github.com/Justity/uptime-monitor/internal/scheduler"
)

func main() {
	cfg, err := config.Load("configs/config.yaml")
	if err != nil {
		panic(err)
	}

	reg := checker.NewRegistry()
	s := scheduler.New(func(ctx context.Context, m monitor.Monitor) {
		fmt.Println(reg.Check(ctx, m))
	}, cfg.Scheduler.Workers, slog.Default())

	s.Sync(cfg.ToMonitors())
	s.Run(context.Background())
}
