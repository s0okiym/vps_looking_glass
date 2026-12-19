package panel

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/s0okiym/vps_looking_glass/internal/record"
	"github.com/s0okiym/vps_looking_glass/internal/store"
	assets "github.com/s0okiym/vps_looking_glass/web"
)

type window struct{ duration, step int64 }

var ranges = map[string]window{
	"15m": {900, 5}, "1h": {3600, 10}, "6h": {21600, 30},
	"24h": {86400, 120}, "7d": {604800, 900}, "14d": {1209600, 1800},
}

type cached struct {
	until int64
	data  []byte
}

type panel struct {
	*auth
	db           *store.DB
	data         feed
	node, kernel string
	publicHost   string
	link         *linkAccess
	mu           sync.Mutex
	cache        map[string]cached
}

// Diagnostic commands may target arbitrary systemd units. Keep the eight
// documented names used by the dashboard, but never publish custom targets.
func publicUnit(unit string) string {
	switch unit {
	case "", "multiple", "mira-tts.service", "mira-voicedesign.service", "mira-sfx.service",
		"llama-qwen9b.service", "voice-design-studio.service", "nginx.service", "xray.service", "mira-sg-tunnel.service":
		return unit
	default:
		return "other"
	}
}

func (s *panel) history(w http.ResponseWriter, r *http.Request, readOnly bool) {
	key := r.URL.Query().Get("range")
	if key == "" {
		key = "15m"
	}
	v, ok := ranges[key]
	if !ok {
		http.Error(w, "不支持的时间范围", 400)
		return
	}
	now := time.Now().Unix()
	last, notices := s.data.snapshot(now)
	// Keep public and private encoded windows separate. snapshot returns
	// copies of the latest point and notices, leaving the private feed intact.
	node, kernel := s.node, s.kernel
	if readOnly {
		key = "public:" + key
		node, kernel = "Linux", ""
		last.Unit = publicUnit(last.Unit)
	}
	for i, notice := range notices {
		if notice.unit != "" {
			unit := notice.unit
			if readOnly {
				unit = publicUnit(unit)
			}
			notices[i].Message += " " + unit
		}
	}
	s.mu.Lock()
	page := s.cache[key]
	if page.until <= now || len(page.data) == 0 {
		points, err := s.db.History((now-v.duration)/v.step*v.step, now, v.step)
		if err != nil {
			log.Printf("read history: %v", err)
			notices = append(notices, alert{T: now, Level: "warn", Message: "历史数据暂不可用"})
			page.data = []byte("[]")
		} else {
			if readOnly {
				for i := range points {
					points[i].Unit = publicUnit(points[i].Unit)
				}
			}
			page.data, _ = json.Marshal(points)
			page.until = now + min(v.step, 60)
			if len(points) < 2 {
				page.until = now + 1
			}
			s.cache[key] = page
		}
	}
	s.mu.Unlock()
	meta, err := json.Marshal(struct {
		Node     string       `json:"node"`
		Kernel   string       `json:"kernel"`
		CPUs     int          `json:"cpus"`
		Now      int64        `json:"now"`
		Step     int64        `json:"step"`
		Alerts   []alert      `json:"alerts"`
		Latest   record.Point `json:"latest"`
		ReadOnly bool         `json:"readonly"`
	}{node, kernel, runtime.NumCPU(), now, v.step, notices, last, readOnly})
	if err != nil {
		http.Error(w, "指标无法编码", 500)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Vary", "Accept-Encoding")
	var writer io.Writer = w
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Header().Set("Content-Encoding", "gzip")
		z, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
		defer z.Close()
		writer = z
	}
	// The history is already encoded and can be large. Avoid copying and
	// reparsing a whole JSON array on every five-second refresh.
	writer.Write(meta[:len(meta)-1])
	writer.Write([]byte(`,"points":`))
	writer.Write(page.data)
	writer.Write([]byte("}"))
}

