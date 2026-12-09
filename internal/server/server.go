package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"cashflow/internal/parser"
	"cashflow/internal/store"
)

type Server struct {
	Auth            *Auth
	Store           *store.Store
	DefaultPassword string
	Static          fs.FS
}

func (s *Server) Routes() (http.Handler, error) {
	web, err := newAssets(s.Static)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := s.Store.DB.Ping(r.Context()); err != nil {
			writeErr(w, http.StatusServiceUnavailable, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /api/login", s.Auth.login)
	mux.HandleFunc("POST /api/logout", s.Auth.logout)
	mux.HandleFunc("GET /api/me", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"username": s.Auth.Username})
	})
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
		if s.Auth.valid(r) {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		web.servePage(w, "login.html")
	})
	mux.HandleFunc("POST /api/upload", s.upload)
	mux.HandleFunc("GET /api/periods", s.periods)
	mux.HandleFunc("GET /api/settings", s.getSettings)
	mux.HandleFunc("PUT /api/settings", s.saveSettings)
	mux.HandleFunc("GET /api/summary", s.summary)
	mux.HandleFunc("GET /api/trend", s.trend)
	mux.HandleFunc("GET /api/transactions", s.transactions)
	mux.HandleFunc("POST /api/transactions", s.createManual)
	mux.HandleFunc("POST /api/transactions/status", s.setStatus)
	mux.HandleFunc("PATCH /api/transactions/{id}", s.updateTransaction)
	mux.HandleFunc("DELETE /api/transactions/{id}", s.deleteTransaction)
	mux.HandleFunc("GET /api/transactions/{id}/splits", s.getSplits)
	mux.HandleFunc("PUT /api/transactions/{id}/splits", s.setSplits)
	mux.HandleFunc("GET /api/lines", s.lines)
	mux.HandleFunc("GET /api/categories", s.categories)
	mux.HandleFunc("POST /api/categories", s.createCategory)
	mux.HandleFunc("PATCH /api/categories/{id}", s.updateCategory)
	mux.HandleFunc("DELETE /api/categories/{id}", s.deleteCategory)
	mux.HandleFunc("GET /api/rules", s.rules)
	mux.HandleFunc("POST /api/rules", s.createRule)
	mux.HandleFunc("DELETE /api/rules/{id}", s.deleteRule)
	mux.HandleFunc("POST /api/rules/reapply", s.reapplyRules)
	mux.HandleFunc("GET /api/statements", s.statements)
	mux.HandleFunc("DELETE /api/statements/{id}", s.deleteStatement)
	mux.Handle("GET /", web.static())
	return logRequests(s.Auth.Middleware(mux)), nil
}

func logRequests(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			log.Printf("%s %s", r.Method, r.URL.RequestURI())
		}
		h.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store") // data keuangan: jangan pernah di-cache (browser/Cloudflare)
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error, extra ...map[string]any) {
	body := map[string]any{"error": err.Error()}
	for _, e := range extra {
		for k, v := range e {
			body[k] = v
		}
	}
	if code >= 500 {
		log.Printf("error: %v", err)
	}
	writeJSON(w, code, body)
}

func pathID(r *http.Request) (int64, error) {
	return strconv.ParseInt(r.PathValue("id"), 10, 64)
}

func respond(w http.ResponseWriter, v any, err error) {
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// upload menerima satu atau beberapa PDF (field "file") dan PIN opsional (field "password").
func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	password := r.FormValue("password")
	if password == "" {
		password = s.DefaultPassword
	}
	files := r.MultipartForm.File["file"]
	if len(files) == 0 {
		writeErr(w, http.StatusBadRequest, errors.New("tidak ada file yang diupload"))
		return
	}
	type result struct {
		File     string              `json:"file"`
		OK       bool                `json:"ok"`
		Error    string              `json:"error,omitempty"`
		Problems []string            `json:"problems,omitempty"`
		Result   *store.ImportResult `json:"result,omitempty"`
	}
	var out []result
	for _, fh := range files {
		res := result{File: fh.Filename}
		ir, problems, err := s.importOne(r, fh.Filename, func() (io.ReadCloser, error) { return fh.Open() }, password)
		res.Result, res.Problems = ir, problems
		if err != nil {
			res.Error = err.Error()
		} else {
			res.OK = true
		}
		out = append(out, res)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) importOne(r *http.Request, name string, open func() (io.ReadCloser, error), password string) (*store.ImportResult, []string, error) {
	src, err := open()
	if err != nil {
		return nil, nil, err
	}
	defer src.Close()
	tmp, err := os.CreateTemp("", "mutasi-*.pdf")
	if err != nil {
		return nil, nil, err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), src); err != nil {
		tmp.Close()
		return nil, nil, err
	}
	tmp.Close()

	st, err := parser.ParsePDF(r.Context(), tmp.Name(), password)
	var verr *parser.ValidationError
	if errors.As(err, &verr) {
		// Jangan simpan data yang tidak konsisten dengan PDF.
		return nil, verr.Problems, errors.New("hasil baca PDF tidak cocok dengan saldo di mutasi — data tidak disimpan")
	}
	if err != nil {
		return nil, nil, err
	}
	ir, err := s.Store.Import(r.Context(), st, filepath.Base(name), hex.EncodeToString(h.Sum(nil)))
	return ir, nil, err
}

