package store

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// ---------- Pengaturan ----------

type Settings struct {
	// PeriodMode: "calendar" (tanggal 1), "day" (tanggal PeriodDay tiap bulan),
	// "anchor" (mulai dari transaksi penanda, mis. gaji masuk).
	PeriodMode       string `json:"period_mode"`
	PeriodDay        int    `json:"period_day"`
	PeriodCategoryID *int64 `json:"period_category_id"` // mode anchor: pemasukan berkategori ini otomatis jadi penanda
}

func (s *Store) Settings(ctx context.Context) (Settings, error) {
	st := Settings{PeriodMode: "calendar", PeriodDay: 1}
	rows, err := s.DB.Query(ctx, `SELECT key, value FROM settings`)
	if err != nil {
		return st, err
	}
	kv, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) ([2]string, error) {
		var x [2]string
		return x, r.Scan(&x[0], &x[1])
	})
	if err != nil {
		return st, err
	}
	for _, x := range kv {
		switch x[0] {
		case "period_mode":
			st.PeriodMode = x[1]
		case "period_day":
			if d, err := strconv.Atoi(x[1]); err == nil {
				st.PeriodDay = d
			}
		case "period_category_id":
			if id, err := strconv.ParseInt(x[1], 10, 64); err == nil {
				st.PeriodCategoryID = &id
			}
		}
	}
	return st, nil
}

func (s *Store) SaveSettings(ctx context.Context, st Settings) error {
	switch st.PeriodMode {
	case "calendar", "day", "anchor":
	default:
		return fmt.Errorf("mode periode tidak valid: %q", st.PeriodMode)
	}
	if st.PeriodDay < 1 || st.PeriodDay > 28 {
		return errors.New("tanggal awal periode harus 1–28")
	}
	cat := ""
	if st.PeriodCategoryID != nil {
		cat = strconv.FormatInt(*st.PeriodCategoryID, 10)
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		for k, v := range map[string]string{"period_mode": st.PeriodMode, "period_day": strconv.Itoa(st.PeriodDay), "period_category_id": cat} {
			if _, err := tx.Exec(ctx, `INSERT INTO settings(key,value) VALUES ($1,$2) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value`, k, v); err != nil {
				return err
			}
		}
		return nil
	})
}

// ---------- Periode ----------

type Period struct {
	Label  string     `json:"label"`
	From   time.Time  `json:"from"`
	To     *time.Time `json:"to"` // nil = masih berjalan
	Anchor string     `json:"anchor,omitempty"`
}

var bulanPendek = []string{"Jan", "Feb", "Mar", "Apr", "Mei", "Jun", "Jul", "Agu", "Sep", "Okt", "Nov", "Des"}
var bulanPanjang = []string{"Januari", "Februari", "Maret", "April", "Mei", "Juni", "Juli", "Agustus", "September", "Oktober", "November", "Desember"}

var jakarta = func() *time.Location {
	if l, err := time.LoadLocation("Asia/Jakarta"); err == nil {
		return l
	}
	return time.FixedZone("WIB", 7*3600)
}()

func dShort(t time.Time) string {
	t = t.In(jakarta)
	return fmt.Sprintf("%d %s", t.Day(), bulanPendek[t.Month()-1])
}

func rangeLabel(from time.Time, to *time.Time, inclusiveEnd bool) string {
	from = from.In(jakarta)
	if to == nil {
		return fmt.Sprintf("%s %d – sekarang", dShort(from), from.Year())
	}
	end := to.In(jakarta)
	if inclusiveEnd {
		end = end.Add(-time.Second)
	}
	if from.Year() == end.Year() {
		return fmt.Sprintf("%s – %s %d", dShort(from), dShort(end), end.Year())
	}
	return fmt.Sprintf("%s %d – %s %d", dShort(from), from.Year(), dShort(end), end.Year())
}

// anchorGap: penanda yang berdekatan (mis. gaji dikirim 2x dalam beberapa hari) digabung.
const anchorGap = 7 * 24 * time.Hour

