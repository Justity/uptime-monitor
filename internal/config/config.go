package config

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Justity/uptime-monitor/internal/monitor"
	"gopkg.in/yaml.v3"
)

const (
	defaultListen          = ":8080"
	defaultReadTimeout     = 10 * time.Second
	defaultWriteTimeout    = 15 * time.Second
	defaultShutdownTimeout = 15 * time.Second
	defaultLogLevel        = "info"
	defaultLogFormat       = "json"
	defaultStorageDriver   = "sqlite"
	defaultSQLiteDSN       = "file:data/uptime.db"
	defaultRetention       = 720 * time.Hour
	defaultWorkers         = 10
	defaultInterval        = 30 * time.Second
	defaultTimeout         = 10 * time.Second
	defaultFailureThresh   = 2
	defaultRecoveryThresh  = 1
	defaultSLOTarget       = 99.9
	defaultCertWarning     = 336 * time.Hour
	defaultTelegramAPIURL  = "https://api.telegram.org"
	defaultStatusTitle     = "Uptime Guard Status"
	defaultStatusDesc      = "Service availability and incident history."
)

var slugPattern = regexp.MustCompile(`^[a-z0-9-]+$`)

type Config struct {
	Server        ServerConfig        `yaml:"server"`
	Log           LogConfig           `yaml:"log"`
	Storage       StorageConfig       `yaml:"storage"`
	Scheduler     SchedulerConfig     `yaml:"scheduler"`
	Auth          AuthConfig          `yaml:"auth"`
	StatusPage    StatusPageConfig    `yaml:"status_page"`
	Metrics       MetricsConfig       `yaml:"metrics"`
	Notifications NotificationsConfig `yaml:"notifications"`
	Maintenance   []MaintenanceConfig `yaml:"maintenance"`
	Monitors      []MonitorConfig     `yaml:"monitors"`
}

type ServerConfig struct {
	Listen          string        `yaml:"listen"`
	ReadTimeout     time.Duration `yaml:"read_timeout"`
	WriteTimeout    time.Duration `yaml:"write_timeout"`
	ShutdownTimeout time.Duration `yaml:"shutdown_timeout"`
}

type LogConfig struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

type StorageConfig struct {
	Driver    string        `yaml:"driver"`
	DSN       string        `yaml:"dsn"`
	Retention time.Duration `yaml:"retention"`
}

type SchedulerConfig struct {
	Workers         int           `yaml:"workers"`
	DefaultInterval time.Duration `yaml:"default_interval"`
	DefaultTimeout  time.Duration `yaml:"default_timeout"`
}

type AuthConfig struct {
	Enabled bool           `yaml:"enabled"`
	APIKeys []APIKeyConfig `yaml:"api_keys"`
}

type APIKeyConfig struct {
	Name      string `yaml:"name"`
	Role      string `yaml:"role"`
	Key       string `yaml:"key"`
	KeySHA256 string `yaml:"key_sha256"`
}

type StatusPageConfig struct {
	Enabled     *bool  `yaml:"enabled"`
	Title       string `yaml:"title"`
	Description string `yaml:"description"`
}

func (s StatusPageConfig) IsEnabled() bool {
	return s.Enabled == nil || *s.Enabled
}

type MetricsConfig struct {
	Enabled *bool `yaml:"enabled"`
}

func (m MetricsConfig) IsEnabled() bool {
	return m.Enabled == nil || *m.Enabled
}

type NotificationsConfig struct {
	DefaultChannels []string        `yaml:"default_channels"`
	Channels        []ChannelConfig `yaml:"channels"`
}

type ChannelConfig struct {
	Name     string          `yaml:"name"`
	Type     string          `yaml:"type"`
	Telegram *TelegramConfig `yaml:"telegram"`
	Slack    *SlackConfig    `yaml:"slack"`
	Webhook  *WebhookConfig  `yaml:"webhook"`
}

type TelegramConfig struct {
	BotToken string `yaml:"bot_token"`
	ChatID   string `yaml:"chat_id"`
	APIURL   string `yaml:"api_url"`
}

type SlackConfig struct {
	WebhookURL string `yaml:"webhook_url"`
}

