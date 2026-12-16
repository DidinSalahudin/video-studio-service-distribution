# DECISIONS.md — Architecture Decision Records (ADR): `service-distribution`

Dokumen ini mencatat keputusan-keputusan arsitektural penting yang disepakati untuk microservice `service-distribution`.

---

## ADR-001: Pemisahan Microservice Distribusi & Multi-Repo Strategy

- **Tanggal:** 22 November 2026
- **Status:** Diterima (*Accepted*)
- **Konteks:**
  Platform Video Studio CMS memerlukan kemampuan mengunggah video hasil potongan 9:16 ke berbagai platform sosial media (YouTube, Meta, TikTok) secara otomatis maupun terjadwal. Logika OAuth 2.0 multi-provider, pengelolaan token, penanganan rate limit, dan resumable upload memiliki siklus rilis dan kebutuhan resource yang berbeda dari core CMS maupun clipping FFmpeg engine.
- **Keputusan:**
  Membangun `service-distribution` sebagai microservice mandiri berbasis Go + Fiber yang berjalan di port `8082` (di balik Caddy reverse proxy `/api/distribution/*`). Service memiliki repositori tersendiri dan database logis tersendiri (`distribution_db`).
- **Konsekuensi:**
  - Isolasi kegagalan: Masalah kuota atau downtime pada platform eksternal (misal YouTube API) tidak mengganggu operasional inti CMS atau proses video editing.
  - Membutuhkan integrasi berbasis event/webhook HTTP untuk sinkronisasi status kembali ke `service-cms-core`.

---

## ADR-002: Token Security Vault via AES-256-GCM Encryption at Rest

- **Tanggal:** 22 November 2026
- **Status:** Diterima (*Accepted*)
- **Konteks:**
  Access token dan refresh token OAuth 2.0 memberikan akses langsung ke channel YouTube dan akun media sosial kreator. Jika database mengalami kebocoran data, token plaintext akan menjadi bencana keamanan besar (*catastrophic breach*).
- **Keputusan:**
  Seluruh access token dan refresh token wajib dienkripsi sebelum disimpan ke kolom `bytea` di PostgreSQL menggunakan **AES-256-GCM** dengan salt dan master key 32-byte dari environment variable (`ENCRYPTION_MASTER_KEY`).
  Setiap enkripsi menghasilkan nonce acak 12-byte baru. Kunci tidak pernah diekspos melalui API response HTTP ke frontend.
- **Konsekuensi:**
  - Database dump tidak mengekspos token kredensial apa pun.
  - Ada sedikit overhead CPU untuk proses dekripsi saat worker melakukan upload (sangat kecil, < 1ms pada Go crypto package).

---

## ADR-003: Distributed Task Queue & Scheduling dengan Asynq (Redis DB 2)

- **Tanggal:** 22 November 2026
- **Status:** Diterima (*Accepted*)
- **Konteks:**
  Pengunggahan video adalah operasi I/O intensif yang memakan waktu lama (beberapa detik hingga menit). Pengguna juga membutuhkan fitur *Schedule Post* untuk menerbitkan video di masa depan (misal besok jam 18:00 WIB).
- **Keputusan:**
  Menggunakan `hibiken/asynq` pada Redis database index `2` (`REDIS_DB=2`).
  - Untuk *Publish Now*: Task `publish:execute` di-enqueue dengan delay `0`.
  - Untuk *Schedule Post*: Task `publish:execute` di-enqueue dengan opsi `asynq.ProcessAt(scheduledAt)`.
  - Untuk *Auto-Refresh Token*: Cron / standing worker `token:refresh` memeriksa token yang mendekati kedaluwarsa.
- **Konsekuensi:**
  - Penjadwalan terdistribusi yang persisten dan tahan terhadap restart container.
  - Tidak membebani thread HTTP request Fiber (request API selesai < 50ms dengan return HTTP `202 Accepted`).

---

## ADR-004: Direct S3 Stream Piping untuk Video Upload (Zero-Disk Bloat)

- **Tanggal:** 22 November 2026
- **Status:** Diterima (*Accepted*)
- **Konteks:**
  Server VPS yang ditargetkan memiliki resource 4 vCPU / 8 GB RAM. Jika setiap video klip berukuran 50–200 MB didownload utuh ke memori atau disk lokal sebelum diunggah ke YouTube, disk VPS akan cepat penuh dan penggunaan RAM melonjak tajam saat beberapa worker berjalan bersamaan.
- **Keputusan:**
  Menggunakan pola *Streaming Pipe*: Worker membuka stream `io.ReadCloser` dari MinIO / Cloudflare R2 (`s3.GetObjectStream`) dan langsung meneruskannya sebagai `body io.Reader` ke HTTP request resumable upload YouTube / Meta Graph API.
- **Konsekuensi:**
  - Penggunaan RAM worker tetap sangat rendah (< 150 MB per proses).
  - Mengurangi waktu latensi karena proses upload ke YouTube dapat dimulai bersamaan dengan pembacaan paket data dari storage.

---

## ADR-005: Platform Adapter Extensibility Pattern (Factory Pattern)

- **Tanggal:** 22 November 2026
- **Status:** Diterima (*Accepted*)
- **Konteks:**
  Platform sosial media memiliki format API, alur otentikasi, dan aturan metadata yang sangat berbeda:
  - YouTube mewajibkan resumable multipart upload dengan tag dan kategori.
  - Meta Graph API (Instagram/Facebook) menggunakan video session upload ID.
  - TikTok menggunakan Direct Post v2 dengan batasan privasi pembuat konten.
- **Keputusan:**
  Mendefinisikan interface murni `domain/publisher.Publisher`:
  ```go
  type Publisher interface {
      Platform() Platform
      Publish(ctx context.Context, req PublishRequest) (*PublishResult, error)
      RefreshToken(ctx context.Context, refreshToken string) (*TokenResponse, error)
  }
  ```
  Dan menginstansiasinya melalui `PublisherFactory`.
- **Konsekuensi:**
  - Penambahan platform baru di masa depan (misalnya X/Twitter, Threads, LinkedIn) hanya memerlukan penambahan 1 adapter baru tanpa mengubah logika inti queue atau worker.
