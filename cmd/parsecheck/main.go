// parsecheck: alat CLI untuk mengecek hasil parse sebuah PDF mutasi tanpa menyimpan ke database.
//
//	go run ./cmd/parsecheck -pw 123456 file.pdf
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"

	"cashflow/internal/parser"
)

func main() {
	pw := flag.String("pw", os.Getenv("PDF_PASSWORD"), "PIN/password PDF")
	asJSON := flag.Bool("json", false, "cetak semua transaksi sebagai JSON")
	flag.Parse()
	exit := 0
	for _, f := range flag.Args() {
		st, err := parser.ParsePDF(context.Background(), f, *pw)
		var verr *parser.ValidationError
		if err != nil && !errors.As(err, &verr) {
			fmt.Fprintf(os.Stderr, "%s: %v\n", f, err)
			exit = 1
			continue
		}
		fmt.Printf("%s\n  %s %s (%s) periode %s s/d %s\n  %d transaksi | saldo awal %d | masuk %d | keluar %d | saldo akhir %d (sen)\n",
			f, st.Bank, st.AccountNo, st.AccountName,
			st.PeriodStart.Format("2006-01-02"), st.PeriodEnd.Format("2006-01-02"),
			len(st.Transactions), st.OpeningBalance, st.TotalIn, st.TotalOut, st.ClosingBalance)
		if verr != nil {
			fmt.Println("  VERIFIKASI GAGAL:")
			for _, p := range verr.Problems {
				fmt.Println("   -", p)
			}
			exit = 1
		} else {
			fmt.Println("  verifikasi saldo: OK")
		}
		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(st.Transactions)
		}
	}
	os.Exit(exit)
}
