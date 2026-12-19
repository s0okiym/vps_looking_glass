package agent

import (
	"encoding/json"
	"github.com/s0okiym/vps_looking_glass/internal/record"
	"testing"
	"time"
)

func TestLocalRequest(t *testing.T) {
	for _, cmd := range []string{"sched", "block extra", "sched ../other.service", "sched a/b.service", "net", "sched .service"} {
		if _, _, err := parseCommand(cmd); err == nil {
			t.Errorf("accepted %q", cmd)
		}
	}
	if args, unit, err := parseCommand("block"); err != nil || len(args) != 1 || unit != "" {
		t.Fatal(args, unit, err)
	}
}

func TestBatch(t *testing.T) {
	b := batch{p: record.New(0)}
	for _, n := range []string{"2", "6"} {
		b.add(event{mode: "net", data: map[string]json.RawMessage{"edge.retrans": []byte(n)}})
	}
	b.add(event{mode: "sched", unit: "test.service", data: map[string]json.RawMessage{
		"wake": []byte("[1,2,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]"), "misses": []byte("8"),
	}})
	p := b.finish(time.Now(), 2, map[string]float64{"net.rx_bps": 4096}, true)
	if p.Unit != "test.service" || p.M["net.edge.retrans"] != 4 || p.M["net.rx_bps"] != 4096 || p.M["sched.wake.p95"] != 0.025 || p.M["sched.misses"] != 8 || p.M["probe.net"] != 1 {
		t.Fatal(p)
	}
	next := b.finish(time.Now(), 5, nil, false)
	if _, ok := next.M["net.edge.retrans"]; ok || next.M["probe.net"] != 0 || next.Unit != "" || len(next.H) != 0 {
		t.Fatal(next)
	}
}
