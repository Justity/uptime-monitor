# Uptime Monitor

[![CI](https://github.com/Justity/uptime-monitor/actions/workflows/ci.yml/badge.svg)](https://github.com/Justity/uptime-monitor/actions/workflows/ci.yml)
[![Go Version](https://img.shields.io/badge/Go-1.26%2B-00ADD8?logo=go)](go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

Self-hosted uptime monitoring service written in Go. Runs HTTP(S), TCP, TLS, and DNS checks, tracks incidents, sends alerts, exposes Prometheus metrics, and serves a lightweight public status page from a single binary.

## Features

* **Probes:** HTTP(S) (status codes, body substring, latency threshold, TLS expiry), TCP connect, standalone TLS certificate checks, and DNS (`A`, `AAAA`, `CNAME`, `MX`, `TXT`).
* **YAML Config:** Strict YAML parsing with `${ENV_VAR}` expansion, `uptime-monitor validate`, and live reload via `SIGHUP` or `POST /api/v1/admin/reload`.
* **Storage:** Embedded SQLite (WAL mode) for simple setups or PostgreSQL (`pgx/v5`) with SQL migrations and automatic history retention cleanup.
* **Incidents & Alerts:** Failure/recovery thresholds to avoid flapping, maintenance windows, and async retries for Telegram, Slack, and HMAC-signed webhooks.
* **API & Status Page:** Versioned REST API (`/api/v1/*`) with optional API key roles (`viewer`, `operator`, `admin`), OpenAPI 3.1 spec, and an HTML status page at `/status` with no client-side JS.
* **Observability & Deploy:** Prometheus `/metrics`, alert rules, Grafana dashboard, Dockerfile, Docker Compose stack, and Kubernetes manifests.

## Quick Start

### Local (SQLite)

Requires Go 1.26+:

```bash
go run ./cmd/uptime-monitor validate -config configs/config.yaml
go run ./cmd/uptime-monitor serve -config configs/config.yaml
```

Then open:

* Status page: `http://localhost:8080/status`
* Monitors API: `http://localhost:8080/api/v1/monitors`
* Prometheus metrics: `http://localhost:8080/metrics`
* OpenAPI spec: `http://localhost:8080/api/v1/openapi.yaml`

### Docker Compose

Starts PostgreSQL 17, `uptime-monitor`, Prometheus, and Grafana:

```bash
docker compose up -d --build
```

* Status page & API: `http://localhost:8080/status`
* Prometheus: `http://localhost:9090`
* Grafana: `http://localhost:3000` (`admin` / `admin`)

## Configuration

Everything is configured in a single YAML file (see [configs/config.production.example.yaml](configs/config.production.example.yaml)):

```yaml
storage:
  driver: postgres
  dsn: ${DATABASE_URL}
  retention: 2160h

auth:
  enabled: true
  api_keys:
    - name: sre-oncall-operator
      role: operator
      key_sha256: 486ea46224d1bb4fb680f34f7c9ad96a8f24ec88be73ea8e5a6c65260e9cb8a7

monitors:
  - id: checkout-api
    name: Checkout API
    type: http
    target: https://api.acme.example.com/healthz
    interval: 15s
    timeout: 5s
    failure_threshold: 2
    public: true
    slo_target: 99.95
    notify: [oncall-telegram, pager-webhook]
    http:
      expected_status: [200]
      latency_threshold: 750ms
      cert_expiry_warning: 336h
```

To generate an API key and its SHA-256 hash:

```bash
go run ./cmd/uptime-monitor keygen
```

## API & Endpoints

```bash
# 30-day uptime and SLO error budget
curl -s -H "Authorization: Bearer $VIEWER_KEY" \
  "http://localhost:8080/api/v1/monitors/checkout-api/uptime?window=30d" | jq .

# Acknowledge an open incident
curl -s -X POST -H "Authorization: Bearer $OPERATOR_KEY" \
  -H "Content-Type: application/json" \
  -d '{"by":"oncall-sre"}' \
  http://localhost:8080/api/v1/incidents/inc_0123456789abcdef/acknowledge | jq .

# Reload monitors and maintenance windows
curl -s -X POST -H "Authorization: Bearer $ADMIN_KEY" \
  http://localhost:8080/api/v1/admin/reload | jq .
```

See [docs/api.md](docs/api.md) and [api/openapi.yaml](api/openapi.yaml) for the full API reference.

## Docs

* [Architecture](docs/architecture.md)
* [Configuration Reference](docs/configuration.md)
* [REST API Guide](docs/api.md)
* [Operations Guide](docs/operations.md)
* [OpenAPI 3.1 Spec](api/openapi.yaml)

## License

[MIT](LICENSE)