type WebhookConfig struct {
	URL     string            `yaml:"url"`
	Secret  string            `yaml:"secret"`
	Headers map[string]string `yaml:"headers"`
}

type MaintenanceConfig struct {
	Name     string    `yaml:"name"`
	Start    time.Time `yaml:"start"`
	End      time.Time `yaml:"end"`
	Monitors []string  `yaml:"monitors"`
}

type MonitorConfig struct {
	ID                string            `yaml:"id"`
	Name              string            `yaml:"name"`
	Type              monitor.Type      `yaml:"type"`
	Target            string            `yaml:"target"`
	Interval          time.Duration     `yaml:"interval"`
	Timeout           time.Duration     `yaml:"timeout"`
	FailureThreshold  int               `yaml:"failure_threshold"`
	RecoveryThreshold int               `yaml:"recovery_threshold"`
	Group             string            `yaml:"group"`
	Public            bool              `yaml:"public"`
	Tags              map[string]string `yaml:"tags"`
	SLOTarget         float64           `yaml:"slo_target"`
	Notify            []string          `yaml:"notify"`
	HTTP              *HTTPConfig       `yaml:"http"`
	TLS               *TLSConfig        `yaml:"tls"`
	DNS               *DNSConfig        `yaml:"dns"`
}

type HTTPConfig struct {
	Method             string            `yaml:"method"`
	Headers            map[string]string `yaml:"headers"`
	Body               string            `yaml:"body"`
	ExpectedStatus     []int             `yaml:"expected_status"`
	BodyContains       string            `yaml:"body_contains"`
	FollowRedirects    *bool             `yaml:"follow_redirects"`
	InsecureSkipVerify bool              `yaml:"insecure_skip_verify"`
	LatencyThreshold   time.Duration     `yaml:"latency_threshold"`
	CertExpiryWarning  time.Duration     `yaml:"cert_expiry_warning"`
}

type TLSConfig struct {
	ExpiryWarning time.Duration `yaml:"expiry_warning"`
	ServerName    string        `yaml:"server_name"`
}

type DNSConfig struct {
	RecordType string   `yaml:"record_type"`
	Expected   []string `yaml:"expected"`
	Resolver   string   `yaml:"resolver"`
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %q: %w", path, err)
	}
	cfg, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("parse config %q: %w", path, err)
	}
	return cfg, nil
}

