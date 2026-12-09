// Package parser membaca PDF "Laporan Mutasi Rekening" BNI menjadi data terstruktur.
//
// Teks diambil dengan `pdftotext -layout` (Poppler), lalu diparse baris per baris.
// Setiap transaksi BNI memuat saldo berjalan, sehingga hasil parse selalu
// diverifikasi: saldo[i] == saldo[i-1] + nominal[i], dan total pemasukan,
// pengeluaran, serta saldo akhir harus sama dengan ringkasan di halaman pertama.
package parser

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var ErrWrongPassword = errors.New("PIN/password PDF salah")

type Transaction struct {
	Time        time.Time `json:"time"`
	Type        string    `json:"type"`        // mis. "Pembayaran Qris", "Transfer", "Ewallet"
	Description string    `json:"description"` // mis. "GRAB TRANSPORT - JAKARTA"
	Amount      int64     `json:"amount"`      // dalam sen; negatif = keluar
	Balance     int64     `json:"balance"`     // dalam sen
}

type Statement struct {
	Bank           string        `json:"bank"`
	AccountNo      string        `json:"account_no"`
	AccountName    string        `json:"account_name"`
	Product        string        `json:"product"`
	PeriodStart    time.Time     `json:"period_start"`
	PeriodEnd      time.Time     `json:"period_end"`
	OpeningBalance int64         `json:"opening_balance"`
	ClosingBalance int64         `json:"closing_balance"`
	TotalIn        int64         `json:"total_in"`
	TotalOut       int64         `json:"total_out"` // negatif
	Transactions   []Transaction `json:"transactions"`
}

// ExtractText menjalankan pdftotext pada file PDF (dengan password opsional).
func ExtractText(ctx context.Context, pdfPath, password string) (string, error) {
	args := []string{"-layout", "-enc", "UTF-8"}
	if password != "" {
		args = append(args, "-upw", password)
	}
	args = append(args, pdfPath, "-")
	cmd := exec.CommandContext(ctx, "pdftotext", args...)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		msg := stderr.String()
		if strings.Contains(strings.ToLower(msg), "password") {
			return "", ErrWrongPassword
		}
		if errors.Is(err, exec.ErrNotFound) {
			return "", fmt.Errorf("pdftotext tidak ditemukan: install poppler (brew install poppler)")
		}
		return "", fmt.Errorf("pdftotext gagal: %v: %s", err, strings.TrimSpace(msg))
	}
	return out.String(), nil
}

// ParsePDF = ExtractText + ParseText + Validate.
func ParsePDF(ctx context.Context, pdfPath, password string) (*Statement, error) {
	text, err := ExtractText(ctx, pdfPath, password)
	if err != nil {
		return nil, err
	}
	st, err := ParseText(text)
	if err != nil {
		return nil, err
	}
	if errs := st.Validate(); len(errs) > 0 {
		return st, &ValidationError{Problems: errs}
	}
	return st, nil
}

type ValidationError struct{ Problems []string }

func (e *ValidationError) Error() string {
	return "hasil parse tidak lolos verifikasi saldo: " + strings.Join(e.Problems, "; ")
}

var (
	reTxDate    = regexp.MustCompile(`^\s*(\d{1,2}) ([A-Za-z]{3}) (\d{4})(?:\s+(\S.*?))?\s*$`)
	reTxTime    = regexp.MustCompile(`^\s*(\d{2}):(\d{2}):(\d{2})\s*WIB(?:\s+(\S.*?))?\s*$`)
	reAmountBal = regexp.MustCompile(`([+-]\s?[\d.,]+)\s+(-?[\d.,]+)\s*$`)
	reAccount   = regexp.MustCompile(`^(.*?)\s{2,}(\S.*?)\s+-\s+(\d{6,})\s*$`)
	rePeriod    = regexp.MustCompile(`Periode:\s*(\d{1,2})(?:\s+([A-Za-z]+))?(?:\s+(\d{4}))?\s*-\s*(\d{1,2})\s+([A-Za-z]+)\s+(\d{4})`)
	reNumber    = regexp.MustCompile(`[+-]?[\d][\d.,]*`)
	reSaldoAkhr = regexp.MustCompile(`^\s*Saldo Akhir\s+(-?[\d.,]+)\s*$`)
	reSaldoAwal = regexp.MustCompile(`^\s*Saldo Awal\s+(-?[\d.,]+)\s*$`)
)

// Baris header/footer halaman yang bisa muncul di tengah transaksi saat pindah halaman.
var noiseMarkers = []string{
	"PT Bank Negara Indonesia",
	"peserta penjaminan",
	"Laporan Mutasi Rekening",
	"Periode:",
	"Tanggal & Waktu",
}

func isNoise(line string) bool {
	for _, m := range noiseMarkers {
		if strings.Contains(line, m) {
			return true
		}
	}
	return false
}

var wib = time.FixedZone("WIB", 7*3600)

