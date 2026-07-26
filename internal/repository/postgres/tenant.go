package postgres

import (
    "context"
    "encoding/json"
    "fmt"

    "github.com/jackc/pgx/v5/pgxpool"
    "github.com/ronaldo/notification-svc/internal/crypto"
    "github.com/ronaldo/notification-svc/internal/domain"
)

type TenantRepo struct {
    pool          *pgxpool.Pool
    encryptionKey []byte
}

func NewTenantRepo(pool *pgxpool.Pool, encryptionKey []byte) *TenantRepo {
    return &TenantRepo{pool: pool, encryptionKey: encryptionKey}
}

func (r *TenantRepo) FindByAPIKey(ctx context.Context, apiKey string) (*domain.Tenant, error) {
    var t domain.Tenant
    err := r.pool.QueryRow(ctx,
        `SELECT id, name, api_key, is_active, created_at, updated_at
         FROM tenants WHERE api_key = $1`, apiKey,
    ).Scan(&t.ID, &t.Name, &t.APIKey, &t.IsActive, &t.CreatedAt, &t.UpdatedAt)
    if err != nil {
        return nil, fmt.Errorf("find tenant by api key: %w", err)
    }
    return &t, nil
}

func (r *TenantRepo) GetProviderConfigs(ctx context.Context, tenantID string) ([]domain.TenantProviderConfig, error) {
    rows, err := r.pool.Query(ctx,
        `SELECT id, tenant_id, provider_name, config, config_encrypted, is_default, created_at
         FROM tenant_providers WHERE tenant_id = $1`, tenantID,
    )
    if err != nil {
        return nil, fmt.Errorf("get provider configs: %w", err)
    }
    defer rows.Close()

    var configs []domain.TenantProviderConfig
    for rows.Next() {
        var c domain.TenantProviderConfig
        var rawConfig []byte
        var encrypted []byte
        if err := rows.Scan(&c.ID, &c.TenantID, &c.Provider, &rawConfig, &encrypted, &c.IsDefault, &c.CreatedAt); err != nil {
            return nil, fmt.Errorf("scan provider config: %w", err)
        }

        if err := r.decryptConfig(&c, rawConfig, encrypted); err != nil {
            return nil, fmt.Errorf("decrypt config: %w", err)
        }

        configs = append(configs, c)
    }

    return configs, nil
}

func (r *TenantRepo) decryptConfig(c *domain.TenantProviderConfig, rawConfig, encrypted []byte) error {
    if len(encrypted) > 0 && r.encryptionKey != nil {
        plaintext, err := crypto.Decrypt(encrypted, r.encryptionKey)
        if err != nil {
            return fmt.Errorf("decrypt provider config: %w", err)
        }
        return json.Unmarshal(plaintext, &c.Config)
    }

    if len(rawConfig) > 0 {
        return json.Unmarshal(rawConfig, &c.Config)
    }

    return nil
}
