# Architecture

## Overview

The ngo-notification service is a multi-tenant email dispatch system built in Go. It accepts email requests via HTTP, routes them through pluggable providers (SendGrid, SMTP, Mock), persists an outbox for reliability, and tracks delivery status via webhooks. It also exposes a tenant-scoped provider admin API used by the `ngo-backend` admin proxy to configure SendGrid credentials, encrypted at rest, and to run test-sends.

## Components

```
┌─────────────────────────────────────────────────────────┐
│                      HTTP Server                         │
│  ┌──────────┐  ┌──────────┐  ┌──────────┐  ┌─────────┐ │
│  │  Health  │  │   Auth   │  │  Logger  │  │ Request │ │
│  │          │  │Middleware│  │Middleware│  │    ID   │ │
│  └──────────┘  └──────────┘  └──────────┘  └─────────┘ │
│       │              │              │              │      │
│       ▼              ▼              ▼              ▼      │
│  ┌──────────────────────────────────────────────────┐    │
│  │              Fiber Router (api.Group)             │    │
│  │  /health  /api/v1/send  /api/v1/emails/:id       │    │
│  │  /api/v1/providers*  /v1/notifications            │    │
│  │  /webhooks/sendgrid                               │    │
│  └──────────────────────┬───────────────────────────┘    │
└─────────────────────────┼───────────────────────────────┘
                          │
                          ▼
              ┌─────────────────────┐
              │    Engine (core)    │
              │  Orchestration +    │
              │  Provider selection │
              └──┬──────┬──────┬───┘
                 │      │      │
        ┌────────┘      │      └────────┐
        ▼               ▼               ▼
  ┌──────────┐   ┌──────────┐   ┌──────────────┐
  │ SendGrid │   │   SMTP   │   │ Mock (test)  │
  └──────────┘   └──────────┘   └──────────────┘
        │               │
        ▼               ▼
  ┌─────────────────────────────────────────────────────┐
  │                    MySQL                              │
  │  ┌──────────┐  ┌──────────┐  ┌──────────┐  ┌─────┐ │
  │  │ Tenants  │  │  Outbox  │  │EmailLogs │  │ ... │ │
  │  └──────────┘  └──────────┘  └──────────┘  └─────┘ │
  └─────────────────────────────────────────────────────┘
                          ▲
                          │
              ┌───────────┴───────────┐
              │   Background Worker   │
              │  (poll every 15s)     │
              │  Retry failed outbox  │
              └───────────────────────┘
```

## Layers

### API Layer (`internal/api/`)
Fiber-based HTTP handlers, middleware (auth, request ID, logging), and router definitions. Includes the provider admin handlers:
- `GET /api/v1/providers` — list tenant provider rows as masked summaries.
- `PUT /api/v1/providers/sendgrid` — create/update SendGrid config (encrypted at rest).
- `POST /api/v1/providers/sendgrid/test` — send a fixed test email using the stored provider config.

### Engine Layer (`internal/engine/`)
Core business logic: selects the right provider, persists to outbox, handles success/failure.

### Provider Layer (`internal/provider/`)
Pluggable interface with three implementations:
- **SendGrid** — Production email delivery via SendGrid v3 API
- **SMTP** — Local development via `net/smtp` (MailHog)
- **Mock** — In-memory mock for unit tests

### Repository Layer (`internal/repository/`)
Abstract interfaces with MySQL implementation via `database/sql` and `go-sql-driver/mysql`. Provider admin methods on `ProviderConfigRepository`:
- `ListProviderConfigs` — decrypt (if applicable) and mask tenant rows; never returns secrets.
- `GetProviderConfig` — decrypt one provider row for send/test paths.
- `UpsertProviderConfig` — atomic transaction: lock existing row, decrypt it, apply key/from fields (empty request key preserves the stored one), encrypt, clear other providers' defaults, write row, commit.

### Worker Layer (`internal/worker/`)
Background goroutine that polls for outbox records in `retrying` status and re-attempts delivery with exponential backoff.

### Crypto Layer (`internal/crypto/`)
AES-256-GCM authenticated encryption for provider API keys at rest. `ENCRYPTION_KEY` is a hex-encoded 32-byte key (64 hex chars); an invalid value stops startup. An unset key logs a warning, leaves legacy plaintext rows readable, and makes provider admin writes fail with `503`. See the key rotation runbook in the [README](../../README.md).

## Data Flow (Send)

```
Client → POST /api/v1/send [X-API-Key]
  → AuthMiddleware looks up tenant by API key (tenant_api_keys hash lookup)
  → Handler validates request body
  → Engine.Send():
      1. Fetch provider configs for tenant (decrypt config_encrypted with
         ENCRYPTION_KEY; legacy plaintext config fallback)
      2. Select provider (explicit / default / first)
      3. Insert outbox record (status: pending)
      4. Call provider.Send() with 30s timeout
      5a. Success → update outbox → sent, insert email_logs
      5b. Failure → update outbox → retrying, schedule retry
  → Response { status, message_id, provider }
```

Provider config is read from MySQL on every send and retry attempt, so provider admin updates apply to subsequent deliveries and retries.

## Data Flow (Retry)

```
Background Worker (every 15s):
  → Fetch outbox WHERE status = retrying AND next_retry_at <= now
  → For each outbox:
      → Engine.RetryOutbox():
          1. Re-fetch provider configs (decrypt current config)
          2. Call provider.Send() with 30s timeout
          3a. Success → update outbox → sent, insert email_logs
          3b. Failure → increment retry_count:
              - retry_count ≥ max_retries (3) → status = failed
              - otherwise → next_retry_at = now + backoff
```

