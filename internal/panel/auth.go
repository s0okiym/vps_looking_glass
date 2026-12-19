package panel

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// No third-party assets, URL credentials, persistent sessions or access logs.
const cookieName = "vlg_session"
const lifetime = 12 * time.Hour

type auth struct {
	password []byte
	mu       sync.Mutex
	sessions map[string]time.Time
	failures int
	reset    time.Time
}

func newAuth(pw []byte) *auth { return &auth{password: pw, sessions: map[string]time.Time{}} }

func (a *auth) valid(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sessions[c.Value].After(time.Now())
}

func (a *auth) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		a.mu.Lock()
		delete(a.sessions, c.Value)
		a.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (a *auth) login(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "请求无效", 400)
		return
	}
	now := time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	if now.After(a.reset) {
		a.reset = now.Add(time.Minute)
		a.failures = 0
	}
	if a.failures >= 10 {
		http.Error(w, "尝试次数过多，请稍后重试", 429)
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.PostForm.Get("password")), a.password) != 1 {
		a.failures++
		http.Redirect(w, r, "/login?invalid", http.StatusSeeOther)
		return
	}
	for s, expiry := range a.sessions {
		if expiry.Before(now) {
			delete(a.sessions, s)
		}
	}
	if len(a.sessions) >= 64 {
		http.Error(w, "会话数量已达上限", 429)
		return
	}
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		http.Error(w, "无法创建会话", 500)
		return
	}
	token := hex.EncodeToString(buf[:])
	a.sessions[token] = now.Add(lifetime)
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", Value: token, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: int(lifetime.Seconds())})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func localOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; script-src 'self'; frame-ancestors 'none'; form-action 'self'; object-src 'none'; base-uri 'none'")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = strings.Trim(r.Host, "[]")
		}
		origin := r.Header.Get("Origin")
		if (host != "127.0.0.1" && host != "localhost" && host != "::1") ||
			(origin != "" && origin != "http://"+r.Host) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			http.Error(w, "仅允许从本机访问", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
