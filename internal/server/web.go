package server

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/alim-tg/dozor/web"
)

const cookieName = "dozor_session"

func (s *Server) routes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/node/report", s.handleReport)
	mux.HandleFunc("GET /api/ping/{id}", s.handlePing)
	mux.HandleFunc("POST /api/ping/{id}", s.handlePing)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /auth", s.handleAuth)
	mux.HandleFunc("POST /logout", s.handleLogout)
	api := func(pattern string, h func(*http.Request) (any, error)) {
		mux.HandleFunc(pattern, s.authed(func(w http.ResponseWriter, r *http.Request) {
			v, err := h(r)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, v)
		}))
	}
	api("GET /api/overview", s.apiOverview)
	api("GET /api/check/{id}", s.apiCheck)
	api("GET /api/nodes/{name}", s.apiNode)
	api("GET /api/seo", s.apiSEO)
	api("GET /api/seo/{site}", s.apiSEOSite)
	api("GET /api/traffic", s.apiTraffic)
	api("GET /api/umami", func(r *http.Request) (any, error) {
		st, err := s.umamiStats(r.Context(), r.URL.Query().Get("site"), r.URL.Query().Get("range"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"stats": st, "sites": s.umamiSites(r.Context())}, nil
	})
	api("GET /api/live", func(r *http.Request) (any, error) { return s.umamiLive(r.Context()) })
	api("GET /api/incidents", s.apiIncidents)
	api("GET /api/infra", s.apiInfra)
	api("POST /api/action", s.apiAction)
	static, _ := fs.Sub(web.Files, "dist")
	files := http.FileServer(http.FS(static))
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'")
		files.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func (s *Server) authed(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.devAuth || s.validSession(r) {
			h(w, r)
			return
		}
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "login"})
	}
}

func (s *Server) validSession(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	if err != nil || len(c.Value) < 32 {
		return false
	}
	var exp int64
	if s.db.QueryRow(`select expires from sessions where token=?`, c.Value).Scan(&exp) != nil {
		return false
	}
	return exp > time.Now().UnixMilli()
}

func (s *Server) handleAuth(w http.ResponseWriter, r *http.Request) {
	t := r.URL.Query().Get("t")
	res, err := s.db.Exec(`delete from login_tokens where token=? and expires > ?`, t, time.Now().UnixMilli())
	n, _ := res.RowsAffected()
	if err != nil || n == 0 || t == "" {
		http.Error(w, "Ссылка устарела. Напишите боту /login, чтобы получить новую.", http.StatusUnauthorized)
		return
	}
	session := randomToken()
	exp := time.Now().Add(30 * 24 * time.Hour)
	s.db.Exec(`insert into sessions(token, expires) values(?,?)`, session, exp.UnixMilli())
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: session, Path: "/", Expires: exp, HttpOnly: true, Secure: strings.HasPrefix(s.cfg.PublicURL, "https"), SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/", http.StatusFound)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		s.db.Exec(`delete from sessions where token=?`, c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePing(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	for _, b := range s.cfg.Beats {
		if b.ID == id {
			s.db.Exec(`insert into heartbeats(id, last) values(?,?) on conflict(id) do update set last=excluded.last`, id, time.Now().UnixMilli())
			w.Write([]byte("ok"))
			return
		}
	}
	http.NotFound(w, r)
}
