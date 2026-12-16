# PLAN.md — Social Media Distribution Microservice (`service-distribution`)

**Berdasarkan:** `PRD.md` & `MASTER_PLAN.md`  
**Versi:** 1.0.0  
**Tanggal:** 22 November 2026  
**Prinsip Arsitektur:** Clean Architecture Berlapis (`domain → adapters → handler`), konsisten 100% dengan `service-cms-core` dan `service-clipping`, memisahkan 2 binary (`cmd/api` & `cmd/worker`) dalam 1 repositori.

---

## 1. Prinsip Arsitektur & Layering

```mermaid
flowchart TD
    subgraph Handler["Handler Layer (internal/handler)"]
        HTTP["HTTP API (Fiber port 8082)\nOAuth, Accounts, Publications, Health, Docs"]
        WorkerHandler["Worker Consumers (Asynq)\npublish:execute, publish:schedule, token:refresh"]
    end

    subgraph Domain["Domain Layer (internal/domain)"]
        DA["domain/account\nSocialAccount, Platform, OAuthState, Repository"]
        DP["domain/publication\nPublication, PublicationTarget, Log, Repository"]
        DPub["domain/publisher\nPublisher Interface, UploadOptions, PublishResult"]
    end

    subgraph Adapters["Adapters Layer (internal/adapters)"]
        PG["adapters/postgres\npgx/v5 Pool, AccountRepo, PublicationRepo"]
        Crypto["adapters/crypto\nAES-256-GCM Token Encryption, HMAC Webhook Signer"]
        Queue["adapters/queue\nAsynq Client & Server (Redis DB 2)"]
        Storage["adapters/storage\nMinIO / Cloudflare R2 Streaming Client"]
        YT["adapters/publisher/youtube\nYouTube Data API v3 Client (Resumable Upload)"]
        Meta["adapters/publisher/meta\nMeta Graph API (FB & IG Reels)"]
        TikTok["adapters/publisher/tiktok\nTikTok Content Posting API"]
        WH["adapters/webhook\nHMAC Callback Notifier to service-cms-core"]
    end

    Handler --> Domain
    Adapters --> Domain
    Handler --> Adapters
```

1. **Strict Layering (`depguard` enforced):**
   - `internal/domain/**`: Logika domain murni, state machine publikasi, interface repository dan publisher. Nol dependensi ke `fiber`, `pgx`, `asynq`, `minio-go`, `google.golang.org`, dll.
   - `internal/adapters/**`: Implementasi teknis I/O konkret (PostgreSQL via pgx v5, Redis Queue via Asynq, Enkripsi AES-256-GCM, S3 download stream, Social Media API clients).
   - `internal/handler/**`: Routing Fiber HTTP (API), middleware JWT & workspace resolution, dan task handler worker (Asynq).
2. **Pemisahan Binary:**
   - `cmd/api`: Server HTTP Fiber (port `8082`), melayani request OAuth, manajemen akun, penjadwalan publikasi, dan monitoring.
   - `cmd/worker`: Consumer Asynq untuk menjalankan proses berat (streaming upload video ke YouTube/Meta/TikTok dan auto-refresh token).
3. **Zero-Trust Token Vault:**
   - Seluruh token (`access_token` dan `refresh_token`) dienkripsi menggunakan **AES-256-GCM** dengan kunci rahasia 32-byte (`ENCRYPTION_MASTER_KEY`).
   - Browser klien tidak pernah melihat token biner maupun plaintext.
4. **Isolasi Workspace & Multi-Tenancy:**
   - Setiap akun sosial dan publikasi terikat ketat dengan `workspace_id`. Tidak ada kebocoran akun antar workspace.

---

## 2. Struktur Folder Repositori

