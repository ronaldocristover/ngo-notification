# Database Schema

MySQL 8.0+. All timestamps are stored as UTC `DATETIME(6)`; the app DSN uses `parseTime=true&loc=UTC` and queries use `UTC_TIMESTAMP(6)`.

## Table: `tenants`

| Column | Type | Constraints |
|--------|------|-------------|
| `id` | CHAR(36) ASCII | PK, supplied by app/seed |
| `name` | VARCHAR(255) | NOT NULL |
| `api_key` | VARCHAR(255) ASCII (`ascii_bin`) | NOT NULL, UNIQUE, case-sensitive |
| `is_active` | TINYINT(1) | NOT NULL, DEFAULT `1` |
| `created_at` | DATETIME(6) | NOT NULL, DEFAULT `CURRENT_TIMESTAMP(6)` |
| `updated_at` | DATETIME(6) | NOT NULL, DEFAULT `CURRENT_TIMESTAMP(6)`, ON UPDATE `CURRENT_TIMESTAMP(6)` |

**Seed:**
```
id       = 11000000-0000-0000-0000-000000000001
name     = 'Default App'
api_key  = 'dev-notify-key'
is_active = 1
```

## Table: `tenant_providers`

| Column | Type | Constraints |
|--------|------|-------------|
| `id` | CHAR(36) ASCII | PK, supplied by app/seed |
| `tenant_id` | CHAR(36) ASCII | NOT NULL, FK → `tenants(id)` ON DELETE CASCADE |
| `provider_name` | VARCHAR(50) | NOT NULL |
| `config` | JSON | NOT NULL |
| `config_encrypted` | BLOB | nullable |
| `is_default` | TINYINT(1) | NOT NULL, DEFAULT `0` |
| `created_at` | DATETIME(6) | NOT NULL, DEFAULT `CURRENT_TIMESTAMP(6)` |

**Seed:**
```
id            = 22000000-0000-0000-0000-000000000001
tenant_id     = 11000000-0000-0000-0000-000000000001
provider_name = 'smtp'
config        = {"api_key":"","from_email":"noreply@ngo.local","from_name":"NGO","host":"mailhog","port":"1025"}
is_default    = 1
```

### Encryption

Provider configurations can be stored:
- **Plaintext:** In the `config` JSON column (dev fallback)
- **Encrypted:** AES-256-GCM ciphertext in `config_encrypted` BLOB column

When `ENCRYPTION_KEY` is set, the app decrypts `config_encrypted` at read time. When empty, it falls back to the plaintext `config` column with a startup warning.

## Table: `outbox`

| Column | Type | Constraints |
|--------|------|-------------|
| `id` | CHAR(36) ASCII | PK, supplied by app |
| `tenant_id` | CHAR(36) ASCII | NOT NULL, FK → `tenants(id)` |
| `email_payload` | JSON | NOT NULL |
| `status` | VARCHAR(20) | NOT NULL, DEFAULT `'pending'` |
| `retry_count` | INT | NOT NULL, DEFAULT `0` |
| `max_retries` | INT | NOT NULL, DEFAULT `3` |
| `next_retry_at` | DATETIME(6) | nullable |
| `last_error` | TEXT | nullable |
| `locked_by` | VARCHAR(64) | nullable, claim token worker |
| `locked_until` | DATETIME(6) | nullable, lease expiry |
| `created_at` | DATETIME(6) | NOT NULL, DEFAULT `CURRENT_TIMESTAMP(6)` |
| `updated_at` | DATETIME(6) | NOT NULL, DEFAULT `CURRENT_TIMESTAMP(6)`, ON UPDATE `CURRENT_TIMESTAMP(6)` |

**Statuses:** `pending`, `retrying`, `sent`, `failed`

**Indexes:**
```sql
CREATE INDEX idx_outbox_retry ON outbox (status, next_retry_at);
CREATE INDEX idx_outbox_tenant ON outbox (tenant_id);
```

MySQL has no partial index; `idx_outbox_retry` is a regular composite index that serves the retry query (`status = 'retrying' AND next_retry_at <= ?`).

## Table: `email_logs`

| Column | Type | Constraints |
|--------|------|-------------|
| `id` | CHAR(36) ASCII | PK, supplied by app |
| `tenant_id` | CHAR(36) ASCII | NOT NULL, FK → `tenants(id)` |
| `message_id` | VARCHAR(255) (`utf8mb4_bin`) | NOT NULL, case-sensitive |
| `to_email` | VARCHAR(255) | NOT NULL |
| `status` | VARCHAR(30) | NOT NULL, DEFAULT `'accepted'` |
| `raw_event` | JSON | nullable |
| `created_at` | DATETIME(6) | NOT NULL, DEFAULT `CURRENT_TIMESTAMP(6)` |
| `updated_at` | DATETIME(6) | NOT NULL, DEFAULT `CURRENT_TIMESTAMP(6)`, ON UPDATE `CURRENT_TIMESTAMP(6)` |

**Statuses:** `accepted`, `delivered`, `bounce`, `drop`, `deferred`, `open`, `click`, `spam_report`

**Indexes:**
```sql
CREATE INDEX idx_email_logs_message_id ON email_logs (message_id);
CREATE INDEX idx_email_logs_tenant ON email_logs (tenant_id, created_at);
```

## Table: `idempotency_keys`

| Column | Type | Constraints |
|--------|------|-------------|
| `tenant_id` | CHAR(36) ASCII | PK part, FK tenant (logical) |
| `idempotency_key` | VARCHAR(255) ASCII | PK part, case-sensitive |
| `request_hash` | CHAR(64) ASCII | SHA-256 raw request body |
| `status` | VARCHAR(20) | `in_progress`, `completed` |
| `response_json` | JSON | stored response for replay |
| `outbox_id` | CHAR(36) ASCII | nullable |
| `expires_at` | DATETIME(6) | NOT NULL, indexed |
| `created_at` / `updated_at` | DATETIME(6) | timestamps |

## Table: `rate_limits`

| Column | Type | Constraints |
|--------|------|-------------|
| `bucket` | VARCHAR(255) ASCII | PK, e.g. `api:<hash>` / `authfail:<ip>` |
| `window_start` | DATETIME(6) | NOT NULL |
| `count` | INT | NOT NULL |

Fixed-window limiter: atomic upsert increments count and resets when window changes.

## Table: `tenant_api_keys`

| Column | Type | Constraints |
|--------|------|-------------|
| `id` | CHAR(36) ASCII | PK |
| `tenant_id` | CHAR(36) ASCII | NOT NULL, FK → `tenants(id)` ON DELETE CASCADE |
| `key_hash` | CHAR(64) ASCII | NOT NULL, UNIQUE, SHA-256 of raw API key |
| `label` | VARCHAR(100) | nullable |
| `created_at` | DATETIME(6) | NOT NULL, DEFAULT `CURRENT_TIMESTAMP(6)` |
| `revoked_at` | DATETIME(6) | nullable |
| `expires_at` | DATETIME(6) | nullable |

`tenants.api_key` is retained as a legacy/backfill column and stores the hash for seed data; authentication uses `tenant_api_keys.key_hash`.

## Relationships

```
tenants 1──N tenant_providers
tenants 1──N outbox
tenants 1──N email_logs
tenants 1──N tenant_api_keys
```
