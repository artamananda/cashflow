package store

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"cashflow/internal/parser"
)

//go:embed schema.sql
var schemaSQL string

type Store struct{ DB *pgxpool.Pool }

func Open(ctx context.Context, url string) (*Store, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	// Tunggu database siap (mis. container Postgres baru start) hingga ~60 detik.
	for i := 0; ; i++ {
		err = pool.Ping(ctx)
		if err == nil {
			break
		}
		if i >= 30 {
			pool.Close()
			return nil, fmt.Errorf("tidak bisa konek ke Postgres: %w", err)
		}
		time.Sleep(2 * time.Second)
	}
	s := &Store{DB: pool}
	if _, err := pool.Exec(ctx, schemaSQL); err != nil {
		return nil, fmt.Errorf("migrasi skema: %w", err)
	}
	if err := s.seed(ctx); err != nil {
		return nil, fmt.Errorf("seed kategori: %w", err)
	}
	return s, nil
}

// ---------- Seed kategori & aturan bawaan (hanya saat tabel kategori masih kosong) ----------

type seedCat struct {
	name, kind string
	rules      []seedRule
}
type seedRule struct {
	pattern, dir string
	prio         int
}

func r(dir string, prio int, patterns ...string) []seedRule {
	out := make([]seedRule, len(patterns))
	for i, p := range patterns {
		out[i] = seedRule{p, dir, prio}
	}
	return out
}

var defaultCategories = []seedCat{
	{"Makan & Minum", "expense", r("out", 100, "restaurant", "resto", "warung", "pecel", "seblak", "coffee", "kopi", "chicken", "telor gulong", "bakso", "cafe", "kfc", "mcdonald", "starbucks", "food")},
	{"Transportasi", "expense", r("out", 100, "grab transport", "gojek", "gocar", "access by kai", "kereta", "bluebird", "pertamina", "spbu")},
	{"Minimarket & Kebutuhan Harian", "expense", r("out", 100, "indomaret", "alfamart", "alfamidi", " afm ", "hitz mart", "superindo", "hypermart")},
	{"Belanja Online", "expense", r("out", 100, "tokopedia", "shopee", "lazada", "blibli")},
	{"Pakaian", "expense", r("out", 100, "pakaian", "baju")},
	{"Pulsa, Internet & Tagihan", "expense", r("out", 100, "telkomsel", "my republic", "indihome", "pln", "tagihan", "indosat", "xl axiata", "smartfren")},
	{"Cicilan", "expense", r("out", 80, "cicilan", "angsuran", "kredivo", "akulaku", "home credit", "homecredit", "adira",
		" fif ", "spaylater", "shopee paylater", "gopaylater", "kredit plus", "kreditplus", " kpr", "bfi finance",
		"mandiri tunas", "wom finance", "oto finance", "atome", "indodana", "easycash", "julo")},
	{"Hiburan & Wisata", "expense", r("out", 100, "museum", "cineplex", "cinema", "xxi", "cgv")},
	{"Top Up E-Wallet", "expense", r("out", 90, "ewallet", "top up dana", "top up ovo", "top up gopay")},
	{"Tarik Tunai", "expense", r("out", 90, "tarik tunai")},
	{"Biaya Bank", "expense", r("out", 50, "biaya ")},
	{"Transfer Keluar", "transfer", r("out", 200, "transfer ")},
	{"Transfer Masuk", "income", r("in", 200, "transfer ")},
	{"Bunga", "income", r("in", 50, "bunga")},
	{"Gaji", "income", nil},
	{"Lainnya", "expense", nil},
}

// Warna & ikon bawaan. 8 hue kategorikal (palet tervalidasi) untuk kategori pengeluaran
// utama; sisanya netral. Ikon + nama selalu tampil, jadi warna tidak jadi satu-satunya pembeda.
var defaultLook = map[string][2]string{
	"Transportasi":                  {"#257de0", "🚗"},
	"Makan & Minum":                 {"#f47230", "🍜"},
	"Minimarket & Kebutuhan Harian": {"#00b894", "🛒"},
	"Pulsa, Internet & Tagihan":     {"#f2a600", "📱"},
	"Belanja Online":                {"#ee7fac", "📦"},
	"Top Up E-Wallet":               {"#008a17", "👛"},
	"Tarik Tunai":                   {"#6a4ce2", "💵"},
	"Transfer Keluar":               {"#ec4647", "📤"},
	"Pakaian":                       {"#b07cc6", "👕"},
	"Cicilan":                       {"#9c6b30", "💳"},
	"Hiburan & Wisata":              {"#3fa7b5", "🎬"},
	"Biaya Bank":                    {"#8a8f98", "🏦"},
	"Lainnya":                       {"#a3a3a3", "📌"},
	"Transfer Masuk":                {"#257de0", "📥"},
	"Gaji":                          {"#008a17", "💼"},
	"Bunga":                         {"#00b894", "📈"},
}