```text
service-distribution/
├── .github/
│   └── workflows/
│       └── ci-release.yml           # Test, lint, build, Docker build & push GHCR
├── cmd/
│   ├── api/
│   │   └── main.go                  # Entrypoint HTTP API Server (port 8082)
│   └── worker/
│       └── main.go                  # Entrypoint Asynq Background Worker
├── docker/
│   ├── Dockerfile.api               # Multi-stage Alpine container untuk API
│   └── Dockerfile.worker            # Multi-stage Alpine container untuk Worker
├── docs/
│   ├── DECISIONS.md                 # Architecture Decision Records (ADR)
│   └── api-spec.yaml                # OpenAPI 3.0.3 Contract
├── internal/
│   ├── config/
│   │   ├── config.go                # Envconfig struct validator
│   │   └── config_test.go
│   ├── domain/
│   │   ├── account/                 # SocialAccount, Platform, AccountStatus, Repository
│   │   ├── publication/             # Publication, Target, Log, Status State Machine, Repository
│   │   └── publisher/               # Interface Publisher, UploadRequest, PublishResult
│   ├── adapters/
│   │   ├── crypto/                  # AES-256-GCM encrypt/decrypt, HMAC signer
│   │   ├── postgres/                # pgx/v5 Pool & implementasi Repository
│   │   ├── queue/                   # Asynq client & worker setup (Redis DB 2)
│   │   ├── storage/                 # MinIO / Cloudflare R2 streaming client
│   │   ├── webhook/                 # HMAC Callback Notifier ke service-cms-core
│   │   └── publisher/
│   │       ├── factory.go           # PublisherFactory (Platform -> Publisher)
│   │       ├── youtube/             # YouTube Data API v3 OAuth & Resumable Upload
│   │       ├── meta/                # Meta Graph API (Instagram & Facebook Reels)
│   │       └── tiktok/              # TikTok Content Posting API
│   ├── handler/
│   │   ├── http/
│   │   │   ├── app.go               # Fiber App setup & global error handler
│   │   │   ├── routes.go            # Route registration
│   │   │   ├── oauth_handler.go     # GET /oauth/:platform/auth-url & callback
│   │   │   ├── account_handler.go   # CRUD Social Accounts
│   │   │   ├── publication_handler.go # Create, List, Detail, Retry, Cancel Publication
│   │   │   ├── health_handler.go    # GET /health
│   │   │   ├── docs_handler.go      # GET /docs & /docs/spec
│   │   │   └── middleware/
│   │   │       ├── auth.go          # JWT Bearer verification & workspace resolver
│   │   │       ├── logger.go        # HTTP request logging
│   │   │       └── ratelimit.go     # Rate limiting
│   │   └── worker/
│   │       ├── publish_task_handler.go # Eksekusi publish:execute
│   │       └── refresh_token_handler.go# Eksekusi token:refresh
│   └── pkg/
│       └── logger/                  # log/slog structured logger
├── migrations/
│   ├── 000001_create_social_accounts.up.sql
│   ├── 000001_create_social_accounts.down.sql
│   ├── 000002_create_publications.up.sql
│   ├── 000002_create_publications.down.sql
│   ├── 000003_create_publication_targets.up.sql
│   ├── 000003_create_publication_targets.down.sql
│   ├── 000004_create_publication_logs.up.sql
│   ├── 000004_create_publication_logs.down.sql
│   ├── 000005_create_oauth_states.up.sql
│   └── 000005_create_oauth_states.down.sql
├── test/
│   └── integration/                 # Integration test suite
├── CHANGELOG.md
├── CONVENTIONS.md
├── Makefile
├── PLAN.md
├── PRD.md
├── README.md
└── TASKS.md
```

---

## 3. Skema Database Global (`distribution_db`), ERD & Relasi

```mermaid
erDiagram
    SOCIAL_ACCOUNTS ||--o{ PUBLICATION_TARGETS : "1:N (has many targets)"
    PUBLICATIONS ||--|{ PUBLICATION_TARGETS : "1:N (has many targets)"
    PUBLICATION_TARGETS ||--o{ PUBLICATION_LOGS : "1:N (has audit logs)"
    OAUTH_STATES

    SOCIAL_ACCOUNTS {
        uuid id PK
        uuid workspace_id "Index, Tenant Isolation"
        text platform "YOUTUBE | FACEBOOK | INSTAGRAM | TIKTOK"
        text platform_account_id "Channel ID / Page ID / Open ID"
        text account_name "Display Name / Handle"
        text avatar_url "Profile picture URL"
        bytea access_token_enc "AES-256-GCM Encrypted"
        bytea refresh_token_enc "AES-256-GCM Encrypted"
        timestamptz token_expires_at "Token expiration timestamp"
        text[] scopes "OAuth Granted Scopes"
        text status "CONNECTED | EXPIRED | REVOKED"
        timestamptz created_at
        timestamptz updated_at
    }

    PUBLICATIONS {
        uuid id PK
        uuid workspace_id "Index"
        uuid clip_id "Logical reference to cms_db.clips.id"
        text title "Global post title"
        text description "Global post caption/description"
        text[] hashtags "Tags array"
        timestamptz scheduled_at "Nullable: NULL = Publish Now"
        text status "DRAFT | SCHEDULED | PROCESSING | COMPLETED | FAILED | PARTIALLY_FAILED"
        timestamptz created_at
        timestamptz updated_at
    }

    PUBLICATION_TARGETS {
        uuid id PK
        uuid publication_id FK "ON DELETE CASCADE"
        uuid social_account_id FK "ON DELETE RESTRICT"
        text platform "YOUTUBE | FACEBOOK | INSTAGRAM | TIKTOK"
        jsonb platform_specific_config "Platform-specific settings (privacy, tags, category)"
        text status "PENDING | UPLOADING | PROCESSING | PUBLISHED | FAILED"
        text platform_post_id "External Video ID"
        text platform_post_url "Public URL (e.g. youtube.com/shorts/...)"
        text error_message "Failure explanation"
        int retry_count "Default 0"
        timestamptz published_at
        timestamptz created_at
        timestamptz updated_at
    }

    PUBLICATION_LOGS {
        uuid id PK
        uuid publication_target_id FK "ON DELETE CASCADE"
        text level "INFO | WARN | ERROR"
        text message "Log message"
        jsonb metadata "Debug details / HTTP status code"
        timestamptz created_at
    }

    OAUTH_STATES {
        uuid id PK
        uuid workspace_id "Index"
        text platform "YOUTUBE | FACEBOOK | INSTAGRAM | TIKTOK"
        text state_token UK "CSRF protection token"
        text code_verifier "PKCE code verifier"
        text redirect_url "Frontend destination after OAuth"
        timestamptz expires_at "TTL 10 minutes"
        timestamptz created_at
    }
```

