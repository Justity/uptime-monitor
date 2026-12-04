package config

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Justity/uptime-monitor/internal/monitor"
)

func TestParse_DefaultsAndEnvExpansion(t *testing.T) {
	t.Setenv("TEST_TG_TOKEN", "secret-bot-token")
	t.Setenv("TEST_MONITOR_URL", "https://api.example.com/healthz")

	raw := `
notifications:
  default_channels: [tg]
  channels:
    - name: tg
      type: telegram
      telegram:
        bot_token: ${TEST_TG_TOKEN}
        chat_id: "-100123"
monitors:
  - id: core-api
    name: Core API
    type: http
    target: ${TEST_MONITOR_URL}
`
	cfg, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}

	if cfg.Server.Listen != ":8080" {
		t.Errorf("Server.Listen = %q, want :8080", cfg.Server.Listen)
	}
	if cfg.Storage.Driver != "sqlite" || cfg.Storage.DSN != "file:data/uptime.db" {
		t.Errorf("unexpected storage defaults: %+v", cfg.Storage)
	}
	if !cfg.StatusPage.IsEnabled() || !cfg.Metrics.IsEnabled() {
		t.Errorf("expected status page and metrics enabled by default")
	}
	if got := cfg.Notifications.Channels[0].Telegram.BotToken; got != "secret-bot-token" {
		t.Errorf("expanded BotToken = %q, want secret-bot-token", got)
	}
	if got := cfg.Notifications.Channels[0].Telegram.APIURL; got != defaultTelegramAPIURL {
		t.Errorf("Telegram APIURL = %q, want %q", got, defaultTelegramAPIURL)
	}

	monitors := cfg.ToMonitors()
	if len(monitors) != 1 {
		t.Fatalf("len(monitors) = %d, want 1", len(monitors))
	}
	m := monitors[0]
	if m.Interval != 30*time.Second || m.Timeout != 10*time.Second {
		t.Errorf("unexpected monitor timings: interval=%v timeout=%v", m.Interval, m.Timeout)
	}
	if m.FailureThreshold != 2 || m.RecoveryThreshold != 1 || m.SLOTarget != 99.9 {
		t.Errorf("unexpected monitor defaults: %+v", m)
	}
	if m.HTTP == nil || !m.HTTP.FollowRedirects || m.HTTP.Method != "GET" || m.HTTP.CertExpiryWarning != 336*time.Hour {
		t.Errorf("unexpected HTTP defaults: %+v", m.HTTP)
	}
}

func TestParse_FollowRedirectsExplicitFalse(t *testing.T) {
	raw := `
monitors:
  - id: login
    name: Login Redirect
    type: http
    target: https://example.com/login
    http:
      follow_redirects: false
`
	cfg, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	monitors := cfg.ToMonitors()
	if monitors[0].HTTP.FollowRedirects {
		t.Fatal("expected FollowRedirects=false when explicitly disabled")
	}
}

func TestParse_RejectsUnknownFields(t *testing.T) {
	raw := `
unknown_top_level: true
monitors: []
`
	if _, err := Parse([]byte(raw)); err == nil {
		t.Fatal("expected error for unknown YAML field, got nil")
	}
}

func TestParse_CollectsAllValidationErrors(t *testing.T) {
	raw := `
storage:
  driver: mysql
  dsn: ""
scheduler:
  workers: -1
  default_interval: 2s
  default_timeout: 5s
auth:
  enabled: true
  api_keys: []
maintenance:
  - name: bad-window
    start: "2026-10-07T12:00:00Z"
    end: "2026-10-07T11:00:00Z"
monitors:
  - id: Bad_ID
    name: ""
    type: http
    target: ftp://invalid.example
    notify: [missing-channel]
  - id: tcp-bad
    name: Bad TCP
    type: tcp
    target: localhost
  - id: tls-bad
    name: Bad TLS
    type: tls
    target: example.com:99999
  - id: dns-bad
    name: Bad DNS
    type: dns
    target: https://go.dev
    dns:
      record_type: SRV
      resolver: not-host-port
`
	_, err := Parse([]byte(raw))
	if err == nil {
		t.Fatal("expected validation errors, got nil")
	}

	msg := err.Error()
	expectedSubstrings := []string{
		"storage.driver",
		"storage.dsn",
		"scheduler.workers",
		"scheduler.default_interval",
		"auth: at least one",
		"end must be after start",
		"id must match",
		"must be an http(s) URL",
		"unknown channel \"missing-channel\"",
		"must be host:port",
		"must be between 1 and 65535",
		"unsupported dns.record_type",
	}
	for _, want := range expectedSubstrings {
		if !strings.Contains(msg, want) {
			t.Errorf("error missing %q\nfull error:\n%s", want, msg)
		}
	}
}

func TestParse_DuplicateIDsAndAuthKeys(t *testing.T) {
	raw := `
auth:
  enabled: true
  api_keys:
    - name: ci
      role: superuser
      key: raw-key
      key_sha256: not-hex
monitors:
  - id: api
    name: API 1
    type: http
    target: https://example.com
  - id: api
    name: API 2
    type: http
    target: https://example.org
`
	_, err := Parse([]byte(raw))
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	for _, want := range []string{"invalid role", "specify exactly one", "duplicate monitor id"} {
		if !strings.Contains(msg, want) {
			t.Errorf("expected %q in error:\n%s", want, msg)
		}
	}
}

func TestLoad_ExampleConfigs(t *testing.T) {
	demoPath := filepath.Join("..", "..", "configs", "config.yaml")
	demoCfg, err := Load(demoPath)
	if err != nil {
		t.Fatalf("Load(%s) error = %v", demoPath, err)
	}
	if len(demoCfg.Monitors) < 5 {
		t.Fatalf("expected demo monitors in %s, got %d", demoPath, len(demoCfg.Monitors))
	}

	t.Setenv("DATABASE_URL", "postgres://uptime:secret@postgres:5432/uptime?sslmode=disable")
	t.Setenv("TELEGRAM_BOT_TOKEN", "123456:ABCDEF")
	t.Setenv("TELEGRAM_CHAT_ID", "-100999888")
	t.Setenv("SLACK_WEBHOOK_URL", "https://hooks.slack.com/services/T00/B00/XXX")
	t.Setenv("ALERT_WEBHOOK_URL", "https://alerts.example.com/hook")
	t.Setenv("ALERT_WEBHOOK_SECRET", "whsec_demo")

	prodPath := filepath.Join("..", "..", "configs", "config.production.example.yaml")
	prodCfg, err := Load(prodPath)
	if err != nil {
		t.Fatalf("Load(%s) error = %v", prodPath, err)
	}
	if prodCfg.Storage.Driver != "postgres" || !prodCfg.Auth.Enabled {
		t.Errorf("unexpected production config flags: storage=%s auth=%v", prodCfg.Storage.Driver, prodCfg.Auth.Enabled)
	}
	if prodCfg.ToMonitors()[0].Type != monitor.TypeHTTP {
		t.Errorf("unexpected first monitor type: %s", prodCfg.ToMonitors()[0].Type)
	}

	composePath := filepath.Join("..", "..", "deploy", "compose", "config.yaml")
	composeCfg, err := Load(composePath)
	if err != nil {
		t.Fatalf("Load(%s) error = %v", composePath, err)
	}
	if composeCfg.Storage.Driver != "postgres" || len(composeCfg.Monitors) < 3 {
		t.Errorf("unexpected compose config: storage=%s monitors=%d", composeCfg.Storage.Driver, len(composeCfg.Monitors))
	}
}
