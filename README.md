# Social Media Distribution Microservice (`service-distribution`)

Microservice backend berbasis **Go + Fiber + Asynq + PostgreSQL** untuk mengelola koneksi OAuth 2.0 akun sosial media, enkripsi token sensitif *at rest*, dan orkestrasi penerbitan video pendek vertikal (YouTube Shorts, Facebook Reels, Instagram Reels, TikTok) secara instan maupun terjadwal.

---

## 1. Fitur Utama

- **OAuth 2.0 Token Vault:** Otentikasi channel/akun kreator dengan penyimpanan `access_token` dan `refresh_token` terenkripsi menggunakan **AES-256-GCM** (Zero-Leakage ke browser klien).
- **Proactive Token Auto-Refresh:** Worker secara otomatis memperbarui access token yang mendekati kedaluwarsa (< 10 menit).
- **Multi-Platform Publishing Engine:**
  - **YouTube Data API v3:** Resumable chunked upload dengan deteksi otomatis format Shorts (vertikal 9:16).
  - **Meta Graph API:** Instagram Reels & Facebook Reels video upload.
  - **TikTok Content Posting API:** Direct Post & Creator Inbox draft.
- **Distributed Scheduling (`asynq`):** Mendukung *Publish Now* maupun *Schedule Later* berbasis Redis Queue DB `2`.
- **Streaming Upload:** Mengalirkan video langsung dari MinIO / Cloudflare R2 ke platform sosial media via `io.Reader` streaming tanpa membebani disk lokal atau RAM server (RAM target < 150 MB).
- **Audit Logs:** Pelacakan log eksekusi bertahap per target sosial media untuk memudahkan investigasi error.

---

## 2. Struktur Teknologi

- **Bahasa:** Go `1.24.0`
- **Framework Web:** `gofiber/fiber/v2` (Port `8082`)
- **Database:** PostgreSQL 16 (`distribution_db`) via `jackc/pgx/v5`
- **Task Queue & Scheduler:** `hibiken/asynq` (Redis DB `2`)
- **Kriptografi:** AES-256-GCM & HMAC-SHA256
- **Storage:** MinIO / Cloudflare R2 via `minio-go/v7`

---

## 3. Menjalankan di Lingkungan Lokal (Dev)

### Prasyarat
Pastikan container infrastruktur dasar telah berjalan dari folder `infra/`:
```bash
# Di root workspace video-studio/
cd infra
docker compose -f docker-compose.dev.yml up -d postgres redis minio caddy
```

### Konfigurasi `.env`
Salin file `.env.example` ke `.env`:
```bash
cp .env.example .env
```
Isi kredensial OAuth Anda (Google Client ID, Meta App ID, TikTok Key).

### Menjalankan API Server
```bash
go run cmd/api/main.go
# Server berjalan di http://localhost:8082 atau via Gateway http://localhost:8000/api/distribution
```

### Menjalankan Background Worker
```bash
go run cmd/worker/main.go
```

### Menjalankan Pengujian & Linting
```bash
go test ./...
golangci-lint run ./...
```
