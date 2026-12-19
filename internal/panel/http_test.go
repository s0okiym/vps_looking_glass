package panel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/s0okiym/vps_looking_glass/internal/record"
	"github.com/s0okiym/vps_looking_glass/internal/store"
)

func TestPanel(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	pw := strings.Repeat("x", 36)
	s := panel{auth: newAuth([]byte(pw)), db: db, cache: map[string]cached{}}
	handler := s.routes()
	const base = "http://127.0.0.1:19090"
	var session *http.Cookie
	call := func(method, path, password, origin string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, base+path, strings.NewReader(url.Values{"password": {password}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
		if session != nil {
			r.AddCookie(session)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s got %d expected %d", method, path, w.Code, want)
		}
		return w
	}
	call("GET", "/api/history", "", "", 401)
	call("POST", "/login", pw, "https://outside.invalid", 403)
	call("POST", "/login", "wrong", base, 303)
	login := call("POST", "/login", pw, base, 303)
	session = login.Result().Cookies()[0]
	if !session.HttpOnly || session.SameSite != http.SameSiteStrictMode {
		t.Fatal("missing cookie safeguards")
	}
	p := record.New(time.Now().Unix())
	p.M["probe.net"] = 1
	p.M["cpu.busy"] = 3.5
	if err = db.Append(p); err != nil {
		t.Fatal(err)
	}
	s.data.update(p, nil)
	for k := range ranges {
		w := call("GET", "/api/history?range="+k, "", "", 200)
		var v struct {
			Latest record.Point
			Points []record.Point
		}
		if json.Unmarshal(w.Body.Bytes(), &v) != nil || len(v.Points) != 1 || v.Latest.M["cpu.busy"] != 3.5 {
			t.Fatal(k, w.Body.String())
		}
	}
	call("GET", "/api/history?range=forever", "", "", 400)
	call("POST", "/logout", "", base, 303)
	call("GET", "/api/history", "", "", 401)
}
func TestHealth(t *testing.T) {
	f := feed{}
	p := record.New(100)
	p.M["probe.net"] = 1
	p.M["psi.cpu_some"] = 40
	for i := 0; i < 8; i++ {
		f.update(p, nil)
		p.T += 5
	}
	_, a := f.snapshot(p.T)
	if len(a) != 1 || a[0].Level != "warn" {
		t.Fatal(a)
	}
	p.M["psi.cpu_some"] = 0
	f.update(p, nil)
	_, a = f.snapshot(p.T + 20)
	if len(a) != 3 || a[1].Level != "info" {
		t.Fatal(a)
	}
}
func TestBaseline(t *testing.T) {
	hist := make([]record.Point, 96)
	for i := range hist {
		hist[i] = record.New(int64(i) * 900)
		hist[i].M = map[string]float64{"rtt.edge.p95_ms": 300, "rtt.edge.samples": 4, "interval": 895}
	}
	if rttLimit(hist) != 450 || rttLimit(hist[:95]) != 0 {
		t.Fatal("unexpected threshold")
	}
	for i := 0; i < 30; i++ {
		delete(hist[i].M, "rtt.edge.p95_ms")
	}
	if rttLimit(hist) != 0 {
		t.Fatal("sparse baseline")
	}
}
