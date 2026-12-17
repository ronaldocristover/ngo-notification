# Request Lifecycle

## POST /api/v1/send

Detailed step-by-step walkthrough of a send request.

### 1. HTTP Request Arrival

```
POST /api/v1/send
X-API-Key: test-api-key-123
Content-Type: application/json

{
  "to": ["user@example.com"],
  "subject": "Welcome!",
  "html_body": "<h1>Hi</h1>",
  "provider": "sendgrid"
}
```

### 2. Middleware Chain

Each middleware runs in sequence before the handler:

#### 2a. Recover Middleware
Catches panics, returns 500, prevents server crash.

#### 2b. RequestIDMiddleware (`internal/api/middleware.go`)
```
1. Read X-Request-ID header
2. If absent, generate UUID
3. Store in context as ctxkey.RequestID
4. Set X-Request-ID response header
```

#### 2c. LoggerMiddleware (`internal/api/middleware.go`)
```
1. Record start time
2. Call c.Next()
3. Log: method, path, status, duration, request_id
```

#### 2d. AuthMiddleware (`internal/api/middleware.go`)
```
1. Extract X-API-Key header → "test-api-key-123"
2. If empty → 401 { error: "missing X-API-Key header" }
3. tenantRepo.FindByAPIKey(ctx, "test-api-key-123")
   → SELECT * FROM tenants WHERE api_key = 'test-api-key-123'
4. If not found → 401 { error: "invalid API key" }
5. If !tenant.IsActive → 403 { error: "tenant is inactive" }
6. Store *domain.Tenant in context (ctxkey.Tenant)
7. c.Next()
```

### 3. Handler.Send (`internal/api/handler.go`)

```
1. c.BodyParser(&req) → SendRequest struct
2. Validate: len(To) > 0 && Subject != ""
   → 400 { error: "to and subject are required" }
3. Extract tenant from context
4. If req.FromName == "" → defaults to tenant.Name
5. Build domain.Email{
       TenantID:  tenant.ID,
       To:        ["user@example.com"],
       Subject:   "Welcome!",
       HTMLBody:  "<h1>Hi</h1>",
       Provider:  "sendgrid",
   }
6. engine.Send(ctx, email)
```

### 4. Engine.Send (`internal/engine/engine.go`)

#### 4a. Fetch Provider Configs
```
tenantRepo.GetProviderConfigs(ctx, tenantID)
→ SELECT * FROM tenant_providers WHERE tenant_id = ?
→ Returns []domain.TenantProviderConfig
→ Decrypts config_encrypted if ENCRYPTION_KEY is set
```

#### 4b. Select Provider
```
If email.Provider == "sendgrid":
    Find config where provider_name = "sendgrid"
Else if a default config exists:
    Use the default
Else:
    Use configs[0]
If no configs found → error "no provider configs"
```

#### 4c. Validate Provider
```
Check engine.providers["sendgrid"] exists
If not → error "provider not registered"
```

#### 4d. Insert Outbox
```
outbox = {
    ID:          uuid.New(),
    TenantID:    tenant.ID,
    Email:       email (serialized to JSON),
    Status:      "pending",
    MaxRetries:  3,
}
outboxRepo.Insert(ctx, outbox)
→ INSERT INTO outbox (id, tenant_id, email_payload, ...)
```

#### 4e. Send via Provider
```
sendCtx, cancel := context.WithTimeout(ctx, 30s)
defer cancel()

messageID, err := provider.Send(sendCtx, email, providerConfig)
```

**On Success:**
```
1. outboxRepo.UpdateStatus(ctx, outbox.ID, "sent", "")
   → UPDATE outbox SET status = 'sent' WHERE id = ?

2. For each recipient in email.To:
     emailLogRepo.Insert(ctx, EmailLog{
         MessageID: messageID,
         ToEmail:   recipient,
         Status:    "accepted",
     })
     → INSERT INTO email_logs (...)

3. Return SendResult{MessageID: messageID, Provider: "sendgrid"}
```

**On Failure:**
```
1. Log error
2. nextRetryAt = time.Now().Add(30 * time.Second)
3. outboxRepo.IncrementRetry(ctx, outbox.ID, nextRetryAt)
   → UPDATE outbox SET status = 'retrying',
       retry_count = retry_count + 1,
       next_retry_at = ?
     WHERE id = ?
4. Return error
```

### 5. HTTP Response

**Success (200):**
```json
{
  "status": "accepted",
  "message_id": "sg_abc123def456",
  "provider": "sendgrid"
}
```

**Error (500):**
```json
{
  "error": "sendgrid: 401 unauthorized"
}
```

## Retry Lifecycle

### Background Worker (`internal/worker/worker.go`)

```
1. Ticker fires every 15 seconds
2. outboxRepo.FetchForRetry(ctx, 50, time.Now())
   → SELECT * FROM outbox
     WHERE status = 'retrying' AND next_retry_at <= UTC_TIMESTAMP(6)
     ORDER BY next_retry_at ASC
     LIMIT 50
3. For each outbox:
     engine.RetryOutbox(ctx, outbox)
```

### Engine.RetryOutbox

```
1. Re-fetch provider configs (fresh from DB)
2. Re-select provider (same algorithm)
3. Call provider.Send() with 30s timeout
4. Success → same as above (update outbox → sent, insert email_logs)
5. Failure:
     If retry_count + 1 >= max_retries (3):
       Update outbox status → "failed"
     Else:
       nextRetryAt = now + backoff(retry_count)
       Update outbox → increment retry, set next_retry_at
```

### Backoff Calculation

| Retry Count | Backoff | Next Retry |
|-------------|---------|------------|
| 0           | 30s     | now + 30s  |
| 1           | 5m      | now + 5m   |
| 2+          | 1h      | now + 1h   |

## Webhook Lifecycle

```
SendGrid → POST /webhooks/sendgrid
[
  {"email": "user@example.com", "event": "delivered", "sg_event_id": "sg-xxx"},
  {"email": "user@example.com", "event": "open", "sg_event_id": "sg-yyy"}
]

1. BodyParser → []map[string]interface{}
2. For each event:
     event["event"] = "delivered" → EmailLogDelivered
     event["sg_event_id"] = "sg-xxx"
     emailLogRepo.UpdateStatus(ctx, "sg-xxx", "delivered", event)
     → UPDATE email_logs SET status = 'delivered',
         raw_event = ?,
         updated_at = UTC_TIMESTAMP(6)
       WHERE message_id = 'sg-xxx'
3. Unrecognized events are silently skipped
4. 200 OK
```
