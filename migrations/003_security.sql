CREATE TABLE IF NOT EXISTS rate_limits (
    bucket VARCHAR(255) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    window_start DATETIME(6) NOT NULL,
    count INT NOT NULL,
    PRIMARY KEY (bucket)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS tenant_api_keys (
    id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    tenant_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    key_hash CHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    label VARCHAR(100) NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    revoked_at DATETIME(6) NULL,
    expires_at DATETIME(6) NULL,
    PRIMARY KEY (id),
    UNIQUE KEY uq_tenant_api_key_hash (key_hash),
    KEY idx_tenant_api_keys_tenant (tenant_id),
    CONSTRAINT fk_tenant_api_keys_tenant FOREIGN KEY (tenant_id)
        REFERENCES tenants(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Seed the development key and backfill legacy plaintext keys.
INSERT INTO tenant_api_keys (id, tenant_id, key_hash, label)
SELECT '33000000-0000-0000-0000-000000000001', id, SHA2('dev-notify-key', 256), 'dev'
FROM tenants
WHERE id = '11000000-0000-0000-0000-000000000001'
ON DUPLICATE KEY UPDATE revoked_at = NULL, expires_at = NULL;

INSERT IGNORE INTO tenant_api_keys (id, tenant_id, key_hash, label)
SELECT UUID(), t.id, SHA2(t.api_key, 256), 'migrated'
FROM tenants t
WHERE t.api_key IS NOT NULL AND t.api_key <> '' AND LENGTH(t.api_key) <> 64;
