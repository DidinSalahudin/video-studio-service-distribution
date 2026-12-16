# TASKS.md — Task Breakdown & Checklist: `service-distribution`

**Referensi:** `PRD.md`, `PLAN.md`, `CONVENTIONS.md`, `docs/api-spec.yaml`  
**Status Eksekusi:** Tahap Perencanaan Fase 3

---

## M1 — Inisialisasi Project, Config & Logging

- [x] **D001** — Inisialisasi Go Module `github.com/DidinSalahudin/service-distribution` dan konfigurasi environment.
  - File: `go.mod`, `internal/config/config.go`, `internal/config/config_test.go`, `.env.example`.
  - AC: Mendukung parsing seluruh env var di `PLAN.md §5` dengan validasi wajib (`DATABASE_URL`, `REDIS_ADDR`, `ENCRYPTION_MASTER_KEY`, dll.), unit test 100% pass.
- [x] **D002** — Implementasi Structured JSON Logger (`log/slog`).
  - File: `internal/pkg/logger/logger.go`.
  - AC: Format JSON dengan level log terkonfigurasi, context logging (request_id, workspace_id).

---

## M2 — Database Migrations & Domain Entities

- [x] **D003** — Pembuatan skema migrasi SQL PostgreSQL untuk `distribution_db`.
  - File:
    - `migrations/000001_create_social_accounts.up.sql` / `.down.sql`
    - `migrations/000002_create_publications.up.sql` / `.down.sql`
    - `migrations/000003_create_publication_targets.up.sql` / `.down.sql`
    - `migrations/000004_create_publication_logs.up.sql` / `.down.sql`
    - `migrations/000005_create_oauth_states.up.sql` / `.down.sql`
  - AC: Sintaks migrasi valid, indeks dan constraint sesuai `PLAN.md §3`, berhasil diaplikasikan ke live database `distribution_db`.
- [x] **D004** — Implementasi Domain Entity `domain/account`.
  - File: `internal/domain/account/entity.go`, `internal/domain/account/repository.go`, `internal/domain/account/entity_test.go`.
  - AC: Struct `SocialAccount`, `OAuthState`, tipe `Platform`, `AccountStatus`, dan interface `AccountRepository`. Bebas dari dependensi framework/driver eksternal. 100% test pass.
- [x] **D005** — Implementasi Domain Entity `domain/publication`.
  - File: `internal/domain/publication/entity.go`, `internal/domain/publication/repository.go`, `internal/domain/publication/entity_test.go`.
  - AC: Struct `Publication`, `PublicationTarget`, `PublicationLog`, state transitions (`DRAFT`, `SCHEDULED`, `PROCESSING`, `COMPLETED`, `FAILED`, `PARTIALLY_FAILED`), dan interface `PublicationRepository`. 100% test pass.

---

## M3 — Cryptography Vault & Security

- [x] **D006** — Implementasi AES-256-GCM Token Encryption & Decryption.
  - File: `internal/adapters/crypto/aes_gcm.go`, `internal/adapters/crypto/aes_gcm_test.go`.
  - AC: Enkripsi dan dekripsi token aman menggunakan nonce acak 12-byte, otentikasi tag 16-byte, unit test verifikasi enkripsi-dekripsi bolak-balik 100% pass.
- [x] **D007** — Implementasi HMAC-SHA256 Signer untuk Webhook Callback.
  - File: `internal/adapters/crypto/hmac.go`, `internal/adapters/crypto/aes_gcm_test.go`.
  - AC: Menghasilkan signature hex string yang valid untuk otentikasi webhook antar-service. 100% test pass.

---

## M4 — Storage Streaming Adapter

- [x] **D008** — Implementasi S3 / MinIO Streaming Client.
  - File: `internal/adapters/storage/s3_storage.go`, `internal/adapters/storage/s3_storage_test.go`.
  - AC: Mendukung `GetObjectStream(ctx, bucket, key) (io.ReadCloser, int64, string, error)` untuk streaming video langsung dari MinIO/R2 ke publisher tanpa buffering seluruh file di RAM.

---

## M5 — PostgreSQL Repositories (pgx/v5)

- [x] **D009** — Implementasi `AccountRepository` dengan PostgreSQL pgx v5.
  - File: `internal/adapters/postgres/account_repository.go`, `test/integration/postgres_test.go`.
  - AC: Operasi CRUD `social_accounts` (Save, GetByID, ListByWorkspace, Delete) dan `oauth_states` (SaveState, ValidateAndConsumeState) dengan transaksi aman. Teruji live di `distribution_db`.
- [x] **D010** — Implementasi `PublicationRepository` dengan PostgreSQL pgx v5.
  - File: `internal/adapters/postgres/publication_repository.go`, `test/integration/postgres_test.go`.
  - AC: Operasi CRUD `publications`, `publication_targets`, dan `publication_logs`, update status atomik per target, filtering status. Teruji live di `distribution_db`.

---

## M6 — YouTube Publisher & OAuth 2.0 Engine

- [x] **D011** — Implementasi Google / YouTube OAuth 2.0 Flow.
  - File: `internal/adapters/publisher/youtube/oauth.go`, `internal/adapters/publisher/youtube/oauth_test.go`.
  - AC: Pembuatan Auth URL Google Consent (`youtube.upload`, `youtube.readonly`), penukaran auth code menjadi token, dan auto-refresh token via Google Token Endpoint.
