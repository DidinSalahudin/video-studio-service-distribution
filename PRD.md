# PRD.md — Social Media Distribution Microservice (`service-distribution`)

**Versi:** 1.0.0  
**Tanggal:** 22 November 2026  
**Status:** DRAFT Disetujui — Fondasi Fase 3  
**Penulis:** Team Lead & Solution Architect  
**Repositori Terkait:** `infra`, `service-cms-core`, `web-dashboard`, `service-clipping`

---

## 1. Executive Summary

`service-distribution` adalah microservice backend berbasis Go + Fiber + Asynq yang bertanggung jawab atas **orkestrasi multi-platform publishing dan scheduling** konten video klip vertikal (9:16 Shorts/Reels/TikTok) ke jejaring media sosial eksternal:
1. **YouTube Data API v3** (YouTube Shorts & regular video upload)
2. **Meta Graph API** (Instagram Reels & Facebook Reels)
3. **TikTok Content Posting API** (Direct Post & Creator Inbox Draft)

Service ini mengisolasi seluruh kompleksitas OAuth 2.0 flow, enkripsi token sensitif *at rest*, auto-refresh access token, resumable chunked video upload, penjadwalan terdistribusi, serta pelacakan status log per target sosial media.

---

## 2. Sasaran Bisnis & Metrik Sukses

- **Otomatisasi Distribusi Satu Pintu:** Kreator hanya perlu mengunggah 1 video podcast dan memotong segmen di Video Studio CMS, lalu menerbitkannya ke 3–4 platform sosial media sekaligus dalam 1 klik.
- **Keamanan Token Tingkat Tinggi (Zero-Leak):** Seluruh `access_token` dan `refresh_token` disimpan terenkripsi menggunakan **AES-256-GCM** dengan nonce unik 12-byte. Token tidak pernah dikirim kembali ke browser klien.
- **Resiliensi Pengiriman (Fault Tolerance):** Kegagalan posting pada satu platform (misal Instagram rate-limit) tidak membatalkan atau mengganggu publikasi di platform lain (misal YouTube Shorts). Mendukung auto-retry bertahap dengan exponential backoff.
- **Akurasi Jadwal (Time Accuracy):** Penjadwalan posting via `asynq.ProcessAt` dengan toleransi delay < 5 detik dari target waktu yang ditentukan pengguna.

---

## 3. Personas & Use Cases

### Persona
- **Kreator Konten / Podcaster:** Ingin memperluas jangkauan konten pendek secara konsisten setiap hari tanpa perlu membuka aplikasi YouTube, Instagram, dan TikTok satu per satu.
- **Social Media Manager / Admin Studio:** Mengelola multiple channel/akun sosial media milik brand/agensi dalam workspace terpisah, menyusun antrean konten terjadwal (*Content Calendar*).

### Use Cases Utama
1. **UC-01 (OAuth Connection):** Pengguna menghubungkan channel YouTube, akun Facebook/Instagram, atau TikTok ke workspace Video Studio via standar OAuth 2.0.
2. **UC-02 (Publish Now):** Pengguna memilih klip 9:16 dari CMS, memilih platform target, mengisi judul/deskripsi/tag, dan langsung menerbitkannya saat itu juga.
3. **UC-03 (Schedule Post):** Pengguna menjadwalkan publikasi klip pada tanggal dan jam tertentu di masa depan.
4. **UC-04 (Token Auto-Refresh):** Worker secara otomatis mendeteksi access token yang akan kedaluwarsa (< 10 menit) dan merefresh token menggunakan refresh token yang tersimpan di DB.
5. **UC-05 (Multi-Target Status Tracking & Retry):** Pengguna memantau progres upload/publishing tiap platform (`PENDING`, `UPLOADING`, `PROCESSING`, `PUBLISHED`, `FAILED`) dan dapat memicu retry manual untuk target yang gagal.

---

## 4. Alur Kerja Sistem (System Workflow)

