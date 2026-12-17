# Architecture

## Overview

The ngo-notification service is a multi-tenant email dispatch system built in Go. It accepts email requests via HTTP, routes them through pluggable providers (SendGrid, SMTP, Mock), persists an outbox for reliability, and tracks delivery status via webhooks.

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
│  │              /webhooks/sendgrid                    │    │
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
Fiber-based HTTP handlers, middleware (auth, request ID, logging), and router definitions.

### Engine Layer (`internal/engine/`)
Core business logic: selects the right provider, persists to outbox, handles success/failure.

### Provider Layer (`internal/provider/`)
Pluggable interface with three implementations:
- **SendGrid** — Production email delivery via SendGrid v3 API
- **SMTP** — Local development via `net/smtp` (MailHog)
- **Mock** — In-memory mock for unit tests

### Repository Layer (`internal/repository/`)
Abstract interfaces with MySQL implementation via `database/sql` and `go-sql-driver/mysql`.

### Worker Layer (`internal/worker/`)
Background goroutine that polls for outbox records in `retrying` status and re-attempts delivery with exponential backoff.

### Crypto Layer (`internal/crypto/`)
AES-256-GCM authenticated encryption for provider API keys at rest.

## Data Flow (Send)

```
Client → POST /api/v1/send [X-API-Key]
  → AuthMiddleware looks up tenant by API key
  → Handler validates request body
  → Engine.Send():
      1. Fetch provider configs for tenant
      2. Select provider (explicit / default / first)
      3. Insert outbox record (status: pending)
      4. Call provider.Send() with 30s timeout
      5a. Success → update outbox → sent, insert email_logs
      5b. Failure → update outbox → retrying, schedule retry
  → Response { status, message_id, provider }
```

## Data Flow (Retry)

```
Background Worker (every 15s):
  → Fetch outbox WHERE status = retrying AND next_retry_at <= now
  → For each outbox:
      → Engine.RetryOutbox():
          1. Re-fetch provider configs
          2. Call provider.Send() with 30s timeout
          3a. Success → update outbox → sent, insert email_logs
          3b. Failure → increment retry_count:
              - retry_count ≥ max_retries (3) → status = failed
              - otherwise → next_retry_at = now + backoff
```

## Backoff Schedule

| Retry Attempt | Wait Duration |
|---------------|---------------|
| 1             | 30 seconds    |
| 2             | 5 minutes     |
| 3+            | 1 hour        |

## Security

- AES-256-GCM encryption for provider API keys at rest
- API key-based authentication per tenant
- Distroless Docker image, non-root user, read-only filesystem
- `cap_drop: ALL`, `no-new-privileges` in production
