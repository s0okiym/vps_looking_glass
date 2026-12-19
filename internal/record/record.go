// Package record defines the data crossing the unprivileged boundary.
// Timestamps are Unix seconds, durations in the UI are milliseconds.
package record

import (
	"math"
	"strings"
)

type Point struct {
	T    int64               `json:"t"`
	M    map[string]float64  `json:"m"`
	H    map[string][]uint64 `json:"h"`
	Unit string              `json:"unit,omitempty"`
}

var LimitsUS = [...]uint64{10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 10000, 25000, 50000, 100000, 250000, 500000, 1000000}

func New(t int64) Point {
	return Point{T: t, M: make(map[string]float64), H: make(map[string][]uint64)}
}

func (p Point) AddHistogram(k string, h []uint64) {
	if len(h) != len(LimitsUS)+1 {
		return
	}
	if p.H[k] == nil {
		p.H[k] = make([]uint64, len(h))
	}
	for i, n := range h {
		p.H[k][i] += n
	}
}

// Percentiles are bucket upper bounds. The unbounded last bucket has
// no finite upper limit, so we expose its count instead of guessing.
func (p Point) Summarize() {
	for name, h := range p.H {
		if len(h) != len(LimitsUS)+1 {
			continue
		}
		var total uint64
		for _, n := range h {
			total += n
		}
		p.M[name+".count"] = float64(total)
		p.M[name+".overflow"] = float64(h[len(h)-1])
		if total == 0 {
			continue
		}
		for suffix, percent := range map[string]uint64{".p50": 50, ".p95": 95} {
			var acc uint64
			for i, us := range LimitsUS {
				acc += h[i]
				if acc*100 >= percent*total {
					p.M[name+suffix] = float64(us) / 1000
					break
				}
			}
		}
	}
}

// Bucket combines gauges/rates by observation duration, counters by sum,
// probe flags by maximum and histograms by adding non-cumulative bins.
type Bucket struct {
	point   Point
	weights map[string]float64
}

func (b *Bucket) Add(p Point, bucket int64) {
	if b.weights == nil {
		b.point = New(bucket)
		b.weights = map[string]float64{}
	}
	dst := b.point.M
	if p.Unit != "" {
		if b.point.Unit == "" {
			b.point.Unit = p.Unit
		} else if b.point.Unit != p.Unit {
			b.point.Unit = "multiple"
		}
	}
	for name, h := range p.H {
		b.point.AddHistogram(name, h)
	}
	for name, v := range p.M {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		if strings.HasPrefix(name, "sched.") || strings.HasPrefix(name, "block.") {
			// Discard derived statistics. Recompute from the merged bins.
			if strings.Count(name, ".") == 1 {
				dst[name] += v
			}
			continue
		}
		if strings.HasPrefix(name, "probe.") {
			dst[name] = max(dst[name], v)
			continue
		}
		weight := 1.0
		if p.M["interval"] > 0 {
			weight = p.M["interval"]
		}
		if name == "interval" {
			dst[name] += v
			continue
		}
		dst[name] += weight * v
		b.weights[name] += weight
	}
}

func (b *Bucket) Finish() Point {
	for k, w := range b.weights {
		b.point.M[k] /= w
	}
	b.point.Summarize()
	p := b.point
	*b = Bucket{}
	return p
}