var months = map[string]time.Month{
	"jan": 1, "januari": 1, "january": 1,
	"feb": 2, "februari": 2, "february": 2, "peb": 2,
	"mar": 3, "maret": 3, "march": 3,
	"apr": 4, "april": 4,
	"may": 5, "mei": 5,
	"jun": 6, "juni": 6, "june": 6,
	"jul": 7, "juli": 7, "july": 7,
	"aug": 8, "agu": 8, "agt": 8, "agustus": 8, "august": 8,
	"sep": 9, "september": 9,
	"oct": 10, "okt": 10, "oktober": 10, "october": 10,
	"nov": 11, "november": 11, "nop": 11, "nopember": 11,
	"dec": 12, "des": 12, "desember": 12, "december": 12,
}

func month(s string) (time.Month, bool) {
	m, ok := months[strings.ToLower(s)]
	return m, ok
}

// parseAmount mengubah "1,200,000", "+8,693,502", "-2,500.50" menjadi sen.
func parseAmount(s string) (int64, error) {
	s = strings.ReplaceAll(strings.TrimSpace(s), " ", "")
	neg := false
	switch {
	case strings.HasPrefix(s, "-"):
		neg, s = true, s[1:]
	case strings.HasPrefix(s, "+"):
		s = s[1:]
	}
	intPart, frac := s, "00"
	// Format BNI: koma = ribuan, titik = desimal. Jika ada titik dengan 1-2 digit
	// di belakangnya, anggap itu desimal.
	if i := strings.LastIndex(s, "."); i >= 0 && len(s)-i-1 <= 2 && !strings.Contains(s[i+1:], ",") {
		intPart, frac = s[:i], (s[i+1:] + "00")[:2]
	}
	intPart = strings.NewReplacer(",", "", ".", "").Replace(intPart)
	if intPart == "" {
		return 0, fmt.Errorf("angka kosong: %q", s)
	}
	v, err := strconv.ParseInt(intPart+frac, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("angka tidak valid %q: %w", s, err)
	}
	if neg {
		v = -v
	}
	return v, nil
}

type txBlock struct {
	lines []string
}

// ParseText memparse keluaran `pdftotext -layout` mutasi BNI.
func ParseText(text string) (*Statement, error) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	st := &Statement{Bank: "BNI"}

	haveSummary := false
	for i, ln := range lines {
		if st.AccountNo == "" {
			if m := reAccount.FindStringSubmatch(ln); m != nil {
				st.AccountName = strings.TrimSpace(m[1])
				st.Product = strings.TrimSpace(m[2])
				st.AccountNo = m[3]
			}
		}
		if st.PeriodEnd.IsZero() {
			if m := rePeriod.FindStringSubmatch(ln); m != nil {
				if err := st.setPeriod(m); err != nil {
					return nil, err
				}
			}
		}
		if !haveSummary && strings.Contains(ln, "Total Pemasukan") && strings.Contains(ln, "Saldo Akhir") {
			for j := i + 1; j < len(lines) && j < i+6; j++ {
				nums := reNumber.FindAllString(lines[j], -1)
				if len(nums) == 4 {
					vals := make([]int64, 4)
					for k, n := range nums {
						v, err := parseAmount(n)
						if err != nil {
							return nil, err
						}
						vals[k] = v
					}
					st.OpeningBalance, st.TotalIn, st.TotalOut, st.ClosingBalance = vals[0], vals[1], vals[2], vals[3]
					if st.TotalOut > 0 {
						st.TotalOut = -st.TotalOut
					}
					haveSummary = true
					break
				}
			}
		}
	}
	if st.AccountNo == "" {
		return nil, errors.New("nomor rekening tidak ditemukan — apakah ini mutasi BNI?")
	}
	if st.PeriodEnd.IsZero() {
		return nil, errors.New("periode mutasi tidak ditemukan")
	}
	if !haveSummary {
		return nil, errors.New("ringkasan saldo (Saldo Awal/Total Pemasukan/...) tidak ditemukan")
	}

	// Kelompokkan baris menjadi blok transaksi. Blok dimulai di baris tanggal
	// dan berakhir di baris tanggal berikutnya atau "Saldo Akhir".
	var blocks []txBlock
	var cur *txBlock
	inBody := false
	for _, ln := range lines {
		if !inBody {
			if reSaldoAwal.MatchString(ln) {
				inBody = true
			}
			continue
		}
		if reSaldoAkhr.MatchString(ln) || strings.HasPrefix(strings.TrimSpace(ln), "Informasi Lainnya") {
			break
		}
		if strings.TrimSpace(ln) == "" || isNoise(ln) {
			continue
		}
		if reTxDate.MatchString(ln) {
			blocks = append(blocks, txBlock{})
			cur = &blocks[len(blocks)-1]
		}
		if cur == nil {
			return nil, fmt.Errorf("baris tak terduga sebelum transaksi pertama: %q", strings.TrimSpace(ln))
		}
		cur.lines = append(cur.lines, ln)
	}

	for _, b := range blocks {
		tx, err := parseBlock(b)
		if err != nil {
			return nil, err
		}
		st.Transactions = append(st.Transactions, tx)
	}
	return st, nil
}

