# ADR 0001: NATS inbound intake and local SMTP templates

- Status: Accepted
- Date: 2026-12-12

## Context

`ngo-backend` workers already publish notification requests to JetStream subject `notifications.inbound.{app_id}` with headers `X-API-Key` and `Idempotency-Key` and a JSON body of `{idempotency_key, channel, account, email.{to,template_id,variables}}`. End-to-end tests assert that shape.

This service previously only exposed `POST /api/v1/send` with a different body (`to`, `subject`, `html_body`, …). There was no NATS consumer, so published messages were never delivered. Local development also had no SendGrid account; SMTP to MailHog is the intended catcher.

## Decision

1. **Primary intake is NATS JetStream.** On boot, ensure stream `NOTIFICATIONS` with subjects `notifications.inbound.>`, and run durable consumer `notify-inbound`. Successful processing Acks; permanent errors (bad key / bad payload) Term; transient errors Nak.
2. **Shared processor.** The same intake processor handles NATS messages and HTTP `POST /v1/notifications`, returning `{inbox_id}` for HTTP so the master-be HTTP adapter stays compatible as a debug/fallback transport.
3. **Local templates.** Template IDs prefixed `local-` are rendered to subject + HTML inside this service and sent via SMTP (MailHog in docker-compose). Production continues to use SendGrid dynamic template IDs (`d-*`) without local HTML rendering.

## Update 2026-12-23

NATS intake no longer carries `X-API-Key`. The publisher addresses `notifications.inbound.<tenant_id>` and sends only `Idempotency-Key`; the consumer resolves the tenant from the subject tenant ID. NATS authentication and subject ACLs are the publisher trust boundary, so the broker must not allow arbitrary publishers on that subject. HTTP `/api/v1/*` and `/v1/notifications` still authenticate with `X-API-Key`.

## Consequences

- This service must share the same NATS cluster as master-be workers.
- Dev seed uses API key `dev-notify-key` and SMTP host `mailhog:1025`.
- Two intake paths exist; both must stay on the same request contract as master-be.

## Alternatives rejected

- HTTP-only local wiring (`NOTIFY_TRANSPORT=http`) as the default — inconsistent with worker default and e2e.
- Rendering HTML inside master-be — keeps notify as a dumb relay but duplicates template concerns.
- Requiring a SendGrid account for local development.
