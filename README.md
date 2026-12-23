# ngo-notification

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
- **Provider admin API** — Tenant-scoped `GET/PUT /api/v1/providers*` and test-send; API key is write-only and only masked status/`api_key_last4` is returned
- **Observability** — Structured JSON logging (`slog`), Request ID tracing, OpenTelemetry-ready, Prometheus metrics endpoint
- **Secure by default** — Distroless Docker image, non-root, read-only filesystem, no privileges

## Breaking Changes & Upgrade Notes

- **Webhook signature required in production** — set `SENDGRID_WEBHOOK_PUBLIC_KEY` (PEM or base64 DER). Unsigned SendGrid webhook events are only accepted when `APP_ENV=dev` or `APP_ENV=development`; without a public key, production rejects webhook events with `401`.
- **Database migrations required before deploy** — apply `migrations/001_init.sql`, `migrations/002_reliability.sql`, and `migrations/003_security.sql`. Outbox gains `locked_by`/`locked_until`; new tables: `idempotency_keys`, `rate_limits`, `tenant_api_keys`.
- **API keys are stored hashed** — authentication reads `tenant_api_keys.key_hash` (SHA-256). Existing keys are backfilled by `003_security.sql`; `tenants.api_key` is now a legacy/backfill column and is no longer used for authentication. Revoked or expired keys are rejected.
- **Rate limiting is enabled by default** — `/api/v1/*` and `/v1/notifications` return `429` + `Retry-After` after 120 requests/minute per API key; failed auth is limited to 20 attempts per 5 minutes per IP. Tune with the env vars below or temporarily disable with `RATE_LIMIT_ENABLED=false`.
- **NATS intake is enqueue-only** — NATS messages are acknowledged after the outbox row is persisted; provider delivery and retries are owned by the worker. HTTP `/v1/notifications` and `/api/v1/send` remain synchronous.
- **Webhook acceptance is fail-closed in production** — do not deploy production without `SENDGRID_WEBHOOK_PUBLIC_KEY` if SendGrid webhook delivery is expected.
- **Provider admin API writes require `ENCRYPTION_KEY`** — `/api/v1/providers*` routes are mounted on the existing tenant-auth API group; `PUT /api/v1/providers/sendgrid` returns `503` unless a 32-byte `ENCRYPTION_KEY` (64 hex chars) is configured. Invalid keys make startup fail; unset keys still allow reading legacy plaintext `config` rows.

## Documentation

Full documentation is available in the [`docs/`](docs/) directory:

- [Architecture Overview](docs/flow/architecture.md) — System components and data flow diagrams
- [Request Lifecycle](docs/flow/request-lifecycle.md) — Step-by-step walkthrough of send, status, retry, and webhook flows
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

Set `NATS_URL` (compose sets `nats://nats:4222`) so the JetStream consumer reads `notifications.inbound.>`. Point the master-be worker at the same NATS cluster and set its `NOTIFY_TENANT_ID` to this tenant's ID; NATS carries the tenant ID in the subject and no API key. Restrict publish/subscribe on `notifications.inbound.>` with NATS auth and ACLs. See [ADR 0001](docs/adr/0001-nats-inbound-intake-and-local-smtp-templates.md).

### Local Development

