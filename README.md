# Notification Service

Multi-tenant email notification service with pluggable providers (SendGrid, SMTP, Mock) built in Go.

## Features

- **Multi-tenant** — Setiap aplikasi punya API key dan konfigurasi provider sendiri
- **Pluggable providers** — SendGrid (production), SMTP (dev/testing), Mock (unit test)
- **Multi-recipient** — `to`, `cc`, `bcc` support
- **Template support** — SendGrid dynamic templates via `template_id`
- **Outbox + Retry** — Exponential backoff (30s → 5m → 1h), max 3 retries
- **Status tracking** — Webhook dari SendGrid untuk update `delivered`/`bounce`/`open`
- **Idempotency** — `Idempotency-Key` mencegah duplikasi request/outbox
- **Rate limiting** — Limiter MySQL per API key/IP dengan `429` + `Retry-After`; proteksi brute force auth
- **Webhook signature** — Verifikasi ECDSA SendGrid; wajib di production
- **Tenant-scoped status** — Status email hanya dapat dibaca tenant pemilik message
- **Encrypted storage** — Provider API keys dienkripsi AES-256-GCM di database
- **Observability** — Structured JSON logging (`slog`), Request ID tracing, OpenTelemetry-ready, Prometheus metrics endpoint
- **Secure by default** — Distroless Docker image, non-root, read-only filesystem, no privileges

## Breaking Changes & Upgrade Notes

- **Webhook signature required in production** — set `SENDGRID_WEBHOOK_PUBLIC_KEY` (PEM or base64 DER). Unsigned SendGrid webhook events are only accepted when `APP_ENV=dev` or `APP_ENV=development`; without a public key, production rejects webhook events with `401`.
- **Database migrations required before deploy** — apply `migrations/001_init.sql`, `migrations/002_reliability.sql`, and `migrations/003_security.sql`. Outbox gains `locked_by`/`locked_until`; new tables: `idempotency_keys`, `rate_limits`, `tenant_api_keys`.
- **API keys are stored hashed** — authentication reads `tenant_api_keys.key_hash` (SHA-256). Existing keys are backfilled by `003_security.sql`; `tenants.api_key` is now a legacy/backfill column and is no longer used for authentication. Revoked or expired keys are rejected.
- **Rate limiting is enabled by default** — `/api/v1/*` and `/v1/notifications` return `429` + `Retry-After` after 120 requests/minute per API key; failed auth is limited to 20 attempts per 5 minutes per IP. Tune with the env vars below or temporarily disable with `RATE_LIMIT_ENABLED=false`.
- **NATS intake is enqueue-only** — NATS messages are acknowledged after the outbox row is persisted; provider delivery and retries are owned by the worker. HTTP `/v1/notifications` and `/api/v1/send` remain synchronous.
- **Webhook acceptance is fail-closed in production** — do not deploy production without `SENDGRID_WEBHOOK_PUBLIC_KEY` if SendGrid webhook delivery is expected.

## Documentation

Full documentation is available in the [`docs/`](docs/) directory:

- [Architecture Overview](docs/flow/architecture.md) — System components and data flow diagrams
- [Request Lifecycle](docs/flow/request-lifecycle.md) — Step-by-step walkthrough of every endpoint
- [Database Schema](docs/flow/database-schema.md) — Tables, indexes, relationships

## API Testing with Bruno

