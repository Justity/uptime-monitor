package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/Justity/uptime-monitor/internal/checker"
	"github.com/Justity/uptime-monitor/internal/config"
	"github.com/Justity/uptime-monitor/internal/monitor"
	"github.com/Justity/uptime-monitor/internal/scheduler"
	"github.com/Justity/uptime-monitor/internal/version"
)

const defaultConfigPath = "configs/config.yaml"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	subcmd := "serve"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		subcmd = args[0]
		args = args[1:]
	}

	if subcmd == "version" {
		fmt.Fprintln(stdout, version.String())
		return 0
	}

	defaultCfg := defaultConfigPath
	if envCfg := os.Getenv("UPTIME_CONFIG"); envCfg != "" {
		defaultCfg = envCfg
	}

	fs := flag.NewFlagSet(subcmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", defaultCfg, "path to YAML configuration file")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	switch subcmd {
	case "validate":
		cfg, err := config.Load(*configPath)
		if err != nil {
			fmt.Fprintf(stderr, "validation failed:\n%v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "configuration valid (%d monitors)\n", len(cfg.Monitors))
		return 0

	case "serve":
		cfg, err := config.Load(*configPath)
		if err != nil {
			fmt.Fprintf(stderr, "load config: %v\n", err)
			return 1
		}
		logger := newLogger(cfg.Log, stdout)
		return runServe(cfg, logger)

	default:
		fmt.Fprintf(stderr, "unknown command %q\n", subcmd)
		fmt.Fprintln(stderr, "usage: uptime-monitor [serve|validate|version] [-config path]")
		return 2
	}
}

func runServe(cfg *config.Config, logger *slog.Logger) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	reg := checker.NewRegistry()
	monitors := cfg.ToMonitors()

	sched := scheduler.New(func(checkCtx context.Context, m monitor.Monitor) {
		res := reg.Check(checkCtx, m)
		logger.Info("check completed",
			"monitor", res.MonitorID,
			"type", m.Type,
			"status", res.Status,
			"latency_ms", res.Latency.Milliseconds(),
			"status_code", res.StatusCode,
			"message", res.Message,
		)
	}, cfg.Scheduler.Workers, logger)

	sched.Sync(monitors)
	logger.Info("uptime-monitor started",
		"version", version.Version,
		"monitors", len(monitors),
		"workers", cfg.Scheduler.Workers,
	)

	sched.Run(ctx)
	logger.Info("uptime-monitor stopped")
	return 0
}

func newLogger(cfg config.LogConfig, out io.Writer) *slog.Logger {
	var level slog.Level
	switch strings.ToLower(cfg.Level) {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		level = slog.LevelInfo
	}

	opts := &slog.HandlerOptions{Level: level}
	var handler slog.Handler
	if strings.EqualFold(cfg.Format, "text") {
		handler = slog.NewTextHandler(out, opts)
	} else {
		handler = slog.NewJSONHandler(out, opts)
	}
	return slog.New(handler)
}
