# CHANGELOG — `service-distribution`

Dokumentasi perubahan versi pada microservice distribusi dan penjadwalan multi-platform `service-distribution`.

---

## [Unreleased] - 2026-11-22

### Added
- **Paket Dokumentasi & Spesifikasi Teknis Lengkap (Fase 3):**
  - `PRD.md`: Kebutuhan bisnis, persona pengguna, arsitektur alur kerja, use cases, batasan, dan risiko mitigasi.
  - `PLAN.md`: Arsitektur Clean Architecture berlapis, skema database lengkap (`distribution_db`), ERD Mermaid, matriks kardinalitas & relasi, aturan `ON DELETE`, indeks, breakdown modul implementasi (`M1`–`M12`), dan daftar variabel lingkungan.
  - `CONVENTIONS.md`: Aturan layering ketat `depguard`, konvensi struktur error/response HTTP seragam, aturan keamanan token vault AES-256-GCM, dan penamaan queue Asynq.
  - `TASKS.md`: Rincian tugas teknis bertahap bernomor (`D001`–`D027`) lengkap dengan kriteria penerimaan (Acceptance Criteria).
  - `docs/DECISIONS.md`: Catatan keputusan arsitektural (ADR-001 s/d ADR-005).
  - `docs/api-spec.yaml`: Kontrak antarmuka OpenAPI 3.0.3 lengkap untuk OAuth, Social Accounts, dan Publications.
  - `README.md`: Panduan pengembangan lokal dan operasional service.
- **Implementasi Database & Storage:**
  - Migrasi skema database `distribution_db` (000001–000005) PostgreSQL 16.
  - Repository `AccountRepository` dan `PublicationRepository` dengan pgx/v5.
  - Crypto vault AES-256-GCM dan HMAC-SHA256 signature generator.
  - S3 / MinIO storage adapter dengan streaming video langsung tanpa membebani RAM.
- **Multi-Platform Publisher Adapters:**
  - YouTube Data API v3 publisher dengan resumable chunked streaming upload & deteksi Shorts (`#shorts`).
  - Meta Graph API publisher (Facebook Page & Instagram Reels) dengan OAuth token exchange.
  - TikTok Content Posting API publisher dengan direct post & upload initialization.
  - `PublisherFactory` untuk resolusi publisher dinamis berdasar platform.
- **Queue & Background Worker Pipeline:**
  - Asynq dispatcher & worker server (Redis DB 2) dengan queue prioritas `critical`, `default`, dan `low`.
  - Task handler `publish:execute` dan `publish:schedule` dengan status state machine & audit log.
  - Task handler `token:refresh` & periodic sweeper untuk auto-refresh token yang kedaluwarsa < 10 menit.
- **HTTP Handlers & Middleware:**
  - JWT HS256 auth middleware dengan proteksi multi-tenant `workspace_id`.
  - Rate limiter memory sliding window.
  - OAuth handlers (`GET /auth-url`, `GET /callback`), Accounts handlers (CRUD), Publications handlers (CRUD, retry, cancel).
  - Healthcheck handler (`/health`) & Swagger UI docs (`/docs`).
  - Webhook callback notifier dengan tanda tangan HMAC `X-Distribution-Signature` ke `service-cms-core`.
- **Packaging & CI:**
  - Multi-stage Dockerfiles (`Dockerfile.api` dan `Dockerfile.worker`).
  - GitHub Actions CI workflow (`ci-release.yml`).
