# Notification Service Reliability & Security Hardening Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Menghilangkan duplikasi pengiriman, membatasi retry/request storm, menegakkan rate limit + brute-force protection, dan mengamankan webhook/tenant scoping tanpa menambah infrastruktur baru (tetap MySQL 8 + NATS JetStream).

**Architecture:** Tambahkan idempotency table, outbox claim/lease atomik, pemisahan jalur NATS enqueue-only dari HTTP sync, rate limiter MySQL, verifikasi signature SendGrid, dan query status yang tenant-scoped. Semua perubahan additive dan dapat di-rollout bertahap.

**Tech Stack:** Go 1.26, Fiber v2, MySQL 8, NATS JetStream, `database/sql` + `go-sql-driver/mysql`.

**Spec:** Dokumen ini, diturunkan dari analisis failure mode tanggal 2026-12-17.

## Global Constraints

- Tidak menambah layanan infrastruktur baru; rate limit/idempotency memakai MySQL yang sudah ada.
- Migration bersifat additive/idempotent; jangan drop kolom/tabel lama sebelum satu rilis penuh.
- `make test-cover` tetap >= 80% dengan `MYSQL_TEST_DSN`; test ber-DB memakai `-p 1`.
- Bitbucket Pipelines tetap tanpa aksi DB; integrasi MySQL hanya lokal + GitHub Actions.
- API contract lama dipertahankan kecuali disebut eksplisit di task.
- Semua key/env baru punya default aman dan terdokumentasi di README.

## Review Focus

- Dua instance worker mengambil outbox yang sama saat lease belum/telah expired.
- Request duplikat dengan key sama tetapi body berbeda; key sama saat request pertama masih in-flight.
- NATS redelivery setelah Ack gagal/crash tidak boleh membuat outbox/pengiriman kedua.
- Provider timeout setelah email benar-benar terkirim tidak boleh memicu loop duplikat tanpa batas.
- Webhook palsu/stale/replay dan tenant A membaca status message milik tenant B.
- Rate limiter salah membatasi tenant lain atau meloloskan brute force saat window berganti.
- Kegagalan MySQL pada rate limiter: perilaku fail-open/fail-closed harus eksplisit dan teruji.

---

## Task 1: Migration plumbing + skema reliability

**Files:**
- Create: `migrations/002_reliability.sql`
- Modify: `internal/testutil/mysqltest/mysqltest.go`
- Modify: `Makefile`, `docker-compose.yml`

**Schema baru:**
```sql
CREATE TABLE IF NOT EXISTS idempotency_keys (
  tenant_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  idempotency_key VARCHAR(255) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  request_hash CHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  status VARCHAR(20) NOT NULL,              -- in_progress | completed
  response_json JSON NULL,
  outbox_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NULL,
  expires_at DATETIME(6) NOT NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6)
    ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (tenant_id, idempotency_key),
  KEY idx_idempotency_expires (expires_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
```
Tambahkan `outbox.locked_by VARCHAR(64) NULL`, `outbox.locked_until DATETIME(6) NULL`, dan index `(status, next_retry_at, locked_until)` secara kondisional lewat `information_schema` + prepared statement (MySQL 8 tidak punya `ADD COLUMN IF NOT EXISTS`).

- [ ] Ubah `mysqltest.applySchema` membaca semua `migrations/*.sql` urut nama dan menjalankannya.
- [ ] Ubah compose mount direktori `./migrations:/docker-entrypoint-initdb.d:ro`; Makefile `db-migrate` loop semua file urut nama.
- [ ] Test: migration dijalankan dua kali tetap sukses; seed tidak duplikat; kolom `locked_by/locked_until` ada.
- [ ] Test: `make db-migrate` pada volume existing menambah kolom tanpa error.

## Task 2: Idempotency repository

**Files:**
- Create: `internal/repository/mysql/idempotency.go`, `idempotency_test.go`
- Modify: `internal/repository/interfaces.go`, `internal/domain/`

