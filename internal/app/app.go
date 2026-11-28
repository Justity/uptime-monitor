package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/Justity/uptime-monitor/internal/api"
	"github.com/Justity/uptime-monitor/internal/checker"
	"github.com/Justity/uptime-monitor/internal/config"
	"github.com/Justity/uptime-monitor/internal/engine"
	"github.com/Justity/uptime-monitor/internal/metrics"
	"github.com/Justity/uptime-monitor/internal/monitor"
	"github.com/Justity/uptime-monitor/internal/notify"
	"github.com/Justity/uptime-monitor/internal/scheduler"
	"github.com/Justity/uptime-monitor/internal/statuspage"
	"github.com/Justity/uptime-monitor/internal/storage"
	"github.com/Justity/uptime-monitor/internal/storage/sqlstore"
	"github.com/Justity/uptime-monitor/internal/version"
)

type App struct {
	cfgPath    string
	cfg        *config.Config
	logger     *slog.Logger
	store      storage.Store
	registry   *checker.Registry
	dispatcher *notify.Dispatcher
	engine     *engine.Engine
	scheduler  *scheduler.Scheduler
	statusPage *statuspage.Handler
	apiServer  *api.Server
	httpServer *http.Server

	reloadMu   sync.Mutex
	addrMu     sync.RWMutex
	listenAddr string
	ready      chan struct{}
	readyOnce  sync.Once
}

type Options struct {
	OpenAPISpec    []byte
	MetricsHandler http.Handler
	EngineMetrics  engine.Metrics
	NotifyMetrics  notify.Metrics
}

