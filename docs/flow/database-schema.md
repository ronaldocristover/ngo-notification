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
api_key  = SHA2('dev-notify-key', 256)  -- hash; raw dev key seeded in tenant_api_keys
is_active = 1
```

## Table: `tenant_providers`

| Column | Type | Constraints |
|--------|------|-------------|
| `id` | CHAR(36) ASCII (`ascii_bin`) | PK, supplied by app |
| `tenant_id` | CHAR(36) ASCII (`ascii_bin`) | NOT NULL, FK → `tenants(id)` ON DELETE CASCADE |
| `provider_name` | VARCHAR(50) | NOT NULL |
| `config` | JSON | NOT NULL |
| `config_encrypted` | BLOB | NULL |
| `is_default` | TINYINT(1) | NOT NULL, DEFAULT `0` |
| `created_at` | DATETIME(6) | NOT NULL, DEFAULT `CURRENT_TIMESTAMP(6)` |

**Indexes and constraints:**
```sql
PRIMARY KEY (id)
KEY idx_tenant_providers_tenant (tenant_id)
CONSTRAINT fk_tenant_providers_tenant FOREIGN KEY (tenant_id)
    REFERENCES tenants(id) ON DELETE CASCADE
```

There is no unique constraint on (`tenant_id`, `provider_name`). Single-row provider reads (`GetProviderConfig`) and upserts pick the row ordered by `is_default DESC, created_at ASC LIMIT 1`; upsert updates that existing row (`FOR UPDATE`) or inserts a new row, preserving `id` and `created_at` on update. The list endpoint returns all rows for the tenant (`ListProviderConfigs`, ordered `provider_name`, `created_at`).

**Seed:**
```
id            = 22000000-0000-0000-0000-000000000001
tenant_id     = 11000000-0000-0000-0000-000000000001
provider_name = 'smtp'
config        = {"api_key":"","from_email":"noreply@ngo.local","from_name":"NGO","host":"mailhog","port":"1025"}
is_default    = 1
```

### `config` vs `config_encrypted`

- **`config` (JSON, NOT NULL):** provider configuration without secrets for API-written rows. `PUT /api/v1/providers/sendgrid` always writes `JSON_OBJECT()` (`{}`) here. Legacy/seed rows (such as the local SMTP seed) may contain plaintext config; those rows remain readable on the send path and are masked in responses.
- **`config_encrypted` (BLOB, NULL):** AES-256-GCM ciphertext of the JSON `ProviderConfig` (`api_key`, `from_email`, `from_name`, plus legacy optional fields), prefixed with a random 12-byte GCM nonce (`nonce || ciphertext`). Key is `ENCRYPTION_KEY` (hex-encoded 32-byte key, 64 hex chars). NULL for legacy plaintext rows.
- **Read path:** when `config_encrypted` is non-empty and an encryption key is configured, the app decrypts it and prefers that config; otherwise it unmarshals legacy plaintext `config`. A decrypt failure with the configured key is an error (generic load/save error to clients).
- **Write path:** provider admin upsert requires a 32-byte key (missing → `503 provider configuration encryption unavailable`, no row change). Inside one transaction it locks the existing row, decrypts it if present, replaces the API key only when a non-empty `api_key` is supplied (empty/omitted preserves the stored key), requires a non-empty resulting key, encrypts the JSON config with a fresh nonce, writes `config = JSON_OBJECT()` and `config_encrypted = ciphertext`, clears `is_default` on the tenant's other providers, and marks this provider `is_default = 1` (or inserts a new row with `is_default = 1`).
- **Masking:** API responses never return `api_key`. Summaries expose `provider`, `api_key_configured` (decrypted key non-empty), `api_key_last4` (last 4 chars only when key length > 4; omitted otherwise), `from_email`, and `from_name`.
- **Usage on send:** the send path and retry worker fetch provider configs from MySQL per attempt, so provider updates apply to subsequent sends/retries.
- **Key rotation:** only one `ENCRYPTION_KEY` is supported at a time; changing it makes existing `config_encrypted` rows unreadable, and `PUT /api/v1/providers/sendgrid` cannot decrypt/overwrite them. Reset affected rows (`config = JSON_OBJECT(), config_encrypted = NULL` or delete) and re-enter provider config under the new key; see the key rotation runbook in the [README](../../README.md). Back up keys in a secret manager; never commit them.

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
