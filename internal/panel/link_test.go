package panel

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var testKey = strings.Repeat("a0", 32)

func testLinks(t *testing.T, dir, key string) *linkAccess {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "vlg-link-key"), []byte(key+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	l, err := openLinks(dir, filepath.Join(dir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.db.Close() })
	return l
}

func TestLinkCredentials(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sessions.db")
	for i, k := range []string{"", " ", testKey[:63], testKey + "1", strings.ToUpper(testKey), testKey + "\n\n", " " + testKey} {
		if i > 0 {
			if err := os.WriteFile(filepath.Join(dir, "vlg-link-key"), []byte(k), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := openLinks(dir, path); err == nil {
			t.Fatalf("invalid key %d accepted", i)
		}
	}
}

func TestLinkBootstrap(t *testing.T) {
	const host = "monitor.example.org"
	s := panel{auth: newAuth([]byte("test-credential-for-unit-tests-only")), publicHost: host, link: testLinks(t, t.TempDir(), testKey)}
	handler := s.routes()
	for _, file := range []string{"", "login", "login.html", "guide.html", "access.js", "brand.svg", "theme.css", "theme.js", "login.css"} {
		page := file == "" || file == "login" || file == "login.html" || file == "guide.html"
		r := httptest.NewRequest("GET", "https://"+host+publicPrefix+"/"+file, nil)
		r.Header.Set("X-Forwarded-Proto", "https")
		if page {
			r.Header.Set("Sec-Fetch-Site", "cross-site")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 200 || w.Header().Get("Location") != "" || w.Header().Get("Cache-Control") != "no-store" || w.Body.Len() == 0 {
			t.Errorf("%q did not render in place, status %d", file, w.Code)
		}
		if page && !strings.Contains(w.Body.String(), "access.js") {
			t.Errorf("%q did not serve bootstrap", file)
		}
	}
}

func TestLinkAccess(t *testing.T) {
	const host = "monitor.example.org"
	const origin = "https://" + host
	const base = origin + publicPrefix + "/"
	const claim = base + "api/session/claim"
	body := `{"access_key":"` + testKey + `"}`
	dir := t.TempDir()
	s := panel{auth: newAuth([]byte("test-credential-for-unit-tests-only")), publicHost: host, link: testLinks(t, dir, testKey)}
	handler := s.routes()
	var cookie *http.Cookie
	call := func(method, url, source, site, proto, content string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, url, strings.NewReader(content))
		r.Header.Set("X-Forwarded-Proto", proto)
		r.Header.Set("Sec-Fetch-Site", site)
		if source != "" {
			r.Header.Set("Origin", source)
		}
		r.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), testKey) {
			t.Fatalf("%s %s: got %d expected %d without caching or key disclosure", method, url, w.Code, status)
		}
		return w
	}
	get := func(file string, status int) *httptest.ResponseRecorder {
		t.Helper()
		return call("GET", base+file, "", "same-origin", "https", "", status)
	}
	for _, file := range []string{"app.js", "guide.css", "diagrams.css", "views.js"} {
		get(file, 403)
	}
	get("api/history", 401)
	if got := strings.TrimSpace(get("api/session", 200).Body.String()); got != `{"ready":false}` {
		t.Fatal(got)
	}
	call("GET", base, "", "", "http", "", 403)
	call("GET", origin+"/", "", "", "https", "", 404)
	call("GET", "https://other.example.org"+publicPrefix+"/", "", "", "https", "", 403)
	call("GET", base+"../index.html", "", "", "https", "", 404)
	call("GET", base+"api/history", "", "cross-site", "https", "", 403)
	call("POST", base+"login", origin, "same-origin", "https", "", 405)
	for _, badOrigin := range []string{"", "null", "https://outside.invalid"} {
		call("POST", claim, badOrigin, "same-origin", "https", body, 403)
	}
	for _, wrong := range []string{"", "{}", "invalid", body + body, strings.ToUpper(body), strings.Repeat("x", 1025)} {
		if w := call("POST", claim, origin, "same-origin", "https", wrong, 403); len(w.Result().Cookies()) > 0 {
			t.Fatal("failed claim received cookie")
		}
	}

	w := call("POST", claim, origin, "same-origin", "https", body, 200)
	if strings.TrimSpace(w.Body.String()) != `{"ready":true}` || len(w.Result().Cookies()) != 1 {
		t.Fatal("claim failed")
	}
	cookie = w.Result().Cookies()[0]
	if cookie.Name != "__Secure-vlg_session" || cookie.Path != publicPrefix+"/" || cookie.Domain != "" || !cookie.HttpOnly ||
		!cookie.Secure || cookie.SameSite != http.SameSiteStrictMode || !hexToken.MatchString(cookie.Value) || cookie.Value == testKey ||
		cookie.MaxAge != 400*86400 {
		t.Fatal("invalid grant cookie")
	}
	get("app.js", 200)
	again := call("POST", claim, origin, "same-origin", "https", body, 200)
	if got := again.Result().Cookies(); len(got) != 1 || got[0].Value != cookie.Value || got[0].MaxAge > cookie.MaxAge {
		t.Fatal("duplicate claim changed an existing grant")
	}
	call("GET", "http://127.0.0.1:19090/api/history", "", "", "", "", 401)
	if _, err := s.link.db.Exec("UPDATE sessions SET expires=expires-86400"); err != nil {
		t.Fatal(err)
	}
	if err := s.link.db.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "sessions.db"))
	if err != nil || bytes.Contains(raw, []byte(testKey)) || bytes.Contains(raw, []byte(cookie.Value)) {
		t.Fatal("session storage must contain digests only")
	}
	s.link = testLinks(t, dir, testKey)
	handler = s.routes()
	for _, file := range []string{"", "guide.html"} {
		w := get(file, 200)
		cs := w.Result().Cookies()
		if len(cs) != 1 || cs[0].Value != cookie.Value || cs[0].MaxAge > cookie.MaxAge-86400 || cs[0].MaxAge < cookie.MaxAge-86405 {
			t.Fatal("cookie was replaced or expiry was extended")
		}
	}
	if got := strings.TrimSpace(get("api/session", 200).Body.String()); got != `{"ready":true}` {
		t.Fatal(got)
	}
	call("POST", base+"logout", "https://outside.invalid", "", "https", "", 403)
	out := call("POST", base+"logout", origin, "same-origin", "https", "", 303)
	if out.Header().Get("Location") != publicPrefix+"/" || out.Result().Cookies()[0].MaxAge != -1 {
		t.Fatal("logout did not remove cookie")
	}
	get("api/history", 401)
	get("app.js", 403)
}

