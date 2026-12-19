package panel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/s0okiym/vps_looking_glass/internal/record"
	"github.com/s0okiym/vps_looking_glass/internal/store"
)

func TestReadOnlyHistoryIsolation(t *testing.T) {
	const host = "monitor.example.org"
	const guest = "https://" + host + publicPrefix + "/api/history"
	const local = "http://127.0.0.1:19090/api/history"
	const privateUnit = "private-service-123.service"
	db, err := store.Open(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := panel{auth: newAuth([]byte("test-credential-for-unit-tests-only")), publicHost: host, link: testLinks(t, t.TempDir(), testKey),
		node: "private-hostname", kernel: "private-release", db: db, cache: map[string]cached{}}
	handler := s.routes()
	token, _, err := s.link.issue(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s.sessions["test-session"] = time.Now().Add(time.Hour)
	now := time.Now().Unix()
	for i, unit := range []string{"mira-tts.service", privateUnit} {
		p := record.New(now - 15 + int64(i)*10)
		p.Unit = unit
		p.M["cpu.busy"] = 12.5
		p.M["probe.sched"] = float64(i)
		p.M["probe.net"] = 1
		if err := db.Append(p); err != nil {
			t.Fatal(err)
		}
		s.data.update(p, nil)
	}
	// Warm the cache from both sides in both orders. Offer the private session
	// even to the public reader to ensure it cannot change the response scope.
	for _, url := range []string{local, guest, local, guest + "?range=1h", local + "?range=1h", guest + "?range=1h"} {
		r := httptest.NewRequest("GET", url, nil)
		r.Header.Set("X-Forwarded-Proto", "https")
		r.AddCookie(&http.Cookie{Name: s.cookieName, Value: "test-session"})
		r.AddCookie(&http.Cookie{Name: "__Secure-vlg_session", Value: token})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		var data struct {
			Node, Kernel string
			ReadOnly     *bool
			Latest       record.Point
			Points       []record.Point
			Alerts       []alert
		}
		readOnly := strings.HasPrefix(url, guest)
		if w.Code != 200 || w.Header().Get("Set-Cookie") != "" || json.Unmarshal(w.Body.Bytes(), &data) != nil ||
			data.ReadOnly == nil || *data.ReadOnly != readOnly || len(data.Alerts) == 0 || data.Latest.M["cpu.busy"] != 12.5 {
			t.Fatalf("bad history for %s: %s", url, w.Body.String())
		}
		want := privateUnit
		if readOnly {
			want = "other"
			if data.Node != "Linux" || data.Kernel != "" || strings.Contains(w.Body.String(), "private-") {
				t.Fatal("private fields exposed", w.Body.String())
			}
		} else if data.Node != s.node || data.Kernel != s.kernel {
			t.Fatal("private metadata redacted")
		}
		if data.Latest.Unit != want || !strings.Contains(data.Alerts[0].Message, want) {
			t.Fatal("wrong latest point or notice", w.Body.String())
		}
		if len(data.Points) != 2 || data.Points[0].Unit != "mira-tts.service" || data.Points[1].Unit != want {
			t.Fatal("wrong history scope", w.Body.String())
		}
	}
}
