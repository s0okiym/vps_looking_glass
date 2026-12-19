// Package metrics collects host, service and TCP snapshots from Linux.
// It never loads probes, changes kernel settings or records socket addresses.
package metrics

import (
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

// Collector holds the node's service profile and last counters.
// Use one collector per serial sampler.
type Collector struct {
	at       time.Time
	counters map[string]uint64
	services map[string]string
}

// New selects the node profile once for both service and socket sampling.
func New() *Collector {
	return &Collector{services: serviceUnits(os.Getenv("VLG_PROFILE"))}
}

// Sample returns fresh values only. An unavailable source is not equivalent to
// a measured zero. Rates need two consecutive samples of the same source.
func (c *Collector) Sample() map[string]float64 {
	s := c.begin(time.Now())
	s.cpu(readText("/proc/stat"))
	s.load(readText("/proc/loadavg"))
	s.memory(readText("/proc/meminfo"), readText("/proc/vmstat"))
	s.pressures("/proc/pressure", "psi.", "")
	s.space()
	if device := rootDevice(); device != "" {
		s.disk(readText("/proc/diskstats"), device)
	}
	s.network(readText("/proc/net/dev"), uplinks())
	s.tcp(readText("/proc/net/snmp"))
	for id, unit := range c.services {
		s.service(id, serviceDir(unit))
	}
	if data, err := sockets(c.tunnelID()); err == nil {
		data.export(s.out)
	}
	return s.out
}

type sample struct {
	out       map[string]float64
	now, prev map[string]uint64
	seconds   float64
}

func (c *Collector) begin(at time.Time) sample {
	s := sample{
		out: make(map[string]float64, 224), now: make(map[string]uint64, 160),
		prev: c.counters, seconds: at.Sub(c.at).Seconds(),
	}
	c.at, c.counters = at, s.now
	return s
}

func (s sample) delta(key string, value uint64) (float64, bool) {
	s.now[key] = value
	old, ok := s.prev[key]
	if !ok || value < old || s.seconds <= 0 {
		return 0, false
	}
	return float64(value - old), true
}

func (s sample) rate(key, source string, value uint64, factor float64) {
	if d, ok := s.delta(source+key, value); ok {
		s.out[key] = factor * d / s.seconds
	}
}

func readText(file string) string {
	// All source files are bounded kernel statistics or cgroup metadata.
	// An I/O error invalidates this source only.
	data, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	return string(data)
}

func uintField(text string) (uint64, bool) {
	n, err := strconv.ParseUint(strings.TrimSpace(text), 10, 64)
	return n, err == nil
}

// Kernel files such as cpu.stat, vmstat and meminfo start each line with
// a key and an integer. Retain the native units until a specific key is read.
func fields(text string) map[string]uint64 {
	values := make(map[string]uint64)
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		if n, ok := uintField(f[1]); ok {
			values[strings.TrimSuffix(f[0], ":")] = n
		}
	}
	return values
}

func percent(part, total float64) float64 {
	return math.Min(100, 100*part/total)
}