func Parse(raw []byte) (*Config, error) {
	expanded := []byte(os.ExpandEnv(string(raw)))

	var cfg Config
	dec := yaml.NewDecoder(bytes.NewReader(expanded))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("decode yaml: %w", err)
	}

	cfg.applyDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *Config) applyDefaults() {
	if c.Server.Listen == "" {
		c.Server.Listen = defaultListen
	}
	if c.Server.ReadTimeout == 0 {
		c.Server.ReadTimeout = defaultReadTimeout
	}
	if c.Server.WriteTimeout == 0 {
		c.Server.WriteTimeout = defaultWriteTimeout
	}
	if c.Server.ShutdownTimeout == 0 {
		c.Server.ShutdownTimeout = defaultShutdownTimeout
	}

	if c.Log.Level == "" {
		c.Log.Level = defaultLogLevel
	}
	if c.Log.Format == "" {
		c.Log.Format = defaultLogFormat
	}

	if c.Storage.Driver == "" {
		c.Storage.Driver = defaultStorageDriver
	}
	if c.Storage.DSN == "" && c.Storage.Driver == defaultStorageDriver {
		c.Storage.DSN = defaultSQLiteDSN
	}
	if c.Storage.Retention == 0 {
		c.Storage.Retention = defaultRetention
	}

	if c.Scheduler.Workers == 0 {
		c.Scheduler.Workers = defaultWorkers
	}
	if c.Scheduler.DefaultInterval == 0 {
		c.Scheduler.DefaultInterval = defaultInterval
	}
	if c.Scheduler.DefaultTimeout == 0 {
		c.Scheduler.DefaultTimeout = defaultTimeout
	}

	if c.StatusPage.Enabled == nil {
		c.StatusPage.Enabled = boolPtr(true)
	}
	if c.StatusPage.Title == "" {
		c.StatusPage.Title = defaultStatusTitle
	}
	if c.StatusPage.Description == "" {
		c.StatusPage.Description = defaultStatusDesc
	}

	if c.Metrics.Enabled == nil {
		c.Metrics.Enabled = boolPtr(true)
	}

	for i := range c.Notifications.Channels {
		ch := &c.Notifications.Channels[i]
		if ch.Type == "telegram" && ch.Telegram != nil && ch.Telegram.APIURL == "" {
			ch.Telegram.APIURL = defaultTelegramAPIURL
		}
	}

	for i := range c.Monitors {
		m := &c.Monitors[i]
		if m.Interval == 0 {
			m.Interval = c.Scheduler.DefaultInterval
		}
		if m.Timeout == 0 {
			m.Timeout = c.Scheduler.DefaultTimeout
		}
		if m.FailureThreshold == 0 {
			m.FailureThreshold = defaultFailureThresh
		}
		if m.RecoveryThreshold == 0 {
			m.RecoveryThreshold = defaultRecoveryThresh
		}
		if m.SLOTarget == 0 {
			m.SLOTarget = defaultSLOTarget
		}

		switch m.Type {
		case monitor.TypeHTTP:
			if m.HTTP == nil {
				m.HTTP = &HTTPConfig{}
			}
			if m.HTTP.Method == "" {
				m.HTTP.Method = "GET"
			}
			m.HTTP.Method = strings.ToUpper(m.HTTP.Method)
			if m.HTTP.FollowRedirects == nil {
				m.HTTP.FollowRedirects = boolPtr(true)
			}
			if m.HTTP.CertExpiryWarning == 0 {
				m.HTTP.CertExpiryWarning = defaultCertWarning
			}
		case monitor.TypeTLS:
			if m.TLS == nil {
				m.TLS = &TLSConfig{}
			}
			if m.TLS.ExpiryWarning == 0 {
				m.TLS.ExpiryWarning = defaultCertWarning
			}
		case monitor.TypeDNS:
			if m.DNS == nil {
				m.DNS = &DNSConfig{}
			}
			if m.DNS.RecordType == "" {
				m.DNS.RecordType = "A"
			}
			m.DNS.RecordType = strings.ToUpper(m.DNS.RecordType)
		}
	}
}

func (c *Config) Validate() error {
	var errs []error

	errs = append(errs, c.validateCore()...)
	errs = append(errs, c.validateAuth()...)

	channelNames, chErrs := c.validateNotifications()
	errs = append(errs, chErrs...)

	monitorIDs, monErrs := c.validateMonitors(channelNames)
	errs = append(errs, monErrs...)

	errs = append(errs, c.validateMaintenance(monitorIDs)...)

	return errors.Join(errs...)
}

func (c *Config) validateCore() []error {
	var errs []error

	if _, _, err := net.SplitHostPort(c.Server.Listen); err != nil {
		errs = append(errs, fmt.Errorf("server.listen %q: %w", c.Server.Listen, err))
	}
	if c.Server.ReadTimeout <= 0 {
		errs = append(errs, errors.New("server.read_timeout must be positive"))
	}
	if c.Server.WriteTimeout <= 0 {
		errs = append(errs, errors.New("server.write_timeout must be positive"))
	}
	if c.Server.ShutdownTimeout <= 0 {
		errs = append(errs, errors.New("server.shutdown_timeout must be positive"))
	}

	switch strings.ToLower(c.Log.Level) {
	case "debug", "info", "warn", "error":
	default:
		errs = append(errs, fmt.Errorf("log.level: unsupported level %q (expected debug, info, warn, or error)", c.Log.Level))
	}
	switch strings.ToLower(c.Log.Format) {
	case "json", "text":
	default:
		errs = append(errs, fmt.Errorf("log.format: unsupported format %q (expected json or text)", c.Log.Format))
	}

	switch c.Storage.Driver {
	case "sqlite", "postgres":
	default:
		errs = append(errs, fmt.Errorf("storage.driver: unsupported driver %q (expected sqlite or postgres)", c.Storage.Driver))
	}
	if strings.TrimSpace(c.Storage.DSN) == "" {
		errs = append(errs, errors.New("storage.dsn must not be empty"))
	}
	if c.Storage.Retention <= 0 {
		errs = append(errs, errors.New("storage.retention must be positive"))
	}

	if c.Scheduler.Workers < 1 {
		errs = append(errs, errors.New("scheduler.workers must be at least 1"))
	}
	if c.Scheduler.DefaultInterval < 5*time.Second {
		errs = append(errs, errors.New("scheduler.default_interval must be at least 5s"))
	}
	if c.Scheduler.DefaultTimeout <= 0 {
		errs = append(errs, errors.New("scheduler.default_timeout must be positive"))
	} else if c.Scheduler.DefaultTimeout >= c.Scheduler.DefaultInterval {
		errs = append(errs, errors.New("scheduler.default_timeout must be less than scheduler.default_interval"))
	}

	return errs
}

