# ADR 0006: SendGrid webhook authenticity and tenant-scoped status

- Status: Accepted
- Date: 2026-12-17

## Context

`POST /webhooks/sendgrid` currently accepts any JSON payload without verifying the SendGrid signed-event signature. The handler maps `sg_event_id` to `message_id` and updates all matching `email_logs` rows. Separately, `GET /api/v1/emails/:id` is protected by API key authentication but `FindByMessageID` does not filter by tenant, so a tenant that knows another tenant's message id can read its status.

## Decision

1. Verify SendGrid signed-event webhook requests using ECDSA P-256 SHA-256 over `timestamp + raw body`, with headers `X-Twilio-Email-Event-Webhook-Signature` and `X-Twilio-Email-Event-Webhook-Timestamp`. Public key is configured through `SENDGRID_WEBHOOK_PUBLIC_KEY`; reject missing/invalid signatures and timestamps older than five minutes.
2. In production (non-dev), fail closed when the webhook public key is not configured. In dev, allow unsigned events only with a warning.
3. Scope `EmailLogRepository.FindByMessageID` by `tenant_id` and pass the authenticated tenant from the request context; unknown or foreign message ids return 404.
4. Keep webhook status updates keyed by provider message id because SendGrid payloads do not carry tenant identity, but only accept them after signature verification. Replays within the validity window are idempotent status updates.

## Consequences

- Forged or replayed webhook events are rejected; deployment must configure the SendGrid public key before enabling production webhook delivery.
- Tenant status leakage is removed for tenant-authenticated endpoints.
- Webhook handlers must read the raw body before JSON parsing and preserve exact bytes for signature verification.
- Existing message ids remain the mapping key; if provider message ids are ever reused across tenants, a tenant-aware mapping must be added.

## Breaking Changes / Migration

- Production webhook requests must be signed by SendGrid and verified with `SENDGRID_WEBHOOK_PUBLIC_KEY`; without the public key the handler fails closed with `401`.
- Unsigned webhook events are accepted only when `APP_ENV=dev` or `APP_ENV=development` (with a warning). Deployments must configure the public key and enable "Signed Event Webhook" in SendGrid before upgrading.
- `GET /api/v1/emails/:id` now filters by the authenticated tenant; message ids belonging to another tenant return `404`. Clients must use the API key of the tenant that owns the message.

## Alternatives rejected

- Shared static webhook secret — sendgrid signed event webhook is the provider-supported mechanism and includes replay protection via timestamp.
- Verify signature only when a key is set, in all environments — would silently accept forged events in production.
- Require tenant id in the SendGrid payload — SendGrid does not provide it without custom args; signature + message id mapping is sufficient for now.
