# Cashflow

Dashboard keuangan dari PDF mutasi rekening BNI: upload PDF → dibaca & diverifikasi → disimpan di PostgreSQL → ditampilkan di dashboard.

## Kebutuhan
- Go 1.22+ (untuk build), PostgreSQL, dan `pdftotext` dari Poppler (`brew install poppler postgresql`).

## Deploy (Docker)
Setiap push ke `main` → GitHub Actions menjalankan test lalu build image multi-arch (amd64 & arm64) dan push ke
`ghcr.io/artamananda/cashflow` dengan tag `latest` dan `sha-<commit>` (tag git `v1.2.3` → `1.2.3`).

Di server (memakai PostgreSQL & cloudflared yang sudah ada di host):
```sh
# 1. database (sekali saja)
sudo -u postgres psql -c "CREATE USER cashflow WITH PASSWORD 'ganti-password';"
sudo -u postgres psql -c "CREATE DATABASE cashflow OWNER cashflow;"

# 2. aplikasi
mkdir ~/cashflow && cd ~/cashflow
# salin deploy/docker-compose.yml dan deploy/.env.example ke sini
cp .env.example .env && nano .env        # isi DATABASE_URL, password login, secret
docker login ghcr.io                      # hanya jika package GHCR private (PAT scope read:packages)
docker compose pull && docker compose up -d
```
Container memakai `network_mode: host`, jadi `127.0.0.1:5432` di `DATABASE_URL` = Postgres di host (tanpa perlu
mengubah `pg_hba.conf`). Aplikasi hanya listen di `127.0.0.1:47821` (ubah lewat `APP_PORT`); arahkan cloudflared ke sana:
```yaml
ingress:
  - hostname: cashflow.domainkamu.com
    service: http://127.0.0.1:47821
  - service: http_status:404
```
Update ke versi terbaru: `docker compose pull && docker compose up -d`.
Backup: `pg_dump -h 127.0.0.1 -U cashflow cashflow > backup.sql`

## Menjalankan (development)
```sh
cp .env.example .env    # isi PDF_PASSWORD (PIN PDF) dan DATABASE_URL
make db                 # createdb cashflow
make run                # buka http://127.0.0.1:8080
```
Skema tabel dibuat otomatis saat aplikasi start, beserta kategori & aturan bawaan.

## Login & Cloudflare Tunnel
Login diatur lewat `.env`: `APP_USERNAME`, `APP_PASSWORD` (min. 8 karakter), dan `SESSION_SECRET`
(`openssl rand -hex 32`). Aplikasi tidak mau start kalau username/password kosong.

- Sesi berupa cookie HttpOnly bertanda tangan HMAC, berlaku 30 hari; otomatis `Secure` saat diakses lewat HTTPS.
- 5x salah password dari IP yang sama → dikunci 15 menit (IP diambil dari header `CF-Connecting-IP`).
- Request yang mengubah data dari origin lain ditolak.

Biarkan `ADDR=127.0.0.1:8080` lalu arahkan tunnel ke sana, mis. di `~/.cloudflared/config.yml`:
```yaml
ingress:
  - hostname: cashflow.domainkamu.com
    service: http://127.0.0.1:8080
  - service: http_status:404
```

## Akurasi pembacaan
Setiap transaksi di mutasi BNI memuat saldo berjalan, jadi setiap file diverifikasi:
`saldo_sebelumnya + nominal == saldo` untuk **setiap** baris, dan total pemasukan, pengeluaran, serta saldo akhir
harus sama persis dengan ringkasan di halaman pertama. Jika ada satu saja yang tidak cocok, file ditolak dan tidak disimpan.
Upload ulang file/periode yang sama aman (duplikat dilewati).

Cek PDF tanpa menyimpan: `make check F="mutasi.pdf"`

## Awal periode
Di **Pengaturan → Awal periode**:
- **Bulan kalender**: tanggal 1 s/d akhir bulan (seperti mutasi).
- **Setiap tanggal tertentu**: mis. tanggal 25 → periode 25 s/d 24 bulan berikutnya.
- **Mulai dari gaji masuk**: periode baru dimulai di setiap transaksi penanda. Tandai lewat *Beri keterangan* →
  "🚩 Mulai periode baru dari transaksi ini", atau otomatis untuk semua pemasukan berkategori tertentu (mis. Gaji).
  Penanda yang jaraknya < 7 hari digabung (mis. gaji dikirim 2x).

## Menandai transaksi
- **Abaikan**: untuk transaksi yang bukan uangmu (mis. orang numpang transfer lalu tarik tunai).
  Tetap terlihat dengan tanda *Diabaikan*, tapi tidak dihitung di ringkasan; ringkasan menampilkan jumlahnya agar tetap ketahuan.
- **Hapus**: transaksi disembunyikan & tidak dihitung, dan tidak akan masuk lagi walau PDF diupload ulang. Bisa dipulihkan dari filter *Terhapus*.
- Bisa memilih beberapa transaksi sekaligus (centang) untuk diabaikan/dihapus.
- **+ Tambah**: catat transaksi sendiri (mis. belanja tunai); transaksi manual bisa diedit dan dihapus permanen.

## Kategori, catatan & aturan
- Transaksi otomatis dikategorikan memakai aturan "jika jenis + rincian mengandung teks X".
- Di tab **Transaksi**, klik *Beri keterangan* untuk memberi kategori & catatan (mis. "TOP UP DANA - 0887…" → "Top up DANA pribadi").
  Centang *terapkan ke semua transaksi serupa* agar otomatis berlaku untuk transaksi lama & upload berikutnya.
- Catatan dipakai sebagai nama di daftar "Uang keluar paling besar ke…", jadi dashboard makin jelas seiring waktu.

## Struktur
- `internal/parser` — parser PDF mutasi BNI + verifikasi saldo (ada unit test)
- `internal/store` — skema Postgres, import, aturan kategori, query dashboard
- `internal/server` — REST API
- `web/` — frontend (HTML/CSS/JS, chart SVG tanpa library), di-embed ke binary
