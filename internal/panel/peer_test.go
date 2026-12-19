package panel

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/s0okiym/vps_looking_glass/internal/record"
	"github.com/s0okiym/vps_looking_glass/internal/store"
)

func testPanel(t *testing.T) *panel {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return &panel{db: db, auth: newAuth(nil), node: "private-host", kernel: "private-release", cache: make(map[string]cached)}
}

func TestNodeBoundary(t *testing.T) {
	token := strings.Repeat("b", 64)
	handler := testPanel(t).nodeHandler(token)
	tests := []struct {
		method, path, auth string
		status             int
	}{
		{"GET", "/", "Bearer " + token, 404},
		{"GET", "/api/history", "Bearer " + token, 404},
		{"POST", nodePath, "Bearer " + token, 404},
		{"GET", nodePath + "?range=15m", "", 401},
		{"GET", nodePath + "?range=15m", "Bearer wrong", 401},
		{"GET", nodePath + "?range=never", "Bearer " + token, 400},
		{"GET", nodePath + "?range=1h&since=1", "Bearer " + token, 400},
		{"GET", nodePath + "?range=15m&since=99999999900", "Bearer " + token, 400},
		{"GET", nodePath + "?range=15m&since=-5", "Bearer " + token, 400},
		{"GET", nodePath + "?range=15m", "Bearer " + token, 200},
	}
	for _, tt := range tests {
		req := httptest.NewRequest(tt.method, tt.path, nil)
		req.Header.Set("Authorization", tt.auth)
		req.AddCookie(&http.Cookie{Name: "__Secure-vlg_session", Value: token})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != tt.status || strings.Contains(w.Body.String(), token) || w.Header().Get("Set-Cookie") != "" {
			t.Fatal(tt.path, w.Code)
		}
	}
}

func TestPeerWindowsAndRecovery(t *testing.T) {
	const machine = "independent-test-machine-token"
	node, hub := testPanel(t), testPanel(t)
	hub.sessions["browser"] = time.Now().Add(time.Hour)
	base := time.Now().Unix()/5*5 - 20
	add := func(p *panel, stamp int64, value float64) {
		point := record.New(stamp)
		point.M["probe.net"], point.M["cpu.busy"] = 1, value
		point.Unit = "private-unit.service"
		if err := p.db.Append(point); err != nil {
			t.Fatal(err)
		}
		p.data.update(point, nil)
	}
	add(node, base, 10)
	add(node, base+5, 20)
	add(hub, base+5, 80)
	handler := node.nodeHandler(machine)
	var calls atomic.Int32
	var down atomic.Bool
	var cursor atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+machine || r.Header.Get("Cookie") != "" || r.Header.Get("X-Browser") != "" || r.URL.Query().Has("destination") {
			t.Error("browser data or headers crossed the tunnel")
		}
		stamp, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
		cursor.Store(stamp)
		if down.Load() {
			http.Error(w, "unavailable", 503)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	hub.peer = newPeer(machine)
	hub.peer.endpoint = server.URL + nodePath
	routes := hub.routes()
	type reply struct {
		summary
		Points []record.Point `json:"points"`
	}
	request := func(query string, auth bool, status int) reply {
		req := httptest.NewRequest("GET", "http://127.0.0.1:19090/api/history?"+query, nil)
		req.Header.Set("X-Browser", "private")
		req.Header.Set("Authorization", "Bearer browser")
		if auth {
			req.AddCookie(&http.Cookie{Name: "vlg_session", Value: "browser"})
		}
		w := httptest.NewRecorder()
		routes.ServeHTTP(w, req)
		var v reply
		if status != w.Code || strings.Contains(w.Body.String(), machine) {
			t.Errorf("%s unexpected status %d", query, w.Code)
		}
		if status == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
				t.Error(err)
			}
			if v.ID == "sg" && strings.Contains(w.Body.String(), "private-") {
				t.Error("unsanitized node response")
			}
		}
		return v
	}
	request("node=sg", false, 401)
	for _, bad := range []string{"node=other", "node=mira&node=sg", "node=sg&range=invalid", "node=http://127.0.0.1/"} {
		request(bad, true, 400)
	}
	local := request("range=15m", true, 200)
	if local.ID != "mira" || len(local.Nodes) != 2 || local.Latest.M["cpu.busy"] != 80 || calls.Load() != 0 {
		t.Fatal("local query touched peer")
	}
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got := request("node=sg&range=15m&since=123&destination=fake", true, 200)
			if got.ID != "sg" || got.Offline || len(got.Points) != 2 || got.Latest.M["cpu.busy"] != 20 {
				t.Error("invalid cold load")
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 || cursor.Load() != 0 {
		t.Fatal("duplicate fetch or browser-supplied cursor")
	}
	expire := func(k string) { hub.peer.windows[k].next = time.Time{} }
	add(node, base+6, 30)
	add(node, base+10, 45)
	expire("15m")
	newer := request("node=sg", true, 200)
	if cursor.Load() != base+5 || len(newer.Points) != 3 || newer.Points[1].M["cpu.busy"] != 25 || newer.Latest.M["cpu.busy"] != 45 {
		t.Fatal("mutable tail not replaced")
	}
	down.Store(true)
	expire("15m")
	stale := request("node=sg", true, 200)
	if !stale.Offline || stale.Now != newer.Now || len(stale.Points) != 3 {
		t.Fatal("last good cache not preserved")
	}
	request("node=sg&range=14d", true, 503)
	if request("node=mira", true, 200).Offline {
		t.Fatal("local node polluted")
	}
	down.Store(false)
	add(node, base+15, 55)
	expire("15m")
	back := request("node=sg", true, 200)
	if back.Offline || len(back.Points) != 4 || back.Latest.M["cpu.busy"] != 55 {
		t.Fatal("peer did not recover")
	}
}

func TestMergeBoundary(t *testing.T) {
	v := window{duration: 20, step: 5}
	prior := []remotePoint{{stamp: 75}, {stamp: 80}, {stamp: 85}, {stamp: 90}}
	point := func(t int64) json.RawMessage { return json.RawMessage(fmt.Sprintf(`{"t":%d,"m":{}}`, t)) }
	result, err := mergePoints(v, 100, 90, prior, []json.RawMessage{point(95), point(100)})
	if err != nil || len(result) != 4 || result[0].stamp != 80 || result[2].stamp != 95 {
		t.Fatal("incorrect trim or invented missing bucket")
	}
	for _, rows := range [][]json.RawMessage{{point(85)}, {point(91)}, {point(105)}, {point(95), point(95)}, {point(100), point(95)}, {json.RawMessage(`{"t":95}`)}} {
		if _, err := mergePoints(v, 100, 90, prior, rows); err == nil {
			t.Fatal("invalid delta accepted")
		}
	}
}

func TestPeerNoRedirect(t *testing.T) {
	var leaked atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != nodePath {
			leaked.Store(true)
			return
		}
		http.Redirect(w, r, "/other", 302)
	}))
	defer srv.Close()
	client := newPeer("test")
	client.endpoint = srv.URL + nodePath
	w := httptest.NewRecorder()
	client.serve(w, httptest.NewRequest("GET", "/", nil), "15m", ranges["15m"])
	if w.Code != 503 || leaked.Load() {
		t.Fatal("redirect followed")
	}
}
