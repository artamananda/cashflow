// cashflow: dashboard keuangan dari PDF mutasi rekening BNI.
package main

import (
	"bufio"
	"context"
	"embed"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"cashflow/internal/server"
	"cashflow/internal/store"
)

//go:embed web
var webFS embed.FS

// loadDotEnv membaca file .env sederhana (KEY=VALUE) tanpa menimpa env yang sudah ada.
func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.Trim(strings.TrimSpace(v), `"'`)
		if _, exists := os.LookupEnv(k); !exists {
			os.Setenv(k, v)
		}
	}
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// healthcheck dipakai oleh HEALTHCHECK Docker: `cashflow healthcheck`.
func healthcheck() {
	host, port, err := net.SplitHostPort(env("ADDR", "127.0.0.1:8080"))
	if err != nil {
		os.Exit(1)
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	c := http.Client{Timeout: 4 * time.Second}
	res, err := c.Get("http://" + net.JoinHostPort(host, port) + "/healthz")
	if err != nil || res.StatusCode != http.StatusOK {
		os.Exit(1)
	}
	os.Exit(0)
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		healthcheck()
	}
	loadDotEnv(".env")
	ctx := context.Background()

	st, err := store.Open(ctx, env("DATABASE_URL", "postgres://localhost:5432/cashflow?sslmode=disable"))
	if err != nil {
		log.Fatal(err)
	}
	user, pass := os.Getenv("APP_USERNAME"), os.Getenv("APP_PASSWORD")
	if user == "" || len(pass) < 8 {
		log.Fatal("APP_USERNAME dan APP_PASSWORD (minimal 8 karakter) wajib diisi di .env")
	}
	static, _ := fs.Sub(webFS, "web")
	srv := &server.Server{
		Auth:            server.NewAuth(user, pass, os.Getenv("SESSION_SECRET")),
		Store:           st,
		DefaultPassword: os.Getenv("PDF_PASSWORD"),
		Static:          static,
	}

	addr := env("ADDR", "127.0.0.1:8080")
	log.Printf("cashflow berjalan di http://%s", addr)
	handler, err := srv.Routes()
	if err != nil {
		log.Fatal(err)
	}
	log.Fatal(http.ListenAndServe(addr, handler))
}
