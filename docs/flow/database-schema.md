# Database Schema

## Table: `tenants`

| Column | Type | Constraints |
|--------|------|-------------|
| `id` | UUID | PK, DEFAULT `gen_random_uuid()` |
| `name` | VARCHAR(255) | NOT NULL |
| `api_key` | VARCHAR(255) | NOT NULL, UNIQUE |
| `is_active` | BOOLEAN | NOT NULL, DEFAULT `true` |
| `created_at` | TIMESTAMPTZ | NOT NULL, DEFAULT `NOW()` |
| `updated_at` | TIMESTAMPTZ | NOT NULL, DEFAULT `NOW()` |

**Seed:**
```
id      = t1000000-0000-0000-0000-000000000001
name    = 'Default App'
api_key = 'test-api-key-123'
```

## Table: `tenant_providers`

| Column | Type | Constraints |
|--------|------|-------------|
| `id` | UUID | PK, DEFAULT `gen_random_uuid()` |
| `tenant_id` | UUID | NOT NULL, FK → `tenants(id)` ON DELETE CASCADE |
| `provider_name` | VARCHAR(50) | NOT NULL |
| `config` | JSONB | NOT NULL, DEFAULT `'{}'` |
| `config_encrypted` | BYTEA | nullable |
| `is_default` | BOOLEAN | NOT NULL, DEFAULT `false` |
| `created_at` | TIMESTAMPTZ | NOT NULL, DEFAULT `NOW()` |

**Seed:**
```
tenant_id      = t1000000-0000-0000-0000-000000000001
provider_name  = 'mock'
config         = {"api_key": "", "from_email": "noreply@example.com", "from_name": "Notification Service"}
is_default     = true
```

### Encryption

Provider configurations can be stored:
- **Plaintext:** In the `config` JSONB column (dev fallback)
- **Encrypted:** AES-256-GCM ciphertext in `config_encrypted` BYTEA column

When `ENCRYPTION_KEY` is set, the app decrypts `config_encrypted` at read time. When empty, it falls back to the plaintext `config` column with a startup warning.

## Table: `outbox`

| Column | Type | Constraints |
|--------|------|-------------|
| `id` | UUID | PK |
| `tenant_id` | UUID | NOT NULL |
| `email_payload` | JSONB | NOT NULL |
| `status` | VARCHAR(20) | NOT NULL, DEFAULT `'pending'` |
| `retry_count` | INT | NOT NULL, DEFAULT `0` |
| `max_retries` | INT | NOT NULL, DEFAULT `3` |
| `next_retry_at` | TIMESTAMPTZ | nullable |
| `last_error` | TEXT | nullable |
| `created_at` | TIMESTAMPTZ | NOT NULL, DEFAULT `NOW()` |
| `updated_at` | TIMESTAMPTZ | NOT NULL, DEFAULT `NOW()` |

**Statuses:** `pending`, `retrying`, `sent`, `failed`

**Index:**
```sql
CREATE INDEX idx_outbox_retry
  ON outbox (status, next_retry_at)
  WHERE status = 'retrying';
```

## Table: `email_logs`

| Column | Type | Constraints |
|--------|------|-------------|
| `id` | UUID | PK |
| `tenant_id` | UUID | NOT NULL |
| `message_id` | VARCHAR(255) | NOT NULL |
| `to_email` | VARCHAR(255) | NOT NULL |
| `status` | VARCHAR(30) | NOT NULL, DEFAULT `'accepted'` |
| `raw_event` | JSONB | nullable |
| `created_at` | TIMESTAMPTZ | NOT NULL, DEFAULT `NOW()` |
| `updated_at` | TIMESTAMPTZ | NOT NULL, DEFAULT `NOW()` |

**Statuses:** `accepted`, `delivered`, `bounce`, `drop`, `deferred`, `open`, `click`, `spam_report`

**Indexes:**
```sql
CREATE INDEX idx_email_logs_message_id ON email_logs (message_id);
CREATE INDEX idx_email_logs_tenant ON email_logs (tenant_id, created_at DESC);
```

## Relationships

```
tenants 1──N tenant_providers
tenants 1──N outbox
tenants 1──N email_logs
```
