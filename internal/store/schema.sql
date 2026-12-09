-- Skema idempoten: dijalankan setiap aplikasi start.

CREATE TABLE IF NOT EXISTS accounts (
    id           BIGSERIAL PRIMARY KEY,
    bank         TEXT NOT NULL,
    account_no   TEXT NOT NULL,
    account_name TEXT NOT NULL DEFAULT '',
    product      TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (bank, account_no)
);

CREATE TABLE IF NOT EXISTS statements (
    id              BIGSERIAL PRIMARY KEY,
    account_id      BIGINT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    file_name       TEXT NOT NULL,
    file_sha256     TEXT NOT NULL,
    period_start    DATE NOT NULL,
    period_end      DATE NOT NULL,
    opening_balance NUMERIC(18,2) NOT NULL,
    closing_balance NUMERIC(18,2) NOT NULL,
    total_in        NUMERIC(18,2) NOT NULL,
    total_out       NUMERIC(18,2) NOT NULL,
    tx_count        INT NOT NULL,
    uploaded_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (account_id, file_sha256)
);

CREATE TABLE IF NOT EXISTS categories (
    id         BIGSERIAL PRIMARY KEY,
    name       TEXT NOT NULL UNIQUE,
    kind       TEXT NOT NULL DEFAULT 'expense' CHECK (kind IN ('expense','income','transfer')),
    sort_order INT NOT NULL DEFAULT 100
);

-- Aturan auto-kategori: jika "jenis + rincian" transaksi mengandung pattern
-- (tanpa peduli huruf besar/kecil) dan arahnya cocok, set kategori & catatan.
-- Prioritas kecil dievaluasi lebih dulu; aturan pertama yang cocok menang.
CREATE TABLE IF NOT EXISTS category_rules (
    id          BIGSERIAL PRIMARY KEY,
    pattern     TEXT NOT NULL,
    direction   TEXT NOT NULL DEFAULT 'any' CHECK (direction IN ('any','in','out')),
    category_id BIGINT REFERENCES categories(id) ON DELETE CASCADE,
    note        TEXT NOT NULL DEFAULT '',
    priority    INT NOT NULL DEFAULT 100,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (pattern, direction)
);

CREATE TABLE IF NOT EXISTS transactions (
    id              BIGSERIAL PRIMARY KEY,
    account_id      BIGINT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    statement_id    BIGINT REFERENCES statements(id) ON DELETE CASCADE,
    tx_time         TIMESTAMPTZ NOT NULL,
    tx_type         TEXT NOT NULL,
    description     TEXT NOT NULL,
    amount          NUMERIC(18,2) NOT NULL,
    balance         NUMERIC(18,2) NOT NULL,
    category_id     BIGINT REFERENCES categories(id) ON DELETE SET NULL,
    category_source TEXT CHECK (category_source IN ('rule','manual')),
    rule_id         BIGINT REFERENCES category_rules(id) ON DELETE SET NULL,
    note            TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Mencegah duplikat bila PDF yang periodenya tumpang tindih diupload ulang.
    UNIQUE (account_id, tx_time, amount, balance, description)
);

CREATE INDEX IF NOT EXISTS transactions_time_idx ON transactions (tx_time);
CREATE INDEX IF NOT EXISTS transactions_category_idx ON transactions (category_id);

-- v2: transaksi manual & penandaan.
--   status: active   = dihitung di dashboard
--           ignored  = ditandai "abaikan" (mis. orang numpang tarik tunai) — tetap terlihat, tidak dihitung
--           deleted  = dihapus (disembunyikan; baris tetap disimpan agar tidak masuk lagi saat PDF diupload ulang)
--   source: pdf | manual
ALTER TABLE transactions ADD COLUMN IF NOT EXISTS status TEXT NOT NULL DEFAULT 'active'
    CHECK (status IN ('active','ignored','deleted'));
ALTER TABLE transactions ADD COLUMN IF NOT EXISTS source TEXT NOT NULL DEFAULT 'pdf'
    CHECK (source IN ('pdf','manual'));
ALTER TABLE transactions ALTER COLUMN balance DROP NOT NULL;
CREATE INDEX IF NOT EXISTS transactions_status_idx ON transactions (status);

-- v3: warna & ikon kategori, periode kustom.
ALTER TABLE categories ADD COLUMN IF NOT EXISTS color TEXT NOT NULL DEFAULT '';
ALTER TABLE categories ADD COLUMN IF NOT EXISTS icon TEXT NOT NULL DEFAULT '';
-- Transaksi penanda awal periode (mis. gaji masuk), dipakai saat mode periode = 'anchor'.
ALTER TABLE transactions ADD COLUMN IF NOT EXISTS period_start BOOLEAN NOT NULL DEFAULT FALSE;

CREATE TABLE IF NOT EXISTS settings (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

-- v4: rincian (pecah) transaksi, mis. tarik tunai Rp 500rb → makan 200rb, bensin 150rb, ...
-- amount bertanda sama dengan transaksi induknya; total |rincian| ≤ |transaksi| (dijaga aplikasi).
CREATE TABLE IF NOT EXISTS transaction_splits (
    id             BIGSERIAL PRIMARY KEY,
    transaction_id BIGINT NOT NULL REFERENCES transactions(id) ON DELETE CASCADE,
    amount         NUMERIC(18,2) NOT NULL CHECK (amount <> 0),
    category_id    BIGINT REFERENCES categories(id) ON DELETE SET NULL,
    note           TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS transaction_splits_tx_idx ON transaction_splits (transaction_id);

-- tx_lines: setiap transaksi = baris-baris rinciannya + sisa yang belum dirinci (kategori induk).
-- Transaksi tanpa rincian = satu baris. Dipakai untuk total per kategori di dashboard.
-- Nama kolom sengaja sama dengan tabel transactions agar filter yang sama bisa dipakai.
CREATE OR REPLACE VIEW tx_lines AS
SELECT t.id, t.account_id, t.tx_time, t.tx_type, t.description, t.note, t.status, t.source,
       l.split_id, l.amount, l.category_id, l.line_note
FROM transactions t
CROSS JOIN LATERAL (
    SELECT s.id AS split_id, s.amount, s.category_id, s.note AS line_note
    FROM transaction_splits s WHERE s.transaction_id = t.id
    UNION ALL
    SELECT NULL, t.amount - COALESCE((SELECT sum(s.amount) FROM transaction_splits s WHERE s.transaction_id = t.id), 0),
           t.category_id, ''
) l
WHERE l.amount <> 0;
