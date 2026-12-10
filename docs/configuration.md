# Configuration Reference

Uptime Guard reads a single YAML configuration file (default `configs/config.yaml`, overridden by `-config` or `UPTIME_CONFIG`).

* **Strict Schema:** Unknown keys are rejected at load time (`KnownFields(true)`).
* **Environment Expansion:** `${VAR}` and `$VAR` placeholders are expanded via `os.ExpandEnv` before YAML decoding, keeping secrets out of Git.
* **CI Validation:** Run `uptime-monitor validate -config <path>` to collect and report all schema and cross-reference errors in one pass.

---

## `server`

Configures the HTTP API, status page, and `/metrics` listener.

| Key | Type | Default | Constraints / Notes |
| :--- | :--- | :--- | :--- |
| `server.listen` | `string` | `":8080"` | Valid `host:port` or `:port` |
| `server.read_timeout` | `duration` | `"10s"` | Must be `> 0` |
| `server.write_timeout` | `duration` | `"15s"` | Must be `> 0` |
| `server.shutdown_timeout` | `duration` | `"15s"` | Graceful drain deadline on `SIGINT`/`SIGTERM`; must be `> 0` |

## `log`

Configures structured `slog` output to stdout.

| Key | Type | Default | Constraints / Notes |
| :--- | :--- | :--- | :--- |
| `log.level` | `string` | `"info"` | One of `debug`, `info`, `warn`, `error` |
| `log.format` | `string` | `"json"` | One of `json`, `text` |

## `storage`

Selects embedded SQLite or production PostgreSQL persistence.

| Key | Type | Default | Constraints / Notes |
| :--- | :--- | :--- | :--- |
| `storage.driver` | `string` | `"sqlite"` | One of `sqlite`, `postgres` |
| `storage.dsn` | `string` | `"file:data/uptime.db"` *(when `sqlite`)* | Required non-empty connection string (supports `${DATABASE_URL}`) |
| `storage.retention` | `duration` | `"720h"` (30d) | Must be `> 0`; hourly retention job deletes older `check_results` |

> **SQLite pragmas:** When `driver: sqlite` and no `_pragma` query parameter is present, Uptime Guard automatically applies WAL mode, `busy_timeout(5000)`, `foreign_keys(1)`, and `MaxOpenConns(1)`.

## `scheduler`

Configures probe concurrency and monitor defaults.

| Key | Type | Default | Constraints / Notes |
| :--- | :--- | :--- | :--- |
| `scheduler.workers` | `int` | `10` | Minimum `1` concurrent probe worker |
| `scheduler.default_interval` | `duration` | `"30s"` | Minimum `5s`; applied to monitors omitting `interval` |
| `scheduler.default_timeout` | `duration` | `"10s"` | Must be `> 0` and `< default_interval` |

## `auth`

Configures static Bearer API keys and role-based access control.

| Key | Type | Default | Constraints / Notes |
| :--- | :--- | :--- | :--- |
| `auth.enabled` | `bool` | `false` | When `false`, logs a startup warning and treats callers as `anonymous` |
| `auth.api_keys` | `list` | `[]` | At least 1 entry required when `auth.enabled: true` |
| `auth.api_keys[].name` | `string` | — | Required, unique; recorded in `audit=true` logs |
| `auth.api_keys[].role` | `string` | — | Ordered hierarchy: `viewer`, `operator`, `admin` |
| `auth.api_keys[].key` | `string` | — | Plaintext secret (e.g., `${API_KEY}`); mutually exclusive with `key_sha256` |
| `auth.api_keys[].key_sha256` | `string` | — | 64-char hex SHA-256 digest (generate with `uptime-monitor keygen`) |

## `status_page` & `metrics`

| Key | Type | Default | Notes |
| :--- | :--- | :--- | :--- |
| `status_page.enabled` | `bool` | `true` | Serves zero-JS HTML status page at `GET /status` |
| `status_page.title` | `string` | `"Uptime Guard Status"` | Hot-reloadable via `SIGHUP` / `/api/v1/admin/reload` |
| `status_page.description` | `string` | `"Service availability and incident history."` | Hot-reloadable subtitle |
| `metrics.enabled` | `bool` | `true` | Exposes Prometheus exposition endpoint at `GET /metrics` |

## `notifications`

Defines outbound notification channels and fallback routing.

| Key | Type | Default | Notes |
| :--- | :--- | :--- | :--- |
| `notifications.default_channels` | `[]string` | `[]` | Channel names used when a monitor omits `notify`; every entry must exist in `channels` |
| `notifications.channels[].name` | `string` | — | Required, unique identifier referenced by monitors |
| `notifications.channels[].type` | `string` | — | `telegram`, `slack`, or `webhook` |
| `telegram.bot_token` | `string` | — | Required for `type: telegram` (`${TELEGRAM_BOT_TOKEN}`) |
| `telegram.chat_id` | `string` | — | Required for `type: telegram` |
| `telegram.api_url` | `string` | `"https://api.telegram.org"` | Must be an `http(s)` URL |
| `slack.webhook_url` | `string` | — | Required `http(s)` URL for `type: slack` |
| `webhook.url` | `string` | — | Required `http(s)` URL for `type: webhook` |
| `webhook.secret` | `string` | `""` | Optional HMAC-SHA256 signing key (`X-Uptime-Signature: sha256=<hex>`) |
| `webhook.headers` | `map[string]string` | `{}` | Optional extra HTTP headers sent on every delivery |