```mermaid
sequenceDiagram
    autonumber
    actor Creator as Creator / Dashboard UI
    participant Web as web-dashboard
    participant DistAPI as service-distribution (API :8082)
    participant DB as PostgreSQL (distribution_db)
    participant Redis as Redis Queue (DB 2)
    participant Worker as service-distribution (Worker)
    participant S3 as MinIO / Cloudflare R2
    participant YT as YouTube Data API v3
    participant Meta as Meta Graph API (IG/FB)
    participant CMS as service-cms-core (:8081)

    %% 1. OAuth Flow
    Note over Creator,YT: Alur 1: OAuth 2.0 Connect Account
    Creator->>Web: Klik "Hubungkan YouTube"
    Web->>DistAPI: GET /api/v1/oauth/youtube/auth-url
    DistAPI->>DB: Simpan state_token + code_verifier (PKCE)
    DistAPI-->>Web: Return auth_url (Google Consent Screen)
    Web-->>Creator: Redirect ke Google OAuth
    Creator->>YT: Setujui izin (Scopes: upload, readonly)
    YT-->>Web: Redirect callback (/api/v1/oauth/youtube/callback?code=...)
    Web->>DistAPI: Handle callback code
    DistAPI->>YT: Exchange code -> access_token + refresh_token
    DistAPI->>DistAPI: Enkripsi tokens via AES-256-GCM
    DistAPI->>DB: INSERT INTO social_accounts
    DistAPI-->>Web: Redirect kembali ke /accounts (Connected)

    %% 2. Publish Flow
    Note over Creator,CMS: Alur 2: Publish / Schedule Clip
    Creator->>Web: Buat Publikasi (Klip 9:16 -> YouTube + Instagram)
    Web->>DistAPI: POST /api/v1/publications (clip_id, targets, scheduled_at)
    DistAPI->>DB: INSERT INTO publications & publication_targets
    alt Publish Langsung (scheduled_at == null)
        DistAPI->>Redis: Enqueue Task publish:execute (Delay: 0s)
    else Terjadwal (scheduled_at != null)
        DistAPI->>Redis: Enqueue Task publish:execute (ProcessAt: scheduled_at)
    end
    DistAPI-->>Web: 202 Accepted (publication_id, status: SCHEDULED/PENDING)

    %% 3. Worker Execution
    Note over Worker,CMS: Alur 3: Worker Processing
    Redis->>Worker: Consume Task publish:execute (target_id)
    Worker->>DB: Ambil target detail & decrypted token akun
    Worker->>Worker: Cek masa berlaku token (Auto-refresh jika perlu)
    Worker->>DB: UPDATE target status = UPLOADING
    Worker->>S3: Download video klip MP4 (atau stream)
    Worker->>YT: Resumable chunk upload (Shorts format)
    YT-->>Worker: Upload sukses (video_id, watch_url)
    Worker->>DB: UPDATE target status = PUBLISHED, platform_post_url
    Worker->>DistAPI: Cek apakah seluruh target selesai
    DistAPI->>DB: UPDATE publication status = COMPLETED / PARTIALLY_FAILED
    Worker-->>CMS: Webhook callback (status publikasi klip)
```

---

## 5. Kebutuhan Fungsional (Functional Requirements)

### FR-01: OAuth 2.0 & Token Vault
- Mendukung OAuth 2.0 authorization code flow untuk:
  - Google / YouTube Data API v3 (`youtube.upload`, `youtube.readonly`)
  - Meta Graph API (`pages_show_list`, `instagram_basic`, `instagram_content_publish`, `pages_read_engagement`, `pages_manage_posts`)
  - TikTok Content Posting API (`video.upload`, `video.publish`, `user.info.basic`)
- Penyimpanan token wajib terenkripsi menggunakan **AES-256-GCM** dengan salt/key dari env var `ENCRYPTION_MASTER_KEY` (32 bytes).
- Mendukung auto-refresh access token proaktif saat token tersisa waktu < 10 menit sebelum kedaluwarsa.
- Kemampuan mencabut (*revoke*) koneksi akun sosial media dan menghapus token dari database.