// addedLater: kategori bawaan yang ditambahkan setelah rilis awal. Dibuat sekali di database
// lama (ditandai di tabel settings), sehingga tidak muncul lagi bila pengguna menghapusnya.
var addedLater = []string{"Cicilan"}

func (s *Store) seedAddedLater(ctx context.Context) error {
	for _, name := range addedLater {
		key := "seeded_category:" + name
		var done bool
		if err := s.DB.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM settings WHERE key=$1)`, key).Scan(&done); err != nil || done {
			if err != nil {
				return err
			}
			continue
		}
		var def *seedCat
		for i := range defaultCategories {
			if defaultCategories[i].name == name {
				def = &defaultCategories[i]
			}
		}
		if def == nil {
			continue
		}
		err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
			var id int64
			err := tx.QueryRow(ctx, `SELECT id FROM categories WHERE name=$1`, name).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				look := defaultLook[name]
				err = tx.QueryRow(ctx, `INSERT INTO categories(name, kind, color, icon, sort_order)
					VALUES ($1,$2,$3,$4,(SELECT COALESCE(max(sort_order),0)+10 FROM categories)) RETURNING id`,
					name, def.kind, look[0], look[1]).Scan(&id)
			}
			if err != nil {
				return err
			}
			for _, rl := range def.rules {
				if _, err := tx.Exec(ctx, `INSERT INTO category_rules(pattern, direction, category_id, priority)
					VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`, rl.pattern, rl.dir, id, rl.prio); err != nil {
					return err
				}
			}
			if _, err := tx.Exec(ctx, `INSERT INTO settings(key, value) VALUES ($1, 'true')`, key); err != nil {
				return err
			}
			// Terapkan aturan baru ke transaksi lama (yang tidak diatur manual).
			_, err = applyRules(ctx, tx, nil)
			return err
		})
		if err != nil {
			return fmt.Errorf("tambah kategori %s: %w", name, err)
		}
	}
	return nil
}

func (s *Store) seed(ctx context.Context) error {
	defer func() {
		if err := s.seedAddedLater(ctx); err != nil {
			log.Printf("seed: %v", err)
		}
		for name, l := range defaultLook {
			_, _ = s.DB.Exec(ctx, `UPDATE categories SET color=$2 WHERE name=$1 AND color=''`, name, l[0])
			_, _ = s.DB.Exec(ctx, `UPDATE categories SET icon=$2 WHERE name=$1 AND icon=''`, name, l[1])
		}
	}()
	var n int
	if err := s.DB.QueryRow(ctx, `SELECT count(*) FROM categories`).Scan(&n); err != nil || n > 0 {
		return err
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		for i, c := range defaultCategories {
			var id int64
			if err := tx.QueryRow(ctx, `INSERT INTO categories(name, kind, sort_order) VALUES ($1,$2,$3) RETURNING id`,
				c.name, c.kind, (i+1)*10).Scan(&id); err != nil {
				return err
			}
			for _, rl := range c.rules {
				if _, err := tx.Exec(ctx, `INSERT INTO category_rules(pattern, direction, category_id, priority)
					VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`, rl.pattern, rl.dir, id, rl.prio); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// ---------- Import ----------

var ErrAlreadyImported = errors.New("file ini sudah pernah diupload")

type ImportResult struct {
	StatementID int64   `json:"statement_id"`
	AccountNo   string  `json:"account_no"`
	AccountName string  `json:"account_name"`
	PeriodStart string  `json:"period_start"`
	PeriodEnd   string  `json:"period_end"`
	Parsed      int     `json:"parsed"`
	Inserted    int     `json:"inserted"`
	Duplicates  int     `json:"duplicates"`
	Categorized int     `json:"categorized"`
	TotalInRp   float64 `json:"total_in"`
	TotalOutRp  float64 `json:"total_out"`
	ClosingRp   float64 `json:"closing_balance"`
	OpeningRp   float64 `json:"opening_balance"`
}

func rp(cents int64) float64 { return float64(cents) / 100 }

func (s *Store) Import(ctx context.Context, st *parser.Statement, fileName, sha string) (*ImportResult, error) {
	res := &ImportResult{
		AccountNo: st.AccountNo, AccountName: st.AccountName,
		PeriodStart: st.PeriodStart.Format("2006-01-02"), PeriodEnd: st.PeriodEnd.Format("2006-01-02"),
		Parsed: len(st.Transactions), TotalInRp: rp(st.TotalIn), TotalOutRp: rp(st.TotalOut),
		ClosingRp: rp(st.ClosingBalance), OpeningRp: rp(st.OpeningBalance),
	}
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var accID int64
		if err := tx.QueryRow(ctx, `INSERT INTO accounts(bank, account_no, account_name, product) VALUES ($1,$2,$3,$4)
			ON CONFLICT (bank, account_no) DO UPDATE SET account_name = EXCLUDED.account_name, product = EXCLUDED.product
			RETURNING id`, st.Bank, st.AccountNo, st.AccountName, st.Product).Scan(&accID); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `INSERT INTO statements(account_id, file_name, file_sha256, period_start, period_end,
				opening_balance, closing_balance, total_in, total_out, tx_count)
			VALUES ($1,$2,$3,$4,$5,$6::numeric/100,$7::numeric/100,$8::numeric/100,$9::numeric/100,$10)
			ON CONFLICT (account_id, file_sha256) DO NOTHING RETURNING id`,
			accID, fileName, sha, st.PeriodStart, st.PeriodEnd,
			st.OpeningBalance, st.ClosingBalance, st.TotalIn, st.TotalOut, len(st.Transactions)).Scan(&res.StatementID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAlreadyImported
		}
		if err != nil {
			return err
		}
		var newIDs []int64
		for _, t := range st.Transactions {
			var id int64
			err := tx.QueryRow(ctx, `INSERT INTO transactions(account_id, statement_id, tx_time, tx_type, description, amount, balance)
				VALUES ($1,$2,$3,$4,$5,$6::numeric/100,$7::numeric/100)
				ON CONFLICT (account_id, tx_time, amount, balance, description) DO NOTHING RETURNING id`,
				accID, res.StatementID, t.Time, t.Type, t.Description, t.Amount, t.Balance).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				res.Duplicates++
				continue
			}
			if err != nil {
				return err
			}
			newIDs = append(newIDs, id)
		}
		res.Inserted = len(newIDs)
		n, err := applyRules(ctx, tx, newIDs)
		res.Categorized = n
		return err
	})
	return res, err
}

// ---------- Aturan kategori ----------

type Rule struct {
	ID           int64  `json:"id"`
	Pattern      string `json:"pattern"`
	Direction    string `json:"direction"`
	CategoryID   *int64 `json:"category_id"`
	CategoryName string `json:"category_name"`
	Note         string `json:"note"`
	Priority     int    `json:"priority"`
	Matches      int    `json:"matches"`
}

func loadRules(ctx context.Context, q pgx.Tx) ([]Rule, error) {
	rows, err := q.Query(ctx, `SELECT id, pattern, direction, category_id, note, priority
		FROM category_rules ORDER BY priority, length(pattern) DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Rule, error) {
		var r Rule
		err := row.Scan(&r.ID, &r.Pattern, &r.Direction, &r.CategoryID, &r.Note, &r.Priority)
		return r, err
	})
}

