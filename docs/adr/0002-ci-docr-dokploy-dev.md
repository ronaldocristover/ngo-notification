# ADR 0002: CI publishes the notification development image

- Status: Accepted
- Date: 2026-12-16

## Context

The notification service already ran vet, test, and build on GitHub Actions. Dokploy development pulls images from DigitalOcean Container Registry `so-thai`. The GitHub repository name is `notification-svc`; the image name is `ngo-notification-dev`.

## Decision

1. Keep vet, test, and binary build as the required gate.
2. On a green push to `main`, push `vars.DOCR_REGISTRY/ngo-notification-dev` with tags SHA and `latest`. Deploy fails if `DOCR_REGISTRY` is empty. The development value is `registry.digitalocean.com/so-thai`.
3. Then POST `DOKPLOY_WEBHOOK_NOTIFICATION`.

## Consequences

- Dokploy development pulls `registry.digitalocean.com/so-thai/ngo-notification-dev:latest`.
- Bitbucket Pipelines stays a lint/test/build pipeline and does not push to DOCR.

## Alternatives rejected

- Reuse the GitHub repository name as the image name — rejected because the agreed image name is `ngo-notification-dev`.