### FR-02: Manajemen Publikasi (Composer & Scheduling)
- Mendukung publikasi instan (*Publish Now*) maupun terjadwal (*Schedule Later*).
- Setiap publikasi dapat memiliki multiple `targets` (mis. 1 YouTube Shorts + 1 Instagram Reels).
- Kustomisasi spesifik platform:
  - YouTube: Privacy (`public`, `unlisted`, `private`), Category ID, Made for Kids flag, Tags.
  - Instagram/Facebook Reels: Cover offset frame, share to feed toggle.
  - TikTok: Privacy level (`PUBLIC_TO_EVERYONE`, `MUTUAL_FOLLOW_FRIENDS`, `SELF_ONLY`), allow comments, allow duet, allow stitch.

### FR-03: Publishing Engine & Worker Pipeline
- Menggunakan Redis Queue (`asynq`) pada database terisolasi (Redis DB `2`).
- Worker mengambil file video klip dari MinIO / Cloudflare R2 secara streaming (atau buffer lokal sementara) untuk menghemat RAM VPS.
- Resumable chunk upload untuk file video besar agar tahan gangguan jaringan.
- Logging terperinci pada tabel `publication_logs` (`INFO`, `WARN`, `ERROR`) untuk audit trail dan kemudahan debugging.
- Mekanisme retry otomatis hingga 3 kali dengan exponential backoff untuk error transient (5xx, network timeout).

### FR-04: Integrasi Webhook ke `service-cms-core`
- Mengirim callback HTTP POST ke `service-cms-core` saat status publikasi berubah menjadi `PUBLISHED` atau `FAILED`.
- Menandatangani payload webhook dengan HMAC-SHA256 signature (`X-Distribution-Signature`).

---

## 6. Kebutuhan Non-Fungsional (Non-Functional Requirements)

1. **Efisiensi Memori (Low Footprint):**
   - Memory usage target API: < 50 MB RAM.
   - Memory usage target Worker saat streaming upload: < 150 MB RAM (menggunakan I/O streaming `io.Reader` tanpa memuat seluruh biner video ke memori).
2. **Keamanan:**
   - Isolasi multi-tenant: setiap entitas wajib berelasi dengan `workspace_id`.
   - Sanitasi input dan proteksi CSRF pada OAuth state token (disimpan dengan TTL 10 menit di DB/Redis).
   - Rate limit protektif pada endpoint publik.
3. **Observabilitas & Logging:**
   - Structured JSON logging (`log/slog`) dengan penyertaan `workspace_id`, `publication_id`, `platform`.
   - Endpoint `/api/v1/health` dengan rincian status PostgreSQL, Redis, dan token scheduler.
   - Dokumentasi interaktif Swagger UI `/docs` dan OpenAPI spec `/docs/spec`.

---

## 7. Batasan & Risiko (Constraints & Risks)

| Risiko | Dampak | Mitigasi |
| :--- | :--- | :--- |
| **Batas Kuota YouTube Data API** | Kuota harian default YouTube adalah 10.000 unit. 1 video upload memakan 1.600 unit (~6 video/hari). | Validasi kuota, sediakan instruksi penambahan kuota di Google Cloud Console, implementasi antrean cerdas. |
| **Meta & TikTok Redirect URI HTTPS Publik** | Meta dan TikTok menolak Redirect URI non-HTTPS / `localhost`. | Di lingkungan lokal dev gunakan Caddy Auto-HTTPS atau Cloudflare Tunnel / Ngrok. Di production menggunakan domain resmi dengan Caddy Auto-SSL. |
| **Token Kedaluwarsa Permanen / Revoke oleh User** | Publikasi terjadwal gagal karena akun tidak lagi memiliki izin. | Tandai status akun menjadi `EXPIRED` atau `REVOKED`, rekam log yang jelas, dan kirim notifikasi ke user via webhook/UI. |