- [x] **D012** — Implementasi YouTube Resumable Video Uploader (Shorts & Video).
  - File: `internal/adapters/publisher/youtube/uploader.go`, `internal/adapters/publisher/youtube/uploader_test.go`.
  - AC: Upload video resumable via YouTube Data API v3 (`videos.insert`), otomatis set format Shorts jika rasio 9:16 dan durasi <= 180s, mengembalikan video ID dan URL (`https://youtube.com/shorts/{id}`).

---

## M7 — Meta & TikTok Publisher Interfaces & Stubs

- [x] **D013** — Implementasi Meta Graph API Publisher (Facebook & Instagram Reels).
  - File: `internal/adapters/publisher/meta/publisher.go`, `internal/adapters/publisher/meta/publisher_test.go`.
  - AC: OAuth token exchange, Facebook Page / Instagram Business account discovery, Reels video upload session.
- [x] **D014** — Implementasi TikTok Content Posting API Publisher.
  - File: `internal/adapters/publisher/tiktok/publisher.go`, `internal/adapters/publisher/tiktok/publisher_test.go`.
  - AC: TikTok OAuth code exchange, Direct Post upload & Creator Inbox draft flow.
- [x] **D015** — Implementasi `PublisherFactory`.
  - File: `internal/adapters/publisher/factory.go`.
  - AC: Menghasilkan instance `domain/publisher.Publisher` berdasarkan platform (`YOUTUBE`, `FACEBOOK`, `INSTAGRAM`, `TIKTOK`).

---

## M8 — Queue & Asynq Worker Pipeline

- [x] **D016** — Setup Asynq Task Dispatcher & Worker Server (Redis DB 2).
  - File: `internal/adapters/queue/asynq_client.go`, `internal/adapters/queue/asynq_server.go`.
  - AC: Inisialisasi client pengirim task dan server consumer worker dengan concurrency terkontrol.
- [x] **D017** — Implementasi Task Handler `publish:execute` dan `publish:schedule`.
  - File: `internal/handler/worker/publish_task_handler.go`, `internal/handler/worker/publish_task_handler_test.go`.
  - AC: Worker memproses antrean, streaming video dari storage, upload ke platform via publisher adapter, update status target ke DB, rekam audit log ke `publication_logs`.
- [x] **D018** — Implementasi Task Handler `token:refresh`.
  - File: `internal/handler/worker/token_refresh_handler.go`.
  - AC: Proactive worker memperbarui access token yang masa berlakunya tinggal < 10 menit.

---

## M9 — Fiber HTTP API Handlers & Middleware

- [x] **D019** — Implementasi Middleware Auth, Workspace Resolution, Logger & Rate Limiter.
  - File: `internal/handler/http/middleware/auth.go`, `internal/handler/http/middleware/ratelimit.go`.
  - AC: Memverifikasi JWT HS256, mengekstrak `workspace_id`, mengembalikan 401/403 jika tidak valid.
- [x] **D020** — Implementasi OAuth HTTP Handlers.
  - File: `internal/handler/http/oauth_handler.go`, `internal/handler/http/oauth_handler_test.go`.
  - AC: `GET /api/v1/oauth/:platform/auth-url` dan `GET /api/v1/oauth/:platform/callback`.
- [x] **D021** — Implementasi Social Accounts HTTP Handlers.
  - File: `internal/handler/http/account_handler.go`, `internal/handler/http/account_handler_test.go`.
  - AC: `GET /api/v1/accounts`, `GET /api/v1/accounts/:id`, `DELETE /api/v1/accounts/:id`.
- [x] **D022** — Implementasi Publications HTTP Handlers.
  - File: `internal/handler/http/publication_handler.go`, `internal/handler/http/publication_handler_test.go`.
  - AC: `POST /api/v1/publications`, `GET /api/v1/publications`, `GET /api/v1/publications/:id`, `POST /api/v1/publications/:id/retry`, `DELETE /api/v1/publications/:id`.
- [x] **D023** — Implementasi Healthcheck & Swagger Docs Handlers.
  - File: `internal/handler/http/health_handler.go`, `internal/handler/http/docs_handler.go`.
  - AC: `GET /api/v1/health` (mengecek DB, Redis, Queue), `GET /docs` dan `GET /docs/spec`.

---

## M10 — Webhook Callback Notifier ke `service-cms-core`

- [x] **D024** — Implementasi Webhook Client Notifier.
  - File: `internal/adapters/webhook/notifier.go`, `internal/adapters/webhook/notifier_test.go`.
  - AC: Mengirim status publikasi selesai/gagal ke `service-cms-core` dengan signature HMAC `X-Distribution-Signature`.

---

## M11 — Quality Gate, Testing & Docker Containerization

- [x] **D025** — Pembuatan Unit & Integration Tests.
  - AC: Seluruh unit test domain, adapters, dan handler lulus 100% (`go test ./...`).
- [x] **D026** — Linter & Static Analysis.
  - AC: `golangci-lint run ./...` lulus dengan 0 warning / 0 issue.
- [x] **D027** — Multi-Stage Dockerfile & GitHub Actions Workflow.
  - File: `docker/Dockerfile.api`, `docker/Dockerfile.worker`, `.github/workflows/ci-release.yml`.
  - AC: Binary terkompilasi bersih, image Docker Alpine berukuran ringan (< 50 MB), pipeline CI tervalidasi.