### Matriks Relasi & Kardinalitas

| Entitas Asal | Relasi | Entitas Tujuan | Kardinalitas | Aturan `ON DELETE` | Penjelasan |
| :--- | :---: | :--- | :---: | :---: | :--- |
| `PUBLICATIONS` | memiliki | `PUBLICATION_TARGETS` | 1 : N | `CASCADE` | Menghapus publikasi otomatis menghapus seluruh target posting terkait. |
| `SOCIAL_ACCOUNTS`| menjadi target | `PUBLICATION_TARGETS` | 1 : N | `RESTRICT` | Akun sosial media tidak dapat dihapus jika masih ada target posting aktif. |
| `PUBLICATION_TARGETS` | memiliki | `PUBLICATION_LOGS` | 1 : N | `CASCADE` | Menghapus target posting otomatis membersihkan riwayat log eksekusinya. |
| `OAUTH_STATES` | terisolasi | - | Standalone | - | State token sementara untuk CSRF protection flow OAuth 2.0 (TTL 10 menit). |

### Indeks & Constraint Database

1. **`social_accounts`:**
   - UNIQUE Constraint: `UNIQUE (workspace_id, platform, platform_account_id)` (Mencegah duplikasi channel/akun yang sama dalam 1 workspace).
   - Index: `idx_social_accounts_ws_platform ON social_accounts (workspace_id, platform)`.
   - Index: `idx_social_accounts_token_exp ON social_accounts (token_expires_at) WHERE status = 'CONNECTED'` (Untuk background worker auto-refresh token).
2. **`publications`:**
   - Index: `idx_publications_ws_status ON publications (workspace_id, status)`.
   - Index: `idx_publications_scheduled ON publications (scheduled_at) WHERE status = 'SCHEDULED'`.
   - Index: `idx_publications_clip_id ON publications (clip_id)`.
3. **`publication_targets`:**
   - Index: `idx_pub_targets_pub_id ON publication_targets (publication_id)`.
   - Index: `idx_pub_targets_account_id ON publication_targets (social_account_id)`.
   - Index: `idx_pub_targets_status ON publication_targets (status)`.
4. **`oauth_states`:**
   - UNIQUE: `UNIQUE (state_token)`.
   - Index: `idx_oauth_states_expires ON oauth_states (expires_at)`.

---

## 4. State Machine Publikasi

```mermaid
stateDiagram-v2
    [*] --> DRAFT : Create publication draft
    DRAFT --> SCHEDULED : Set scheduled_at (Future)
    DRAFT --> PROCESSING : Publish Now (Immediate)
    SCHEDULED --> PROCESSING : Worker triggers at scheduled_at

    state PROCESSING {
        [*] --> PENDING_TARGETS
        PENDING_TARGETS --> UPLOADING : Stream S3 -> Platform
        UPLOADING --> TARGET_PROCESSING : Platform encoding
        TARGET_PROCESSING --> PUBLISHED : Platform post active
        UPLOADING --> TARGET_FAILED : Error transient / auth
        TARGET_PROCESSING --> TARGET_FAILED : Render error
        TARGET_FAILED --> UPLOADING : Retry (Max 3)
    }

    PROCESSING --> COMPLETED : All targets PUBLISHED
    PROCESSING --> PARTIALLY_FAILED : Some targets PUBLISHED, some FAILED
    PROCESSING --> FAILED : All targets FAILED

    SCHEDULED --> CANCELLED : User cancels before schedule
    CANCELLED --> [*]
    COMPLETED --> [*]
    PARTIALLY_FAILED --> [*]
    FAILED --> [*]
```