## `maintenance`

Suppresses alert deliveries during scheduled `[start, end)` intervals (hot-reloadable).

| Key | Type | Default | Constraints / Notes |
| :--- | :--- | :--- | :--- |
| `maintenance[].name` | `string` | — | Required label |
| `maintenance[].start` | `RFC3339` | — | Required window start timestamp |
| `maintenance[].end` | `RFC3339` | — | Required; must be strictly after `start` |
| `maintenance[].monitors` | `[]string` | `[]` | Empty list suppresses **all** monitors; otherwise each ID must exist in `monitors` |

## `monitors`

Defines synthetic probes (hot-reloadable via `SIGHUP` and `POST /api/v1/admin/reload`).

| Key | Type | Default | Constraints / Notes |
| :--- | :--- | :--- | :--- |
| `monitors[].id` | `string` | — | Required, unique slug matching `^[a-z0-9-]+$` |
| `monitors[].name` | `string` | — | Required human-readable display name |
| `monitors[].type` | `string` | — | `http`, `tcp`, `tls`, or `dns` |
| `monitors[].target` | `string` | — | `http(s)://...` for `http`; `host:port` for `tcp`/`tls`; hostname for `dns` |
| `monitors[].interval` | `duration` | `scheduler.default_interval` | Minimum `5s` |
| `monitors[].timeout` | `duration` | `scheduler.default_timeout` | Must be `> 0` and `< interval` |
| `monitors[].failure_threshold` | `int` | `2` | Consecutive failures required to open an incident (`>= 1`) |
| `monitors[].recovery_threshold` | `int` | `1` | Consecutive healthy/degraded results required to resolve (`>= 1`) |
| `monitors[].group` | `string` | `""` | Grouping header on `/status` (defaults to `"Services"` when rendered) |
| `monitors[].public` | `bool` | `false` | Controls visibility on `/status` and `/api/v1/status` |
| `monitors[].tags` | `map[string]string` | `{}` | Arbitrary key-value labels (e.g., `team`, `tier`) |
| `monitors[].slo_target` | `float64` | `99.9` | Percentage in `(0, 100]` used for error-budget reporting |
| `monitors[].notify` | `[]string` | `[]` | Overrides `default_channels`; all entries must exist in `notifications.channels` |

### `monitors[].http` (`type: http`)

| Key | Type | Default | Notes |
| :--- | :--- | :--- | :--- |
| `method` | `string` | `"GET"` | Uppercased HTTP verb |
| `headers` | `map[string]string` | `{}` | Custom request headers |
| `body` | `string` | `""` | Optional request payload |
| `expected_status` | `[]int` | `[]` | Valid codes in `100..599`; empty accepts `200..399` |
| `body_contains` | `string` | `""` | Substring asserted against up to `1 MiB` of response body |
| `follow_redirects` | `bool` | `true` | Follows up to 10 redirects when `true` |
| `insecure_skip_verify` | `bool` | `false` | Disables TLS certificate verification for self-signed endpoints |
| `latency_threshold` | `duration` | `0s` (off) | Exceeding this marks status `degraded` |
| `cert_expiry_warning` | `duration` | `"336h"` (14d) | HTTPS leaf certs expiring sooner mark status `degraded` |

### `monitors[].tls` (`type: tls`)

| Key | Type | Default | Notes |
| :--- | :--- | :--- | :--- |
| `expiry_warning` | `duration` | `"336h"` (14d) | Marks status `degraded` when leaf certificate expires within window |
| `server_name` | `string` | host from `target` | Overrides SNI server name during handshake |

### `monitors[].dns` (`type: dns`)

| Key | Type | Default | Notes |
| :--- | :--- | :--- | :--- |
| `record_type` | `string` | `"A"` | One of `A`, `AAAA`, `CNAME`, `MX`, `TXT` |
| `expected` | `[]string` | `[]` | Passes if any returned record matches (case-insensitive, trailing `.` trimmed) |
| `resolver` | `string` | `""` | Optional `host:port` DNS resolver overriding system DNS |

---

## Live Reload vs. Restart Scope

Sending `SIGHUP` or calling `POST /api/v1/admin/reload` atomically updates:
* `monitors` (adds/removes/restarts probe loops and preserves paused flags)
* `maintenance` windows
* `status_page.title` and `status_page.description`

Changes to `server`, `log`, `storage`, `scheduler.workers`, `auth`, `metrics`, or `notifications.channels` require a full process restart.