func (st *Statement) setPeriod(m []string) error {
	endDay, _ := strconv.Atoi(m[4])
	endMon, ok := month(m[5])
	if !ok {
		return fmt.Errorf("bulan tidak dikenal: %q", m[5])
	}
	endYear, _ := strconv.Atoi(m[6])
	startDay, _ := strconv.Atoi(m[1])
	startMon, startYear := endMon, endYear
	if m[2] != "" {
		if startMon, ok = month(m[2]); !ok {
			return fmt.Errorf("bulan tidak dikenal: %q", m[2])
		}
		if startMon > endMon {
			startYear--
		}
	}
	if m[3] != "" {
		startYear, _ = strconv.Atoi(m[3])
	}
	st.PeriodStart = time.Date(startYear, startMon, startDay, 0, 0, 0, 0, wib)
	st.PeriodEnd = time.Date(endYear, endMon, endDay, 0, 0, 0, 0, wib)
	return nil
}

func parseBlock(b txBlock) (Transaction, error) {
	var tx Transaction
	var (
		date              time.Time
		hh, mm, ss        int
		haveTime, haveAmt bool
		desc              []string
	)
	ctx := strings.TrimSpace(strings.Join(b.lines, " | "))
	for i, ln := range b.lines {
		// Nominal & saldo bisa berada di baris tersendiri atau menempel di baris lain.
		if m := reAmountBal.FindStringSubmatchIndex(ln); m != nil && !haveAmt {
			amt, err := parseAmount(ln[m[2]:m[3]])
			if err != nil {
				return tx, err
			}
			bal, err := parseAmount(ln[m[4]:m[5]])
			if err != nil {
				return tx, err
			}
			tx.Amount, tx.Balance, haveAmt = amt, bal, true
			ln = ln[:m[0]]
		}
		if i == 0 {
			dm := reTxDate.FindStringSubmatch(ln)
			if dm == nil {
				return tx, fmt.Errorf("format tanggal tidak dikenali: %q", ctx)
			}
			d, _ := strconv.Atoi(dm[1])
			mon, ok := month(dm[2])
			if !ok {
				return tx, fmt.Errorf("bulan tidak dikenal %q di: %q", dm[2], ctx)
			}
			y, _ := strconv.Atoi(dm[3])
			date = time.Date(y, mon, d, 0, 0, 0, 0, wib)
			tx.Type = strings.TrimSpace(dm[4])
			continue
		}
		if tm := reTxTime.FindStringSubmatch(ln); tm != nil && !haveTime {
			hh, _ = strconv.Atoi(tm[1])
			mm, _ = strconv.Atoi(tm[2])
			ss, _ = strconv.Atoi(tm[3])
			haveTime = true
			if s := strings.TrimSpace(tm[4]); s != "" {
				desc = append(desc, s)
			}
			continue
		}
		if s := strings.Join(strings.Fields(ln), " "); s != "" {
			if tx.Type == "" {
				tx.Type = s
			} else {
				desc = append(desc, s)
			}
		}
	}
	if !haveAmt {
		return tx, fmt.Errorf("nominal/saldo tidak ditemukan pada transaksi: %q", ctx)
	}
	if !haveTime {
		return tx, fmt.Errorf("jam transaksi tidak ditemukan: %q", ctx)
	}
	tx.Time = date.Add(time.Duration(hh)*time.Hour + time.Duration(mm)*time.Minute + time.Duration(ss)*time.Second)
	tx.Description = strings.Join(desc, " ")
	return tx, nil
}

// Validate memeriksa rantai saldo dan kecocokan dengan ringkasan. Mengembalikan
// daftar masalah; kosong berarti hasil parse 100% konsisten dengan PDF.
func (st *Statement) Validate() []string {
	var problems []string
	bal := st.OpeningBalance
	var in, out int64
	for i, tx := range st.Transactions {
		if bal+tx.Amount != tx.Balance {
			problems = append(problems, fmt.Sprintf("transaksi #%d (%s %s): saldo %s + %s ≠ %s",
				i+1, tx.Time.Format("02 Jan 15:04:05"), tx.Description,
				fmtRp(bal), fmtRp(tx.Amount), fmtRp(tx.Balance)))
		}
		bal = tx.Balance
		if tx.Amount >= 0 {
			in += tx.Amount
		} else {
			out += tx.Amount
		}
	}
	if bal != st.ClosingBalance {
		problems = append(problems, fmt.Sprintf("saldo akhir hasil hitung %s ≠ ringkasan %s", fmtRp(bal), fmtRp(st.ClosingBalance)))
	}
	if in != st.TotalIn {
		problems = append(problems, fmt.Sprintf("total pemasukan %s ≠ ringkasan %s", fmtRp(in), fmtRp(st.TotalIn)))
	}
	if out != st.TotalOut {
		problems = append(problems, fmt.Sprintf("total pengeluaran %s ≠ ringkasan %s", fmtRp(out), fmtRp(st.TotalOut)))
	}
	return problems
}

func fmtRp(cents int64) string {
	return strconv.FormatFloat(float64(cents)/100, 'f', -1, 64)
}
