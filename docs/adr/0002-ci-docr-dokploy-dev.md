# ADR 0002: CI publishes the ngo-notification development image

- Status: Accepted
- Date: 2026-12-16

## Context

The ngo-notification service already ran vet, test, and build on GitHub Actions. Dokploy development pulls images from DigitalOcean Container Registry `so-thai`. The GitHub repository, app, image, and database names are aligned on ngo-notification (`ngo_notification` for MySQL).

## Decision

1. Keep vet, test, and binary build as the required gate.
2. On a green push to `main`, push `vars.DOCR_REGISTRY/ngo-notification` with tags SHA and `latest`. Deploy fails if `DOCR_REGISTRY` is empty. The development value is `registry.digitalocean.com/so-thai`.
3. Then POST `DOKPLOY_WEBHOOK_NOTIFICATION`.

## Consequences

- Dokploy development pulls `registry.digitalocean.com/so-thai/ngo-notification:latest`.
- The legacy image name `ngo-notification-dev` is no longer published; Dokploy must be updated before the next deploy.
- Bitbucket Pipelines stays a lint/test/build pipeline and does not push to DOCR.

## Alternatives rejected

- Keep the legacy image name `ngo-notification-dev` — rejected to keep repository, app, database, and image names consistent.