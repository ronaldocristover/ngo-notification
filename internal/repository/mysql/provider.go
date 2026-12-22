package mysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"ngo-notification/internal/crypto"
	"ngo-notification/internal/domain"
	"ngo-notification/internal/repository"
)

func (r *TenantRepo) ListProviderConfigs(ctx context.Context, tenantID string) ([]domain.ProviderConfigSummary, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, tenant_id, provider_name, config, config_encrypted, is_default, created_at
         FROM tenant_providers WHERE tenant_id = ?
         ORDER BY provider_name ASC, created_at ASC`, tenantID,
	)
	if err != nil {
		return nil, fmt.Errorf("list provider configs: %w", err)
	}
	defer rows.Close()

	summaries := make([]domain.ProviderConfigSummary, 0)
	for rows.Next() {
		var c domain.TenantProviderConfig
		var rawConfig []byte
		var encrypted []byte
		if err := rows.Scan(&c.ID, &c.TenantID, &c.Provider, &rawConfig, &encrypted, &c.IsDefault, &c.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan provider config: %w", err)
		}
		if err := r.decryptConfig(&c, rawConfig, encrypted); err != nil {
			return nil, fmt.Errorf("decrypt provider config: %w", err)
		}
		summaries = append(summaries, maskProviderConfig(c))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list provider configs rows: %w", err)
	}
	return summaries, nil
}

func (r *TenantRepo) GetProviderConfig(ctx context.Context, tenantID, providerName string) (*domain.TenantProviderConfig, error) {
	var c domain.TenantProviderConfig
	var rawConfig []byte
	var encrypted []byte
	err := r.db.QueryRowContext(ctx,
		`SELECT id, tenant_id, provider_name, config, config_encrypted, is_default, created_at
         FROM tenant_providers
         WHERE tenant_id = ? AND provider_name = ?
         ORDER BY is_default DESC, created_at ASC
         LIMIT 1`, tenantID, providerName,
	).Scan(&c.ID, &c.TenantID, &c.Provider, &rawConfig, &encrypted, &c.IsDefault, &c.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, repository.ErrProviderConfigNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get provider config: %w", err)
	}
	if err := r.decryptConfig(&c, rawConfig, encrypted); err != nil {
		return nil, fmt.Errorf("decrypt provider config: %w", err)
	}
	return &c, nil
}

func (r *TenantRepo) UpsertProviderConfig(ctx context.Context, tenantID, providerName string, input domain.ProviderConfigInput) (*domain.ProviderConfigSummary, error) {
	if len(r.encryptionKey) != 32 {
		return nil, repository.ErrEncryptionKeyUnavailable
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin provider upsert: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var existingID string
	var rawConfig []byte
	var encrypted []byte
	var isDefault bool
	var createdAt time.Time
	err = tx.QueryRowContext(ctx,
		`SELECT id, config, config_encrypted, is_default, created_at
         FROM tenant_providers
         WHERE tenant_id = ? AND provider_name = ?
         ORDER BY is_default DESC, created_at ASC
         LIMIT 1
         FOR UPDATE`, tenantID, providerName,
	).Scan(&existingID, &rawConfig, &encrypted, &isDefault, &createdAt)

	found := true
	if errors.Is(err, sql.ErrNoRows) {
		found = false
	} else if err != nil {
		return nil, fmt.Errorf("select provider config for update: %w", err)
	}

	var cfg domain.ProviderConfig
	if found {
		existing := domain.TenantProviderConfig{
			ID:        existingID,
			TenantID:  tenantID,
			Provider:  providerName,
			IsDefault: isDefault,
			CreatedAt: createdAt,
		}
		if err := r.decryptConfig(&existing, rawConfig, encrypted); err != nil {
			return nil, fmt.Errorf("decrypt existing provider config: %w", err)
		}
		cfg = existing.Config
	}

	if input.APIKey != "" {
		cfg.APIKey = input.APIKey
	}
	if cfg.APIKey == "" {
		return nil, repository.ErrProviderAPIKeyRequired
	}
	cfg.FromEmail = input.FromEmail
	cfg.FromName = input.FromName

	plaintext, err := json.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("marshal provider config: %w", err)
	}
	ciphertext, err := crypto.Encrypt(plaintext, r.encryptionKey)
	if err != nil {
		return nil, fmt.Errorf("encrypt provider config: %w", err)
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE tenant_providers SET is_default = 0
         WHERE tenant_id = ? AND provider_name <> ? AND is_default = 1`,
		tenantID, providerName,
	); err != nil {
		return nil, fmt.Errorf("clear default providers: %w", err)
	}

	if found {
		if _, err := tx.ExecContext(ctx,
			`UPDATE tenant_providers
             SET config = JSON_OBJECT(), config_encrypted = ?, is_default = 1
             WHERE id = ? AND tenant_id = ?`,
			ciphertext, existingID, tenantID,
		); err != nil {
			return nil, fmt.Errorf("update provider config: %w", err)
		}
	} else {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO tenant_providers
                (id, tenant_id, provider_name, config, config_encrypted, is_default)
             VALUES (?, ?, ?, JSON_OBJECT(), ?, 1)`,
			uuid.NewString(), tenantID, providerName, ciphertext,
		); err != nil {
			return nil, fmt.Errorf("insert provider config: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit provider upsert: %w", err)
	}

	summary := &domain.ProviderConfigSummary{
		Provider:         providerName,
		APIKeyConfigured: true,
		APIKeyLast4:      apiKeyLast4(cfg.APIKey),
		FromEmail:        cfg.FromEmail,
		FromName:         cfg.FromName,
	}
	return summary, nil
}

func maskProviderConfig(c domain.TenantProviderConfig) domain.ProviderConfigSummary {
	return domain.ProviderConfigSummary{
		Provider:         c.Provider,
		APIKeyConfigured: c.Config.APIKey != "",
		APIKeyLast4:      apiKeyLast4(c.Config.APIKey),
		FromEmail:        c.Config.FromEmail,
		FromName:         c.Config.FromName,
	}
}

func apiKeyLast4(key string) string {
	if len(key) <= 4 {
		return ""
	}
	return key[len(key)-4:]
}
