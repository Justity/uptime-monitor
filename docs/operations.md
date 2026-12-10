# Operations Guide

This guide covers deploying, sizing, backing up, upgrading, securing, and troubleshooting **Uptime Guard** (`uptime-monitor`) in production environments.

---

## 1. Deployment Options

### Single Static Binary (SQLite)
Ideal for edge nodes, small teams, or standalone VM deployments:
```bash
make build
./bin/uptime-monitor validate -config configs/config.yaml
./bin/uptime-monitor migrate  -config configs/config.yaml
./bin/uptime-monitor serve    -config configs/config.yaml
```
Use `UPTIME_CONFIG=/etc/uptime-monitor/config.yaml` with systemd or supervisord.

### Docker Compose (Full Observability Stack)
Launches PostgreSQL 17, Uptime Guard, Prometheus, and Grafana with pre-configured datasources, dashboards, and alert rules:
```bash
docker compose up -d --build
```
See [docker-compose.yml](../docker-compose.yml) and [deploy/compose/config.yaml](../deploy/compose/config.yaml).

### Kubernetes (Kustomize)
```bash
# 1. Create a real Secret from the template
cp deploy/kubernetes/secret.example.yaml deploy/kubernetes/secret.yaml
# Edit secret.yaml with real DATABASE_URL, ADMIN_API_KEY, and channel tokens,
# or provision uptime-monitor-secrets via External Secrets Operator.

# 2. Apply manifests
kubectl apply -k deploy/kubernetes
kubectl -n uptime-guard apply -f deploy/kubernetes/secret.yaml
```

---

## 2. Sizing & Capacity Planning

* **Worker Pool (`scheduler.workers`):** Size workers relative to `(number of monitors / shortest interval) * average timeout`. As a rule of thumb, `10–25` workers comfortably serve `50–250` monitors at `15s–30s` intervals. Increase workers if slow endpoints temporarily hold probe goroutines up to `timeout`.
* **Memory:** Typical runtime footprint is `~25–80 MiB` RSS depending on active monitor count and HTTP connection pool concurrency. Kubernetes defaults (`64Mi` request / `256Mi` limit) leave ample headroom.
* **Database Growth (`check_results`):** Each check row takes ~150–250 bytes (including indexes). For `100` monitors checked every `30s` (`288,000` rows/day):
  * `30d` retention (`720h`): ~`8.6M` rows (~`1.5–2.2 GB`).
  * `90d` retention (`2160h`): ~`26M` rows (~`4.5–6.5 GB`).
  * Ensure `storage.retention` aligns with database disk allocation; an automated cleanup pass runs at startup and hourly thereafter.

---

## 3. Backup & Restore

### SQLite (WAL Mode)
Never copy an open WAL-mode `.db` file with `cp` while `uptime-monitor` is writing unless you use SQLite's online backup API:
```bash
sqlite3 data/uptime.db ".backup '/backups/uptime-$(date -u +%Y%m%d).db'"
```
Restore by stopping `uptime-monitor`, replacing `data/uptime.db` (and removing stale `-wal`/`-shm` files), and starting again.

### PostgreSQL
Perform logical backups with `pg_dump` or physical PITR snapshots via WAL archiving:
```bash
pg_dump "$DATABASE_URL" --format=custom --file="uptime-$(date -u +%Y%m%d).dump"
```
Restore into a clean database with `pg_restore --dbname="$DATABASE_URL" uptime-*.dump`.

---

## 4. Upgrades & Migrations

1. **Validate Config Compatibility:**
   ```bash
   uptime-monitor validate -config /etc/uptime-monitor/config.yaml
   ```
2. **Apply Schema Migrations:**
   Both `uptime-monitor migrate` and `uptime-monitor serve` execute pending embedded SQL scripts inside transactions tracked by `schema_migrations`. On PostgreSQL, migrations acquire session-scoped `pg_advisory_lock(0x757074696d65)` so concurrent invocations safely serialize.
3. **Graceful Restart:**
   Send `SIGTERM` or `SIGINT`. Within `server.shutdown_timeout` (default `15s`), Uptime Guard stops accepting new HTTP requests, cancels probe loops, lets in-flight checks finish writing, drains queued notifications, and closes database handles cleanly.
