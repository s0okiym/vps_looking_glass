package panel

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3"
	assets "github.com/s0okiym/vps_looking_glass/web"
)

const maxLinkSessions = 64

var hexToken = regexp.MustCompile("^[0-9a-f]{64}$")

// linkAccess belongs only to the HTTPS entrypoint. Store one-way digests of
// the key and random session IDs; neither bearer value goes into SQLite.
type linkAccess struct {
	db      *sql.DB
	keyHash [sha256.Size]byte
}

func openLinks(dir, filename string) (*linkAccess, error) {
	if dir == "" {
		return nil, errors.New("missing credentials directory for link access")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "vlg-link-key"))
	if err != nil {
		return nil, err
	}
	key := strings.TrimSuffix(string(raw), "\n")
	if !hexToken.MatchString(key) {
		return nil, errors.New("invalid link credential format")
	}
	db, err := sql.Open("sqlite3", "file:"+filename+"?_busy_timeout=3000&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	a := &linkAccess{db: db, keyHash: sha256.Sum256([]byte(key))}
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS sessions (
		digest BLOB PRIMARY KEY, binding BLOB NOT NULL, expires INTEGER NOT NULL
	) WITHOUT ROWID`)
	if err == nil {
		// Invalidate older grants on rotation even if the old key is later restored.
		_, err = db.Exec("DELETE FROM sessions WHERE binding<>? OR expires<=?", a.keyHash[:], time.Now().Unix())
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return a, nil
}

func (l *linkAccess) issue(now time.Time) (string, int, error) {
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", 0, err
	}
	token := hex.EncodeToString(random[:])
	hash := sha256.Sum256([]byte(token))
	expiry := now.Add(400 * 24 * time.Hour).Unix()
	tx, err := l.db.Begin()
	if err != nil {
		return "", 0, err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("DELETE FROM sessions WHERE expires<=?", now.Unix()); err != nil {
		return "", 0, err
	}
	// Keep the newest devices. Expiry is fixed at creation, never extended.
	if _, err = tx.Exec(`DELETE FROM sessions WHERE digest IN
		(SELECT digest FROM sessions ORDER BY expires DESC LIMIT -1 OFFSET ?)`, maxLinkSessions-1); err != nil {
		return "", 0, err
	}
	if _, err = tx.Exec("INSERT INTO sessions(digest,binding,expires) VALUES (?,?,?)", hash[:], l.keyHash[:], expiry); err != nil {
		return "", 0, err
	}
	if err = tx.Commit(); err != nil {
		return "", 0, err
	}
	return token, int(expiry - now.Unix()), nil
}

func (l *linkAccess) session(r *http.Request, a *auth) (string, int) {
	c, err := r.Cookie(a.cookieName)
	if err != nil || !hexToken.MatchString(c.Value) {
		return "", 0
	}
	hash := sha256.Sum256([]byte(c.Value))
	var expiry int64
	if err = l.db.QueryRow("SELECT expires FROM sessions WHERE digest=? AND binding=?", hash[:], l.keyHash[:]).Scan(&expiry); err != nil {
		return "", 0
	}
	remaining := expiry - time.Now().Unix()
	if remaining <= 0 {
		return "", 0
	}
	return c.Value, int(remaining)
}

func ready(w http.ResponseWriter, status int, ok bool) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]bool{"ready": ok})
}

func (l *linkAccess) claim(w http.ResponseWriter, r *http.Request, a *auth) {
	// entrypoints has already enforced HTTPS, Host and an exact Origin.
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		ready(w, 403, false)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
	var input struct {
		Key string `json:"access_key"`
	}
	if err != nil || json.Unmarshal(raw, &input) != nil {
		ready(w, 403, false)
		return
	}
	got := sha256.Sum256([]byte(input.Key))
	if subtle.ConstantTimeCompare(got[:], l.keyHash[:]) != 1 {
		ready(w, 403, false)
		return
	}
	token, age := l.session(r, a)
	if age == 0 {
		token, age, err = l.issue(time.Now())
		if err != nil {
			ready(w, 503, false)
			return
		}
	}
	a.setCookie(w, token, age)
	ready(w, 200, true)
}

func (l *linkAccess) logout(w http.ResponseWriter, r *http.Request, a *auth) {
	if c, err := r.Cookie(a.cookieName); err == nil {
		hash := sha256.Sum256([]byte(c.Value))
		if _, err = l.db.Exec("DELETE FROM sessions WHERE digest=?", hash[:]); err != nil {
			http.Error(w, "会话撤销失败，请重试", 503)
			return
		}
	}
	a.setCookie(w, "", -1)
	http.Redirect(w, r, publicPrefix+"/", http.StatusSeeOther)
}

// Authorization is checked on every data and asset request. The public
// bootstrap only sees the browser fragment via its same-origin access.js.
func (s *panel) linkRoutes(a *auth) http.Handler {
	l := s.link
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/session/claim", func(w http.ResponseWriter, r *http.Request) { l.claim(w, r, a) })
	mux.HandleFunc("POST /logout", func(w http.ResponseWriter, r *http.Request) { l.logout(w, r, a) })
	files := http.FileServer(http.FS(assets.Files))
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Path
		if loginAsset(name) || name == "/access.js" {
			files.ServeHTTP(w, r)
			return
		}
		token, age := l.session(r, a)
		if name == "/api/session" {
			ready(w, 200, age > 0)
			return
		}
		page := name == "/" || name == "/guide.html"
		login := name == "/login" || name == "/login.html"
		if age == 0 {
			switch {
			case page || login:
				html, err := assets.Files.ReadFile("access.html")
				if err != nil {
					http.Error(w, "引导页不可用", 503)
					return
				}
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Write(html)
			case strings.HasPrefix(name, "/api/"):
				ready(w, 401, false)
			default:
				http.Error(w, "需要访问授权", 403)
			}
			return
		}
		switch {
		case login:
			http.Redirect(w, r, publicPrefix+"/", http.StatusSeeOther)
		case name == "/api/history":
			s.history(w, r, true)
		case strings.Contains(name[1:], "/"):
			http.NotFound(w, r)
		default:
			if page && r.Method == http.MethodGet {
				a.setCookie(w, token, age)
			}
			files.ServeHTTP(w, r)
		}
	})
	return mux
}