// Periods mengembalikan daftar periode (terbaru dulu) sesuai pengaturan.
func (s *Store) Periods(ctx context.Context) ([]Period, Settings, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return nil, st, err
	}
	var minT, maxT *time.Time
	if err := s.DB.QueryRow(ctx, `SELECT min(tx_time), max(tx_time) FROM transactions WHERE status <> 'deleted'`).Scan(&minT, &maxT); err != nil {
		return nil, st, err
	}
	if minT == nil {
		return []Period{}, st, nil
	}
	var out []Period
	switch st.PeriodMode {
	case "anchor":
		out, err = s.anchorPeriods(ctx, st, *minT)
		if err != nil {
			return nil, st, err
		}
		if out != nil {
			break
		}
		// Belum ada penanda: pakai bulan kalender dulu.
		fallthrough
	default:
		day := st.PeriodDay
		if st.PeriodMode != "day" {
			day = 1
		}
		t := minT.In(jakarta)
		start := time.Date(t.Year(), t.Month(), day, 0, 0, 0, 0, jakarta)
		if start.After(t) {
			start = start.AddDate(0, -1, 0)
		}
		for !start.After(*maxT) {
			end := start.AddDate(0, 1, 0)
			p := Period{From: start, To: &end}
			if day == 1 {
				p.Label = fmt.Sprintf("%s %d", bulanPanjang[start.Month()-1], start.Year())
			} else {
				p.Label = rangeLabel(start, &end, true)
			}
			out = append(out, p)
			start = end
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].From.After(out[j].From) })
	return out, st, nil
}

func (s *Store) anchorPeriods(ctx context.Context, st Settings, minT time.Time) ([]Period, error) {
	rows, err := s.DB.Query(ctx, `SELECT tx_time, COALESCE(NULLIF(note,''), NULLIF(description,''), tx_type) FROM transactions
		WHERE status <> 'deleted' AND amount > 0 AND (period_start OR category_id = $1) ORDER BY tx_time`, st.PeriodCategoryID)
	if err != nil {
		return nil, err
	}
	type anchor struct {
		t    time.Time
		name string
	}
	all, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (anchor, error) {
		var a anchor
		return a, r.Scan(&a.t, &a.name)
	})
	if err != nil || len(all) == 0 {
		return nil, err
	}
	var anchors []anchor
	for _, a := range all {
		if len(anchors) > 0 && a.t.Sub(anchors[len(anchors)-1].t) < anchorGap {
			continue
		}
		anchors = append(anchors, a)
	}
	var out []Period
	if minT.Before(anchors[0].t) {
		to := anchors[0].t
		out = append(out, Period{From: minT, To: &to, Label: "Sebelum " + dShort(to) + " " + strconv.Itoa(to.In(jakarta).Year())})
	}
	for i, a := range anchors {
		p := Period{From: a.t, Anchor: a.name}
		if i+1 < len(anchors) {
			to := anchors[i+1].t
			p.To = &to
		}
		p.Label = rangeLabel(p.From, p.To, false)
		out = append(out, p)
	}
	return out, nil
}

type PeriodTrend struct {
	Label string    `json:"label"`
	From  time.Time `json:"from"`
	In    float64   `json:"in"`
	Out   float64   `json:"out"`
}

// Trend: total masuk/keluar per periode (12 periode terakhir, urut lama → baru).
func (s *Store) Trend(ctx context.Context) ([]PeriodTrend, error) {
	periods, _, err := s.Periods(ctx)
	if err != nil {
		return nil, err
	}
	if len(periods) > 12 {
		periods = periods[:12]
	}
	out := make([]PeriodTrend, len(periods))
	for i, p := range periods {
		args := []any{}
		w := TxFilter{From: &p.From, To: p.To, Status: "counted"}.where(&args)
		var in, o float64
		if err := s.DB.QueryRow(ctx, `SELECT COALESCE(sum(amount) FILTER (WHERE amount>0),0)::float8,
				COALESCE(-sum(amount) FILTER (WHERE amount<0),0)::float8 FROM transactions t WHERE `+w, args...).Scan(&in, &o); err != nil {
			return nil, err
		}
		out[len(periods)-1-i] = PeriodTrend{Label: p.Label, From: p.From, In: in, Out: o}
	}
	return out, nil
}
