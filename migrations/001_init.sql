CREATE EXTENSION IF NOT EXISTS "pgcrypto";

CREATE TABLE tenants (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name VARCHAR(255) NOT NULL,
    api_key VARCHAR(255) NOT NULL UNIQUE,
    is_active BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE tenant_providers (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    provider_name VARCHAR(50) NOT NULL,
    config JSONB NOT NULL DEFAULT '{}',
    config_encrypted BYTEA,
    is_default BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE outbox (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL REFERENCES tenants(id),
    email_payload JSONB NOT NULL,
    status VARCHAR(20) NOT NULL DEFAULT 'pending',
    retry_count INT NOT NULL DEFAULT 0,
    max_retries INT NOT NULL DEFAULT 3,
    next_retry_at TIMESTAMPTZ,
    last_error TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_outbox_retry ON outbox (status, next_retry_at) WHERE status = 'retrying';

CREATE TABLE email_logs (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL REFERENCES tenants(id),
    message_id VARCHAR(255) NOT NULL,
    to_email VARCHAR(255) NOT NULL,
    status VARCHAR(30) NOT NULL DEFAULT 'accepted',
    raw_event JSONB,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_email_logs_message_id ON email_logs (message_id);
CREATE INDEX idx_email_logs_tenant ON email_logs (tenant_id, created_at DESC);

-- Seed: tenant default + SMTP → MailHog for local development
INSERT INTO tenants (id, name, api_key) VALUES
    ('11000000-0000-0000-0000-000000000001', 'Default App', 'dev-notify-key');

INSERT INTO tenant_providers (tenant_id, provider_name, config, is_default) VALUES
    ('11000000-0000-0000-0000-000000000001', 'smtp', '{
        "api_key": "",
        "from_email": "noreply@ngo.local",
        "from_name": "NGO",
        "host": "mailhog",
        "port": "1025"
    }', true);