func (c *Config) validateAuth() []error {
	var errs []error
	if c.Auth.Enabled && len(c.Auth.APIKeys) == 0 {
		errs = append(errs, errors.New("auth: at least one entry in api_keys is required when auth is enabled"))
	}

	seen := make(map[string]struct{}, len(c.Auth.APIKeys))
	for i, k := range c.Auth.APIKeys {
		prefix := fmt.Sprintf("auth.api_keys[%d] (%s)", i, k.Name)
		if strings.TrimSpace(k.Name) == "" {
			errs = append(errs, fmt.Errorf("auth.api_keys[%d]: name is required", i))
		} else if _, dup := seen[k.Name]; dup {
			errs = append(errs, fmt.Errorf("%s: duplicate key name", prefix))
		} else {
			seen[k.Name] = struct{}{}
		}

		switch k.Role {
		case "viewer", "operator", "admin":
		default:
			errs = append(errs, fmt.Errorf("%s: invalid role %q (expected viewer, operator, or admin)", prefix, k.Role))
		}

		hasKey := strings.TrimSpace(k.Key) != ""
		hasHash := strings.TrimSpace(k.KeySHA256) != ""
		if hasKey == hasHash {
			errs = append(errs, fmt.Errorf("%s: specify exactly one of key or key_sha256", prefix))
		} else if hasHash && !isValidSHA256Hex(k.KeySHA256) {
			errs = append(errs, fmt.Errorf("%s: key_sha256 must be a 64-character hex digest", prefix))
		}
	}

	return errs
}

func (c *Config) validateNotifications() (map[string]struct{}, []error) {
	var errs []error
	channels := make(map[string]struct{}, len(c.Notifications.Channels))

	for i, ch := range c.Notifications.Channels {
		prefix := fmt.Sprintf("notifications.channels[%d] (%s)", i, ch.Name)
		if strings.TrimSpace(ch.Name) == "" {
			errs = append(errs, fmt.Errorf("notifications.channels[%d]: name is required", i))
		} else if _, dup := channels[ch.Name]; dup {
			errs = append(errs, fmt.Errorf("%s: duplicate channel name", prefix))
		} else {
			channels[ch.Name] = struct{}{}
		}

		switch ch.Type {
		case "telegram":
			if ch.Telegram == nil {
				errs = append(errs, fmt.Errorf("%s: telegram configuration is required", prefix))
				continue
			}
			if strings.TrimSpace(ch.Telegram.BotToken) == "" {
				errs = append(errs, fmt.Errorf("%s: telegram.bot_token is required", prefix))
			}
			if strings.TrimSpace(ch.Telegram.ChatID) == "" {
				errs = append(errs, fmt.Errorf("%s: telegram.chat_id is required", prefix))
			}
			if err := validateHTTPURL(ch.Telegram.APIURL); err != nil {
				errs = append(errs, fmt.Errorf("%s: telegram.api_url %w", prefix, err))
			}
		case "slack":
			if ch.Slack == nil {
				errs = append(errs, fmt.Errorf("%s: slack configuration is required", prefix))
				continue
			}
			if err := validateHTTPURL(ch.Slack.WebhookURL); err != nil {
				errs = append(errs, fmt.Errorf("%s: slack.webhook_url %w", prefix, err))
			}
		case "webhook":
			if ch.Webhook == nil {
				errs = append(errs, fmt.Errorf("%s: webhook configuration is required", prefix))
				continue
			}
			if err := validateHTTPURL(ch.Webhook.URL); err != nil {
				errs = append(errs, fmt.Errorf("%s: webhook.url %w", prefix, err))
			}
		default:
			errs = append(errs, fmt.Errorf("%s: unsupported type %q (expected telegram, slack, or webhook)", prefix, ch.Type))
		}
	}

	for _, name := range c.Notifications.DefaultChannels {
		if _, ok := channels[name]; !ok {
			errs = append(errs, fmt.Errorf("notifications.default_channels: unknown channel %q", name))
		}
	}

	return channels, errs
}

