package parser

import (
	"strings"
	"testing"
)

const sample = `
                                                                    Laporan Mutasi Rekening
                                                                          Periode: 1 - 31 Oktober 2026

BUDI SANTOSO                                                     TAPLUS PEGAWAI - 1234567890
JL. CONTOH                                                       Kantor Cabang: SENAYAN • Mata Uang: IDR

           Saldo Awal                       Total Pemasukan                     Total Pengeluaran                       Saldo Akhir
           100,000                           +1,000,000                           -52,500                           1,047,500

  Tanggal & Waktu                           Rincian Transaksi                               Nominal (IDR)                        Saldo (IDR)

                        Saldo Awal                                                                                                    100,000

       01 Oct 2026      Pembayaran Qris
                                                                                                 -50,000                             50,000
     02:42:52 WIB       TOKO R&R, KEJAJAR - WONOSOBO

       30 Oct 2026      Transfer
                                                                                            +1,000,000                          1,050,000
               PT Bank Negara Indonesia (Persero) Tbk. berizin dan diawasi oleh Otoritas Jasa Keuangan (OJK) serta merupakan
               peserta penjaminan Lembaga Penjamin Simpanan (LPS).                                                                       1 dari 2
                                                                                               Laporan Mutasi Rekening
                                                                                                                 Periode: 1 - 31 Oktober 2026
Tanggal & Waktu                          Rincian Transaksi                               Nominal (IDR)                        Saldo (IDR)
    16:57:18 WIB   BCA - BUDI
                   SANTOSO PRIBADI

    30 Oct 2026    Biaya
                                                                                                -2,500                          1,047,500
   16:59:22 WIB    Transfer BI-FAST

                        Saldo Akhir                                                                                                   1,047,500
`

func TestParseText(t *testing.T) {
	st, err := ParseText(sample)
	if err != nil {
		t.Fatal(err)
	}
	if st.AccountNo != "1234567890" || st.AccountName != "BUDI SANTOSO" || st.Product != "TAPLUS PEGAWAI" {
		t.Errorf("akun salah: %+v", st)
	}
	if got := st.PeriodStart.Format("2006-01-02") + ".." + st.PeriodEnd.Format("2006-01-02"); got != "2026-10-01..2026-10-31" {
		t.Errorf("periode = %s", got)
	}
	if len(st.Transactions) != 3 {
		t.Fatalf("jumlah transaksi = %d", len(st.Transactions))
	}
	tx := st.Transactions[1]
	if tx.Type != "Transfer" || tx.Description != "BCA - BUDI SANTOSO PRIBADI" || tx.Amount != 100000000 {
		t.Errorf("transaksi lintas halaman salah: %+v", tx)
	}
	if tx.Time.Format("2006-01-02 15:04:05") != "2026-10-30 16:57:18" {
		t.Errorf("waktu = %s", tx.Time)
	}
	if p := st.Validate(); len(p) != 0 {
		t.Errorf("validasi gagal: %v", p)
	}
}

func TestValidateDetectsMismatch(t *testing.T) {
	st, err := ParseText(strings.Replace(sample, "-50,000", "-5,000", 1))
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Validate()) == 0 {
		t.Fatal("seharusnya gagal validasi")
	}
}

func TestParseAmount(t *testing.T) {
	cases := map[string]int64{
		"1,200,000": 120000000, "+8,693,502": 869350200, "-2,500": -250000,
		"2": 200, "-2,500.50": -250050, "0": 0,
	}
	for in, want := range cases {
		got, err := parseAmount(in)
		if err != nil || got != want {
			t.Errorf("parseAmount(%q) = %d, %v; mau %d", in, got, err, want)
		}
	}
}