func (s *panel) routes() http.Handler {
	var public http.Handler
	if s.publicHost != "" {
		a := newPublicAuth(s.password)
		if s.link != nil {
			public = s.linkRoutes(a)
		} else {
			public = s.serve(a)
		}
		public = http.StripPrefix(publicPrefix, public)
	}
	return entrypoints(s.serve(s.auth), public, s.publicHost, s.link != nil)
}

func loginAsset(name string) bool {
	return name == "/brand.svg" || name == "/login.css" || name == "/theme.css" || name == "/theme.js"
}

func (s *panel) serve(a *auth) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login", a.login)
	mux.HandleFunc("POST /logout", a.logout)
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
		if a.valid(r) {
			http.Redirect(w, r, a.prefix+"/", http.StatusSeeOther)
			return
		}
		html, _ := assets.Files.ReadFile("login.html")
		msg := ""
		if r.URL.Query().Has("invalid") {
			msg = "口令不正确，请重新输入。"
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(bytes.Replace(html, []byte("<!--message-->"), []byte(msg), 1))
	})
	mux.HandleFunc("GET /api/history", func(w http.ResponseWriter, r *http.Request) {
		if !a.valid(r) {
			http.Error(w, "请重新登录", http.StatusUnauthorized)
			return
		}
		s.history(w, r, false)
	})
	files := http.FileServer(http.FS(assets.Files))
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Path
		if name == "/login.html" {
			http.Redirect(w, r, a.prefix+"/login", http.StatusSeeOther)
			return
		}
		if !loginAsset(name) && !a.valid(r) {
			http.Redirect(w, r, a.prefix+"/login", http.StatusSeeOther)
			return
		}
		if name != "/" && strings.Contains(name[1:], "/") {
			http.NotFound(w, r)
			return
		}
		files.ServeHTTP(w, r)
	})
	return mux
}

func Run(parent context.Context) error {
	credential := filepath.Join(os.Getenv("CREDENTIALS_DIRECTORY"), "vlg-password")
	pw, err := os.ReadFile(credential)
	if err != nil {
		return err
	}
	pw = bytes.TrimSpace(pw)
	if len(pw) < 24 {
		return fmt.Errorf("panel credential too short")
	}
	db, err := store.Open("/var/lib/vlg/history.db")
	if err != nil {
		return err
	}
	defer db.Close()
	node, _ := os.Hostname()
	kernel, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	host := os.Getenv("VLG_PUBLIC_HOST")
	if host != "" && (len(host) > 253 || !hostPattern.MatchString(host) || host == "localhost") {
		return fmt.Errorf("VLG_PUBLIC_HOST must be an exact lowercase DNS host without a scheme, port or path")
	}
	p := panel{
		auth: newAuth(pw), publicHost: host,
		db: db, node: node, kernel: strings.TrimSpace(string(kernel)), cache: make(map[string]cached),
	}
	if os.Getenv("VLG_PUBLIC_LINK") == "1" {
		if host == "" {
			return fmt.Errorf("VLG_PUBLIC_LINK requires VLG_PUBLIC_HOST")
		}
		p.link, err = openLinks(os.Getenv("CREDENTIALS_DIRECTORY"), "/var/lib/vlg/sessions.db")
		if err != nil {
			return fmt.Errorf("opening link authorization: %w", err)
		}
		defer p.link.db.Close()
	}
	c, err := listen()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	srv := http.Server{Addr: "127.0.0.1:19090", Handler: p.routes(), ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 8 * time.Second, WriteTimeout: 12 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192}
	result := make(chan error, 2)
	go func() { result <- p.data.receive(ctx, c, db) }()
	go func() { result <- srv.ListenAndServe() }()
	select {
	case <-ctx.Done():
	case err = <-result:
	}
	cancel()
	c.Close()
	stop, done := context.WithTimeout(context.Background(), 4*time.Second)
	defer done()
	srv.Shutdown(stop)
	return err
}