func (c *Config) validateMonitors(channels map[string]struct{}) (map[string]struct{}, []error) {
	var errs []error
	ids := make(map[string]struct{}, len(c.Monitors))

	for i, m := range c.Monitors {
		prefix := fmt.Sprintf("monitors[%d] (%s)", i, m.ID)
		if m.ID == "" {
			errs = append(errs, fmt.Errorf("monitors[%d]: id is required", i))
		} else {
			if !slugPattern.MatchString(m.ID) {
				errs = append(errs, fmt.Errorf("%s: id must match [a-z0-9-]+", prefix))
			}
			if _, dup := ids[m.ID]; dup {
				errs = append(errs, fmt.Errorf("%s: duplicate monitor id", prefix))
			}
			ids[m.ID] = struct{}{}
		}

		if strings.TrimSpace(m.Name) == "" {
			errs = append(errs, fmt.Errorf("%s: name is required", prefix))
		}
		if m.Interval < 5*time.Second {
			errs = append(errs, fmt.Errorf("%s: interval must be at least 5s", prefix))
		}
		if m.Timeout <= 0 {
			errs = append(errs, fmt.Errorf("%s: timeout must be positive", prefix))
		} else if m.Timeout >= m.Interval {
			errs = append(errs, fmt.Errorf("%s: timeout must be less than interval", prefix))
		}
		if m.FailureThreshold < 1 {
			errs = append(errs, fmt.Errorf("%s: failure_threshold must be at least 1", prefix))
		}
		if m.RecoveryThreshold < 1 {
			errs = append(errs, fmt.Errorf("%s: recovery_threshold must be at least 1", prefix))
		}
		if m.SLOTarget <= 0 || m.SLOTarget > 100 {
			errs = append(errs, fmt.Errorf("%s: slo_target must be in (0, 100]", prefix))
		}

		for _, ch := range m.Notify {
			if _, ok := channels[ch]; !ok {
				errs = append(errs, fmt.Errorf("%s: notify references unknown channel %q", prefix, ch))
			}
		}

		switch m.Type {
		case monitor.TypeHTTP:
			if err := validateHTTPURL(m.Target); err != nil {
				errs = append(errs, fmt.Errorf("%s: target %w", prefix, err))
			}
			if m.HTTP != nil {
				for _, code := range m.HTTP.ExpectedStatus {
					if code < 100 || code > 599 {
						errs = append(errs, fmt.Errorf("%s: invalid expected_status code %d", prefix, code))
					}
				}
				if m.HTTP.LatencyThreshold < 0 {
					errs = append(errs, fmt.Errorf("%s: latency_threshold must be non-negative", prefix))
				}
				if m.HTTP.CertExpiryWarning < 0 {
					errs = append(errs, fmt.Errorf("%s: cert_expiry_warning must be non-negative", prefix))
				}
			}
		case monitor.TypeTCP:
			if err := validateHostPort(m.Target); err != nil {
				errs = append(errs, fmt.Errorf("%s: target %w", prefix, err))
			}
		case monitor.TypeTLS:
			if err := validateHostPort(m.Target); err != nil {
				errs = append(errs, fmt.Errorf("%s: target %w", prefix, err))
			}
			if m.TLS != nil && m.TLS.ExpiryWarning < 0 {
				errs = append(errs, fmt.Errorf("%s: tls.expiry_warning must be non-negative", prefix))
			}
		case monitor.TypeDNS:
			if strings.TrimSpace(m.Target) == "" || strings.Contains(m.Target, "://") || strings.ContainsAny(m.Target, " \t\n") {
				errs = append(errs, fmt.Errorf("%s: target must be a hostname or domain", prefix))
			}
			if m.DNS != nil {
				switch m.DNS.RecordType {
				case "A", "AAAA", "CNAME", "MX", "TXT":
				default:
					errs = append(errs, fmt.Errorf("%s: unsupported dns.record_type %q", prefix, m.DNS.RecordType))
				}
				if m.DNS.Resolver != "" {
					if err := validateHostPort(m.DNS.Resolver); err != nil {
						errs = append(errs, fmt.Errorf("%s: dns.resolver %w", prefix, err))
					}
				}
			}
		default:
			errs = append(errs, fmt.Errorf("%s: unsupported monitor type %q (expected http, tcp, tls, or dns)", prefix, m.Type))
		}
	}

	return ids, errs
}