---

## 5. Variabel Lingkungan (`.env`)

```bash
# Server Configuration
API_PORT=8082
API_ENV=development
API_PUBLIC_BASE_URL=http://localhost:8000/api/distribution

# Database PostgreSQL (distribution_db)
DATABASE_URL=postgres://clipuser:clippass@localhost:15432/distribution_db?sslmode=disable

# Redis Queue (Asynq - Redis DB 2)
REDIS_ADDR=localhost:16379
REDIS_DB=2
WORKER_CONCURRENCY=5

# Security & Encryption Vault
JWT_SECRET=dev-jwt-secret-change-me-32bytes-min
ENCRYPTION_MASTER_KEY=0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
CMS_WEBHOOK_URL=http://localhost:8081/api/v1/webhooks/distribution
DISTRIBUTION_WEBHOOK_SECRET=dev-webhook-secret-change-me

# Object Storage (MinIO Dev / Cloudflare R2 Prod)
STORAGE_ENDPOINT=localhost:19000
STORAGE_ACCESS_KEY=minioadmin
STORAGE_SECRET_KEY=minioadmin
STORAGE_BUCKET_CLIPS=clips
STORAGE_USE_SSL=false

# 1. Google / YouTube OAuth & Data API v3
GOOGLE_CLIENT_ID=your-google-client-id.apps.googleusercontent.com
GOOGLE_CLIENT_SECRET=your-google-client-secret
GOOGLE_REDIRECT_URI=http://localhost:8000/api/distribution/v1/oauth/youtube/callback

# 2. Meta (Facebook & Instagram) Graph API
META_APP_ID=your-meta-app-id
META_APP_SECRET=your-meta-app-secret
META_REDIRECT_URI=http://localhost:8000/api/distribution/v1/oauth/meta/callback

# 3. TikTok Content Posting API
TIKTOK_CLIENT_KEY=your-tiktok-client-key
TIKTOK_CLIENT_SECRET=your-tiktok-client-secret
TIKTOK_REDIRECT_URI=http://localhost:8000/api/distribution/v1/oauth/tiktok/callback

# Documentation Swagger
DOCS_SPEC_PATH=docs/api-spec.yaml
DOCS_USERNAME=admin
DOCS_PASSWORD=docs-change-me
```

---

## 6. Breakdown Modul Implementasi (`M1`..`M12`)

1. **`M1: Scaffolding, Config & Logger`:**
   - Inisialisasi Go module `github.com/DidinSalahudin/service-distribution`, `internal/config`, `internal/pkg/logger`.
2. **`M2: Database Migrations & Entities`:**
   - Migrasi SQL 000001–000005 (`social_accounts`, `publications`, `publication_targets`, `publication_logs`, `oauth_states`).
   - Domain entity & repository interface.
3. **`M3: Cryptography & Security Vault`:**
   - Enkripsi/dekripsi AES-256-GCM dengan nonce acak 12-byte.
   - HMAC-SHA256 signer untuk webhook callback.
4. **`M4: Storage Streaming Adapter`:**
   - MinIO / S3 adapter yang mendukung `io.ReadCloser` streaming download video klip.
5. **`M5: PostgreSQL Repositories`:**
   - Implementasi pgx v5 repository dengan transaksi database untuk `AccountRepo` dan `PublicationRepo`.
6. **`M6: YouTube Publisher & OAuth Adapter`:**
   - OAuth 2.0 flow Google (Auth URL, Code Exchange, Token Refresh).
   - YouTube Data API v3 resumable chunked video uploader (Shorts autodetection).
7. **`M7: Meta & TikTok Publishers (Extensible Interface)`:**
   - Interface `publisher.Publisher` seragam untuk Meta & TikTok.
8. **`M8: Asynq Queue & Worker Pipeline`:**
   - Setup Asynq task dispatcher dan task handler (`publish:execute`, `publish:schedule`, `token:refresh`).
9. **`M9: HTTP API & Middleware`:**
   - Fiber app, auth middleware (JWT + workspace ID), OAuth routes, Accounts routes, Publications routes.
10. **`M10: Webhook Callback Notifier`:**
    - Kirim status hasil publikasi ke `service-cms-core`.
11. **`M11: Unit & Integration Testing`:**
    - 100% test pass untuk domain, crypto, repo, handler mock, dan live Postgres.
12. **`M12: Quality Gate, Docker & CI/CD`:**
    - `golangci-lint` (0 issue), multi-stage Dockerfile, GitHub Actions workflow `.github/workflows/ci-release.yml`.