func TestLinkExpiryRotationAndLimit(t *testing.T) {
	dir := t.TempDir()
	l := testLinks(t, dir, testKey)
	a := newPublicAuth(nil)
	issue := func(now time.Time) *http.Request {
		t.Helper()
		token, _, err := l.issue(now)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("GET", "/", nil)
		r.AddCookie(&http.Cookie{Name: a.cookieName, Value: token})
		return r
	}
	expired := issue(time.Now().Add(-401 * 24 * time.Hour))
	if _, n := l.session(expired, a); n > 0 {
		t.Fatal("accepted expired session")
	}
	var valid *http.Request
	for i := 0; i <= maxLinkSessions; i++ {
		valid = issue(time.Now().Add(time.Duration(i) * time.Second))
	}
	var total int
	if l.db.QueryRow("SELECT COUNT(*) FROM sessions").Scan(&total) != nil || total != maxLinkSessions {
		t.Fatal("unexpected session count", total)
	}
	if _, n := l.session(valid, a); n == 0 {
		t.Fatal("fresh cookie rejected")
	}
	l.db.Close()
	for _, key := range []string{strings.Repeat("12", 32), testKey} {
		l = testLinks(t, dir, key)
		if _, n := l.session(valid, a); n != 0 {
			t.Fatal("rotated grant still accepted")
		}
		l.db.Close()
	}
}
