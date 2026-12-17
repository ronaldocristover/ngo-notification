# Notification Service — Rencana Implementasi

## 1. Arsitektur

```
┌──────────────┐    ┌──────────────┐    ┌──────────────┐
│   App A      │    │   App B      │    │   App C      │
│  (API Key)   │    │  (API Key)   │    │  (API Key)   │
└──────┬───────┘    └──────┬───────┘    └──────┬───────┘
       │                   │                   │
       └───────────────────┼───────────────────┘
                           │
                    ┌──────▼───────┐
│   Fiber      │
│   :8080      │
                    └──────┬───────┘
                           │
              ┌────────────▼────────────┐
              │     Middleware Chain     │
              │  1. RequestID           │
              │  2. StructuredLogging   │  (slog + context)
              │  3. OpenTelemetry Tracer│  (start span)
              │  4. API Key Auth        │
              │  5. Tenant Lookup       │
              │  6. Rate Limit          │
              │  7. Recovery           │
              └────────────┬────────────┘
                           │
              ┌────────────▼────────────┐
              │      HTTP Handlers      │
              │  POST /api/v1/send      │
              │  GET  /api/v1/emails/   │
              │  POST /webhooks/sendgrid│
              └────────────┬────────────┘
                           │
              ┌────────────▼────────────┐
              │  Engine (Core Logic)    │
              │  - Pilih provider       │
              │  - Insert outbox        │
              │  - Panggil provider     │
              │  - Update status        │
              └────────────┬────────────┘
                           │
              ┌────────────▼────────────┐
              │   Provider Layer        │
              │  ┌──────────────────┐   │
              │  │  SendGrid        │   │
              │  ├──────────────────┤   │
              │  │  SMTP/MailHog    │   │
              │  ├──────────────────┤   │
              │  │  Mock (testing)  │   │
              │  └──────────────────┘   │
              └────────────┬────────────┘
                           │
              ┌────────────▼────────────┐
              │    Worker (goroutine)   │
              │  - Proses outbox        │
              │  - Retry logic          │
              │  - Exponential backoff  │
              └────────────┬────────────┘
                           │
              ┌────────────▼────────────┐
              │    Database (MySQL)     │
              │  - tenants              │
              │  - tenant_providers     │
              │  - outbox               │
              │  - email_logs           │
              └─────────────────────────┘
```

## 2. Stack Final

| Concern | Library | Alasan |
|---------|---------|--------|
| HTTP Router | `gofiber/fiber/v2` | Express.js-style, cepat, built-in middleware |
| .env file | `godotenv` | Standard, zero dependency |
| Logger | `log/slog` (stdlib) | Go 1.21+, structured, `slog.With()` untuk context fields |
| Request ID | chi middleware + context.Context | Inject ke context, propagate via slog |
| Tracing | `go.opentelemetry.io/otel` | Standard industry, distributed trace |
| Metrics | `prometheus/client_golang` | Latency, error rate, request count |
| DB | `database/sql` + `go-sql-driver/mysql` | MySQL 8 driver |
| SendGrid | `sendgrid-go` | Official SendGrid client |

## 3. Context.Context — Best Practice

### Golden Rules

1. **Context sebagai parameter pertama** — setiap fungsi yang I/O atau butuh cancellation
2. **Jangan simpan context di struct** — selalu pass via parameter
3. **Selalu `defer cancel()`** — setelah `context.WithCancel` / `WithTimeout`
4. **Cek `ctx.Err()`** — sebelum operasi berat
5. **Context.Value untuk data request-scope saja** — request_id, trace_id, tenant_id
6. **Gunakan custom key type** — hindari collision antar package

### Fiber Context vs Go Context

Fiber punya `fiber.Ctx` sendiri (bukan `context.Context`). Strategi:

1. **Fiber.Ctx** untuk request-scope data (params, query, body, locals)
2. **`ctx.UserContext()`** untuk propagate `context.Context` ke layer bawah
3. Semua fungsi Engine/Provider/Repository tetap pakai `context.Context` standar

### Context Flow Across Layers

