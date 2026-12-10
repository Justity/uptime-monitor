# System Architecture

Uptime Guard is structured as a modular Go monolith (`cmd/uptime-monitor` + `internal/*`) compiled into a single static binary. Each subsystem communicates through small Go interfaces so components remain independently testable and loosely coupled.

---

## 1. Component Architecture

```mermaid
flowchart TD
    CLI["CLI Entrypoint (serve / validate / migrate / keygen)"] --> Config["YAML Config Loader + Validator"]
    Config --> App["App Orchestrator"]

    App --> Sched["Per-Monitor Scheduler (Jitter + Worker Pool)"]
    App --> Store["SQL Store (SQLite WAL / PostgreSQL)"]
    App --> Disp["Async Notification Dispatcher"]
    App --> Engine["Incident Engine"]
    App --> Metrics["Prometheus Registry (/metrics)"]
    App --> API["HTTP Server + RBAC Middleware"]

    Sched --> Registry["Checker Registry"]
    Registry --> Probes["HTTP / TCP / TLS / DNS Checkers"]
    Probes --> Engine

    Engine --> Store
    Engine --> Disp
    Engine --> Metrics

    Disp --> Maint["Maintenance Window Filter"]
    Maint --> Channels["Telegram / Slack / HMAC Webhook"]

    API --> Store
    API --> Engine
    API --> Report["Uptime & SLO Error Budget"]
    API --> Status["Zero-JS HTML Status Page (/status)"]
    API --> Spec["Embedded OpenAPI 3.1 Spec"]
```

### Package Boundaries

| Package | Responsibility |
| :--- | :--- |
| `internal/monitor` | Dependency-free core domain types (`Monitor`, `Result`, `Incident`, `Event`, `Type`, `Status`) |
| `internal/config` | YAML parsing with `KnownFields(true)`, `${ENV}` expansion, semantic defaults, and `errors.Join` validation |
| `internal/checker` | `Checker` interface, timeout-enforcing `Registry`, and pooled `HTTP`, `TCP`, `TLS`, `DNS` probes |
| `internal/scheduler` | Per-monitor jittered ticker goroutines feeding a bounded worker pool; live `Sync` and `Pause`/`Resume` |
| `internal/storage` | `Store` interface, retention pruning loop, and `sqlstore` implementing portable SQLite + PostgreSQL queries |
| `internal/engine` | Pure `Evaluate` transition logic plus stateful `Engine` managing outage persistence and restoration |
| `internal/notify` | Non-blocking buffered `Dispatcher`, retry backoff, maintenance window filtering, and Telegram/Slack/Webhook clients |
| `internal/report` | Availability percentage (`Uptime`) and SLO `ComputeErrorBudget` arithmetic |
| `internal/metrics` | Isolated Prometheus registry for checks, histograms, availability gauges, TLS expiry, and notifications |
| `internal/api` | Go 1.22+ `http.ServeMux` REST v1 handlers, request IDs, access logs, panic recovery, and SHA-256 RBAC |
| `internal/statuspage` | Embedded `html/template` zero-JS status page rendering 30-day history bars and active incidents |
| `internal/app` | Lifecycle wiring, `SIGHUP` + admin API hot reload, and graceful shutdown drain |

---

## 2. Check Execution & Alert Sequence

```mermaid
sequenceDiagram
    participant S as Scheduler Loop
    participant W as Worker Pool
    participant C as Checker Registry
    participant E as Incident Engine
    participant DB as SQL Store
    participant D as Alert Dispatcher
    participant N as External Channel

    S->>W: Enqueue active monitor job
    W->>C: Check(ctx_with_timeout, monitor)
    C-->>W: Result (status, latency, cert_expires_at)
    W->>E: HandleResult(ctx, monitor, result)
    E->>DB: SaveResult(result)
    E->>E: Evaluate(prevState, result, monitor)
    alt Incident opened or resolved
        E->>DB: CreateIncident / ResolveIncident
    end
    E->>D: Publish(Event) non-blocking
    Note over D: Suppressed if Maintenance active
    D->>N: Notify with exponential backoff retries
```

---

## 3. Incident State Machine

The state machine in `internal/engine/state.go` separates single-probe glitches from genuine outages using configurable `failure_threshold` (default `2`) and `recovery_threshold` (default `1`) counters:

```mermaid
stateDiagram-v2
    [*] --> Unknown
    Unknown --> Up : Healthy probe
    Unknown --> Degraded : Latency SLA or TLS warning
    Unknown --> Down : Failures reach failure_threshold

    Up --> Degraded : Latency SLA or TLS warning
    Degraded --> Up : Healthy probe

    Up --> Down : Consecutive failures >= failure_threshold (IncidentOpened)
    Degraded --> Down : Consecutive failures >= failure_threshold (IncidentOpened)

    Down --> Up : Consecutive successes >= recovery_threshold (IncidentResolved)
    Down --> Degraded : Consecutive degraded >= recovery_threshold (IncidentResolved)
```

---

## 4. Production Deployment Topology

```mermaid
flowchart LR
    Internet["External & Internal Endpoints"]
    Users["Users / CI"] -->|"HTTPS / TLS"| Ingress["Ingress / Reverse Proxy"]
    Ingress --> App["uptime-monitor (replicas: 1, nonroot)"]
    App -->|"Probes (HTTP/TCP/TLS/DNS)"| Internet
    App -->|"pgx/v5"| PG["PostgreSQL 17"]
    App -->|"Alert webhooks"| Alerts["Telegram / Slack / Webhook"]
    Prom["Prometheus"] -->|"GET /metrics"| App
    Graf["Grafana"] -->|"PromQL"| Prom
```