## Data Flow (Provider Admin API)

Tenant-scoped, authenticated by the tenant `X-API-Key` on the `/api/v1` group (authenticated, rate-limited, auth-failure-limited). `cmd/server/main.go` enables the routes with `api.WithProviderAdmin(tenantRepo, provider.NewSendGrid())`; tests inject a fake sender.

```
GET /api/v1/providers [X-API-Key]
  → /api/v1 middleware: authFailure limit → rate limit → tenant auth
  → providerAdminHandler.ListProviders:
      1. tenantID from auth context
      2. tenantRepo.ListProviderConfigs(tenantID)
         → SELECT tenant rows ORDER BY provider_name, created_at
         → decrypt config_encrypted with ENCRYPTION_KEY (or legacy config)
      3. mask each row: provider, api_key_configured,
         api_key_last4 (only if key length > 4), from_email, from_name
  → 200 { providers: [...] }   (never includes api_key)

PUT /api/v1/providers/sendgrid [X-API-Key]
  → strict JSON body: api_key?, from_email, from_name
  → validate: from_email single addr, from_name non-empty <=100 runes,
              api_key <=512 bytes
  → tenantRepo.UpsertProviderConfig(tenantID, "sendgrid", input):
      TX:
        1. SELECT existing row FOR UPDATE
        2. decrypt existing config (if any) with current key
        3. if api_key provided (non-empty) replace; else preserve
        4. resulting api_key must be non-empty (else api_key required)
        5. apply from_email/from_name
        6. encrypt JSON config (AES-256-GCM, random nonce)
        7. clear is_default on other providers for tenant
        8. update existing row or insert new row:
             config = JSON_OBJECT(), config_encrypted = ciphertext,
             is_default = 1
        9. COMMIT
  → 200 masked ProviderConfigSummary
  → errors: 400 validation/key required, 503 ENCRYPTION_KEY unavailable,
            500 generic storage/decrypt error (no secret in response)
```

`config` never stores a secret for API-written rows; secrets live only in `config_encrypted`.

## Data Flow (Provider Test-Send)

```
POST /api/v1/providers/sendgrid/test [X-API-Key]
  → body: {"to": "<email>"} (single valid address, no display name)
  → tenantRepo.GetProviderConfig(tenantID, "sendgrid")
      → 422 { error: "provider not configured" } if missing or key empty
      → decrypt stored config
  → sender.Send(fixed plain-text email, stored config)
      (subject "SendGrid test email"; handler sets no template ID and
       does not validate SendGrid template existence)
  → 200 { status: "sent", message_id: "..." }
  → provider error: 500 { error: "test email send failed: <detail>" }
      (configured API key replaced with [redacted], detail <= 200 runes)
```

The handler accepts an injectable `provider.Provider` sender; production uses `provider.NewSendGrid()`. Unit/integration tests use a fake sender, so no real SendGrid key is needed. The endpoint only checks that the provider is configured; it does not validate SendGrid template existence or IDs.

## Backend Admin Proxy vs Service API

```
Admin browser
  → ngo-backend admin API (admin auth + menu guard notification_config)
  → proxy client with NOTIFY_HTTP_URL + NOTIFY_API_KEY (tenant API key)
      GET/PUT  /api/v1/providers*
      POST     /api/v1/providers/sendgrid/test
      POST     /api/v1/send   (used for template test-send)
  → ngo-notification returns masked summaries / status
  → ngo-backend maps statuses/errors to its envelope
       {"error":{"code","message","fields"?}}
```

- The browser never receives `NOTIFY_API_KEY` or the SendGrid API key; it sees `configured`, `api_key_last4?`, `from_email`, and `from_name` from the backend admin API.
- Backend admin endpoint paths (for example `/v1/notification-provider`, `/v1/notification-provider/test`, `/v1/notification-templates/:id/test`) and error-code mapping are backend-side concerns; this service only exposes the `/api/v1/providers*` and `/api/v1/send` endpoints above.
- `POST /api/v1/send` is synchronous; template test-send goes through that send path, while provider test-send goes through `POST /api/v1/providers/sendgrid/test`.

## Backoff Schedule

| Retry Attempt | Wait Duration |
|---------------|---------------|
| 1             | 30 seconds    |
| 2             | 5 minutes     |
| 3+            | 1 hour        |

## Security

- AES-256-GCM encryption for provider API keys at rest (`config_encrypted`); provider admin writes require a 32-byte `ENCRYPTION_KEY` and store `{}` in `config`
- Provider API key is write-only: responses and lists expose only `api_key_configured` and `api_key_last4` (only when key length > 4); test-send errors redact the key (`[redacted]`) and truncate to 200 runes
- Atomic provider upsert (`SELECT ... FOR UPDATE`) marks SendGrid as default and clears other provider defaults; strict JSON rejects unknown fields and trailing data
- API key-based authentication per tenant (hashed `tenant_api_keys` lookup); inactive tenants get `403`
- Rate limiting on `/api/v1/*` and auth-failure limiting per IP (`429` + `Retry-After`)
- Provider config changes are tenant-scoped: auth context supplies the tenant ID, and list/get/upsert queries filter by it
- Distroless Docker image, non-root user, read-only filesystem
- `cap_drop: ALL`, `no-new-privileges` in production
