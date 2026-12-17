# ADR 0005: Rate limiting, brute-force protection, and API key hardening

- Status: Accepted
- Date: 2026-12-17

## Context

HTTP intake and auth have no rate limit, lockout, or backpressure. Each request performs synchronous provider I/O with a 30 second timeout, the MySQL pool is capped at 20 connections, and the retry worker processes 50 rows sequentially every 15 seconds. API keys are static, stored in plaintext in `tenants.api_key`, and compared only by database lookup. This leaves the service exposed to request floods, credential guessing, and plaintext key exposure if the database is read.

## Decision

1. Add a MySQL-backed fixed-window limiter table `rate_limits` (no new infrastructure), with configurable `RATE_LIMIT_PER_MINUTE` per tenant/API key and `AUTH_FAILURE_LIMIT` per IP over `AUTH_FAILURE_WINDOW`.
2. Apply rate limiting to `/api/v1/*` and `/v1/notifications`; count failed auth attempts and return `429` with `Retry-After` once a bucket is exhausted. Limiter storage errors fail open and log an error; auth still fails closed on lookup errors.
3. Add HTTP read/write timeouts and a request body limit through Fiber configuration.
4. Add bounded worker concurrency (`WORKER_CONCURRENCY`, default 4) and provider-aware retry handling: SendGrid 429 is returned as a typed `RateLimitError` with `Retry-After`.
5. Add `tenant_api_keys` with SHA-256 key hashes, labels, revocation and expiry timestamps; backfill existing keys and eventually remove plaintext storage. Support key rotation by allowing multiple active hashed keys per tenant.

## Consequences

- Adds a small MySQL write/read per limited request; acceptable at current scale but a future high-throughput deployment may need an in-memory front bucket or Redis.
- Rate limiting is approximate around window boundaries; concurrency tests enforce that the configured limit is not exceeded.
- Existing clients with no idempotency/rate-limit headers must be monitored; defaults are configurable and can be disabled via flag during rollout.
- API key rotation requires an operational path to add/revoke keys; hashing makes leaked database rows less directly usable.
- Brute-force protection is per IP and per tenant; distributed attackers still require high-entropy keys and monitoring.

## Breaking Changes / Migration

- Apply `migrations/003_security.sql` before deploying the new binary; it creates `rate_limits` and `tenant_api_keys` and backfills hashes from existing `tenants.api_key` values.
- API key authentication now reads `tenant_api_keys.key_hash`; plaintext `tenants.api_key` is no longer used for login. Keys are hashed with SHA-256 and may be revoked or expired.
- Rate limiting is enabled by default (`RATE_LIMIT_PER_MINUTE=120`, `AUTH_FAILURE_LIMIT=20` per 5 minutes). Existing clients can receive `429` with `Retry-After`; set `RATE_LIMIT_ENABLED=false` temporarily during rollout if needed.
- API key rotation currently requires inserting/revoking rows in `tenant_api_keys`; there is no admin HTTP endpoint yet.

## Alternatives rejected

- In-memory-only limiter — does not work across multiple service instances.
- Redis token bucket — rejected because it adds infrastructure.
- Lockout by locking the tenant account — turns credential guessing into a denial of service against legitimate tenants.
- Plaintext API keys with only rate limiting — does not reduce blast radius of a database leak.
