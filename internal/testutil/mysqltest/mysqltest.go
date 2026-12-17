package mysqltest

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"ngo-notification/internal/crypto"
	"ngo-notification/internal/domain"
	mysqlrepo "ngo-notification/internal/repository/mysql"
)

var (
	schemaOnce sync.Once
	schemaErr  error
)

func Open(t testing.TB) *sql.DB {
	t.Helper()

	dsn := os.Getenv("MYSQL_TEST_DSN")
	if dsn == "" {
		t.Skip("MYSQL_TEST_DSN not set; skipping MySQL integration test")
	}

	db, err := mysqlrepo.Connect(withTestParams(dsn))
	if err != nil {
		t.Fatalf("connect MySQL: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})

	ApplySchema(t, db)

	return db
}

func ApplySchema(t testing.TB, db *sql.DB) {
	t.Helper()

	schemaOnce.Do(func() {
		schemaErr = applySchema(db)
	})
	if schemaErr != nil {
		t.Fatalf("apply migration: %v", schemaErr)
	}
}

func ApplySchemaAlways(t testing.TB, db *sql.DB) {
	t.Helper()

	if err := applySchema(db); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
}

func applySchema(db *sql.DB) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	var got sql.NullInt64
	if err := conn.QueryRowContext(ctx, "SELECT GET_LOCK('ngo_notification_test_schema', 30)").Scan(&got); err != nil {
		return err
	}
	if !got.Valid || got.Int64 != 1 {
		return sql.ErrConnDone
	}
	defer func() {
		_, _ = conn.ExecContext(ctx, "SELECT RELEASE_LOCK('ngo_notification_test_schema')")
	}()

	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return sql.ErrNoRows
	}
	root := filepath.Join(filepath.Dir(file), "..", "..", "..")
	entries, err := os.ReadDir(filepath.Join(root, "migrations"))
	if err != nil {
		return err
	}
	var schema strings.Builder
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(root, "migrations", entry.Name()))
		if err != nil {
			return err
		}
		schema.Write(raw)
		schema.WriteString("\n")
	}

	_, err = conn.ExecContext(ctx, schema.String())
	return err
}

func HashAPIKey(apiKey string) string {
	return crypto.HashAPIKey(apiKey)
}

func CreateTenant(t testing.TB, db *sql.DB, active bool) domain.Tenant {
	t.Helper()

	id := uuid.NewString()
	apiKey := "test-" + uuid.NewString()
	name := "Test " + id[:8]
	keyHash := crypto.HashAPIKey(apiKey)

	if _, err := db.Exec(
		`INSERT INTO tenants (id, name, api_key, is_active) VALUES (?, ?, ?, ?)`,
		id, name, keyHash, active,
	); err != nil {
		t.Fatalf("insert tenant: %v", err)
	}
	if _, err := db.Exec(
		`INSERT INTO tenant_api_keys (id, tenant_id, key_hash, label) VALUES (?, ?, ?, ?)`,
		uuid.NewString(), id, keyHash, "test",
	); err != nil {
		t.Fatalf("insert tenant api key: %v", err)
	}

	t.Cleanup(func() {
		DeleteTenant(t, db, id)
	})

	return domain.Tenant{
		ID:       id,
		Name:     name,
		APIKey:   apiKey,
		IsActive: active,
	}
}

func CreateProvider(t testing.TB, db *sql.DB, tenantID, providerName, configJSON string, encrypted []byte, isDefault bool) string {
	t.Helper()

	id := uuid.NewString()
	var encryptedValue any
	if encrypted != nil {
		encryptedValue = encrypted
	}

	if _, err := db.Exec(
		`INSERT INTO tenant_providers
			(id, tenant_id, provider_name, config, config_encrypted, is_default)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		id, tenantID, providerName, configJSON, encryptedValue, isDefault,
	); err != nil {
		t.Fatalf("insert tenant provider: %v", err)
	}

	return id
}

func DeleteTenant(t testing.TB, db *sql.DB, tenantID string) {
	t.Helper()

	queries := []string{
		`DELETE FROM idempotency_keys WHERE tenant_id = ?`,
		`DELETE FROM email_logs WHERE tenant_id = ?`,
		`DELETE FROM outbox WHERE tenant_id = ?`,
		`DELETE FROM tenant_providers WHERE tenant_id = ?`,
		`DELETE FROM tenant_api_keys WHERE tenant_id = ?`,
		`DELETE FROM tenants WHERE id = ?`,
	}
	for _, query := range queries {
		if _, err := db.Exec(query, tenantID); err != nil {
			t.Errorf("cleanup tenant %s: %v", tenantID, err)
		}
	}
}

func withTestParams(dsn string) string {
	params := []string{
		"parseTime=true",
		"loc=UTC",
		"timeTruncate=1us",
		"tinyInt1IsBool=true",
		"multiStatements=true",
		"time_zone=%27%2B00%3A00%27",
	}

	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	for _, param := range params {
		key := strings.SplitN(param, "=", 2)[0] + "="
		if !strings.Contains(dsn, key) {
			dsn += sep + param
			sep = "&"
		}
	}

	return dsn
}