func New(ctx context.Context, cfgPath string, cfg *config.Config, logger *slog.Logger, opts Options) (*App, error) {
	if logger == nil {
		logger = slog.Default()
	}

	store, err := sqlstore.Open(ctx, cfg.Storage.Driver, cfg.Storage.DSN)
	if err != nil {
		return nil, fmt.Errorf("open storage: %w", err)
	}

	cleanupOnErr := func() {
		_ = store.Close()
	}

	if err := store.Migrate(ctx); err != nil {
		cleanupOnErr()
		return nil, fmt.Errorf("migrate storage: %w", err)
	}

	monitors := cfg.ToMonitors()
	if err := store.SyncMonitors(ctx, monitors); err != nil {
		cleanupOnErr()
		return nil, fmt.Errorf("sync monitors: %w", err)
	}

	auth, err := api.NewAuthenticator(cfg.Auth)
	if err != nil {
		cleanupOnErr()
		return nil, fmt.Errorf("configure auth: %w", err)
	}
	if !auth.Enabled() {
		logger.Warn("API authentication is disabled; all endpoints allow anonymous access")
	}

	if cfg.Metrics.IsEnabled() && opts.MetricsHandler == nil && opts.EngineMetrics == nil && opts.NotifyMetrics == nil {
		m := metrics.New(version.Version, version.Commit)
		opts.MetricsHandler = m.Handler()
		opts.EngineMetrics = m
		opts.NotifyMetrics = m
	}

	disp := notify.NewDispatcher(
		buildNotifiers(cfg.Notifications),
		cfg.Notifications.DefaultChannels,
		buildMaintenance(cfg.Maintenance),
		opts.NotifyMetrics,
		logger,
		notify.DispatcherOptions{},
	)

	eng := engine.New(store, disp, opts.EngineMetrics)
	eng.SetMonitors(monitors)
	if err := eng.Restore(ctx); err != nil {
		cleanupOnErr()
		return nil, fmt.Errorf("restore incident state: %w", err)
	}

	reg := checker.NewRegistry()
	sched := scheduler.New(func(checkCtx context.Context, m monitor.Monitor) {
		res := reg.Check(checkCtx, m)
		if err := eng.HandleResult(checkCtx, m, res); err != nil {
			logger.Warn("failed to handle check result", "monitor", m.ID, "error", err)
		}
		logger.Debug("check completed",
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
		cleanupOnErr()
		return nil, fmt.Errorf("list monitor records: %w", err)
	}
	for _, rec := range records {
		if rec.Paused && !rec.Archived {
			sched.Pause(rec.ID)
		}
	}
	sched.Sync(monitors)

	var statusHandler *statuspage.Handler
	if cfg.StatusPage.IsEnabled() {
		statusHandler = statuspage.NewHandler(store, eng, sched, cfg.StatusPage.Title, cfg.StatusPage.Description)
	}

	a := &App{
		cfgPath:    cfgPath,
		cfg:        cfg,
		logger:     logger,
		store:      store,
		registry:   reg,
		dispatcher: disp,
		engine:     eng,
		scheduler:  sched,
		statusPage: statusHandler,
		ready:      make(chan struct{}),
	}

	var metricsHTTP http.Handler
	if cfg.Metrics.IsEnabled() {
		metricsHTTP = opts.MetricsHandler
	}

	a.apiServer = api.NewServer(api.Options{
		Store:       store,
		Engine:      eng,
		Pauser:      sched,
		Auth:        auth,
		Logger:      logger,
		Title:       cfg.StatusPage.Title,
		Description: cfg.StatusPage.Description,
		Metrics:     metricsHTTP,
		StatusPage:  statusHandler,
		OpenAPISpec: opts.OpenAPISpec,
		Reloader:    a.ReloadFromDisk,
	})

	a.httpServer = &http.Server{
		Addr:              cfg.Server.Listen,
		Handler:           a.apiServer.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       cfg.Server.ReadTimeout,
		WriteTimeout:      cfg.Server.WriteTimeout,
	}

	return a, nil
}

func (a *App) Run(ctx context.Context) error {
	defer func() {
		_ = a.store.Close()
	}()

	ln, err := net.Listen("tcp", a.cfg.Server.Listen)
	if err != nil {
		return fmt.Errorf("listen %q: %w", a.cfg.Server.Listen, err)
	}
	a.addrMu.Lock()
	a.listenAddr = ln.Addr().String()
	a.addrMu.Unlock()
	a.readyOnce.Do(func() { close(a.ready) })

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	var wg sync.WaitGroup
	httpErrCh := make(chan error, 1)

	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := a.httpServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			httpErrCh <- err
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		a.scheduler.Run(runCtx)
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		a.dispatcher.Run(runCtx)
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		storage.RunRetentionLoop(runCtx, a.store, a.cfg.Storage.Retention, time.Hour, a.logger)
	}()

	sighupCh := make(chan os.Signal, 1)
	signal.Notify(sighupCh, syscall.SIGHUP)
	defer signal.Stop(sighupCh)

	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-sighupCh:
				a.logger.Info("received SIGHUP, reloading configuration", "path", a.cfgPath)
				if err := a.ReloadFromDisk(runCtx); err != nil {
					a.logger.Error("SIGHUP configuration reload failed", "error", err)
				}
			}
		}
	}()

	a.logger.Info("uptime-monitor started",
		"version", version.Version,
		"listen", a.ListenAddr(),
		"storage", a.cfg.Storage.Driver,
		"monitors", len(a.cfg.Monitors),
		"workers", a.cfg.Scheduler.Workers,
	)

	var runErr error
	select {
	case <-ctx.Done():
	case err := <-httpErrCh:
		runErr = fmt.Errorf("http server error: %w", err)
	}

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), a.cfg.Server.ShutdownTimeout)
	defer cancelShutdown()
	if err := a.httpServer.Shutdown(shutdownCtx); err != nil && runErr == nil {
		runErr = fmt.Errorf("shutdown http server: %w", err)
	}

	cancelRun()
	wg.Wait()
	a.logger.Info("uptime-monitor stopped")
	return runErr
}

func (a *App) ListenAddr() string {
	<-a.ready
	a.addrMu.RLock()
	defer a.addrMu.RUnlock()
	return a.listenAddr
}

func (a *App) ReloadFromDisk(ctx context.Context) error {
	if a.cfgPath == "" {
		return errors.New("config path is empty")
	}
	nextCfg, err := config.Load(a.cfgPath)
	if err != nil {
		return err
	}
	return a.Reload(ctx, nextCfg)
}

func (a *App) Reload(ctx context.Context, nextCfg *config.Config) error {
	if nextCfg == nil {
		return errors.New("nil configuration")
	}
	a.reloadMu.Lock()
	defer a.reloadMu.Unlock()

	monitors := nextCfg.ToMonitors()
	if err := a.store.SyncMonitors(ctx, monitors); err != nil {
		return fmt.Errorf("sync monitors during reload: %w", err)
	}

	a.engine.SetMonitors(monitors)
	a.scheduler.Sync(monitors)
	a.dispatcher.SetMaintenance(buildMaintenance(nextCfg.Maintenance))
	if a.statusPage != nil {
		a.statusPage.SetMetadata(nextCfg.StatusPage.Title, nextCfg.StatusPage.Description)
	}
	a.apiServer.SetStatusMetadata(nextCfg.StatusPage.Title, nextCfg.StatusPage.Description)

	a.logger.Info("configuration reloaded", "monitors", len(monitors))
	return nil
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
