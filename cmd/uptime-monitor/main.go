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
	"syscall"
	"time"

	apispec "github.com/Justity/uptime-monitor/api"
	"github.com/Justity/uptime-monitor/internal/app"
	"github.com/Justity/uptime-monitor/internal/config"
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
		return runServe(*configPath, cfg, logger, stderr)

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

func runServe(cfgPath string, cfg *config.Config, logger *slog.Logger, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	application, err := app.New(ctx, cfgPath, cfg, logger, app.Options{
		OpenAPISpec: apispec.OpenAPIYAML,
	})
	if err != nil {
		fmt.Fprintf(stderr, "initialize application: %v\n", err)
		return 1
	}

	if err := application.Run(ctx); err != nil {
		fmt.Fprintf(stderr, "application error: %v\n", err)
		return 1
	}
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
