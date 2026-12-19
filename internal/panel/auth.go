package panel

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net"
	"net/http"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
)

// The public mount never accepts authentication keys in request URLs.
const publicPrefix = "/looking-glass"

type auth struct {
	password   []byte
	cookieName string
	prefix     string
	lifetime   time.Duration
	mu         sync.Mutex
	sessions   map[string]time.Time
	failures   int
	reset      time.Time
}

func newAuth(pw []byte) *auth {
	return &auth{password: pw, cookieName: "vlg_session", lifetime: 12 * time.Hour, sessions: map[string]time.Time{}}
}

// Separate session tables and failure counters keep the local SSH fallback
// usable during failed sign-in attempts on the public endpoint.
func newPublicAuth(pw []byte) *auth {
	a := newAuth(pw)
	a.cookieName = "__Secure-vlg_session"
	a.prefix = publicPrefix
	a.lifetime = 2 * time.Hour
	return a
}

func (a *auth) setCookie(w http.ResponseWriter, token string, age int) {
	http.SetCookie(w, &http.Cookie{Name: a.cookieName, Path: a.prefix + "/", Value: token,
		Secure: a.prefix != "", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: age})
}

func (a *auth) valid(r *http.Request) bool {
	c, err := r.Cookie(a.cookieName)
	if err != nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sessions[c.Value].After(time.Now())
}

func (a *auth) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(a.cookieName); err == nil {
		a.mu.Lock()
		delete(a.sessions, c.Value)
		a.mu.Unlock()
	}
	a.setCookie(w, "", -1)
	http.Redirect(w, r, a.prefix+"/login", http.StatusSeeOther)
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
		http.Redirect(w, r, a.prefix+"/login?invalid", http.StatusSeeOther)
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
	a.sessions[token] = now.Add(a.lifetime)
	a.setCookie(w, token, int(a.lifetime.Seconds()))
	http.Redirect(w, r, a.prefix+"/", http.StatusSeeOther)
}

var hostPattern = regexp.MustCompile(`^([a-z0-9][a-z0-9-]{0,62}\.)+[a-z][a-z0-9-]{0,62}$`)

// A reverse proxy must overwrite Host and X-Forwarded-Proto. Do not rely on
// caller-provided X-Forwarded-Host, X-Real-IP or X-Forwarded-For.
func entrypoints(local, public http.Handler, publicHost string, linkMode bool) http.Handler {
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
		if public != nil && publicHost != "" && r.Host == publicHost {
			w.Header().Set("X-Robots-Tag", "noindex, nofollow, noarchive")
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
			site := r.Header.Get("Sec-Fetch-Site")
			// Permit bookmarked pages, including legacy login URLs. Assets and
			// metrics remain same-origin even when link access is enabled.
			page := r.URL.Path
			landing := r.Method == http.MethodGet && (page == publicPrefix+"/" || page == publicPrefix+"/login" ||
				(linkMode && (page == publicPrefix+"/login.html" || page == publicPrefix+"/guide.html")))
			if r.Header.Get("X-Forwarded-Proto") != "https" ||
				(origin != "" && origin != "https://"+publicHost) ||
				(r.Method == http.MethodPost && origin == "") ||
				(!landing && (site == "same-site" || site == "cross-site")) {
				http.Error(w, "请求来源不符合要求", http.StatusForbidden)
				return
			}
			if !strings.HasPrefix(r.URL.Path, publicPrefix+"/") || r.URL.RawPath != "" ||
				(r.URL.Path != publicPrefix+"/" && path.Clean(r.URL.Path) != r.URL.Path) {
				http.NotFound(w, r)
				return
			}
			public.ServeHTTP(w, r)
			return
		}
		if (host != "127.0.0.1" && host != "localhost" && host != "::1") ||
			(origin != "" && origin != "http://"+r.Host) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			http.Error(w, "仅允许从本机访问", http.StatusForbidden)
			return
		}
		local.ServeHTTP(w, r)
	})
}