Canonical test runner: `./scripts/test-notification.sh [unit|integration|all]` (default `all`). See [Notification Test Script](#notification-test-script).

```bash
# Unit checks: go vet, temp build, go test ./... -count=1 -p 1
./scripts/test-notification.sh unit

# MySQL + NATS integration tests (requires MYSQL_TEST_DSN and NATS_TEST_URL)
./scripts/test-notification.sh integration

# Unit + integration + coverage gate (>= 80%) + make build
./scripts/test-notification.sh all

# Individual make targets remain available
make test-v
make test-race
make test-nats
make test-cover
go vet ./...
make build

 # Dev environment (MySQL + MailHog + auto-migrate)
 make dev
 ```

### Code comments

Source comments are forbidden in Go files under `cmd/` and `internal/`. `TestNoSourceComments` in
`internal/commentpolicy/comments_test.go` (part of `go test ./...`) allows only tooling directives:
`go:build`, `go:embed`, `nolint`, `line`, `export`, `+build`, `Code generated`. Explain intent in
names, tests and the PR description, not comments.

### Notification Test Script

`./scripts/test-notification.sh` is the canonical automation for this service. It fails closed when prerequisites are missing or the provider-test discovery guard finds no matching tests.

| Mode | Runs | Prerequisites |
|------|------|---------------|
| `unit` | `go vet ./...`; `go build ./cmd/server` into a temp directory (no binary in repo); `go test ./... -count=1 -p 1` | Go toolchain |
| `integration` | Discovery guard; `go test ./... -count=1 -p 1 -v`; `go test ./internal/natsjs -count=1 -p 1 -run Integration -v` | Go, `MYSQL_TEST_DSN`, `NATS_TEST_URL` set and reachable |
| `all` (default) | `unit`, then `integration`, then `make test-cover` (`COVER_MIN=80`, using the exported `MYSQL_TEST_DSN`), then `make build` | Everything from `unit` and `integration` |

- The script does not start Docker. Start MySQL and NATS yourself (for example `docker compose up -d mysql nats`), then export values such as `MYSQL_TEST_DSN='<mysql-user>:<mysql-password>@tcp(127.0.0.1:3306)/ngo_notification?parseTime=true&loc=UTC'` and `NATS_TEST_URL='nats://127.0.0.1:4223'`. Missing env values fail closed; unreachable values fail the test commands.
- Isolation: run each test invocation/worker against dedicated MySQL and NATS instances (or isolated host ports) so integration tests do not share state or collide with dev/backend stacks on the same host. Never document or commit real DSNs or credentials.
- Discovery guard: `go test -list 'TestNotificationProvider' ./internal/api ./internal/repository/mysql` must list at least one `^Test` line; otherwise `integration` and `all` fail. Name new provider integration tests `TestNotificationProvider...`.
- Coverage gate: `make test-cover` uses `COVER_MIN ?= 80` and `MYSQL_TEST_DSN`; `all` also runs `make build` (`bin/ngo-notification`).
- Exit status: `0` only if every step succeeds, `1` if any step failed, `2` for unknown/empty mode or invalid arguments; `--help` prints usage.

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

### Provider Admin API

Tenant-scoped provider configuration endpoints under `/api/v1`, protected by the same `X-API-Key` authentication (tenant API keys stored hashed in `tenant_api_keys`), per-API-key rate limiting, and per-IP auth-failure limiting. `cmd/server/main.go` mounts them with `api.WithProviderAdmin(tenantRepo, provider.NewSendGrid())`; the test-send sender is injectable for tests.

| Method & Path | Purpose |
|---------------|---------|
| `GET /api/v1/providers` | List the authenticated tenant's provider rows, masked |
| `PUT /api/v1/providers/sendgrid` | Create or update the tenant's SendGrid config (encrypted) |
| `POST /api/v1/providers/sendgrid/test` | Send a fixed test email using the stored SendGrid config |

**GET `/api/v1/providers`**

Returns all `tenant_providers` rows for the authenticated tenant (ordered by `provider_name`, then `created_at`). The API key is never returned: each item has `provider`, `api_key_configured`, `api_key_last4` (only present when the decrypted key is longer than 4 characters), `from_email`, and `from_name`. Legacy plaintext rows are masked the same way.

```json
{
  "providers": [
    {
      "provider": "sendgrid",
      "api_key_configured": true,
      "api_key_last4": "9101",
      "from_email": "alerts@example.org",
      "from_name": "NGO"
    }
  ]
}
```

No rows: `{"providers":[]}`. Decrypt/load errors return `500 {"error":"failed to load provider configuration"}`.

**PUT `/api/v1/providers/sendgrid`**

Request body (strict JSON: unknown fields and trailing data are rejected):

| Field | Type | Required | Notes |
|-------|------|----------|-------|
| `api_key` | `string` | First write only | Trimmed; max 512 bytes. Empty/omitted on update preserves the stored key. Never echoed back. |
| `from_email` | `string` | Yes | Single valid email address without display name; max 254 bytes |
| `from_name` | `string` | Yes | Non-empty; max 100 runes |

```json
{
  "api_key": "<sendgrid-api-key>",
  "from_email": "alerts@example.org",
  "from_name": "NGO"
}
```

Success `200` returns the masked summary:

```json
{
  "provider": "sendgrid",
  "api_key_configured": true,
  "api_key_last4": "9101",
  "from_email": "alerts@example.org",
  "from_name": "NGO"
}
```

Behavior and errors:

- Atomic upsert in one MySQL transaction (`SELECT ... FOR UPDATE`, update or insert, commit). Marks `sendgrid` as the tenant default (`is_default = 1`) and clears `is_default` on other providers of the tenant.
- Stores `config = {}` (no secret) and AES-256-GCM ciphertext in `config_encrypted`. Empty/omitted `api_key` preserves the previously decrypted key; if no key exists yet the write is rejected.
- `400 {"error":"..."}`: `invalid request body`, `from_email must be a valid email address`, `from_name is required`, `from_name is too long`, `api_key is too long`, `api_key is required`.
- `503 {"error":"provider configuration encryption unavailable"}` when `ENCRYPTION_KEY` is not configured (a 32-byte key is required for writes).
- `500 {"error":"failed to save provider configuration"}` on storage/decrypt failure. Responses never contain the API key.

**POST `/api/v1/providers/sendgrid/test`**

Request body: `{"to":"employee@example.org"}` (`to` must be a single valid email address without display name).

Sends a fixed plain-text test email using the stored SendGrid configuration (subject `SendGrid test email`, plain body `This is a test email sent from your notification provider configuration.`). The handler does not attach a template ID and does not validate SendGrid template existence; it only checks that the provider is configured.

- `200`: `{"status":"sent","message_id":"<provider-message-id>"}`
- `400`: invalid body or `to` (`invalid request body` / `to must be a valid email address`)
- `422`: `{"error":"provider not configured"}` when the tenant has no SendGrid row or its decrypted API key is empty
- `500`: `{"error":"test email send failed: <detail>"}` on provider failure; the configured API key is replaced with `[redacted]`, the sanitized error string is truncated to 200 runes total, and the sanitized error is logged. Config load/decrypt errors return `failed to load provider configuration`.

**Auth and rate limits**

Missing `X-API-Key` → `401 {"error":"missing X-API-Key header"}`; unknown/revoked/expired key → `401 {"error":"invalid API key"}`; inactive tenant → `403 {"error":"tenant is inactive"}`. Requests count toward the per-API-key rate limit (`429` + `Retry-After`) and repeated auth failures are limited per IP.

**Backend admin proxy (context)**

Admin UIs do not call this service directly and never receive the SendGrid key or the service tenant API key. `ngo-backend` exposes admin endpoints such as `GET/PUT /v1/notification-provider`, `POST /v1/notification-provider/test`, and `POST /v1/notification-templates/:id/test` behind admin authentication and the `notification_config` menu guard (ADMIN; SUPER_ADMIN bypass). The backend proxy calls this service using `NOTIFY_HTTP_URL` and `NOTIFY_API_KEY` (the service tenant API key for that environment, not a SendGrid key) on `/api/v1/providers*` and `/api/v1/send` (used for template test-send with the template ID). Mapping service statuses/errors into the backend envelope `{"error":{"code","message","fields"?}}` (for example `validation_failed`, `provider_not_configured`, `notify_unavailable`, `notify_upstream_error`) is backend-side. E2E must not use a real SendGrid key; unit/integration tests inject a fake sender, and live UI E2E uses placeholder credentials to exercise validation/error paths.

## Providers

| Provider | Config Fields | Use Case |
|----------|---------------|----------|
| `sendgrid` | `api_key`, `from_email`, `from_name`, `template_id` | Production |
| `smtp` | `host`, `port`, `from_email`, `api_key` (password) | Local dev (MailHog) |
| `mock` | — | Unit tests |

### Configuring a Provider

Providers are configured per-tenant in the `tenant_providers` table. Each tenant can have multiple provider rows; one is marked `is_default`.

Configure SendGrid through the [Provider Admin API](#provider-admin-api) (directly with the tenant API key, or through the `ngo-backend` admin proxy). New writes encrypt the configuration and store `{}` in `config`, never a secret:

```bash
# Create or update the tenant's SendGrid configuration
curl -X PUT http://localhost:8088/api/v1/providers/sendgrid \
  -H "X-API-Key: <tenant-api-key>" \
  -H "Content-Type: application/json" \
  -d '{"api_key":"<sendgrid-api-key>","from_email":"alerts@example.org","from_name":"NGO"}'

# List masked provider summaries (the key is never returned)
curl -H "X-API-Key: <tenant-api-key>" http://localhost:8088/api/v1/providers

# Send a test email using the stored SendGrid configuration
curl -X POST http://localhost:8088/api/v1/providers/sendgrid/test \
  -H "X-API-Key: <tenant-api-key>" \
  -H "Content-Type: application/json" \
  -d '{"to":"employee@example.org"}'
```

Local development uses the plaintext SMTP seed from `migrations/001_init.sql` (`mailhog:1025`); legacy plaintext rows remain readable. Do not insert real SendGrid credentials into `config`; plaintext SQL is legacy/seed only:

```sql
-- Legacy/dev SMTP seed (no secret)
INSERT INTO tenant_providers (id, tenant_id, provider_name, config, is_default)
VALUES (
    UUID(),
    '11000000-0000-0000-0000-000000000001',
    'smtp',
    '{"host":"mailhog","port":"1025","from_email":"noreply@example.org","from_name":"NGO","api_key":""}',
    true
);
```

### Provider Selection

When sending an email, the engine selects the provider in this order:

1. **Explicit** — If the request includes `"provider": "sendgrid"`, use that provider config
2. **Default** — If a provider is marked `is_default = true`, use it
3. **First** — Use the first provider config found for the tenant

### Encryption and `ENCRYPTION_KEY`

- `ENCRYPTION_KEY` must be a hex-encoded 32-byte key (64 hex characters), for example `openssl rand -hex 32`. A malformed value (bad hex or wrong length) makes the service exit at startup.
- When unset/empty, startup logs a warning, legacy plaintext `tenant_providers.config` rows remain readable on the send path, and provider admin writes return `503` (`provider configuration encryption unavailable`).
- Provider admin writes encrypt the JSON `ProviderConfig` (`api_key`, `from_email`, `from_name`) with AES-256-GCM using a random nonce, store only the ciphertext in `config_encrypted`, and set `config` to `{}`. Responses, list output, and sanitized errors never include the raw API key.
- The send path and retry worker read provider config from MySQL for each attempt, so provider updates apply to subsequent sends and retries.

### Key Rotation Runbook

Only one `ENCRYPTION_KEY` is supported at a time, and existing `config_encrypted` rows can only be decrypted with the key that wrote them. Changing the environment key makes old ciphertext unreadable, and `PUT /api/v1/providers/sendgrid` cannot overwrite an unreadable row because it decrypts existing config first. Rotate in a controlled window and have the SendGrid API key available from a safe source (SendGrid dashboard/admin).

1. Generate the new key with `openssl rand -hex 32` (64 hex chars / 32 bytes) and store it in the secret manager. Never commit it, paste it into tickets/logs, or place it in repo files/docs.
2. Back up the current `ENCRYPTION_KEY` securely and keep it until rotation is verified. If it is lost, ciphertext written with it is unrecoverable.
3. Stop or restart all notification instances (HTTP API and worker) together with the same new `ENCRYPTION_KEY`. Mixed old/new key instances fail to decrypt provider configs, causing intermittent send/test-send failures.
4. Reset each affected tenant's SendGrid row so it can be rewritten under the new key: back up the database, then delete the row or run `UPDATE tenant_providers SET config = JSON_OBJECT(), config_encrypted = NULL WHERE tenant_id = '<tenant-id>' AND provider_name = 'sendgrid'`. Legacy plaintext rows (`config_encrypted IS NULL`) do not need a reset.
5. Re-enter the provider config via the admin UI/backend proxy or `PUT /api/v1/providers/sendgrid` with `api_key` (required after a reset) plus `from_email` and `from_name`. The row is encrypted with the new key and marked default.
6. Verify `GET /api/v1/providers` reports `api_key_configured: true` and the expected `api_key_last4`, run `POST /api/v1/providers/sendgrid/test` to a staff email (or the admin UI test-send), and confirm `{"status":"sent","message_id":"..."}` plus a normal send/worker delivery.
7. Rollback: while the old ciphertext row still exists, restoring the old `ENCRYPTION_KEY` on all instances makes it readable again. Once rows are reset/rewritten with the new key, the old key cannot decrypt them; rollback requires resetting and re-entering config under the old key (or restoring the database backup). If a key is lost, reset the row and re-enter the API key from SendGrid.

Rotating only the SendGrid API key (same `ENCRYPTION_KEY`) is a normal `PUT /api/v1/providers/sendgrid` with the new `api_key`; an omitted/empty `api_key` preserves the stored key while updating `from_email`/`from_name`.

## Configuration

| Env | Default | Description |
|-----|---------|-------------|
| `PORT` | `8080` | HTTP port |
| `DATABASE_URL` | `notification:notification@tcp(localhost:3306)/ngo_notification?...` | MySQL DSN (`parseTime=true&loc=UTC`) |
| `LOG_LEVEL` | `info` | Log level (debug/info/warn/error) |
| `ENCRYPTION_KEY` | — | Hex-encoded 32-byte AES key (64 hex chars) untuk encrypt/decrypt provider config; wajib untuk provider admin writes (`503` bila kosong), nilai invalid membuat startup gagal; kosong hanya membaca row legacy plaintext (row hanya-encrypted tidak dapat didekripsi) |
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
docker build -t ngo-notification .

# Run with compose (mysql + mailhog + app)
docker compose up -d

# Run standalone
docker run -p 8080:8080 \
  -e DATABASE_URL='notification:notification@tcp(host:3306)/ngo_notification?parseTime=true&loc=UTC' \
  -e ENCRYPTION_KEY=$(openssl rand -hex 32) \
  ngo-notification
```

**Security**: Container jalan sebagai non-root, `read_only: true`, `cap_drop: ALL`, `no-new-privileges`.

## CI/CD

GitHub Actions and Bitbucket Pipelines workflows are configured:

- **Vet** — `go vet ./...`
- **Test** — `go test ./... -count=1`
- **Build** — `go build ./cmd/server/`

Both pipelines run on every push and pull request to the `main` branch.

On a successful push to `main`, GitHub Actions also pushes
`${DOCR_REGISTRY}/ngo-notification` tagged with the commit SHA and `latest`,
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
