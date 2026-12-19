package panel

import (
	"mime"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGuideAndThemeAccess(t *testing.T) {
	const host = "monitor.example.org"
	const pass = "test-credential-for-unit-tests-only"
	for _, site := range []struct {
		name, origin, path string
	}{
		{"local", "http://127.0.0.1:19090", "/"},
		{"public", "https://" + host, publicPrefix + "/"},
	} {
		t.Run(site.name, func(t *testing.T) {
			s := panel{auth: newAuth([]byte(pass)), publicHost: host}
			handler := s.routes()
			call := func(method, file string, session *http.Cookie, status int) *httptest.ResponseRecorder {
				t.Helper()
				body := ""
				if file == "login" {
					body = "password=" + pass
				}
				r := httptest.NewRequest(method, site.origin+site.path+file, strings.NewReader(body))
				if method == http.MethodPost {
					r.Header.Set("Origin", site.origin)
					r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				}
				if site.path != "/" {
					r.Header.Set("X-Forwarded-Proto", "https")
				}
				if session != nil {
					r.AddCookie(session)
				}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				if w.Code != status {
					t.Fatalf("%s %s: got %d, want %d", method, file, w.Code, status)
				}
				return w
			}
			read := func(file, want string, session *http.Cookie) string {
				t.Helper()
				w := call(http.MethodGet, file, session, http.StatusOK)
				media, _, err := mime.ParseMediaType(w.Header().Get("Content-Type"))
				if err != nil || media != want && !(want == "text/javascript" && media == "application/javascript") {
					t.Fatalf("%s: unexpected content type %q", file, w.Header().Get("Content-Type"))
				}
				body := strings.TrimSpace(w.Body.String())
				if body == "" {
					t.Fatalf("%s: empty asset", file)
				}
				return body
			}
			blocked := func(session *http.Cookie) {
				t.Helper()
				for _, file := range []string{"guide.html", "guide.css", "diagrams.css"} {
					w := call(http.MethodGet, file, session, http.StatusSeeOther)
					if location := w.Header().Get("Location"); location != site.path+"login" {
						t.Fatalf("%s: unexpected redirect to %q", file, location)
					}
				}
			}

			read("theme.js", "text/javascript", nil)
			read("theme.css", "text/css", nil)
			read("brand.svg", "image/svg+xml", nil)
			read("login.css", "text/css", nil)
			guide := func(session *http.Cookie) {
				t.Helper()
				if !strings.Contains(read("guide.html", "text/html", session), "<svg") {
					t.Fatal("guide contains no inline SVG")
				}
				read("guide.css", "text/css", session)
				read("diagrams.css", "text/css", session)
			}
			blocked(nil)
			login := call(http.MethodPost, "login", nil, http.StatusSeeOther)
			cookies := login.Result().Cookies()
			if len(cookies) != 1 || cookies[0].Value == "" {
				t.Fatal("login did not issue a session")
			}
			session := cookies[0]
			guide(session)
			call(http.MethodPost, "logout", session, http.StatusSeeOther)
			blocked(session) // Replay the old cookie to verify server-side invalidation.
		})
	}
}
