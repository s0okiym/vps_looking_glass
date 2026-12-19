package panel

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/s0okiym/vps_looking_glass/internal/agent"
	"github.com/s0okiym/vps_looking_glass/internal/record"
	"github.com/s0okiym/vps_looking_glass/internal/store"
)

type alert struct {
	T       int64  `json:"t"`
	Level   string `json:"level"`
	Message string `json:"message"`
	unit    string // formatted only after selecting the viewer's access level
}

type feed struct {
	mu        sync.RWMutex
	last      record.Point
	notices   []alert
	faults    map[string]bool
	since     map[string]int64
	edgeLimit float64
}

func (f *feed) update(p record.Point, writeErr error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.faults == nil {
		f.faults = make(map[string]bool)
		f.since = make(map[string]int64)
	}
	add := func(level, msg string) { f.notices = append(f.notices, alert{T: p.T, Level: level, Message: msg}) }
	diagnostic := func(msg, unit string) {
		f.notices = append(f.notices, alert{T: p.T, Level: "info", Message: msg, unit: unit})
	}
	check := func(name string, bad bool, delay int64, msg string) {
		if bad {
			if _, found := f.since[name]; !found {
				f.since[name] = p.T
			}
			if p.T-f.since[name] < delay {
				return
			}
			if !f.faults[name] {
				add("warn", msg)
			}
		} else {
			if f.faults[name] {
				add("info", name+"已恢复")
			}
			delete(f.since, name)
		}
		f.faults[name] = bad
	}
	if p.T-f.last.T > 15 && f.last.T != 0 {
		add("warn", "采样发生中断，时间轴保留缺口")
		f.since = make(map[string]int64)
	}
	for mode, label := range map[string]string{"sched": "调度诊断", "block": "磁盘诊断"} {
		key := "probe." + mode
		if p.M[key] > 0 && f.last.M[key] == 0 {
			diagnostic(label+"开始", p.Unit)
		}
		if p.M[key] == 0 && f.last.M[key] > 0 {
			diagnostic(label+"结束", f.last.Unit)
		}
	}
	check("历史写入", writeErr != nil, 0, "历史写入失败，当前仅显示实时数据")
	check("网络探针", p.M["probe.net"] == 0, 0, "内核网络探针不可用，保留主机基础指标")
	check("主机 CPU 压力", p.M["psi.cpu_some"] > 30, 30, "CPU 等待压力持续高于 30%，建议检查服务调度")
	check("磁盘等待", p.M["psi.io_some"] > 20, 30, "I/O 等待压力持续高于 20%")
	check("可用内存", p.M["mem.used_pct"] > 92, 30, "内存使用率持续高于 92%")
	// Absolute guardrail while learning. Adapt upwards for consistently
	// high-latency paths after 24 hours of sufficiently complete samples.
	check("公网重传", p.M["net.edge.retrans"] >= 5 && p.M["rtt.edge.p95_ms"] > max(350, f.edgeLimit), 30, "公网重传和 RTT 同时升高，请对照连接数及客户端测量")
	if len(f.notices) > 64 {
		f.notices = f.notices[len(f.notices)-64:]
	}
	f.last = p
}

func (f *feed) snapshot(now int64) (record.Point, []alert) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	a := []alert{}
	if f.last.T == 0 || now-f.last.T > 15 {
		a = append(a, alert{T: now, Level: "warn", Message: "暂无新采样，请检查采集服务"})
	}
	for i := len(f.notices) - 1; i >= 0; i-- {
		a = append(a, f.notices[i])
	}
	return f.last, a
}

// The socket lives inside the web service's private RuntimeDirectory.
// Only the two service identities belong to its write group.
func listen() (*net.UnixConn, error) {
	if err := os.Remove(agent.Ingest); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	c, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: agent.Ingest, Net: "unixgram"})
	if err != nil {
		return nil, err
	}
	if err = os.Chmod(agent.Ingest, 0620); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func (f *feed) receive(ctx context.Context, c *net.UnixConn, db *store.DB) error {
	buf := make([]byte, 64<<10)
	var warned bool
	var period int64
	for {
		n, err := c.Read(buf)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("ingest: %w", err)
		}
		var p record.Point
		now := time.Now().Unix()
		if n == len(buf) || json.Unmarshal(buf[:n], &p) != nil || p.T < now-60 || p.T > now+5 || p.M == nil {
			continue
		}
		err = db.Append(p)
		if err != nil && !warned {
			log.Printf("history unavailable: %v", err)
		}
		warned = err != nil
		if err == nil && p.T/900 != period {
			period = p.T / 900
			end := period * 900
			if hist, readErr := db.History(end-86400, end-1, 900); readErr == nil {
				f.edgeLimit = rttLimit(hist)
			}
		}
		f.update(p, err)
	}
}

// rttLimit uses the median of 15-minute means of snapshot P95s. Samples
// are sparse on quiet machines, so only sufficiently populated bins qualify.
func rttLimit(points []record.Point) float64 {
	if len(points) < 96 {
		return 0
	}
	var values []float64
	for _, p := range points {
		if v, ok := p.M["rtt.edge.p95_ms"]; ok && p.M["interval"] >= 720 && p.M["rtt.edge.samples"] >= 1 {
			values = append(values, v)
		}
	}
	if len(values) < 72 {
		return 0
	}
	slices.Sort(values)
	return 1.5 * values[len(values)/2]
}