// rangeParams membaca ?from=&to= (RFC3339). Kosong = tanpa batas.
func rangeParams(r *http.Request) (from, to *time.Time, err error) {
	parse := func(k string) (*time.Time, error) {
		v := r.URL.Query().Get(k)
		if v == "" {
			return nil, nil
		}
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return nil, fmt.Errorf("parameter %s tidak valid", k)
		}
		return &t, nil
	}
	if from, err = parse("from"); err != nil {
		return
	}
	to, err = parse("to")
	return
}

func (s *Server) periods(w http.ResponseWriter, r *http.Request) {
	p, st, err := s.Store.Periods(r.Context())
	respond(w, map[string]any{"periods": p, "settings": st}, err)
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.Settings(r.Context())
	respond(w, v, err)
}

func (s *Server) saveSettings(w http.ResponseWriter, r *http.Request) {
	var st store.Settings
	if err := json.NewDecoder(r.Body).Decode(&st); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.Store.SaveSettings(r.Context(), st); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) summary(w http.ResponseWriter, r *http.Request) {
	from, to, err := rangeParams(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	v, err := s.Store.Summary(r.Context(), from, to)
	respond(w, v, err)
}

func (s *Server) trend(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.Trend(r.Context())
	respond(w, v, err)
}

func (s *Server) transactions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, to, err := rangeParams(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	f := store.TxFilter{
		From: from, To: to, CategoryID: q.Get("category"), Direction: q.Get("dir"), Query: q.Get("q"),
		Status: q.Get("status"),
	}
	if id := q.Get("id"); id != "" {
		f.ID, _ = strconv.ParseInt(id, 10, 64)
		f.Status = "all"
	}
	v, err := s.Store.Transactions(r.Context(), f)
	respond(w, v, err)
}

func (s *Server) updateTransaction(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var u store.TxUpdate
	if err := json.NewDecoder(r.Body).Decode(&u); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	n, err := s.Store.UpdateTransaction(r.Context(), id, u)
	if errors.Is(err, pgx.ErrNoRows) {
		writeErr(w, http.StatusNotFound, errors.New("transaksi tidak ditemukan"))
		return
	}
	respond(w, map[string]int{"affected": n}, err)
}

func (s *Server) createManual(w http.ResponseWriter, r *http.Request) {
	var m store.ManualTx
	if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	id, err := s.Store.CreateManual(r.Context(), m)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"id": id})
}

func (s *Server) setStatus(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs    []int64 `json:"ids"`
		Status string  `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	n, err := s.Store.SetStatus(r.Context(), body.IDs, body.Status)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"affected": n})
}

func (s *Server) getSplits(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	v, err := s.Store.Splits(r.Context(), id)
	respond(w, v, err)
}

func (s *Server) setSplits(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var body struct {
		Splits []store.Split `json:"splits"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	err = s.Store.SetSplits(r.Context(), id, body.Splits)
	if errors.Is(err, pgx.ErrNoRows) {
		writeErr(w, http.StatusNotFound, errors.New("transaksi tidak ditemukan"))
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) lines(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, to, err := rangeParams(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	v, err := s.Store.Lines(r.Context(), store.TxFilter{
		From: from, To: to, CategoryID: q.Get("category"), Direction: q.Get("dir"), Status: q.Get("status"),
	})
	respond(w, v, err)
}

func (s *Server) deleteTransaction(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	err = s.Store.DeleteTransaction(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		writeErr(w, http.StatusNotFound, errors.New("transaksi tidak ditemukan"))
		return
	}
	respond(w, map[string]bool{"ok": true}, err)
}

func (s *Server) categories(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.Categories(r.Context())
	respond(w, v, err)
}

func (s *Server) createCategory(w http.ResponseWriter, r *http.Request) {
	var body struct{ Name, Kind, Color, Icon string }
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	id, err := s.Store.CreateCategory(r.Context(), body.Name, body.Kind, body.Color, body.Icon)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"id": id})
}

func (s *Server) updateCategory(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var body struct{ Name, Color, Icon string }
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	respond(w, map[string]bool{"ok": true}, s.Store.UpdateCategory(r.Context(), id, body.Name, body.Color, body.Icon))
}

func (s *Server) deleteCategory(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	respond(w, map[string]bool{"ok": true}, s.Store.DeleteCategory(r.Context(), id))
}

func (s *Server) rules(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.Rules(r.Context())
	respond(w, v, err)
}

func (s *Server) createRule(w http.ResponseWriter, r *http.Request) {
	var rl store.Rule
	if err := json.NewDecoder(r.Body).Decode(&rl); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	n, err := s.Store.CreateRule(r.Context(), rl)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"categorized": n})
}

func (s *Server) deleteRule(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	respond(w, map[string]bool{"ok": true}, s.Store.DeleteRule(r.Context(), id))
}

func (s *Server) reapplyRules(w http.ResponseWriter, r *http.Request) {
	n, err := s.Store.ReapplyRules(r.Context())
	respond(w, map[string]int{"categorized": n}, err)
}

func (s *Server) statements(w http.ResponseWriter, r *http.Request) {
	v, err := s.Store.Statements(r.Context())
	respond(w, v, err)
}

func (s *Server) deleteStatement(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	respond(w, map[string]bool{"ok": true}, s.Store.DeleteStatement(r.Context(), id))
}