func matchRule(rules []Rule, txType, desc string, amount float64) *Rule {
	text := " " + strings.ToLower(txType+" "+desc) + " "
	for i := range rules {
		r := &rules[i]
		if r.Direction == "in" && amount < 0 || r.Direction == "out" && amount >= 0 {
			continue
		}
		if strings.Contains(text, strings.ToLower(r.Pattern)) {
			return r
		}
	}
	return nil
}

// applyRules mengkategorikan transaksi yang belum diubah manual. ids == nil berarti semua.
func applyRules(ctx context.Context, tx pgx.Tx, ids []int64) (int, error) {
	if ids != nil && len(ids) == 0 {
		return 0, nil
	}
	rules, err := loadRules(ctx, tx)
	if err != nil {
		return 0, err
	}
	sql := `SELECT id, tx_type, description, amount::float8 FROM transactions WHERE category_source IS DISTINCT FROM 'manual'`
	args := []any{}
	if ids != nil {
		sql += ` AND id = ANY($1)`
		args = append(args, ids)
	}
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return 0, err
	}
	type row struct {
		id        int64
		typ, desc string
		amt       float64
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
		var x row
		return x, r.Scan(&x.id, &x.typ, &x.desc, &x.amt)
	})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, x := range list {
		rl := matchRule(rules, x.typ, x.desc, x.amt)
		if rl == nil {
			if _, err := tx.Exec(ctx, `UPDATE transactions SET category_id=NULL, category_source=NULL, rule_id=NULL WHERE id=$1 AND category_source='rule'`, x.id); err != nil {
				return n, err
			}
			continue
		}
		if _, err := tx.Exec(ctx, `UPDATE transactions SET category_id=$2, category_source='rule', rule_id=$3,
			note = CASE WHEN $4 <> '' THEN $4 ELSE note END WHERE id=$1`, x.id, rl.CategoryID, rl.ID, rl.Note); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func (s *Store) ReapplyRules(ctx context.Context) (n int, err error) {
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		n, err = applyRules(ctx, tx, nil)
		return err
	})
	return
}

