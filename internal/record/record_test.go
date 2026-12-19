package record

import "testing"

func TestMerge(t *testing.T) {
	a, b := New(1), New(6)
	a.M["cpu.busy"] = 10
	a.M["interval"] = 5
	b.M["cpu.busy"] = 70
	b.M["interval"] = 1
	a.M["mem.used"] = 1
	h := make([]uint64, len(LimitsUS)+1)
	h[0] = 100
	a.AddHistogram("sched.wake", h)
	h[0] = 0
	h[8] = 2
	b.AddHistogram("sched.wake", h)
	a.Summarize()
	b.Summarize()
	var agg Bucket
	agg.Add(a, 1)
	agg.Add(b, 1)
	v := agg.Finish()
	if v.M["cpu.busy"] != 20 || v.M["mem.used"] != 1 || v.M["sched.wake.p95"] != 0.01 || v.M["sched.wake.count"] != 102 {
		t.Fatal(v)
	}
}
