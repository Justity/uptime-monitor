# REST API v1 Guide

Uptime Guard exposes a JSON REST API (`/api/v1/*`), health probes (`/healthz`, `/readyz`), an HTML status page (`/status`), Prometheus metrics (`/metrics`), and an embedded OpenAPI 3.1 specification (`/api/v1/openapi.yaml`).

## Authentication & RBAC

When `auth.enabled: true`, protected routes require a Bearer API key:

```text
Authorization: Bearer <your-api-key>
```

Keys are generated with `uptime-monitor keygen` and configured via SHA-256 digests (`key_sha256`). Roles form a strict hierarchy:

| Role | Access Scope |
| :--- | :--- |
| **Public** | `GET /healthz`, `GET /readyz`, `GET /status`, `GET /metrics`, `GET /api/v1/status`, `GET /api/v1/openapi.yaml` |
| **`viewer`** | Read monitors, check results, uptime/SLO reports, and incidents |
| **`operator`** | All `viewer` routes plus `pause`, `resume`, and `acknowledge` |
| **`admin`** | All `operator` routes plus `POST /api/v1/admin/reload` |

All mutating requests (`pause`, `resume`, `acknowledge`, `reload`) emit structured `slog` entries tagged with `audit=true`, the authenticated actor name, role, action, target, and `X-Request-ID`.

## Error Envelope

All non-2xx JSON errors follow a uniform structure:

```json
{
  "error": {
    "code": "not_found",
    "message": "monitor not found"
  }
}
```

## Examples (`curl`)

### Health & Public Status

```bash
curl -s http://localhost:8080/healthz
curl -s http://localhost:8080/readyz
curl -s http://localhost:8080/api/v1/status | jq .
```

### List Monitors & Inspect Uptime / SLO Budget

```bash
export API_KEY="<viewer-or-higher-key>"

curl -s -H "Authorization: Bearer $API_KEY" \
  http://localhost:8080/api/v1/monitors | jq .

curl -s -H "Authorization: Bearer $API_KEY" \
  "http://localhost:8080/api/v1/monitors/self/results?limit=20" | jq .

curl -s -H "Authorization: Bearer $API_KEY" \
  "http://localhost:8080/api/v1/monitors/self/uptime?window=30d" | jq .
```

### Pause / Resume & Acknowledge Incident (`operator+`)

```bash
export OP_KEY="<operator-or-admin-key>"

curl -s -X POST -H "Authorization: Bearer $OP_KEY" \
  http://localhost:8080/api/v1/monitors/self/pause | jq .

curl -s -X POST -H "Authorization: Bearer $OP_KEY" \
  http://localhost:8080/api/v1/monitors/self/resume | jq .

curl -s -X POST -H "Authorization: Bearer $OP_KEY" \
  -H "Content-Type: application/json" \
  -d '{"by":"oncall-sre"}' \
  http://localhost:8080/api/v1/incidents/inc_0123456789abcdef/acknowledge | jq .
```

### Hot-Reload Configuration (`admin`)

```bash
export ADMIN_KEY="<admin-key>"

curl -s -X POST -H "Authorization: Bearer $ADMIN_KEY" \
  http://localhost:8080/api/v1/admin/reload | jq .
```