Import the [`docs/bruno/`](docs/bruno/) folder into [Bruno](https://www.usebruno.com/) to explore every endpoint with pre-configured requests and environment variables.

```bash
# Open the collection in Bruno:
# File → Open Collection → select docs/bruno/
# Then select "Local" environment from the dropdown
```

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
- **Docker + Docker Compose** (for local MySQL + MailHog + NATS)
- **MySQL 8.0+** (if running without Docker)

## Quick Start

```bash
# 1. Start MySQL, MailHog, NATS, and this service
docker compose up -d

# 2. Master-be style intake (same body the worker publishes on NATS)
# Host ports: app :8088, MailHog UI :8025, NATS :4223 (compose maps away from master-be defaults)
curl -X POST http://localhost:8088/v1/notifications \
  -H "X-API-Key: dev-notify-key" \
  -H "Idempotency-Key: demo-1" \
  -H "Content-Type: application/json" \
  -d '{"idempotency_key":"demo-1","channel":"email","email":{"to":["user@test.com"],"template_id":"local-welcome-en","variables":{"first_name":"Ada","portal_url":"http://localhost:3000"}}}'

# 3. Or legacy send API
curl -H "X-API-Key: dev-notify-key" \
  -H "Content-Type: application/json" \
  -d '{"to":["user@test.com"],"subject":"Hello","html_body":"<h1>Hi</h1>"}' \
  http://localhost:8088/api/v1/send

# 4. Open MailHog UI
open http://localhost:8025
```

Set `NATS_URL` (compose sets `nats://nats:4222`) so the JetStream consumer reads `notifications.inbound.>`. Point master-be worker at the same NATS cluster and `NOTIFY_API_KEY=dev-notify-key`. See [ADR 0001](docs/adr/0001-nats-inbound-intake-and-local-smtp-templates.md).

### Local Development

```bash
# Run tests
go test ./... -count=1

# Run with verbose output
make test-v

# Run integration tests (requires MySQL from docker compose)
make test-integration

# Run tests with race detector
make test-race

# Run NATS JetStream integration test
make test-nats

# Check coverage gate (>= 80%, requires MySQL)
make test-cover

# Lint with go vet
go vet ./...

# Build binary
make build

# Dev environment (MySQL + MailHog + auto-migrate)
make dev
```

## API

### Idempotency

Kirim header `Idempotency-Key` (atau field `idempotency_key` pada `/v1/notifications`). Request dengan key dan body sama akan mengembalikan response yang sama tanpa membuat outbox/pengiriman baru. Key sama dengan body berbeda mengembalikan `409 Conflict`.

### Rate limit

`/api/v1/*` dan `/v1/notifications` dibatasi per API key (default 120 request/menit). Kegagalan autentikasi dibatasi per IP (default 20 kali per 5 menit). Response `429` menyertakan `Retry-After`.

### Health Check

```http
GET /health
```

Response `200 OK` when the database is reachable and a configured NATS
connection is up. `nats` is reported as `disabled` when `NATS_URL` is not set.

```json
{
  "status": "ok",
  "checks": {
    "database": "up",
    "nats": "up"
  }
}
```

Response `503 Service Unavailable` when the database is down or NATS is
configured but disconnected:

```json
{
  "status": "unavailable",
  "checks": {
    "database": "up",
    "nats": "down"
  }
}
```

The container healthcheck runs `/server -healthcheck`, which probes
`http://127.0.0.1:${PORT}/health`.

### Send Email

```http
POST /api/v1/send
X-API-Key: <tenant-api-key>
Content-Type: application/json
```

**Request Body:**

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `to` | `[]string` | Yes | Recipient email addresses |
| `cc` | `[]string` | No | CC recipients |
| `bcc` | `[]string` | No | BCC recipients |
| `subject` | `string` | Yes | Email subject line |
| `html_body` | `string` | No | HTML email body |
| `plain_body` | `string` | No | Plain text email body |
| `from_name` | `string` | No | Sender name (defaults to tenant name) |
| `template_id` | `string` | No | SendGrid dynamic template ID |
| `template_data` | `object` | No | Template variables |
| `provider` | `string` | No | Force a provider (`sendgrid`, `smtp`, `mock`) |

```json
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

**Responses:**

| Status | Code | Description |
|--------|------|-------------|
| Accepted | `200` | Email queued and sent |
| Bad Request | `400` | Invalid body or missing required fields |
| Unauthorized | `401` | Missing or invalid API key |
| Forbidden | `403` | Tenant is inactive |
| Internal Error | `500` | Provider failure or internal error |

Success `200`:
```json
{
  "status": "accepted",
  "message_id": "sg_xxxx",
  "provider": "sendgrid"
}
```

Error `400`:
```json
{ "error": "to and subject are required" }
```

Error `401`:
```json
{ "error": "missing X-API-Key header" }
```
```json
{ "error": "invalid API key" }
```

Error `403`:
```json
{ "error": "tenant is inactive" }
```

### Check Status

```http
GET /api/v1/emails/:message_id
X-API-Key: <tenant-api-key>
```

**Path Parameters:**

| Parameter | Description |
|-----------|-------------|
| `message_id` | The message ID returned from the send response |

Success `200`:
```json
{
  "status": "delivered",
  "message_id": "sg_xxxx"
}
```

Possible status values: `accepted`, `delivered`, `bounce`, `drop`, `deferred`, `open`, `click`, `spam_report`

Not Found `404`:
```json
{ "error": "email not found" }
```

## Providers

| Provider | Config Fields | Use Case |
|----------|---------------|----------|
| `sendgrid` | `api_key`, `from_email`, `from_name`, `template_id` | Production |
| `smtp` | `host`, `port`, `from_email`, `api_key` (password) | Local dev (MailHog) |
| `mock` | — | Unit tests |

### Configuring a Provider

Providers are configured per-tenant in the `tenant_providers` table. Each tenant can have multiple providers; one can be marked as `is_default`.

```sql
-- Add SendGrid provider
INSERT INTO tenant_providers (id, tenant_id, provider_name, config, is_default)
VALUES (
    UUID(),
    '11000000-0000-0000-0000-000000000001',
    'sendgrid',
    '{"api_key":"SG.xxxxx","from_email":"noreply@domain.com","from_name":"MyApp"}',
    true
);

-- Add SMTP provider for testing
INSERT INTO tenant_providers (id, tenant_id, provider_name, config, is_default)
VALUES (
    UUID(),
    '11000000-0000-0000-0000-000000000001',
    'smtp',
    '{"host":"mailhog","port":"1025","from_email":"noreply@domain.com","api_key":""}',
    false
);
```

### Provider Selection

When sending an email, the engine selects the provider in this order:

1. **Explicit** — If the request includes `"provider": "sendgrid"`, use that provider config
2. **Default** — If a provider is marked `is_default = true`, use it
3. **First** — Use the first provider config found for the tenant

### Encryption

In production, provider API keys should be stored encrypted in the `config_encrypted` column (BLOB, AES-256-GCM). Set the `ENCRYPTION_KEY` environment variable to enable automatic decryption at read time. Without it, the app falls back to the plaintext `config` JSON column.

```bash
# Generate a 32-byte encryption key
openssl rand -hex 32
```

## Configuration

| Env | Default | Description |
|-----|---------|-------------|
| `PORT` | `8080` | HTTP port |
| `DATABASE_URL` | `notification:notification@tcp(localhost:3306)/notification_svc?...` | MySQL DSN (`parseTime=true&loc=UTC`) |
| `LOG_LEVEL` | `info` | Log level (debug/info/warn/error) |
| `ENCRYPTION_KEY` | — | Hex-encoded 32-byte AES key untuk encrypt provider config |
| `NATS_URL` | — | NATS/JetStream URL; enables inbound consumer and NATS health check |
| `APP_ENV` | `production` | `dev`/`development` mengizinkan webhook unsigned + warning; production fail-closed |
| `IDEMPOTENCY_TTL` | `168h` | TTL record idempotency |
| `RATE_LIMIT_ENABLED` | `true` | Aktifkan rate limiting MySQL |
| `RATE_LIMIT_PER_MINUTE` | `120` | Batas request per API key per menit |
| `AUTH_FAILURE_LIMIT` | `20` | Batas kegagalan auth per IP |
| `AUTH_FAILURE_WINDOW` | `5m` | Window hitungan kegagalan auth |
| `HTTP_READ_TIMEOUT` | `10s` | Fiber read timeout |
| `HTTP_WRITE_TIMEOUT` | `30s` | Fiber write timeout |
| `HTTP_BODY_LIMIT` | `1048576` | Batas ukuran body request (byte) |
| `WORKER_CONCURRENCY` | `4` | Jumlah outbox yang diproses paralel |
| `WORKER_LEASE` | `5m` | Lease klaim outbox; setelah expired worker lain boleh mengambil alih |
| `SENDGRID_WEBHOOK_PUBLIC_KEY` | — | Public key ECDSA SendGrid (PEM atau base64 DER); wajib di production |
| `SENDGRID_WEBHOOK_MAX_AGE` | `5m` | Batas umur timestamp webhook |



## Docker

```bash
# Build
docker build -t notification-svc .

# Run with compose (mysql + mailhog + app)
docker compose up -d

# Run standalone
docker run -p 8080:8080 \
  -e DATABASE_URL='notification:notification@tcp(host:3306)/notification_svc?parseTime=true&loc=UTC' \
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

On a successful push to `main`, GitHub Actions also pushes
`${DOCR_REGISTRY}/ngo-notification-dev` tagged with the commit SHA and `latest`,
then calls the Dokploy development webhook. Required variable: `DOCR_REGISTRY`.
Required secrets: `DIGITALOCEAN_ACCESS_TOKEN`, `DOKPLOY_WEBHOOK_NOTIFICATION`.

## Tech Stack

- **Go 1.26** — `fiber/v2`, `database/sql` + `go-sql-driver/mysql`, `sendgrid-go`
- **MySQL 8** — JSON config, BLOB encrypted storage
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
├── ratelimit/   — MySQL-backed fixed-window rate limiter
├── repository/  — Interfaces + MySQL implementation
└── worker/      — Background retry worker
migrations/      — SQL schema
pkg/errs/        — Common errors
```

## Webhook

SendGrid forwards delivery events to `POST /webhooks/sendgrid`.

Webhook memverifikasi header `X-Twilio-Email-Event-Webhook-Signature` dan `X-Twilio-Email-Event-Webhook-Timestamp` (ECDSA P-256 SHA-256 atas `timestamp + raw body`). Set `SENDGRID_WEBHOOK_PUBLIC_KEY` di production. Jika `APP_ENV=dev`, webhook unsigned diizinkan dengan warning untuk pengembangan lokal. Timestamp di luar `SENDGRID_WEBHOOK_MAX_AGE` (default 5 menit) ditolak.

### Event Mapping

| SendGrid Event | Status Stored | Description |
|----------------|---------------|-------------|
| `delivered` | `delivered` | Email successfully delivered |
| `bounce` | `bounce` | Email bounced |
| `dropped` | `drop` | SendGrid dropped the email |
| `deferred` | `deferred` | Temporary delivery failure |
| `open` | `open` | Recipient opened the email |
| `click` | `click` | Recipient clicked a link |
| `spam_report` | `spam_report` | Recipient marked as spam |

### Setup Instructions

1. Go to **Settings → Mail Settings → Event Webhook** in your SendGrid dashboard
2. Set **HTTP Post URL** to `https://your-host.com/webhooks/sendgrid`
3. Select events: delivered, bounce, dropped, deferred, open, click, spam_report
4. Enable **Signed Event Webhook** (ECDSA) for authenticity verification
5. Copy the public key into `SENDGRID_WEBHOOK_PUBLIC_KEY` (PEM or base64 DER) on the service
6. Click **Save**

### Payload Example

```json
[
  {
    "email": "user@example.com",
    "event": "delivered",
    "sg_event_id": "sg-event-001",
    "timestamp": 1710000000,
    "smtp-id": "<14c5d75ce93.dfd.64b469@localhost>",
    "category": "notification"
  }
]
```

> The webhook maps `sg_event_id` to the `message_id` column in `email_logs` and updates the status.
