package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Justity/uptime-monitor/internal/checker"
	"github.com/Justity/uptime-monitor/internal/config"
	"github.com/Justity/uptime-monitor/internal/engine"
	"github.com/Justity/uptime-monitor/internal/monitor"
	"github.com/Justity/uptime-monitor/internal/notify"
	"github.com/Justity/uptime-monitor/internal/scheduler"
	"github.com/Justity/uptime-monitor/internal/storage"
	"github.com/Justity/uptime-monitor/internal/storage/sqlstore"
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
	if subcmd == "keygen" {
		return runKeygen(stdout, stderr)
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

	case "migrate":
		cfg, err := config.Load(*configPath)
		if err != nil {
			fmt.Fprintf(stderr, "load config: %v\n", err)
			return 1
		}
		return runMigrate(cfg, stdout, stderr)

	case "serve":
		cfg, err := config.Load(*configPath)
		if err != nil {
			fmt.Fprintf(stderr, "load config: %v\n", err)
			return 1
		}
		logger := newLogger(cfg.Log, stdout)
		return runServe(cfg, logger, stderr)

	default:
		fmt.Fprintf(stderr, "unknown command %q\n", subcmd)
		fmt.Fprintln(stderr, "usage: uptime-monitor [serve|validate|migrate|keygen|version] [-config path]")
		return 2
	}
}

func runKeygen(stdout, stderr io.Writer) int {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		fmt.Fprintf(stderr, "generate random key: %v\n", err)
		return 1
	}
	key := base64.RawURLEncoding.EncodeToString(raw[:])
	sum := sha256.Sum256([]byte(key))
	fmt.Fprintf(stdout, "key:        %s\nkey_sha256: %s\n", key, hex.EncodeToString(sum[:]))
	return 0
}

func runMigrate(cfg *config.Config, stdout, stderr io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	store, err := sqlstore.Open(ctx, cfg.Storage.Driver, cfg.Storage.DSN)
	if err != nil {
		fmt.Fprintf(stderr, "open storage: %v\n", err)
		return 1
	}
	defer store.Close()

	if err := store.Migrate(ctx); err != nil {
		fmt.Fprintf(stderr, "run migrations: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "migrations applied (%s)\n", cfg.Storage.Driver)
	return 0
}

func runServe(cfg *config.Config, logger *slog.Logger, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store, err := sqlstore.Open(ctx, cfg.Storage.Driver, cfg.Storage.DSN)
	if err != nil {
		fmt.Fprintf(stderr, "open storage: %v\n", err)
		return 1
	}
	defer store.Close()

	if err := store.Migrate(ctx); err != nil {
		fmt.Fprintf(stderr, "run migrations: %v\n", err)
		return 1
	}

	monitors := cfg.ToMonitors()
	if err := store.SyncMonitors(ctx, monitors); err != nil {
		fmt.Fprintf(stderr, "sync monitors: %v\n", err)
		return 1
	}

	disp := notify.NewDispatcher(
		buildNotifiers(cfg.Notifications),
		cfg.Notifications.DefaultChannels,
		buildMaintenance(cfg.Maintenance),
		nil,
		logger,
		notify.DispatcherOptions{},
	)

	eng := engine.New(store, disp, nil)
	eng.SetMonitors(monitors)
	if err := eng.Restore(ctx); err != nil {
		fmt.Fprintf(stderr, "restore incident state: %v\n", err)
		return 1
	}

	reg := checker.NewRegistry()
	sched := scheduler.New(func(checkCtx context.Context, m monitor.Monitor) {
		res := reg.Check(checkCtx, m)
		if err := eng.HandleResult(checkCtx, m, res); err != nil {
			logger.Warn("failed to handle check result", "monitor", m.ID, "error", err)
		}
		logger.Info("check completed",
			"monitor", res.MonitorID,
			"type", m.Type,
			"status", res.Status,
			"latency_ms", res.Latency.Milliseconds(),
			"status_code", res.StatusCode,
			"message", res.Message,
		)
	}, cfg.Scheduler.Workers, logger)

	records, err := store.ListMonitorRecords(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "list monitor records: %v\n", err)
		return 1
	}
	for _, rec := range records {
		if rec.Paused && !rec.Archived {
			sched.Pause(rec.ID)
		}
	}

	sched.Sync(monitors)
	logger.Info("uptime-monitor started",
		"version", version.Version,
		"storage", cfg.Storage.Driver,
		"monitors", len(monitors),
		"workers", cfg.Scheduler.Workers,
	)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		disp.Run(ctx)
	}()
	go func() {
		defer wg.Done()
		storage.RunRetentionLoop(ctx, store, cfg.Storage.Retention, time.Hour, logger)
	}()

	sched.Run(ctx)
	wg.Wait()
	logger.Info("uptime-monitor stopped")
	return 0
}

func buildNotifiers(cfg config.NotificationsConfig) map[string]notify.Notifier {
	out := make(map[string]notify.Notifier, len(cfg.Channels))
	for _, ch := range cfg.Channels {
		switch ch.Type {
		case "telegram":
			if ch.Telegram != nil {
				out[ch.Name] = notify.NewTelegramNotifier(ch.Name, ch.Telegram.BotToken, ch.Telegram.ChatID, ch.Telegram.APIURL, nil)
			}
		case "slack":
			if ch.Slack != nil {
				out[ch.Name] = notify.NewSlackNotifier(ch.Name, ch.Slack.WebhookURL, nil)
			}
		case "webhook":
			if ch.Webhook != nil {
				out[ch.Name] = notify.NewWebhookNotifier(ch.Name, ch.Webhook.URL, ch.Webhook.Secret, ch.Webhook.Headers, nil)
			}
		}
	}
	return out
}

func buildMaintenance(windows []config.MaintenanceConfig) *notify.Maintenance {
	items := make([]notify.MaintenanceWindow, 0, len(windows))
	for _, w := range windows {
		items = append(items, notify.MaintenanceWindow{
			Name:     w.Name,
			Start:    w.Start,
			End:      w.End,
			Monitors: w.Monitors,
		})
	}
	return notify.NewMaintenance(items)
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
