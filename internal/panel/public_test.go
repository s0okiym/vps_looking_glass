package panel

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPublicEndpoint(t *testing.T) {
	const host = "monitor.example.org"
	const base = "https://" + host
	const path = publicPrefix + "/"
	const local = "http://127.0.0.1:19090"
	const pass = "test-credential-for-unit-tests-only"
	s := panel{auth: newAuth([]byte(pass))}
	var handler = s.routes()
	call := func(method, url, origin, proto string, cookie *http.Cookie, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, url, strings.NewReader("password="+pass))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Forwarded-Proto", proto)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: got %d expected %d", method, url, w.Code, status)
		}
		return w
	}
	call("GET", base+path, "", "https", nil, 403) // off by default
	s.publicHost = host
	handler = s.routes()
	call("GET", base+path, "", "http", nil, 403)
	call("GET", base+"/", "", "https", nil, 404)
	call("GET", "https://other.example.org"+path, "", "https", nil, 403)
	call("GET", base+path+"api/history", "", "https", nil, 401)
	call("GET", base+path+"login", "", "https", nil, 200)
	for _, origin := range []string{"", "null", "http://" + host, "https://other.example.org"} {
		call("POST", base+path+"login", origin, "https", nil, 403)
	}
	res := call("POST", base+path+"login", base, "https", nil, 303)
	if res.Header().Get("Location") != path {
		t.Fatal("login escaped prefix")
	}
	c := res.Result().Cookies()[0]
	if c.Path != path || !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.MaxAge != 7200 || c.Domain != "" {
		t.Fatal("public cookie scope")
	}
	call("GET", base+path, base, "https", c, 200)
	call("GET", base+path+"app.js", base, "https", c, 200)
	call("GET", local+"/api/history", "", "", &http.Cookie{Name: "vlg_session", Value: c.Value}, 401)
	call("POST", base+path+"logout", "https://other.example.org", "https", c, 403)
	out := call("POST", base+path+"logout", base, "https", c, 303)
	if out.Header().Get("Location") != path+"login" || out.Result().Cookies()[0].MaxAge != -1 {
		t.Fatal("logout scope")
	}
	call("GET", base+path+"api/history", "", "https", c, 401)
}