**Interfaces:**
```go
type IdempotencyStatus string // in_progress | completed

type IdempotencyRecord struct {
    TenantID     string
    Key          string
    RequestHash  string
    Status       IdempotencyStatus
    ResponseJSON []byte
    OutboxID     string
    ExpiresAt    time.Time
}

type IdempotencyRepository interface {
    Claim(ctx context.Context, tenantID, key, requestHash string, expiresAt time.Time) (*IdempotencyRecord, bool, error)
    Complete(ctx context.Context, tenantID, key string, outboxID string, responseJSON []byte) error
    Release(ctx context.Context, tenantID, key string) error
    DeleteExpired(ctx context.Context, now time.Time, limit int) (int64, error)
}
```
`Claim` mengembalikan `(existing, claimed, nil)`; `claimed=true` hanya untuk pemilik baru. Gunakan transaksi + `INSERT IGNORE` / `SELECT ... FOR UPDATE`; record expired boleh diambil alih.

- [ ] Test: claim pertama `claimed=true`; claim kedua `claimed=false` dengan status `in_progress`.
- [ ] Test: key sama + hash berbeda mengembalikan record lama (pemanggil memetakan ke 409).
- [ ] Test: 2 goroutine claim bersamaan → hanya satu `claimed=true`.
- [ ] Test: record expired bisa di-claim ulang; `Complete` menyimpan `outbox_id` dan `response_json`.
- [ ] Test: `DeleteExpired` menghapus hanya record kedaluwarsa.

## Task 3: Engine enqueue/send split + idempotency di intake

**Files:**
- Modify: `internal/engine/engine.go`, `internal/intake/intake.go`, `internal/api/handler.go`, `internal/api/intake_http.go`
- Modify: `internal/domain/`, `pkg/errs/errors.go` (tambah `ErrConflict`)

**Desain:**
- `Engine.Enqueue(ctx, email) (*domain.Outbox, error)`: insert outbox `pending`, tanpa panggil provider. Dipakai jalur NATS.
- `Engine.Send(ctx, email) (*SendResult, error)`: Enqueue + deliver sinkron (kontrak `/api/v1/send` tetap).
- `SendResult` mendapatkan `OutboxID` dan tetap mengembalikan hasil parsial saat provider gagal.
- `Processor.Process(ctx, apiKey, idempotencyKey, body)` untuk HTTP sync; `Processor.Enqueue(...)` untuk NATS. Key diambil dari argumen/header/body; jika kosong, perilaku lama (tanpa dedup) atau wajib via config.
- Alur idempotency: hash `sha256(rawBody)`; `Claim`; hash beda → `ErrConflict`/409; `completed` → kembalikan response tersimpan tanpa kirim; jika `in_progress` → 409; sukses/gagal provider → `Complete` dengan `outbox_id` + response; error sebelum outbox dibuat → `Release`.
- Untuk NATS: sukses enqueue → Ack; duplikat completed → Ack; error DB/claim → Nak.

- [ ] Test: request sama 2x → 1 outbox, 1 panggilan provider, response identik.
- [ ] Test: key sama body beda → 409; key sama in-flight → 409.
- [ ] Test: dua request bersamaan key sama → hanya satu outbox.
- [ ] Test: NATS redelivery key sama → tidak menambah outbox.
- [ ] Test: provider gagal → outbox retrying tetap 1, duplicate request mengembalikan hasil/error tersimpan.

## Task 4: Outbox claim/lease atomik + worker

**Files:**
- Modify: `internal/repository/interfaces.go`, `internal/repository/mysql/outbox.go`, `internal/worker/worker.go`, `internal/engine/engine.go`
- Modify tests: `outbox_test.go`, `engine/*_test.go`, `worker_test.go`

**Interfaces:**
```go
ClaimForRetry(ctx context.Context, workerID string, limit int, now time.Time, lease time.Duration) ([]domain.Outbox, error)
UpdateStatusClaimed(ctx context.Context, id, workerID string, status domain.OutboxStatus, lastErr string) error
IncrementRetryClaimed(ctx context.Context, id, workerID string, nextRetryAt time.Time, lastErr string) error
```
Klaim atomik: `UPDATE outbox SET locked_by=?, locked_until=?, updated_at=UTC_TIMESTAMP(6) WHERE status IN ('pending','retrying') AND (next_retry_at IS NULL OR next_retry_at <= ?) AND (locked_until IS NULL OR locked_until < ?) ORDER BY next_retry_at IS NULL DESC, next_retry_at ASC LIMIT ?`; lalu `SELECT ... WHERE locked_by=? AND locked_until=?` (atau token unik per claim).
Worker membuat `workerID` unik (hostname+uuid); lease default 5 menit (opsi `WithLease`); `RetryOutbox(ctx, workerID, outbox)`. Update selalu menyertakan `AND locked_by=?`; lease expired boleh diambil worker lain.