```
HTTP Request
  │
  ▼
Fiber Handler → fiber.Ctx
  │
  ▼
RequestID Middleware → fiber.Ctx.Locals("request_id", uuid)
  │                  → c.SetUserContext(context.WithValue(c.UserContext(), reqIDKey, uuid))
  │
  ▼
Tenant Middleware → fiber.Ctx.Locals("tenant", tenant)
  │               → c.SetUserContext(context.WithValue(c.UserContext(), tenantKey, tenant))
  │
  ▼
Handler → reqID := c.Locals("request_id")
  │      → ctx := c.UserContext()
  │      → log = slog.With("request_id", reqID)
  │      → engine.Send(ctx, email)          // ctx = context.Context standar
  │
  ▼
Engine.Send(ctx, email)
  │   → log.InfoContext(ctx, "calling provider")
  │
  ▼
provider.Send(ctx, email, config)
  │   → SendGrid client.WithContext(ctx)
  │   → database/sql queries with ctx (timeout, cancellation)
  │
  ▼
Response → header X-Request-ID
```

Setiap I/O pake `ctx`:
- `sendgrid-go` → `client.SendWithContext(ctx, mail)`
- `database/sql` → `db.QueryRowContext(ctx, sql, args...)`
- HTTP client → `req.WithContext(ctx)`

### Pengambilan Context Values

```go
// internal/api/ctxkey/ctxkey.go
package ctxkey

type ctxKey string

const (
    RequestID ctxKey = "request_id"
    TraceID   ctxKey = "trace_id"
    TenantID  ctxKey = "tenant_id"
    Tenant    ctxKey = "tenant"
)
```

---

## 4. Logging + Observability

### slog Setup

```go
// Di main.go / config
logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
    Level: slog.LevelInfo,
}))
slog.SetDefault(logger)
```

### Log Statement Pattern

```go
// Handler layer
func (h *Handler) Send(w http.ResponseWriter, r *http.Request) {
    ctx := r.Context()
    reqID := ctx.Value(ctxkey.RequestID).(string)
    tenant := ctx.Value(ctxkey.Tenant).(*domain.Tenant)

    log := slog.With(
        "request_id", reqID,
        "trace_id", ctx.Value(ctxkey.TraceID),
        "tenant_id", tenant.ID,
    )
    log.InfoContext(ctx, "send request received")

    result, err := h.engine.Send(ctx, email)
    if err != nil {
        log.ErrorContext(ctx, "send failed", "error", err)
        // ...
    }
    log.InfoContext(ctx, "email accepted",
        "message_id", result.MessageID,
        "provider", result.Provider,
    )
}
```

### Output

```json
{"level":"INFO","time":"2025-07-25T10:00:00Z",
 "request_id":"abc123","trace_id":"def456",
 "tenant_id":"t1","provider":"sendgrid",
 "msg":"email accepted","message_id":"sg_xxx"}
```

---

## 5. Database Schema

### Table: `tenants`
| Column | Type | Notes |
|--------|------|-------|
| id | CHAR(36) | PK |
| name | VARCHAR | Nama aplikasi |
| api_key | VARCHAR | API key plain (untuk sekarang) |
| is_active | TINYINT(1) | |
| created_at | DATETIME(6) | |
| updated_at | DATETIME(6) | |

### Table: `tenant_providers`
| Column | Type | Notes |
|--------|------|-------|
| id | CHAR(36) | PK |
| tenant_id | CHAR(36) | FK -> tenants.id |
| provider_name | VARCHAR | `sendgrid`, `smtp`, `mock` |
| config | JSON | `{"api_key":"...","from_email":"...","from_name":"...","template_id":"d-xxx"}` |
| is_default | TINYINT(1) | Default provider untuk tenant ini |
| created_at | DATETIME(6) | |

### Table: `outbox`
| Column | Type | Notes |
|--------|------|-------|
| id | CHAR(36) | PK |
| tenant_id | CHAR(36) | FK -> tenants.id |
| email_payload | JSON | Full email request |
| status | VARCHAR | `pending`, `retrying`, `sent`, `failed` |
| retry_count | INT | Default 0 |
| max_retries | INT | Default 3 |
| next_retry_at | DATETIME(6) | Nullable |
| last_error | TEXT | |
| created_at | DATETIME(6) | |
| updated_at | DATETIME(6) | |

### Table: `email_logs`
| Column | Type | Notes |
|--------|------|-------|
| id | CHAR(36) | PK |
| tenant_id | CHAR(36) | FK -> tenants.id |
| message_id | VARCHAR | ID dari provider (SendGrid message_id) |
| to_email | VARCHAR | |
| status | VARCHAR | `accepted`, `delivered`, `bounce`, `drop`, dll |
| raw_event | JSON | Raw payload dari webhook |
| created_at | DATETIME(6) | |
| updated_at | DATETIME(6) | |