4. **Live Reloads:**
   After editing monitors, maintenance windows, or status page titles, trigger hot reload without restarting:
   ```bash
   kill -HUP $(pgrep uptime-monitor)
   # or via Admin API:
   curl -fsS -X POST -H "Authorization: Bearer $ADMIN_KEY" http://localhost:8080/api/v1/admin/reload
   ```

---

## 5. Security Hardening Checklist

* **Enable RBAC Auth:** Set `auth.enabled: true` in production (`configs/config.production.example.yaml`). Generate keys with `uptime-monitor keygen` and store only `key_sha256` hashes in YAML.
* **Least-Privilege Roles:** Grant `viewer` keys to dashboards, `operator` keys to on-call responders, and restrict `admin` keys to CI/GitOps automation.
* **Protect Secrets in Env:** Inject `DATABASE_URL`, `TELEGRAM_BOT_TOKEN`, `SLACK_WEBHOOK_URL`, and `ALERT_WEBHOOK_SECRET` via environment variables / Kubernetes Secrets rather than committing raw values.
* **Verify Webhook Signatures:** Always configure `webhook.secret` and verify `X-Uptime-Signature: sha256=<hmac>` on alert receivers.
* **Terminate TLS Upstream:** Place `uptime-monitor` behind an HTTPS ingress or reverse proxy (Nginx, Envoy, Traefik, AWS ALB) before exposing `/api/v1/*` or `/status` to untrusted networks.
* **Audit Logs:** Forward JSON `slog` output to your SIEM and filter on `audit=true` to review all `pause`, `resume`, `acknowledge`, and `reload` operations.

---

## 6. Prometheus Alert Runbooks

Alerts defined in [deploy/prometheus/alerts.yml](../deploy/prometheus/alerts.yml):

### `MonitorDown` (`uptime_monitor_up == 0` for `1m`)
* **Impact:** Endpoint failed consecutive checks and likely opened an incident.
* **Triage:**
  1. Query `/api/v1/monitors/{id}` and `/api/v1/monitors/{id}/results?limit=10` to read `status_code` and `message`.
  2. Check `/api/v1/incidents?state=open&monitor_id={id}`; acknowledge with `POST /api/v1/incidents/{id}/acknowledge` while investigating.
  3. Verify downstream service health, DNS resolution, or TLS expiration; pause monitor via `POST /api/v1/monitors/{id}/pause` during unplanned maintenance if needed.

### `TLSCertExpiringSoon` (`< 14 days` remaining)
* **Impact:** Leaf certificate will expire soon, risking total client outage when expired.
* **Triage:**
  1. Check `cert_expires_at` in `/api/v1/monitors/{id}/results`.
  2. Verify ACME / cert-manager renewal jobs or renew the certificate manually before expiration.

### `HighCheckLatency` (p95 probe latency `> 2s` over `5m`)
* **Impact:** Endpoint latency is elevated and approaching timeouts or SLO budgets.
* **Triage:**
  1. Inspect Grafana **Probe Latency p95 per Monitor** panel alongside backend application CPU/DB metrics.
  2. Confirm latency spike originates from the target rather than probe host DNS/egress saturation.

### `UptimeMonitorAbsent` (`absent(up{job="uptime-monitor"} == 1)` for `2m`)
* **Impact:** Prometheus cannot scrape Uptime Guard `/metrics`; monitoring visibility is blind.
* **Triage:**
  1. Check pod/container health (`kubectl -n uptime-guard get pods` or `docker compose ps`) and `/healthz` / `/readyz`.
  2. Inspect logs for database connectivity failures (`storage.dsn`) or OOM kills.

---

## 7. Current Limitations

* **Single Replica Only (`replicas: 1`):** Distributed leader election is not implemented yet, so running multiple instances against the same config will duplicate checks and alerts.
* **Restart Required for Core Settings:** Hot reload (`SIGHUP` / `/api/v1/admin/reload`) updates monitors, maintenance windows, and status page metadata only. Changes to `server`, `storage`, `auth`, `metrics`, or `notifications.channels` require a process restart.
* **Single Location:** Probes run from the host where `uptime-monitor` is deployed.
