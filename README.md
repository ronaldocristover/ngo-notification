# Notification Service

Multi-tenant email notification service with pluggable providers (SendGrid, SMTP, Mock) built in Go.

## Features

- **Multi-tenant** — Setiap aplikasi punya API key dan konfigurasi provider sendiri
- **Pluggable providers** — SendGrid (production), SMTP (dev/testing), Mock (unit test)
- **Multi-recipient** — `to`, `cc`, `bcc` support
- **Template support** — SendGrid dynamic templates via `template_id`
- **Outbox + Retry** — Exponential backoff (30s → 5m → 1h), max 3 retries
- **Status tracking** — Webhook dari SendGrid untuk update `delivered`/`bounce`/`open`
- **Encrypted storage** — Provider API keys dienkripsi AES-256-GCM di database
- **Observability** — Structured JSON logging (`slog`), Request ID tracing, OpenTelemetry-ready, Prometheus metrics endpoint
- **Secure by default** — Distroless Docker image, non-root, read-only filesystem, no privileges

## Architecture

```
App → POST /api/v1/send [X-API-Key]
  → Auth Middleware (lookup tenant)
  → Engine (pilih provider, insert outbox)
  → Provider (SendGrid / SMTP / Mock)
  → Response { status, message_id }

Background Worker (tiap 15s):
  → Fetch outbox retrying
  → Retry dengan backoff
  → Update status

SendGrid Webhook:
  → POST /webhooks/sendgrid
  → Update email_logs (delivered/bounce/drop)
```

## Prerequisites

- **Go 1.26+**
- **Docker + Docker Compose** (for local Postgres + MailHog)
- **PostgreSQL 16** (if running without Docker)

## Quick Start

```bash
# 1. Start all services
docker compose up -d

# 2. Test send email
curl -H "X-API-Key: test-api-key-123" \
  -H "Content-Type: application/json" \
  -d '{"to":["user@test.com"],"subject":"Hello","html_body":"<h1>Hi</h1>"}' \
  http://localhost:8080/api/v1/send

# 3. Cek MailHog (SMTP testing)
open http://localhost:8025
```

### Local Development

```bash
# Run tests
go test ./... -count=1

# Run with verbose output
make test-v

# Lint with go vet
go vet ./...

# Build binary
make build

# Dev environment (Postgres + MailHog + auto-migrate)
make dev
```

## API

### Send Email

```http
POST /api/v1/send
X-API-Key: <tenant-api-key>
Content-Type: application/json

{
  "to": ["user@example.com"],
  "cc": ["cc@example.com"],
  "bcc": ["bcc@example.com"],
  "subject": "Welcome!",
  "html_body": "<h1>Welcome</h1>",
  "plain_body": "Welcome",
  "template_id": "d-abc123",
  "template_data": {"name": "Budi"},
  "provider": "sendgrid"
}
```

Response:
```json
{
  "status": "accepted",
  "message_id": "sg_xxxx",
  "provider": "sendgrid"
}
```

### Check Status

```http
GET /api/v1/emails/:message_id
X-API-Key: <tenant-api-key>
```

Response:
```json
{
  "status": "delivered",
  "message_id": "sg_xxxx"
}
```

### Health

```http
GET /health
```

## Providers

| Provider | Config | Use Case |
|----------|--------|----------|
| `sendgrid` | `api_key`, `from_email`, `from_name`, `template_id` | Production |
| `smtp` | `host`, `port`, `from_email`, `api_key` (password) | Local dev (MailHog) |
| `mock` | — | Unit test |

Switch provider via database:
```sql
UPDATE tenant_providers
SET provider_name = 'sendgrid',
    config = '{"api_key":"SG.xxx","from_email":"noreply@domain.com","from_name":"MyApp"}'
WHERE tenant_id = '<tenant_id>';
```

## Configuration

| Env | Default | Description |
|-----|---------|-------------|
| `PORT` | `8080` | HTTP port |
| `DATABASE_URL` | `postgres://...` | Postgres connection string |
| `LOG_LEVEL` | `info` | Log level (debug/info/warn/error) |
| `ENCRYPTION_KEY` | — | Hex-encoded 32-byte AES key untuk encrypt provider config |

Generate encryption key:
```bash
openssl rand -hex 32
```

## Docker

```bash
# Build
docker build -t notification-svc .

# Run with compose (postgres + mailhog + app)
docker compose up -d

# Run standalone
docker run -p 8080:8080 \
  -e DATABASE_URL=postgres://... \
  -e ENCRYPTION_KEY=$(openssl rand -hex 32) \
  notification-svc
```

**Security**: Container jalan sebagai non-root, `read_only: true`, `cap_drop: ALL`, `no-new-privileges`.

## CI/CD

GitHub Actions and Bitbucket Pipelines workflows are configured:

- **Vet** — `go vet ./...`
- **Test** — `go test ./... -count=1`
- **Build** — `go build ./cmd/server/`

Both pipelines run on every push and pull request to the `main` branch.

## Tech Stack

- **Go 1.26** — `fiber/v2`, `pgx/v5`, `sendgrid-go`
- **Postgres 16** — JSONB config, BYTEA encrypted storage
- **Distroless** — Minimal runtime image (~10MB)
- **slog** — Standard library structured logging
- **OpenTelemetry** — Tracing (optional, eksport OTLP)

## Project Structure

```
cmd/server/main.go
internal/
├── api/         — Fiber handlers, middleware, router
├── config/      — Env config
├── crypto/      — AES-256-GCM encrypt/decrypt
├── domain/      — Models (Email, Tenant, Outbox, EmailLog)
├── engine/      — Core orchestration
├── provider/    — Provider interface + implementations
├── repository/  — Interfaces + Postgres implementation
└── worker/      — Background retry worker
migrations/      — SQL schema
pkg/errs/        — Common errors
```

## Webhook

SendGrid Event Webhook → `POST /webhooks/sendgrid`

Setup di SendGrid Dashboard: **Settings → Mail Settings → Event Webhook**
- HTTP Post URL: `https://your-host.com/webhooks/sendgrid`
- Select events: delivered, bounce, dropped, open, click, spam_report
- Enable signed webhook (ECDSA) for security