func (s *Store) Rules(ctx context.Context) ([]Rule, error) {
	rows, err := s.DB.Query(ctx, `SELECT r.id, r.pattern, r.direction, r.category_id, COALESCE(c.name,''), r.note, r.priority,
			(SELECT count(*) FROM transactions t WHERE t.rule_id = r.id)
		FROM category_rules r LEFT JOIN categories c ON c.id = r.category_id
		ORDER BY r.priority, length(r.pattern) DESC, r.id DESC`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Rule, error) {
		var r Rule
		return r, row.Scan(&r.ID, &r.Pattern, &r.Direction, &r.CategoryID, &r.CategoryName, &r.Note, &r.Priority, &r.Matches)
	})
}

func (s *Store) CreateRule(ctx context.Context, r Rule) (n int, err error) {
	if strings.TrimSpace(r.Pattern) == "" {
		return 0, errors.New("pattern wajib diisi")
	}
	if r.Direction == "" {
		r.Direction = "any"
	}
	if r.Priority == 0 {
		r.Priority = 20
	}
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO category_rules(pattern, direction, category_id, note, priority) VALUES ($1,$2,$3,$4,$5)
			ON CONFLICT (pattern, direction) DO UPDATE SET category_id=EXCLUDED.category_id, note=EXCLUDED.note, priority=EXCLUDED.priority`,
			strings.TrimSpace(r.Pattern), r.Direction, r.CategoryID, r.Note, r.Priority); err != nil {
			return err
		}
		n, err = applyRules(ctx, tx, nil)
		return err
	})
	return
}

func (s *Store) DeleteRule(ctx context.Context, id int64) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM category_rules WHERE id=$1`, id); err != nil {
			return err
		}
		_, err := applyRules(ctx, tx, nil)
		return err
	})
}

// ---------- Kategori ----------

type Category struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Color string `json:"color"`
	Icon  string `json:"icon"`
	Count int    `json:"count"`
}

