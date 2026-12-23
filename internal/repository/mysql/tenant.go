package mysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"ngo-notification/internal/crypto"
	"ngo-notification/internal/domain"
)

type TenantRepo struct {
	db            *sql.DB
	encryptionKey []byte
}

func NewTenantRepo(db *sql.DB, encryptionKey []byte) *TenantRepo {
	return &TenantRepo{db: db, encryptionKey: encryptionKey}
}

func (r *TenantRepo) FindByAPIKey(ctx context.Context, apiKey string) (*domain.Tenant, error) {
	var t domain.Tenant
	err := r.db.QueryRowContext(ctx,
		`SELECT t.id, t.name, t.is_active, t.created_at, t.updated_at
         FROM tenants t
         JOIN tenant_api_keys k ON k.tenant_id = t.id
         WHERE k.key_hash = ?
           AND k.revoked_at IS NULL
           AND (k.expires_at IS NULL OR k.expires_at > UTC_TIMESTAMP(6))
         LIMIT 1`, crypto.HashAPIKey(apiKey),
	).Scan(&t.ID, &t.Name, &t.IsActive, &t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("find tenant by api key: %w", err)
	}
	t.APIKey = apiKey
	return &t, nil
}

func (r *TenantRepo) FindByID(ctx context.Context, id string) (*domain.Tenant, error) {
	var t domain.Tenant
	err := r.db.QueryRowContext(ctx,
		`SELECT id, name, is_active, created_at, updated_at
         FROM tenants
         WHERE id = ?
         LIMIT 1`, id,
	).Scan(&t.ID, &t.Name, &t.IsActive, &t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("find tenant by id: %w", err)
	}
	return &t, nil
}

func (r *TenantRepo) GetProviderConfigs(ctx context.Context, tenantID string) ([]domain.TenantProviderConfig, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, tenant_id, provider_name, config, config_encrypted, is_default, created_at
         FROM tenant_providers WHERE tenant_id = ?`, tenantID,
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
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("get provider configs rows: %w", err)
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