func (c *Config) validateMaintenance(monitorIDs map[string]struct{}) []error {
	var errs []error
	for i, w := range c.Maintenance {
		prefix := fmt.Sprintf("maintenance[%d] (%s)", i, w.Name)
		if strings.TrimSpace(w.Name) == "" {
			errs = append(errs, fmt.Errorf("maintenance[%d]: name is required", i))
		}
		if w.Start.IsZero() {
			errs = append(errs, fmt.Errorf("%s: start is required", prefix))
		}
		if w.End.IsZero() {
			errs = append(errs, fmt.Errorf("%s: end is required", prefix))
		}
		if !w.Start.IsZero() && !w.End.IsZero() && !w.End.After(w.Start) {
			errs = append(errs, fmt.Errorf("%s: end must be after start", prefix))
		}
		for _, id := range w.Monitors {
			if _, ok := monitorIDs[id]; !ok {
				errs = append(errs, fmt.Errorf("%s: references unknown monitor %q", prefix, id))
			}
		}
	}
	return errs
}

func (c *Config) ToMonitors() []monitor.Monitor {
	out := make([]monitor.Monitor, 0, len(c.Monitors))
	for _, mc := range c.Monitors {
		m := monitor.Monitor{
			ID:                mc.ID,
			Name:              mc.Name,
			Type:              mc.Type,
			Target:            mc.Target,
			Interval:          mc.Interval,
			Timeout:           mc.Timeout,
			FailureThreshold:  mc.FailureThreshold,
			RecoveryThreshold: mc.RecoveryThreshold,
			Group:             mc.Group,
			Public:            mc.Public,
			Tags:              cloneStringMap(mc.Tags),
			SLOTarget:         mc.SLOTarget,
			Notify:            append([]string(nil), mc.Notify...),
		}
		if mc.HTTP != nil {
			follow := mc.HTTP.FollowRedirects == nil || *mc.HTTP.FollowRedirects
			m.HTTP = &monitor.HTTPOptions{
				Method:             mc.HTTP.Method,
				Headers:            cloneStringMap(mc.HTTP.Headers),
				Body:               mc.HTTP.Body,
				ExpectedStatus:     append([]int(nil), mc.HTTP.ExpectedStatus...),
				BodyContains:       mc.HTTP.BodyContains,
				FollowRedirects:    follow,
				InsecureSkipVerify: mc.HTTP.InsecureSkipVerify,
				LatencyThreshold:   mc.HTTP.LatencyThreshold,
				CertExpiryWarning:  mc.HTTP.CertExpiryWarning,
			}
		}
		if mc.TLS != nil {
			m.TLS = &monitor.TLSOptions{
				ExpiryWarning: mc.TLS.ExpiryWarning,
				ServerName:    mc.TLS.ServerName,
			}
		}
		if mc.DNS != nil {
			m.DNS = &monitor.DNSOptions{
				RecordType: mc.DNS.RecordType,
				Expected:   append([]string(nil), mc.DNS.Expected...),
				Resolver:   mc.DNS.Resolver,
			}
		}
		out = append(out, m)
	}
	return out
}

func validateHTTPURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("must be a valid http(s) URL: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("must be an http(s) URL")
	}
	return nil
}

func validateHostPort(target string) error {
	host, portStr, err := net.SplitHostPort(target)
	if err != nil {
		return fmt.Errorf("must be host:port: %w", err)
	}
	if strings.TrimSpace(host) == "" {
		return errors.New("host must not be empty")
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("port %q must be between 1 and 65535", portStr)
	}
	return nil
}

func isValidSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func boolPtr(b bool) *bool {
	return &b
}

func cloneStringMap(src map[string]string) map[string]string {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]string, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}
