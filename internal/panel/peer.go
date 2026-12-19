package panel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

// All destinations and paths are fixed. In particular a browser cannot supply
// an upstream URL, a cursor, an authorization header, cookies or proxy headers.
type peer struct {
	client          *http.Client
	endpoint, token string
	windows         map[string]*remoteWindow
}

type remoteWindow struct {
	mu     sync.Mutex
	next   time.Time
	info   summary
	points []remotePoint
}

type remotePoint struct {
	stamp int64
	raw   json.RawMessage
}

const maxWindowBytes = 8 << 20

func newPeer(token string) *peer {
	p := &peer{
		client: &http.Client{
			Timeout:       5 * time.Second,
			Transport:     &http.Transport{MaxConnsPerHost: 2, MaxIdleConnsPerHost: 2, IdleConnTimeout: 25 * time.Second, MaxResponseHeaderBytes: 8192},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		endpoint: "http://" + nodeAddress + nodePath,
		token:    token,
		windows:  make(map[string]*remoteWindow),
	}
	for k := range ranges {
		p.windows[k] = &remoteWindow{}
	}
	return p
}

func (p *peer) serve(w http.ResponseWriter, r *http.Request, key string, v window) {
	info, points := p.load(r.Context(), key, v)
	if info.Now == 0 {
		http.Error(w, "sg 暂时不可用", http.StatusServiceUnavailable)
		return
	}
	writeHistory(w, r, info, func(out io.Writer) {
		io.WriteString(out, "[")
		for i, point := range points {
			if i > 0 {
				io.WriteString(out, ",")
			}
			if _, err := out.Write(point.raw); err != nil {
				return
			}
		}
		io.WriteString(out, "]")
	})
}

// Coalesce readers of the same range. No polling in the background. A failed
// request leaves the original timestamp and data intact, marked offline.
// Never hold the local database/cache lock while waiting for the tunnel.
func (p *peer) load(ctx context.Context, key string, v window) (summary, []remotePoint) {
	c := p.windows[key]
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Now().Before(c.next) || ctx.Err() != nil {
		return c.info, c.points
	}
	var since int64
	if c.info.Latest.T > 0 && c.info.Latest.T <= c.info.Now {
		since = c.info.Latest.T / v.step * v.step
	}
	info, points, err := p.fetch(ctx, key, v, since, c.points)
	if err != nil {
		if ctx.Err() == nil {
			c.info.Offline = true
			c.next = time.Now().Add(3 * time.Second)
		}
	} else {
		c.info, c.points = info, points
		c.next = time.Now().Add(3 * time.Second)
	}
	return c.info, c.points
}

func (p *peer) fetch(ctx context.Context, key string, v window, since int64, prior []remotePoint) (summary, []remotePoint, error) {
	q := url.Values{"range": {key}}
	if since > 0 {
		q.Set("since", strconv.FormatInt(since, 10))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.endpoint+"?"+q.Encode(), nil)
	if err != nil {
		return summary{}, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+p.token)
	res, err := p.client.Do(req)
	if err != nil {
		return summary{}, nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return summary{}, nil, fmt.Errorf("node HTTP %d", res.StatusCode)
	}
	// net/http transparently decompresses gzip. Bound the inflated size.
	data, err := io.ReadAll(io.LimitReader(res.Body, maxWindowBytes+1))
	if err != nil || len(data) > maxWindowBytes {
		return summary{}, nil, errors.New("bad node response size")
	}
	var reply struct {
		summary
		Points []json.RawMessage `json:"points"`
	}
	if err = json.Unmarshal(data, &reply); err != nil {
		return summary{}, nil, err
	}
	info := reply.summary
	now := time.Now().Unix()
	if info.ID != "sg" || !info.ReadOnly || info.Offline || info.Step != v.step || info.CPUs < 1 ||
		info.Now < now-120 || info.Now > now+120 || info.Now < since || reply.Points == nil ||
		int64(len(reply.Points)) > v.duration/v.step+1 {
		return summary{}, nil, errors.New("invalid node window")
	}
	info.Nodes = []string{"mira", "sg"}
	info.Node, info.Kernel = "Linux", ""
	points, err := mergePoints(v, info.Now, since, prior, reply.Points)
	return info, points, err
}

// Keep complete buckets only. The previous last bucket can gain samples or
// become empty, so replace the entire tail, never append a duplicate point.
// Allocate a new slice: concurrent browser responses may still use the old one.
func mergePoints(v window, now, since int64, prior []remotePoint, delta []json.RawMessage) ([]remotePoint, error) {
	start := v.start(now)
	out := make([]remotePoint, 0, v.duration/v.step+1)
	size := 0
	for _, p := range prior {
		if p.stamp >= start && p.stamp < since {
			out = append(out, p)
			size += len(p.raw)
		}
	}
	next := max(start, since)
	for _, raw := range delta {
		var item struct {
			T       int64           `json:"t"`
			Metrics json.RawMessage `json:"m"`
		}
		size += len(raw)
		if json.Unmarshal(raw, &item) != nil || item.T < next || item.T > now || item.T%v.step != 0 ||
			len(item.Metrics) == 0 || item.Metrics[0] != '{' || size > maxWindowBytes {
			return nil, errors.New("invalid node sample")
		}
		out = append(out, remotePoint{item.T, raw})
		next = item.T + v.step
	}
	return out, nil
}
