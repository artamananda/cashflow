package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	cookieName  = "cashflow_session"
	sessionTTL  = 30 * 24 * time.Hour
	maxFails    = 5
	lockoutTime = 15 * time.Minute
)

// Auth: login satu pengguna dari env (APP_USERNAME / APP_PASSWORD).
// Sesi disimpan di cookie yang ditandatangani HMAC dengan SESSION_SECRET.
type Auth struct {
	Username string
	Password string
	Secret   []byte

	mu    sync.Mutex
	fails map[string]*failInfo
}

type failInfo struct {
	count int
	until time.Time
}

func NewAuth(user, pass, secret string) *Auth {
	key := []byte(secret)
	if secret == "" {
		key = make([]byte, 32)
		_, _ = rand.Read(key)
		log.Print("PERINGATAN: SESSION_SECRET kosong — memakai secret acak, semua sesi login hilang saat aplikasi restart")
	}
	return &Auth{Username: user, Password: pass, Secret: key, fails: map[string]*failInfo{}}
}

func (a *Auth) sign(payload string) string {
	m := hmac.New(sha256.New, a.Secret)
	m.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (a *Auth) newToken() string {
	payload := a.Username + "|" + strconv.FormatInt(time.Now().Add(sessionTTL).Unix(), 10)
	enc := base64.RawURLEncoding.EncodeToString([]byte(payload))
	return enc + "." + a.sign(enc)
}

func (a *Auth) valid(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}
	enc, sig, ok := strings.Cut(c.Value, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(a.sign(enc))) {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		return false
	}
	user, exp, ok := strings.Cut(string(raw), "|")
	expUnix, err := strconv.ParseInt(exp, 10, 64)
	return ok && err == nil && user == a.Username && time.Now().Unix() < expUnix
}

// clientIP: di balik Cloudflare Tunnel, IP asli ada di CF-Connecting-IP.
func clientIP(r *http.Request) string {
	if ip := r.Header.Get("CF-Connecting-IP"); ip != "" {
		return ip
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return host
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

func (a *Auth) setCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode,
	})
}

func (a *Auth) login(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	a.mu.Lock()
	f := a.fails[ip]
	if f != nil && time.Now().Before(f.until) {
		a.mu.Unlock()
		writeErr(w, http.StatusTooManyRequests, errors.New("terlalu banyak percobaan gagal, coba lagi 15 menit lagi"))
		return
	}
	a.mu.Unlock()

	var body struct{ Username, Password string }
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	userOK := subtle.ConstantTimeCompare([]byte(body.Username), []byte(a.Username)) == 1
	passOK := subtle.ConstantTimeCompare([]byte(body.Password), []byte(a.Password)) == 1
	if !userOK || !passOK {
		a.mu.Lock()
		if f == nil || time.Now().After(f.until) && f.count >= maxFails {
			f = &failInfo{}
			a.fails[ip] = f
		}
		f.count++
		if f.count >= maxFails {
			f.until = time.Now().Add(lockoutTime)
		}
		a.mu.Unlock()
		log.Printf("login gagal dari %s", ip)
		time.Sleep(700 * time.Millisecond)
		writeErr(w, http.StatusUnauthorized, errors.New("username atau password salah"))
		return
	}
	a.mu.Lock()
	delete(a.fails, ip)
	a.mu.Unlock()
	a.setCookie(w, r, a.newToken(), int(sessionTTL.Seconds()))
	writeJSON(w, http.StatusOK, map[string]string{"username": a.Username})
}

func (a *Auth) logout(w http.ResponseWriter, r *http.Request) {
	a.setCookie(w, r, "", -1)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// sameOrigin menolak request yang mengubah data dari situs lain (CSRF).
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host == r.Host
}

// public: halaman/aset yang boleh diakses tanpa login.
var public = map[string]bool{
	"/login": true, "/login.html": true, "/style.css": true, "/login.js": true, "/favicon.svg": true,
	"/api/login": true, "/healthz": true,
}

func (a *Auth) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
			writeErr(w, http.StatusForbidden, errors.New("origin tidak diizinkan"))
			return
		}
		if public[r.URL.Path] || a.valid(r) {
			next.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeErr(w, http.StatusUnauthorized, errors.New("silakan login"))
			return
		}
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	})
}
