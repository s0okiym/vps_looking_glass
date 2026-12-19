package panel

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/s0okiym/vps_looking_glass/internal/store"
)

// The two ends use the same local port: on the dashboard host it belongs
// to the existing SSH LocalForward, on the node to this HTTP service.
const nodeAddress = "127.0.0.1:29100"
const nodePath = "/v1/history"

func peerCredential() (string, error) {
	dir := os.Getenv("CREDENTIALS_DIRECTORY")
	if dir == "" {
		return "", errors.New("missing peer credentials directory")
	}
	data, err := os.ReadFile(filepath.Join(dir, "vlg-peer-token"))
	if err != nil {
		return "", err
	}
	data = bytes.TrimSpace(data)
	if !hexToken.Match(data) {
		return "", errors.New("invalid peer credential format")
	}
	return string(data), nil
}

// RunNode stores local samples and exposes only a machine-authenticated,
// read-only data endpoint. Never mount browser routes or diagnostic commands.
func RunNode(ctx context.Context) error {
	token, err := peerCredential()
	if err != nil {
		return err
	}
	db, err := store.Open("/var/lib/vlg/history.db")
	if err != nil {
		return err
	}
	defer db.Close()
	p := panel{db: db}
	return p.runServer(ctx, nodeAddress, p.nodeHandler(token))
}

func (v window) start(now int64) int64 { return (now - v.duration) / v.step * v.step }

func (p *panel) nodeHandler(token string) http.Handler {
	expected := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet || r.URL.Path != nodePath {
			http.NotFound(w, r)
			return
		}
		if token == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), expected) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		q := r.URL.Query()
		v, ok := ranges[q.Get("range")]
		if !ok || len(q["range"]) != 1 || len(q["since"]) > 1 {
			http.Error(w, "invalid window", http.StatusBadRequest)
			return
		}
		now := time.Now().Unix()
		from := v.start(now)
		if q.Has("since") {
			t, err := strconv.ParseInt(q.Get("since"), 10, 64)
			if err != nil || t < 0 || t > now || t%v.step != 0 {
				http.Error(w, "invalid cursor", http.StatusBadRequest)
				return
			}
			from = max(from, t)
		}
		// Snapshot before the query: the caller will always re-read the
		// bucket containing this sample, including after a delayed write.
		info := p.summary(now, v.step, true)
		info.ID, info.Nodes = "sg", nil
		points, err := p.db.History(from, now, v.step)
		if err != nil {
			log.Printf("read node history: %v", err)
			http.Error(w, "history unavailable", http.StatusServiceUnavailable)
			return
		}
		for i := range points {
			points[i].Unit = publicUnit(points[i].Unit)
		}
		writeHistory(w, r, info, func(out io.Writer) { _ = json.NewEncoder(out).Encode(points) })
	})
}
