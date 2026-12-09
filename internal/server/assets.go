package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/http"
	"strings"
)

// Aset statis dengan cache-busting.
//
// Di balik Cloudflare, file .js/.css di-cache di edge (default ±2 jam). Tanpa versi di URL,
// setelah deploy browser bisa mendapat index.html baru tetapi app.js lama → tombol baru
// tidak berfungsi. Karena itu setiap URL aset di HTML diberi ?v=<hash isi file>, dan:
//   - HTML              → Cache-Control: no-cache (selalu dicek ulang)
//   - aset dengan ?v=   → disimpan setahun (URL berubah otomatis saat isinya berubah)
//   - aset tanpa ?v=    → no-cache
type assets struct {
	fsys  fs.FS
	pages map[string][]byte // index.html, login.html yang URL asetnya sudah diberi versi
}

func newAssets(fsys fs.FS) (*assets, error) {
	a := &assets{fsys: fsys, pages: map[string][]byte{}}
	versions := map[string]string{}
	for _, name := range []string{"app.js", "login.js", "style.css", "favicon.svg"} {
		b, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(b)
		versions[name] = hex.EncodeToString(sum[:])[:12]
	}
	for _, page := range []string{"index.html", "login.html"} {
		b, err := fs.ReadFile(fsys, page)
		if err != nil {
			return nil, err
		}
		for name, v := range versions {
			for _, attr := range []string{`src="/`, `href="/`} {
				b = bytes.ReplaceAll(b, []byte(attr+name+`"`), []byte(attr+name+"?v="+v+`"`))
			}
		}
		a.pages[page] = b
	}
	return a, nil
}

func (a *assets) servePage(w http.ResponseWriter, page string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(a.pages[page])
}

// static melayani file lain dari fsys dengan header cache yang sesuai.
func (a *assets) static() http.Handler {
	files := http.FileServerFS(a.fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/" || r.URL.Path == "/index.html":
			a.servePage(w, "index.html")
			return
		case r.URL.Path == "/login.html":
			a.servePage(w, "login.html")
			return
		case r.URL.Query().Get("v") != "":
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		default:
			w.Header().Set("Cache-Control", "no-cache")
		}
		if strings.HasSuffix(r.URL.Path, "/") && r.URL.Path != "/" {
			http.NotFound(w, r) // jangan tampilkan daftar isi folder
			return
		}
		files.ServeHTTP(w, r)
	})
}
