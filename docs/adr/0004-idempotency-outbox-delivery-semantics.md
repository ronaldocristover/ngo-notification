# ADR 0004: Idempotency and outbox delivery semantics

- Status: Accepted
- Date: 2026-12-17

## Context

The service currently exposes `Idempotency-Key` / `idempotency_key` fields but never enforces them. A repeated HTTP request creates a second outbox row and sends a second email. NATS redelivery after an ack failure or crash can also resend, and the outbox retry worker does not atomically claim rows, so multiple service instances can deliver the same outbox row.

The system is at-least-once by nature: SMTP and SendGrid do not provide a shared idempotency key, and a provider timeout may occur after the provider accepted the message. The goal is therefore to prevent duplicate *requests* from creating duplicate work, not to claim exactly-once delivery from external providers.

## Decision

1. Store request idempotency in MySQL table `idempotency_keys`, keyed by `(tenant_id, idempotency_key)`, with a SHA-256 request hash, status (`in_progress` / `completed`), stored response, outbox id, and expiry.
2. Atomic `Claim` returns either ownership, an existing completed response, or a conflict when the same key arrives with a different body. Concurrent claims for the same key produce one owner.
3. Split engine delivery into `Enqueue` (persist outbox) and synchronous `Send` (enqueue + immediate provider attempt for the legacy API). NATS intake is enqueue-only: it acks after the outbox row is persisted, and the worker owns provider retries. This prevents simultaneous NATS `Nak` and outbox retry.
4. Add lease fields (`locked_by`, `locked_until`) to `outbox`. Workers claim rows atomically with a unique worker id and lease; updates require matching `locked_by`; expired leases are reclaimable.
5. Keep legacy `/api/v1/send` synchronous; `/v1/notifications` keeps its HTTP sync path, while NATS uses enqueue-only.

## Consequences

- Duplicate HTTP requests with the same key return the stored response and do not create a second outbox row.
- NATS redelivery after ack failure is harmless when the same idempotency key is reused.
- Outbox processing is safe across multiple service instances.
- Provider retries remain at-least-once; true provider-level deduplication requires provider support or recipient-side deduplication.
- Adds one write and one read/lock per idempotent request and an extra index on outbox.

## Breaking Changes / Migration

- Apply `migrations/002_reliability.sql` before deploying the new binary; it adds `outbox.locked_by`, `outbox.locked_until`, the claim index, and `idempotency_keys`.
- NATS intake changes from synchronous provider send to enqueue-only: messages are acknowledged after the outbox row is persisted and delivery/retry is handled by the worker. Existing NATS producers continue to work, but must not expect provider message ids in a synchronous response.
- Outbox rows claimed by the new worker require the new lock columns; old binaries running against the migrated schema will ignore them but do not share the new claim safety.

## Alternatives rejected

- Enforce idempotency only in memory — lost on restart and not shared across instances.
- Rely on NATS ack semantics only — does not deduplicate HTTP requests or ack failure redelivery.
- Hold a database transaction during provider send — long transactions and connection exhaustion.
- Use Redis for deduplication or locks — adds infrastructure the team explicitly does not want.
- Claim outbox rows with `SELECT ... FOR UPDATE` in a long transaction — locks the row during provider I/O; lease columns are safer.
