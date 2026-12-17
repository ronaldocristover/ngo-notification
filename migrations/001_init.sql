CREATE TABLE IF NOT EXISTS tenants (
    id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    name VARCHAR(255) NOT NULL,
    api_key VARCHAR(255) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    is_active TINYINT(1) NOT NULL DEFAULT 1,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6)
        ON UPDATE CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_tenants_api_key (api_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS tenant_providers (
    id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    tenant_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    provider_name VARCHAR(50) NOT NULL,
    config JSON NOT NULL,
    config_encrypted BLOB NULL,
    is_default TINYINT(1) NOT NULL DEFAULT 0,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    KEY idx_tenant_providers_tenant (tenant_id),
    CONSTRAINT fk_tenant_providers_tenant FOREIGN KEY (tenant_id)
        REFERENCES tenants(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS outbox (
    id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    tenant_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    email_payload JSON NOT NULL,
    status VARCHAR(20) NOT NULL DEFAULT 'pending',
    retry_count INT NOT NULL DEFAULT 0,
    max_retries INT NOT NULL DEFAULT 3,
    next_retry_at DATETIME(6) NULL,
    last_error TEXT NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6)
        ON UPDATE CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    KEY idx_outbox_retry (status, next_retry_at),
    KEY idx_outbox_tenant (tenant_id),
    CONSTRAINT fk_outbox_tenant FOREIGN KEY (tenant_id) REFERENCES tenants(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS email_logs (
    id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    tenant_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    message_id VARCHAR(255) COLLATE utf8mb4_bin NOT NULL,
    to_email VARCHAR(255) NOT NULL,
    status VARCHAR(30) NOT NULL DEFAULT 'accepted',
    raw_event JSON NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6)
        ON UPDATE CURRENT_TIMESTAMP(6),
    PRIMARY KEY (id),
    KEY idx_email_logs_message_id (message_id),
    KEY idx_email_logs_tenant (tenant_id, created_at),
    CONSTRAINT fk_email_logs_tenant FOREIGN KEY (tenant_id) REFERENCES tenants(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Seed: tenant default + SMTP -> MailHog for local development
INSERT INTO tenants (id, name, api_key, is_active) VALUES
    ('11000000-0000-0000-0000-000000000001', 'Default App', SHA2('dev-notify-key', 256), 1)
ON DUPLICATE KEY UPDATE
    name = VALUES(name),
    api_key = VALUES(api_key),
    is_active = VALUES(is_active);

INSERT INTO tenant_providers
    (id, tenant_id, provider_name, config, is_default)
VALUES (
    '22000000-0000-0000-0000-000000000001',
    '11000000-0000-0000-0000-000000000001',
    'smtp',
    JSON_OBJECT(
        'api_key', '',
        'from_email', 'noreply@ngo.local',
        'from_name', 'NGO',
        'host', 'mailhog',
        'port', '1025'
    ),
    1
)
ON DUPLICATE KEY UPDATE
    provider_name = VALUES(provider_name),
    config = VALUES(config),
    is_default = VALUES(is_default);