- [ ] Test: dua worker claim bersamaan → tiap row hanya diklaim satu worker.
- [ ] Test: lease expired bisa diambil alih; worker lama gagal update (tidak menimpa status).
- [ ] Test: row pending (dari enqueue) ikut diproses; retrying due diproses; future/sent/failed tidak.
- [ ] Test: failure retry memakai backoff + jitter; max retries → failed; lock dibersihkan.
- [ ] Test race: `go test -race` untuk worker + repo.

## Task 5: NATS consumer semantics

**Files:**
- Modify: `internal/natsjs/consumer.go`, `cmd/server/main.go`, tests
- Modify: `internal/intake/intake.go` (method `Enqueue`)

- Handler NATS menerima `apiKey`, `idempotencyKey` (header `Idempotency-Key`), `body`.
- Jalankan handler dengan context timeout 25 detik (di bawah `AckWait` 30 detik); cancel setelah selesai.
- Sukses enqueue → Ack; error permanen (`ErrUnauthorized`, `ErrInvalidPayload`, `ErrConflict`) → Term + log; error transient sebelum outbox tersimpan → Nak.
- Tidak ada panggilan provider di jalur NATS; worker yang memiliki retry, sehingga tidak ada double retry NATS + outbox.

- [ ] Test: handler menerima idempotency key dari header.
- [ ] Test: duplicate message key sama → Ack, tidak ada outbox baru.
- [ ] Test: error invalid payload → Term; error DB transient → Nak; success → Ack.
- [ ] Test: context timeout membatalkan handler.

## Task 6: Rate limiting, brute-force protection, backpressure

**Files:**
- Create: `migrations/003_security.sql`, `internal/ratelimit/` (interface + MySQL impl), `internal/api/ratelimit.go`
- Modify: `internal/config/config.go`, `internal/api/router.go`, `internal/worker/worker.go`, `internal/provider/sendgrid.go`, `internal/engine/engine.go`

**Schema:**
```sql
CREATE TABLE IF NOT EXISTS rate_limits (
  bucket VARCHAR(255) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  window_start DATETIME(6) NOT NULL,
  count INT NOT NULL,
  PRIMARY KEY (bucket)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
```
**Config/env default:**
- `RATE_LIMIT_PER_MINUTE=120` per tenant API key (HTTP `/api/v1/*` + `/v1/notifications`).
- `AUTH_FAILURE_LIMIT=20` per IP per `AUTH_FAILURE_WINDOW=5m`.
- `HTTP_READ_TIMEOUT=10s`, `HTTP_WRITE_TIMEOUT=30s`, `HTTP_BODY_LIMIT=1MB`.
- `WORKER_CONCURRENCY=4`.

**Perilaku:**
- Middleware rate limit mengembalikan `429` JSON + `Retry-After`; bucket per tenant (`tenant_id`) dan per IP untuk auth failure.
- Auth failure: cek blokir IP sebelum lookup API key; increment saat response 401/403; reset/log saat sukses. Jangan log API key lengkap.
- MySQL limiter error: fail-open + log error (ketersediaan) — kecuali auth failure counter; keputusan ini diuji.
- Worker memakai semaphore untuk memproses batch paralel terbatas; test concurrency.
- SendGrid 400/429: provider mengembalikan typed `RateLimitError{RetryAfter}`; engine memakai `next_retry_at` lebih panjang + jitter.

- [ ] Test: limiter mengizinkan N request lalu 429; window baru reset; bucket tenant berbeda independen.
- [ ] Test: 2 goroutine concurrent limit atomik (tidak melebihi N).
- [ ] Test: auth gagal N kali → 429; sukses di IP lain tidak terblokir.
- [ ] Test: body melebihi limit → 413; timeout config terpasang.
- [ ] Test: worker concurrency tidak melebihi batas dan tetap memproses semua row.
- [ ] Test: provider 429 menghasilkan `RateLimitError` dan retry delay sesuai.

## Task 7: Webhook signature + tenant scoping