---

## 6. Provider Interface

```go
type Provider interface {
    Name() string
    Send(ctx context.Context, email *domain.Email, cfg domain.ProviderConfig) (messageID string, err error)
}
```

| Provider | Method Send() | Use Case |
|----------|-----------------------------------------------|-----------------|
| SendGrid | Panggil SendGrid v3 API via `sendgrid-go` | Production |
| SMTP | Kirim via SMTP (MailHog, Mailpit) | Local dev |
| Mock | Simpan ke memory, return sukses | Unit test |

---

## 7. Repository Interface

```go
type TenantRepository interface {
    FindByAPIKey(ctx context.Context, apiKey string) (*domain.Tenant, error)
    GetProviderConfigs(ctx context.Context, tenantID string) ([]domain.TenantProviderConfig, error)
}

type OutboxRepository interface {
    Insert(ctx context.Context, outbox *domain.Outbox) error
    FetchForRetry(ctx context.Context, limit int) ([]domain.Outbox, error)
    UpdateStatus(ctx context.Context, id string, status domain.OutboxStatus, lastErr string) error
    IncrementRetry(ctx context.Context, id string, nextRetryAt time.Time) error
}

type EmailLogRepository interface {
    Insert(ctx context.Context, log *domain.EmailLog) error
    UpdateStatus(ctx context.Context, messageID string, status domain.EmailLogStatus, rawEvent map[string]interface{}) error
    FindByMessageID(ctx context.Context, messageID string) (*domain.EmailLog, error)
}
```

---

## 8. Engine Flow

```
POST /api/v1/send [X-API-Key]
  ↓
Middleware Chain:
  ├── RequestID → generate UUID, inject ke context
  ├── OTel Tracer → start span, inject trace_id ke context
  ├── Auth → lookup tenant by API Key → inject ke context
  │
Handler:
  └── Parse & validate body → domain.Email
  │
  ▼
Engine.Send(ctx, email):
  1. GetDefaultProvider(ctx, tenantID)
     → ambil provider config dari DB
     → init provider (cache)
  2. Insert outbox (status=pending)
  3. Call provider.Send(ctx, email, config)
     ├── OK  → update outbox(sent)
     │         insert email_log(accepted)
     │         return {messageID, nil}
     │
     └── ERR → update outbox(retrying, nextRetryAt=now+30s)
               return {"", err}
  │
  ▼
Response: { status, message_id, provider }
```

---

## 9. Worker (Retry)

- Goroutine background, jalan tiap 15 detik
- Query outbox: `status = 'retrying' AND next_retry_at <= UTC_TIMESTAMP(6)`
- Batch: ambil 50 per iterasi
- Coba kirim ulang
- Exponential backoff:
  - Retry 1: +30 detik
  - Retry 2: +5 menit
  - Retry 3: +1 jam
- Gagal 3x → status = `failed`, trigger alert (opsional)

---

## 10. Webhook Handler

```
POST /webhooks/sendgrid
Body: [{ "email":"...", "event":"delivered", "sg_event_id":"..." }]

Handler:
  - Terima array event dari SendGrid
  - Loop setiap event
  - Parsing: message_id dari sg_event_id
  - Update email_logs: SET status = event["event"]
  - Logger: log.InfoContext(ctx, "webhook event", "event", eventType, "email", to)
  - Return 200 OK
```

---

## 11. API Endpoint

| Method | Path | Auth | Description |
|--------|------|------|-------------|
| POST | /api/v1/send | API Key | Kirim email |
| GET | /api/v1/emails/:id | API Key | Cek status email |
| POST | /webhooks/sendgrid | - | Webhook dari SendGrid |
| GET | /health | - | Health check |
| GET | /metrics | - | Prometheus metrics |

---

## 12. Encryption — Provider Config at Rest

Provider API keys (SendGrid, SMTP) dienkripsi sebelum disimpan di database.

### Algoritma

- **AES-256-GCM** — authenticated encryption (tidak bisa di-tamper)
- Key: 32 bytes (256 bit), dari env `ENCRYPTION_KEY` dalam format hex (64 karakter)
- Nonce: 12 bytes random, digenerate setiap encrypt, disimpan sebagai prefix ciphertext

### Storage