func (s *Store) Categories(ctx context.Context) ([]Category, error) {
	rows, err := s.DB.Query(ctx, `SELECT c.id, c.name, c.kind, c.color, c.icon,
			(SELECT count(*) FROM transactions t WHERE t.category_id=c.id AND t.status <> 'deleted')
		FROM categories c ORDER BY c.sort_order, c.name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Category, error) {
		var c Category
		return c, row.Scan(&c.ID, &c.Name, &c.Kind, &c.Color, &c.Icon, &c.Count)
	})
}

// UpdateCategory mengubah nama/warna/ikon (field kosong = tidak diubah).
func (s *Store) UpdateCategory(ctx context.Context, id int64, name, color, icon string) error {
	_, err := s.DB.Exec(ctx, `UPDATE categories SET name=COALESCE(NULLIF($2,''),name), color=COALESCE(NULLIF($3,''),color),
		icon=COALESCE(NULLIF($4,''),icon) WHERE id=$1`, id, strings.TrimSpace(name), color, strings.TrimSpace(icon))
	return err
}

func (s *Store) CreateCategory(ctx context.Context, name, kind, color, icon string) (int64, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return 0, errors.New("nama kategori wajib diisi")
	}
	if kind == "" {
		kind = "expense"
	}
	var id int64
	if color == "" {
		color = "#8a8f98"
	}
	if icon == "" {
		icon = "🏷️"
	}
	err := s.DB.QueryRow(ctx, `INSERT INTO categories(name, kind, color, icon, sort_order)
		VALUES ($1,$2,$3,$4,(SELECT COALESCE(max(sort_order),0)+10 FROM categories)) RETURNING id`, name, kind, color, icon).Scan(&id)
	return id, err
}

func (s *Store) DeleteCategory(ctx context.Context, id int64) error {
	_, err := s.DB.Exec(ctx, `DELETE FROM categories WHERE id=$1`, id)
	return err
}

// ---------- Transaksi ----------

type Tx struct {
	ID             int64     `json:"id"`
	Time           time.Time `json:"time"`
	Type           string    `json:"type"`
	Description    string    `json:"description"`
	Amount         float64   `json:"amount"`
	Balance        *float64  `json:"balance"`
	CategoryID     *int64    `json:"category_id"`
	CategoryName   string    `json:"category_name"`
	CategorySource string    `json:"category_source"`
	Note           string    `json:"note"`
	Status         string    `json:"status"`
	Source         string    `json:"source"`
	PeriodStart    bool      `json:"period_start"`
	AccountNo      string    `json:"account_no"`
	CategoryColor  string    `json:"category_color"`
	CategoryIcon   string    `json:"category_icon"`
	SplitCount     int       `json:"split_count"`
	SplitTotal     float64   `json:"split_total"` // total nominal yang sudah dirinci (positif)
}

type TxFilter struct {
	From, To   *time.Time // rentang periode [From, To); nil = tanpa batas
	CategoryID string     // id, "none" untuk belum dikategorikan, atau ""
	Direction  string     // in|out|""
	Query      string
	// Status: "" = aktif + diabaikan (tanpa yang terhapus), "active", "ignored", "deleted".
	// Khusus "counted" = hanya yang dihitung di dashboard (active).
	Status string
	// Lines: filter dijalankan pada view tx_lines (per rincian), bukan per transaksi.
	Lines bool
	ID    int64 // >0: hanya transaksi ini
}

const tz = `'Asia/Jakarta'`

func (f TxFilter) where(args *[]any) string {
	conds := []string{"TRUE"}
	add := func(cond string, v any) {
		*args = append(*args, v)
		conds = append(conds, strings.ReplaceAll(cond, "?", fmt.Sprintf("$%d", len(*args))))
	}
	if f.ID > 0 {
		add(`t.id = ?`, f.ID)
	}
	if f.From != nil {
		add(`t.tx_time >= ?`, *f.From)
	}
	if f.To != nil {
		add(`t.tx_time < ?`, *f.To)
	}
	// Di daftar transaksi, filter kategori juga mencocokkan rincian (transaksi yang
	// sebagian rinciannya masuk kategori tsb ikut tampil).
	switch {
	case f.CategoryID == "":
	case f.Lines && f.CategoryID == "none":
		conds = append(conds, "t.category_id IS NULL")
	case f.Lines:
		add("t.category_id = ?::bigint", f.CategoryID)
	case f.CategoryID == "none":
		conds = append(conds, "EXISTS (SELECT 1 FROM tx_lines l WHERE l.id = t.id AND l.category_id IS NULL)")
	default:
		add("EXISTS (SELECT 1 FROM tx_lines l WHERE l.id = t.id AND l.category_id = ?::bigint)", f.CategoryID)
	}
	switch f.Direction {
	case "in":
		conds = append(conds, "t.amount > 0")
	case "out":
		conds = append(conds, "t.amount < 0")
	}
	switch f.Status {
	case "":
		conds = append(conds, "t.status <> 'deleted'")
	case "counted":
		conds = append(conds, "t.status = 'active'")
	case "all":
	default:
		add("t.status = ?", f.Status)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		add(`(t.description ILIKE ? OR t.tx_type ILIKE ? OR t.note ILIKE ?)`, "%"+q+"%")
	}
	return strings.Join(conds, " AND ")
}

func (s *Store) Transactions(ctx context.Context, f TxFilter) ([]Tx, error) {
	args := []any{}
	w := f.where(&args)
	rows, err := s.DB.Query(ctx, `SELECT t.id, t.tx_time, t.tx_type, t.description, t.amount::float8, t.balance::float8,
			t.category_id, COALESCE(c.name,''), COALESCE(t.category_source,''), t.note, t.status, t.source, t.period_start, a.account_no,
			COALESCE(c.color,''), COALESCE(c.icon,''),
			(SELECT count(*) FROM transaction_splits s WHERE s.transaction_id=t.id),
			(SELECT COALESCE(abs(sum(s.amount)),0)::float8 FROM transaction_splits s WHERE s.transaction_id=t.id)
		FROM transactions t JOIN accounts a ON a.id=t.account_id LEFT JOIN categories c ON c.id=t.category_id
		WHERE `+w+` ORDER BY t.tx_time DESC, t.id DESC`, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Tx, error) {
		var t Tx
		return t, row.Scan(&t.ID, &t.Time, &t.Type, &t.Description, &t.Amount, &t.Balance,
			&t.CategoryID, &t.CategoryName, &t.CategorySource, &t.Note, &t.Status, &t.Source, &t.PeriodStart, &t.AccountNo,
			&t.CategoryColor, &t.CategoryIcon, &t.SplitCount, &t.SplitTotal)
	})
}

// ---------- Rincian (pecah transaksi) ----------

type Split struct {
	ID         int64   `json:"id,omitempty"`
	Amount     float64 `json:"amount"` // selalu positif di API; tanda mengikuti transaksi induk
	CategoryID *int64  `json:"category_id"`
	Note       string  `json:"note"`
}

func (s *Store) Splits(ctx context.Context, txID int64) ([]Split, error) {
	rows, err := s.DB.Query(ctx, `SELECT id, abs(amount)::float8, category_id, note FROM transaction_splits
		WHERE transaction_id=$1 ORDER BY id`, txID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Split, error) {
		var x Split
		return x, r.Scan(&x.ID, &x.Amount, &x.CategoryID, &x.Note)
	})
}

// SetSplits mengganti semua rincian sebuah transaksi. Total rincian tidak boleh melebihi
// nominal transaksi; sisanya tetap di kategori transaksi induk.
func (s *Store) SetSplits(ctx context.Context, txID int64, splits []Split) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var amount float64
		if err := tx.QueryRow(ctx, `SELECT amount::float8 FROM transactions WHERE id=$1 FOR UPDATE`, txID).Scan(&amount); err != nil {
			return err
		}
		var total float64
		for i, sp := range splits {
			if sp.Amount <= 0 {
				return fmt.Errorf("rincian #%d: nominal harus lebih dari 0", i+1)
			}
			total += sp.Amount
		}
		if total > abs(amount)+0.001 {
			return fmt.Errorf("total rincian (%s) melebihi nominal transaksi (%s)", rupiahStr(total), rupiahStr(abs(amount)))
		}
		sign := 1.0
		if amount < 0 {
			sign = -1
		}
		if _, err := tx.Exec(ctx, `DELETE FROM transaction_splits WHERE transaction_id=$1`, txID); err != nil {
			return err
		}
		for _, sp := range splits {
			if _, err := tx.Exec(ctx, `INSERT INTO transaction_splits(transaction_id, amount, category_id, note)
				VALUES ($1, $2::float8::numeric(18,2), $3, $4)`, txID, sign*sp.Amount, sp.CategoryID, strings.TrimSpace(sp.Note)); err != nil {
				return err
			}
		}
		return nil
	})
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func rupiahStr(v float64) string {
	n := fmt.Sprintf("%.0f", v)
	var b strings.Builder
	for i, c := range n {
		if i > 0 && (len(n)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(c)
	}
	return "Rp " + b.String()
}

// Line: satu baris rincian (atau transaksi utuh bila tidak dirinci).
type Line struct {
	TxID        int64     `json:"id"`
	SplitID     *int64    `json:"split_id"`
	Time        time.Time `json:"time"`
	Type        string    `json:"type"`
	Description string    `json:"description"`
	Note        string    `json:"note"`      // catatan transaksi
	LineNote    string    `json:"line_note"` // catatan rincian
	Amount      float64   `json:"amount"`
}

// Lines dipakai untuk rincian per kategori di dashboard.
func (s *Store) Lines(ctx context.Context, f TxFilter) ([]Line, error) {
	f.Lines = true
	args := []any{}
	w := f.where(&args)
	rows, err := s.DB.Query(ctx, `SELECT t.id, t.split_id, t.tx_time, t.tx_type, t.description, t.note, t.line_note, t.amount::float8
		FROM tx_lines t WHERE `+w+` ORDER BY abs(t.amount) DESC, t.tx_time DESC`, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Line, error) {
		var l Line
		return l, r.Scan(&l.TxID, &l.SplitID, &l.Time, &l.Type, &l.Description, &l.Note, &l.LineNote, &l.Amount)
	})
}

type TxUpdate struct {
	CategoryID   *int64  `json:"category_id"`
	Note         string  `json:"note"`
	ApplySimilar bool    `json:"apply_similar"`
	Status       *string `json:"status"` // active | ignored | deleted
	PeriodStart  *bool   `json:"period_start"`

	// Hanya untuk transaksi manual:
	Time        *time.Time `json:"time"`
	Description *string    `json:"description"`
	Amount      *float64   `json:"amount"`
}

// UpdateTransaction menyimpan kategori/catatan/status. Jika ApplySimilar, sekaligus dibuat
// aturan dari rincian transaksi ini sehingga semua transaksi serupa (sekarang dan
// yang akan diupload nanti) ikut mendapat kategori & catatan yang sama.
func (s *Store) UpdateTransaction(ctx context.Context, id int64, u TxUpdate) (affected int, err error) {
	if u.Status != nil && !validStatus(*u.Status) {
		return 0, fmt.Errorf("status tidak valid: %q", *u.Status)
	}
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var desc, typ, source string
		var amt float64
		if err := tx.QueryRow(ctx, `SELECT description, tx_type, amount::float8, source FROM transactions WHERE id=$1`, id).
			Scan(&desc, &typ, &amt, &source); err != nil {
			return err
		}
		if u.Status != nil {
			if _, err := tx.Exec(ctx, `UPDATE transactions SET status=$2 WHERE id=$1`, id, *u.Status); err != nil {
				return err
			}
		}
		if u.PeriodStart != nil {
			if _, err := tx.Exec(ctx, `UPDATE transactions SET period_start=$2 WHERE id=$1`, id, *u.PeriodStart); err != nil {
				return err
			}
		}
		if source == "manual" {
			if u.Amount != nil && *u.Amount == 0 {
				return errors.New("nominal tidak boleh 0")
			}
			if _, err := tx.Exec(ctx, `UPDATE transactions SET tx_time=COALESCE($2,tx_time), description=COALESCE($3,description),
				amount=COALESCE($4::float8::numeric(18,2),amount),
				tx_type=CASE WHEN COALESCE($4, amount::float8) >= 0 THEN 'Manual (masuk)' ELSE 'Manual (keluar)' END
				WHERE id=$1`, id, u.Time, u.Description, u.Amount); err != nil {
				return err
			}
		}
		note := strings.TrimSpace(u.Note)
		if !u.ApplySimilar || source == "manual" {
			_, err := tx.Exec(ctx, `UPDATE transactions SET category_id=$2, category_source='manual', rule_id=NULL, note=$3 WHERE id=$1`,
				id, u.CategoryID, note)
			affected = 1
			return err
		}
		pattern := desc
		if strings.TrimSpace(pattern) == "" {
			pattern = typ
		}
		dir := "out"
		if amt >= 0 {
			dir = "in"
		}
		var ruleID int64
		if err := tx.QueryRow(ctx, `INSERT INTO category_rules(pattern, direction, category_id, note, priority) VALUES ($1,$2,$3,$4,10)
			ON CONFLICT (pattern, direction) DO UPDATE SET category_id=EXCLUDED.category_id, note=EXCLUDED.note, priority=10
			RETURNING id`, pattern, dir, u.CategoryID, note).Scan(&ruleID); err != nil {
			return err
		}
		sign := "amount < 0"
		if dir == "in" {
			sign = "amount >= 0"
		}
		ct, err := tx.Exec(ctx, `UPDATE transactions SET category_id=$2, category_source='rule', rule_id=$3, note=$4
			WHERE description=$1 AND source='pdf' AND `+sign, desc, u.CategoryID, ruleID, note)
		affected = int(ct.RowsAffected())
		return err
	})
	return
}

func validStatus(s string) bool { return s == "active" || s == "ignored" || s == "deleted" }

// SetStatus mengubah status beberapa transaksi sekaligus.
func (s *Store) SetStatus(ctx context.Context, ids []int64, status string) (int, error) {
	if !validStatus(status) {
		return 0, fmt.Errorf("status tidak valid: %q", status)
	}
	ct, err := s.DB.Exec(ctx, `UPDATE transactions SET status=$2 WHERE id = ANY($1)`, ids, status)
	return int(ct.RowsAffected()), err
}

// DeleteTransaction: transaksi manual dihapus permanen; transaksi dari PDF ditandai
// "deleted" supaya tidak muncul lagi saat PDF yang sama diupload ulang.
func (s *Store) DeleteTransaction(ctx context.Context, id int64) error {
	ct, err := s.DB.Exec(ctx, `DELETE FROM transactions WHERE id=$1 AND source='manual'`, id)
	if err != nil || ct.RowsAffected() > 0 {
		return err
	}
	ct, err = s.DB.Exec(ctx, `UPDATE transactions SET status='deleted' WHERE id=$1`, id)
	if err == nil && ct.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return err
}

type ManualTx struct {
	Time        time.Time `json:"time"`
	Description string    `json:"description"`
	Amount      float64   `json:"amount"` // negatif = keluar
	CategoryID  *int64    `json:"category_id"`
	Note        string    `json:"note"`
}

// CreateManual menambah transaksi sendiri (mis. belanja tunai, utang/piutang).
func (s *Store) CreateManual(ctx context.Context, m ManualTx) (int64, error) {
	if m.Amount == 0 {
		return 0, errors.New("nominal tidak boleh 0")
	}
	if strings.TrimSpace(m.Description) == "" {
		return 0, errors.New("keterangan wajib diisi")
	}
	if m.Time.IsZero() {
		m.Time = time.Now()
	}
	typ := "Manual (keluar)"
	if m.Amount > 0 {
		typ = "Manual (masuk)"
	}
	var id int64
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var accID int64
		if err := tx.QueryRow(ctx, `INSERT INTO accounts(bank, account_no, account_name, product) VALUES ('MANUAL','manual','Catatan manual','')
			ON CONFLICT (bank, account_no) DO UPDATE SET bank=EXCLUDED.bank RETURNING id`).Scan(&accID); err != nil {
			return err
		}
		src := any(nil)
		if m.CategoryID != nil {
			src = "manual"
		}
		return tx.QueryRow(ctx, `INSERT INTO transactions(account_id, tx_time, tx_type, description, amount, balance,
				category_id, category_source, note, source)
			VALUES ($1,$2,$3,$4,$5::float8::numeric(18,2),NULL,$6,$7,$8,'manual') RETURNING id`,
			accID, m.Time, typ, strings.TrimSpace(m.Description), m.Amount, m.CategoryID, src, strings.TrimSpace(m.Note)).Scan(&id)
	})
	return id, err
}

// ---------- Statement ----------

type StatementInfo struct {
	ID          int64     `json:"id"`
	AccountNo   string    `json:"account_no"`
	AccountName string    `json:"account_name"`
	FileName    string    `json:"file_name"`
	PeriodStart string    `json:"period_start"`
	PeriodEnd   string    `json:"period_end"`
	TxCount     int       `json:"tx_count"`
	Stored      int       `json:"stored"`
	TotalIn     float64   `json:"total_in"`
	TotalOut    float64   `json:"total_out"`
	Closing     float64   `json:"closing_balance"`
	UploadedAt  time.Time `json:"uploaded_at"`
}

func (s *Store) Statements(ctx context.Context) ([]StatementInfo, error) {
	rows, err := s.DB.Query(ctx, `SELECT s.id, a.account_no, a.account_name, s.file_name, to_char(s.period_start,'YYYY-MM-DD'),
			to_char(s.period_end,'YYYY-MM-DD'), s.tx_count, (SELECT count(*) FROM transactions t WHERE t.statement_id=s.id),
			s.total_in::float8, s.total_out::float8, s.closing_balance::float8, s.uploaded_at
		FROM statements s JOIN accounts a ON a.id=s.account_id ORDER BY s.period_start DESC, s.id DESC`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (StatementInfo, error) {
		var x StatementInfo
		return x, row.Scan(&x.ID, &x.AccountNo, &x.AccountName, &x.FileName, &x.PeriodStart, &x.PeriodEnd,
			&x.TxCount, &x.Stored, &x.TotalIn, &x.TotalOut, &x.Closing, &x.UploadedAt)
	})
}

func (s *Store) DeleteStatement(ctx context.Context, id int64) error {
	_, err := s.DB.Exec(ctx, `DELETE FROM statements WHERE id=$1`, id)
	return err
}

// ---------- Dashboard ----------

type CatSum struct {
	CategoryID *int64  `json:"category_id"`
	Name       string  `json:"name"`
	Color      string  `json:"color"`
	Icon       string  `json:"icon"`
	Total      float64 `json:"total"`
	Count      int     `json:"count"`
}

type Summary struct {
	In            float64  `json:"total_in"`
	Out           float64  `json:"total_out"`
	Balance       *float64 `json:"bank_balance"` // saldo rekening di akhir periode (dari mutasi)
	TxCount       int      `json:"tx_count"`
	Uncategorized int      `json:"uncategorized"`
	IgnoredCount  int      `json:"ignored_count"`
	IgnoredIn     float64  `json:"ignored_in"`
	IgnoredOut    float64  `json:"ignored_out"`
	ExpenseByCat  []CatSum `json:"expense_by_category"`
	IncomeByCat   []CatSum `json:"income_by_category"`
}

// Summary hanya menghitung transaksi berstatus "active". Transaksi yang diabaikan
// dilaporkan terpisah supaya tetap ketahuan.
func (s *Store) Summary(ctx context.Context, from, to *time.Time) (*Summary, error) {
	sum := &Summary{}
	args := []any{}
	w := TxFilter{From: from, To: to, Status: "all"}.where(&args)

	if err := s.DB.QueryRow(ctx, `SELECT
			COALESCE(sum(amount) FILTER (WHERE status='active' AND amount>0),0)::float8,
			COALESCE(-sum(amount) FILTER (WHERE status='active' AND amount<0),0)::float8,
			count(*) FILTER (WHERE status='active'),
			count(*) FILTER (WHERE status='active' AND EXISTS (SELECT 1 FROM tx_lines l WHERE l.id=t.id AND l.category_id IS NULL)),
			count(*) FILTER (WHERE status='ignored'),
			COALESCE(sum(amount) FILTER (WHERE status='ignored' AND amount>0),0)::float8,
			COALESCE(-sum(amount) FILTER (WHERE status='ignored' AND amount<0),0)::float8
		FROM transactions t WHERE `+w, args...).Scan(&sum.In, &sum.Out, &sum.TxCount, &sum.Uncategorized,
		&sum.IgnoredCount, &sum.IgnoredIn, &sum.IgnoredOut); err != nil {
		return nil, err
	}
	// Saldo rekening: saldo terakhir tiap rekening bank pada/sebelum akhir periode.
	if err := s.DB.QueryRow(ctx, `SELECT sum(b)::float8 FROM (
			SELECT DISTINCT ON (account_id) balance b FROM transactions t
			WHERE balance IS NOT NULL AND ($1::timestamptz IS NULL OR t.tx_time < $1)
			ORDER BY account_id, tx_time DESC, id DESC) x`, to).Scan(&sum.Balance); err != nil {
		return nil, err
	}

	byCat := func(sign string) ([]CatSum, error) {
		rows, err := s.DB.Query(ctx, `SELECT t.category_id, COALESCE(c.name,'Belum ada kategori'), COALESCE(c.color,''), COALESCE(c.icon,'❓'),
				abs(sum(t.amount))::float8, count(*)
			FROM tx_lines t LEFT JOIN categories c ON c.id=t.category_id
			WHERE `+w+` AND t.status='active' AND t.amount `+sign+` 0 GROUP BY 1,2,3,4 ORDER BY 5 DESC`, args...)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, func(row pgx.CollectableRow) (CatSum, error) {
			var c CatSum
			return c, row.Scan(&c.CategoryID, &c.Name, &c.Color, &c.Icon, &c.Total, &c.Count)
		})
	}
	var err error
	if sum.ExpenseByCat, err = byCat("<"); err != nil {
		return nil, err
	}
	if sum.IncomeByCat, err = byCat(">"); err != nil {
		return nil, err
	}
	return sum, nil
}