**Files:**
- Modify: `internal/api/handler.go`, `internal/api/health.go` (jika perlu), `internal/repository/interfaces.go`, `internal/repository/mysql/emaillog.go`, `internal/api/router.go`
- Modify: `internal/config/config.go`, `README.md`, docs/flow

**Desain:**
- Verifikasi signature SendGrid di `POST /webhooks/sendgrid`:
  - Header `X-Twilio-Email-Event-Webhook-Signature` dan `X-Twilio-Email-Event-Webhook-Timestamp`.
  - Pesan signed = `timestamp + rawBody`; ECDSA P-256 SHA-256 (`ecdsa.VerifyASN1`), public key dari env PEM `SENDGRID_WEBHOOK_PUBLIC_KEY`.
  - Tolak timestamp > 5 menit (replay), signature kosong/invalid → 401.
  - Env kosong: hanya izinkan jika `APP_ENV=dev` (warning); selain itu fail-closed `503`/`401`.
- Tenant scoping:
  - `EmailLogRepository.FindByMessageID(ctx, tenantID, messageID)`; `GetStatus` mengambil tenant dari context; tenant lain → 404.
  - Webhook tetap update berdasarkan `message_id` (tidak ada tenant di payload SendGrid), tetapi dilindungi signature; raw event idempotent.
- Test:
  - Generate ECDSA key di test; sign payload valid → 200; signature salah/absent/stale → 401.
  - Tenant A tidak bisa GET status message tenant B.
  - Webhook valid mengubah status; webhook event unknown tetap 200.

## Task 8: API key hashing/rotation (P2, additive)

**Files:**
- Create: `migrations/004_api_keys.sql`, `internal/repository/mysql/apikey.go`
- Modify: `internal/repository/interfaces.go`, `internal/repository/mysql/tenant.go`, `internal/testutil/mysqltest`

**Schema:**
```sql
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
```
- Lookup: `sha256(rawKey)` hex → join `tenant_api_keys` + `tenants`; tolak `revoked_at IS NOT NULL` atau `expires_at < now`.
- Backfill key lama dari `tenants.api_key` (hash) saat migration; pertahankan kolom lama sementara untuk rollback, lalu drop di rilis berikutnya.
- Test: key valid login; revoked/expired ditolak; hash tidak menyimpan plaintext; backfill idempotent.

## Task 9: Observability, docs, rollout

**Files:**
- Modify: `README.md`, `docs/flow/*`, `docs/adr/0004-0006-*.md` (status Proposed → Accepted), `Makefile`, `.github/workflows/ci.yml`

- Log terstruktur: `idempotency duplicate/conflict`, `rate_limited`, `auth_failed`, `webhook_rejected`, `outbox_claimed`, `nats_ack/nak/term`.
- Tambah coverage test untuk semua branch baru; `make test-cover` tetap >= 80%.
- Tambah `make test-race` dan test konkurensi untuk klaim/rate limit.
- Rollout: deploy migration additive → deploy app dengan flag default aman (`RATE_LIMIT_ENABLED=true`, `WEBHOOK_SIGNATURE_REQUIRED=true` di prod) → aktifkan hashing key → drop kolom lama setelah stabil.
- Rollback: migration additive tidak memutus kode lama; feature flag mematikan rate limit/signature check jika insiden.

## Rencana Pengujian Lengkap

### Prinsip dan lingkungan

- **Unit test** tidak boleh butuh MySQL/NATS; gunakan fake/stub di package test.
- **Integration test** memakai MySQL 8 nyata via `MYSQL_TEST_DSN`; jalankan dengan `-p 1` agar package tidak berebut `mock_msg_id`/fixture.
- **NATS integration test** memakai NATS JetStream nyata via `NATS_TEST_URL` (lokal: `docker compose up -d nats`; port host `4223`). Test wajib skip dengan jelas jika env kosong.
- **E2E** memakai compose (MySQL + MailHog + NATS) dan memeriksa DB, MailHog API, serta status/webhook.
- Test data: tenant ID unik per test, cleanup via `t.Cleanup`, hindari message id global yang sama antar test; schema test memakai lock `GET_LOCK` yang sudah ada.
- Jalankan setiap test baru minimal: normal, `-race`, dan untuk test konkurensi `-count=10` untuk mendeteksi flake.