| Column | Type | Description |
|--------|------|-------------|
| `config` | JSON | Plaintext config (fallback, seed data) |
| `config_encrypted` | BLOB | AES-256-GCM encrypted blob |

### Flow

```
Read:
  SELECT config_encrypted, config FROM tenant_providers
    → config_encrypted IS NOT NULL AND encryption_key ada?
        → Decrypt() → Unmarshal → ProviderConfig
    → fallback: config JSON → Unmarshal

Write (admin tool / migration):
  ProviderConfig → Marshal JSON → Encrypt() → config_encrypted
```

### Setup

```bash
# Generate 32-byte key (64 hex chars)
ENCRYPTION_KEY=$(openssl rand -hex 32)
export ENCRYPTION_KEY

# Jika key tidak diset, system jalan dengan plaintext (dev mode, warning di log)
```

### File

- `internal/crypto/crypto.go` — `Encrypt()`, `Decrypt()`, `ParseEncryptionKey()`
- `internal/repository/mysql/tenant.go` — decrypt otomatis di `GetProviderConfigs()`

---

## 13. Struktur File Final

```
cmd/server/main.go
internal/
├── api/
│   ├── ctxkey/
│   │   └── ctxkey.go       # Custom context key types
│   ├── handler.go           # HTTP handlers (send, status, webhook)
│   ├── middleware.go        # API Key auth, RequestID, logging
│   ├── router.go            # Fiber router setup
│   └── request.go           # Request/response types
├── config/
│   └── config.go            # Env-based config (godotenv)
├── domain/
│   ├── email.go             # Email model
│   ├── tenant.go            # Tenant + ProviderConfig model
│   ├── outbox.go            # Outbox model
│   └── emaillog.go          # EmailLog model
├── engine/
│   └── engine.go            # Core orchestration
├── provider/
│   ├── provider.go          # Interface
│   ├── sendgrid.go          # SendGrid impl
│   ├── smtp.go              # SMTP impl (dev/testing)
│   └── mock.go              # Mock impl (unit test)
├── repository/
│   ├── interfaces.go        # All repository interfaces
│   └── mysql/
│       ├── tenant.go        # Tenant repo impl
│       ├── outbox.go        # Outbox repo impl
│       └── emaillog.go      # EmailLog repo impl
└── worker/
    └── worker.go            # Background retry worker
pkg/errs/errors.go
```

---

## 14. Dependencies (Go Modules)

```
module ngo-notification

go 1.26

require (
    github.com/gofiber/fiber/v2        // HTTP router
    github.com/google/uuid              // UUID generation
    github.com/go-sql-driver/mysql       // MySQL driver
    github.com/joho/godotenv            // .env file loader
    github.com/prometheus/client_golang // Metrics
    github.com/sendgrid/sendgrid-go     // SendGrid API
    go.opentelemetry.io/otel            // Tracing
    go.opentelemetry.io/otel/exporters/otlp/otlptrace  // OTLP exporter
)
```

---

## 15. Tahapan Implementasi

1. **Domain models** — structs, constants, enums
2. **Error types** — common errors
3. **Provider interface + implementasi** — SendGrid, SMTP, Mock
4. **Repository interfaces** — kontrak tanpa implementasi DB
5. **Engine** — core logic (dengan repository interfaces)
6. **Worker** — retry logic
7. **HTTP API** — handlers, middleware, router
8. **Database migration** — SQL schema
9. **MySQL repository impl** — real DB calls
10. **main.go** — wiring everything, slog, OTel, Prometheus
11. **Dockerfile + docker-compose** — mysql + mailhog + app
12. **Unit tests** — mock provider, table-driven tests

---

## 16. Notes

- `ctx` selalu sebagai parameter pertama, tidak pernah disimpan di struct
- `slog.With()` untuk attach request_id, trace_id, tenant_id ke semua log dalam satu request
- `slog.InfoContext(ctx, ...)` untuk attach trace info dari context
- `context.WithTimeout()` untuk setiap call provider (misal: 30s timeout)
- `defer cancel()` wajib setelah WithTimeout / WithCancel
- API key tenant untuk auth dan SendGrid API key adalah dua hal berbeda
- Provider config disimpan di `tenant_providers.config` (plain) atau `config_encrypted` (AES-256-GCM)
- **Fiber.Ctx** untuk data HTTP (params, locals), **context.Context** standar untuk business logic
- **`c.SetUserContext(ctx)`** untuk mereplace context di Fiber, propagate ke `c.UserContext()`
