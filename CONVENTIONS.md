# CONVENTIONS.md — Coding Standards & Architectural Guardrails: `service-distribution`

Dokumen ini memuat standar teknis mutlak yang harus dipatuhi di repositori `service-distribution`.

---

## 1. Versi & Tooling

- **Go Version:** `1.24.0` (atau `1.23+`).
- **HTTP Framework:** `gofiber/fiber/v2` (Fast HTTP, low memory footprint).
- **PostgreSQL Driver:** `jackc/pgx/v5` dengan Connection Pooling (`pgxpool`).
- **Task Queue & Scheduler:** `hibiken/asynq` (Redis DB `2`).
- **Linter:** `golangci-lint` dengan linter aktif: `govet`, `errcheck`, `staticcheck`, `unused`, `gofmt`, `depguard`.

---

## 2. Aturan Layering Bersih (`depguard`)

Arsitektur microservice mengikuti prinsip Clean Architecture yang ketat:

```text
internal/domain  <-- Murni logika bisnis, domain entities, value objects, ports/interfaces.
       ^
       |
internal/adapters<-- Implementasi I/O konkret: postgres, crypto, queue, storage, publishers.
       ^
       |
internal/handler <-- HTTP REST API (Fiber) & Asynq Worker Handlers.
```

### Larangan Impor (Strict Dependency Rules):
1. **`internal/domain/**` DILARANG mengimpor:**
   - Framework HTTP (`github.com/gofiber/fiber/v2`)
   - Driver database (`github.com/jackc/pgx/v5`)
   - Queue library (`github.com/hibiken/asynq`)
   - Storage SDK (`github.com/minio/minio-go/v7`)
   - Paket I/O eksternal (`net/http`, `os/exec`)
2. **`internal/adapters/**` DILARANG mengimpor:**
   - Paket `internal/handler/**`.
3. **`internal/handler/**` DILARANG melakukan:**
   - Eksekusi query SQL mentah (`pgxpool.Pool`) langsung di dalam controller — seluruh akses data wajib melalui interface `domain.Repository`.

---

## 3. Format Respons & Error API Seragam

Semua response HTTP API `service-distribution` wajib mengikuti format standar konsisten:

### A. Respons Berhasil (2xx)
```json
{
  "data": { ... }
}
```
Untuk daftar paginated:
```json
{
  "data": [ ... ],
  "page": 1,
  "limit": 20,
  "total": 45
}
```

### B. Respons Error (4xx & 5xx)
```json
{
  "error": {
    "code": "VALIDATION_ERROR",
    "message": "Field 'scheduled_at' must be a future timestamp"
  }
}
```

### Daftar Error Code Standar:
| HTTP Status | Error Code | Deskripsi |
| :---: | :--- | :--- |
| `400` | `VALIDATION_ERROR` | Request body atau query parameter tidak valid. |
| `401` | `UNAUTHORIZED` | Token JWT tidak ada, expired, atau tanda tangan tidak valid. |
| `403` | `FORBIDDEN` | Pengguna tidak memiliki akses ke resource workspace ini. |
| `404` | `ACCOUNT_NOT_FOUND` / `NOT_FOUND` | Resource tidak ditemukan. |
| `409` | `CONFLICT` | Akun sosial media sudah pernah dihubungkan atau duplikat publikasi. |
| `500` | `INTERNAL_ERROR` | Kesalahan internal server (database crash, panic). |
| `502` | `UPSTREAM_ERROR` | Kegagalan saat memanggil API pihak ketiga (YouTube, Meta, TikTok). |

---

## 4. Keamanan & Token Vault

1. **At-Rest Encryption:**
   - `access_token` dan `refresh_token` disimpan dalam kolom `bytea` di PostgreSQL setelah dienkripsi via `AES-256-GCM`.
   - Menggunakan nonce acak 12-byte per enkripsi: `ciphertext = nonce (12B) + encrypted_data + tag (16B)`.
2. **Zero Client Leakage:**
   - DTO response HTTP (misal `GET /api/v1/accounts`) **TIDAK BOLEH** mengembalikan token, baik ciphertext maupun plaintext.
   - Hanya kembalikan metadata publik: `id`, `platform`, `account_name`, `avatar_url`, `status`, `token_expires_at`, `created_at`.
3. **CSRF State Protection:**
   - Setiap inisiasi OAuth URL membuat `state_token` unik 32-byte acak berkriptografi aman (`crypto/rand`) dengan masa berlaku 10 menit.
   - Nilai `state` divalidasi ketat saat menerima redirect callback dari Google/Meta/TikTok.

---

## 5. Konvensi Queue & Asynq Worker

- **Redis Database:** Wajib menggunakan database index `2` (`REDIS_DB=2`) agar terisolasi dari `service-clipping` (DB `0`) dan `service-cms-core` (DB `1`).
- **Nama Task (Task Types):**
  - `publish:execute`: Eksekusi pengunggahan satu target platform video (`target_id`).
  - `publish:schedule`: Trigger publikasi terjadwal.
  - `token:refresh`: Proactive refresh token akun yang akan kedaluwarsa.
- **Konkurensi Worker:**
  - Default `WORKER_CONCURRENCY=5`.
  - Gunakan I/O streaming saat mengunggah video ke YouTube/Meta/TikTok untuk menjaga alokasi RAM VPS tetap di bawah 150 MB.

---

## 6. Konvensi Penamaan (Naming Conventions)

- **Go Code:**
  - File: `snake_case.go`, file test: `snake_case_test.go`.
  - Interface: Kata benda dengan akhiran `-er` atau representasi tugas: `Publisher`, `AccountRepository`, `PublicationRepository`.
  - Struct & Method: `CamelCase` untuk public, `camelCase` untuk private.
- **Database Tables & Columns:**
  - Nama tabel: Jamak, huruf kecil snake_case: `social_accounts`, `publications`, `publication_targets`, `publication_logs`, `oauth_states`.
  - Nama kolom: `snake_case`. Primary key wajib `id uuid PRIMARY KEY DEFAULT gen_random_uuid()`.
  - Timestamp kolom: `timestamptz DEFAULT NOW()`.
- **REST Endpoints:**
  - Huruf kecil, kata benda jamak, dipisah tanda minus jika multi-kata:
    - `/api/v1/accounts`
    - `/api/v1/publications`
    - `/api/v1/oauth/:platform/auth-url`
    - `/api/v1/oauth/:platform/callback`

---

## 7. Disiplin Testing & Quality Gate

Setiap delivery modul di `service-distribution` harus memenuhi kriteria berikut:
1. `go build ./...` sukses tanpa error.
2. `golangci-lint run ./...` dengan **0 issue**.
3. `go test ./...` lulus 100% dengan assertions yang jelas (Stretchr Testify).
4. Tidak ada hardcoded credentials atau test keys asli yang di-commit.
5. **Dilarang keras menjalankan perintah git apa pun.**