### Matriks pengujian per area

| Area | Level | Kasus wajib |
|---|---|---|
| Idempotency | Integration HTTP + DB | key sama/body sama 2x → 1 outbox, 1 provider call, response sama; key sama/body beda → 409; key in-flight → 409; 2 goroutine key sama → hanya 1 claim; key expired → boleh kirim baru; tenant berbeda key sama → independen; key kosong → perilaku lama |
| Idempotency NATS | Integration NATS + DB | publish 2x dengan `Idempotency-Key` sama → hanya 1 outbox; redelivery setelah Ack gagal → tidak menambah outbox; duplicate completed → Ack |
| Outbox claim/lease | Integration MySQL | 2 worker paralel tidak pernah claim row sama; lease expired bisa diambil alih; worker lama ditolak saat update; pending + retrying due diproses; future/sent/failed tidak; max retries → failed; lock dibersihkan |
| Worker retry | Unit + Integration | backoff 30s/5m/1h dengan jitter dalam batas; batch limit; concurrency tidak melebihi `WORKER_CONCURRENCY`; error provider tidak menghentikan row lain; context cancel menghentikan worker |
| NATS consumer | Unit + Integration NATS | ack sukses; Term untuk `ErrUnauthorized`/`ErrInvalidPayload`; Nak untuk DB/transient; handler timeout membatalkan proses; `Consume` berhenti saat ctx cancel; `EnsureStream` sukses/error; reconnect tidak membuat consumer mati |
| Rate limit | Unit + Integration MySQL | N request diizinkan, N+1 → 429 + `Retry-After`; window baru reset; bucket tenant A tidak memblokir tenant B; bucket IP berbeda independen; concurrent request atomik; DB error sesuai keputusan fail-open |
| Brute force | Integration HTTP | N auth gagal dari IP yang sama → 429; IP lain tetap bisa; sukses tidak menambah counter; header `X-API-Key` tidak pernah muncul di log; API key revoked/expired ditolak |
| Webhook signature | Unit + Integration HTTP | signature valid → 200; signature salah/absent/tampered → 401; timestamp >5 menit → 401; public key kosong: dev allow dengan warning, prod fail-closed; event tidak dikenal tetap 200; update error non-fatal |
| Tenant scoping | Integration HTTP + DB | tenant A `GET /api/v1/emails/:id` untuk message tenant B → 404; message sendiri → 200; webhook valid tetap mengubah status yang benar |
| Provider | Unit | Mock/SMTP/SendGrid existing; SendGrid 429 → typed `RateLimitError` + `Retry-After`; timeout/transport error; fallback response body |
| Migration | Integration MySQL | DB kosong apply semua `migrations/*.sql`; DB existing upgrade menambah kolom/tabel tanpa error; apply ulang idempotent; seed tidak duplikat; constraint/index ada; data lama tetap terbaca |
| API key hashing | Integration MySQL | hash lookup benar; key revoked/expired ditolak; plaintext tidak dipakai setelah backfill; backfill idempotent; rotasi dua key aktif |
| Regression | Unit + Integration + Race | seluruh test lama tetap lulus; coverage >= 80%; `go vet`; `go build`; tidak ada race |

### Failure injection dan load/soak

- Hentikan MySQL saat request berjalan: endpoint mengembalikan 5xx yang benar, tidak panic, health menjadi `unavailable`, rate limiter mengikuti keputusan fail-open.
- Hentikan NATS saat consumer berjalan: consumer reconnect, pesan di stream tetap ada dan diproses setelah NATS kembali; test manual/otomatis dengan env `NATS_TEST_URL`.
- Simulasikan provider timeout setelah email diterima: pastikan outbox retry tetap terbatas dan idempotency mencegah duplikasi request baru.
- Kill worker di tengah proses (atau set lease pendek): worker lain mengambil alih setelah lease expired.
- Load test ringan (tool eksternal opsional seperti `hey`/`vegeta`, tidak ditambahkan ke dependensi):
  - 100 request bersamaan dengan `Idempotency-Key` sama → 1 outbox.
  - 500 request unik → rate limit bekerja, DB pool tidak habis, worker tidak macet.
  - Catat p95 latency, jumlah 429, jumlah retry, panjang backlog outbox, dan jumlah pengiriman duplikat (harus 0 untuk request ber-idempotency key sama).

### File test yang direncanakan

- `internal/repository/mysql/idempotency_test.go`
- `internal/repository/mysql/outbox_claim_test.go`
- `internal/repository/mysql/apikey_test.go`
- `internal/engine/idempotency_integration_test.go`
- `internal/worker/concurrency_test.go`
- `internal/natsjs/integration_test.go` (gated `NATS_TEST_URL`)
- `internal/ratelimit/limiter_test.go` + `internal/repository/mysql/ratelimit_test.go`
- `internal/api/ratelimit_test.go`
- `internal/api/webhook_signature_test.go`
- `internal/api/tenant_scope_test.go`
- `scripts/e2e.sh` atau target `make e2e`

### Gate CI dan definisi selesai pengujian

```bash
make test                      # unit, tanpa DB
make test-integration          # MySQL, -p 1
make test-nats                 # NATS JetStream (NATS_TEST_URL), -p 1
make test-race                 # MySQL, -p 1
make test-cover                # DB, coverage minimum 80%
go vet ./...
go build ./...
```

- GitHub Actions: service MySQL 8 + NATS JetStream (`docker run -d -p 4222:4222 nats:2.10-alpine -js` atau service yang setara); jalankan unit, integration, NATS, race, coverage, build. E2E compose dapat dijalankan sebagai job terpisah atau checklist rilis.
- Bitbucket Pipelines tetap hanya unit/vet/build tanpa aksi DB/NATS.
- Semua test konkurensi/lease harus lulus `-count=10`; test baru harus meningkatkan atau mempertahankan coverage >= 80%.

## ADR yang Menyertai Perbaikan

Tiga ADR sudah dibuat sebagai draft `Proposed` dan menjadi bagian dari deliverable:

- `docs/adr/0004-idempotency-outbox-delivery-semantics.md` — idempotency key, enqueue-only NATS, lease/claim outbox, batas semantik at-least-once.
- `docs/adr/0005-rate-limiting-api-key-hardening.md` — rate limiter MySQL, proteksi brute force, timeout/body limit, worker concurrency, API key hashing/rotation.
- `docs/adr/0006-webhook-signature-tenant-isolation.md` — verifikasi signature SendGrid, fail-closed di production, tenant-scoped status.

Saat implementasi tiap task:
- [ ] Review ADR terkait dan ubah status `Proposed` → `Accepted` setelah keputusan dikonfirmasi.
- [ ] Catat keputusan default final (angka rate limit, TTL idempotency, format public key) di ADR masing-masing.
- [ ] Update `README.md` dan `docs/flow/*` agar konsisten dengan ADR.
- [ ] Jika implementasi berubah dari rencana, update ADR pada PR yang sama; jangan biarkan ADR usang.

## Urutan Eksekusi

1. Task 1–2 (skema + repository idempotency)
2. Task 3 (engine/intake) + test
3. Task 4–5 (outbox claim + NATS)
4. Task 6 (rate limit/brute force/backpressure)
5. Task 7 (webhook + tenant scoping)
6. Task 8 (API key hashing) — bisa menyusul di PR terpisah
7. Task 9 (observability/docs/rollout)

## Verifikasi Akhir

```bash
make test
make test-integration
make test-race
make test-cover
go vet ./...
go build ./...

# E2E wajib:
# 1. kirim request sama 2x dengan Idempotency-Key sama -> hanya 1 outbox
# 2. jalankan 2 worker/instance -> tidak ada pengiriman ganda
# 3. webhook signature invalid -> 401; valid -> status berubah
# 4. tenant A GET status message tenant B -> 404
# 5. brute force auth -> 429 setelah N percobaan
# 6. rate limit tenant -> 429, tenant lain tetap lolos
```

## Keputusan yang Perlu Dikonfirmasi Sebelum Implementasi

- Apakah `Idempotency-Key` wajib untuk `/v1/notifications` (breaking untuk klien lama) atau opsional dulu?
- Apakah `/v1/notifications` HTTP tetap sync seperti sekarang, atau ikut enqueue-only?
- Berapa default rate limit final per tenant?
- Apakah API key hashing/rotation masuk PR yang sama atau PR terpisah setelah reliability selesai?
