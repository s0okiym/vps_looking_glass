package metrics

import (
	"math"
	"os"
	"strconv"
	"strings"
)

func (s sample) cpu(text string) {
	lines := strings.Split(text, "\n")
	num := 0
	for _, line := range lines {
		if len(line) > 3 && strings.HasPrefix(line, "cpu") && line[3] >= '0' && line[3] <= '9' {
			num++
		}
	}
	if num > 0 {
		s.out["cpu.cores"] = float64(num)
	}
	f := strings.Fields(lines[0])
	if len(f) < 9 || f[0] != "cpu" {
		return
	}
	// Guest time is already counted in user and nice. Do not count it twice.
	var ticks [8]float64
	valid := true
	total := 0.0
	for i := range ticks {
		n, ok := uintField(f[i+1])
		if !ok {
			return
		}
		diff, ok := s.delta("cpu."+strconv.Itoa(i), n)
		valid = valid && ok
		ticks[i] = diff
		total += diff
	}
	if !valid || total == 0 {
		return
	}
	user, system := ticks[0]+ticks[1], ticks[2]+ticks[5]+ticks[6]
	s.out["cpu.user"] = percent(user, total)
	s.out["cpu.system"] = percent(system, total)
	s.out["cpu.busy"] = percent(user+system, total)
	s.out["cpu.iowait"] = percent(ticks[4], total)
	s.out["cpu.steal"] = percent(ticks[7], total)
}

func (s sample) load(text string) {
	f := strings.Fields(text)
	if len(f) < 3 {
		return
	}
	for i, period := range []string{"1", "5", "15"} {
		value, err := strconv.ParseFloat(f[i], 64)
		if err == nil && value >= 0 && !math.IsInf(value, 0) {
			s.out["load."+period] = value
		}
	}
}

func (s sample) memory(meminfo, vmstat string) {
	mem := fields(meminfo)
	total, hasTotal := mem["MemTotal"]
	avail, hasAvail := mem["MemAvailable"]
	if hasTotal && hasAvail && total > 0 && avail <= total {
		s.out["mem.total"] = float64(total) * 1024
		s.out["mem.available"] = float64(avail) * 1024
		s.out["mem.used"] = float64(total-avail) * 1024
		s.out["mem.used_pct"] = percent(float64(total-avail), float64(total))
	}
	swap, hasSwap := mem["SwapTotal"]
	free, hasFree := mem["SwapFree"]
	if hasSwap && hasFree && free <= swap {
		s.out["mem.swap_total"] = float64(swap) * 1024
		s.out["mem.swap_used"] = float64(swap-free) * 1024
	}
	vm := fields(vmstat)
	for k, label := range map[string]string{"pswpin": "swap_in_bps", "pswpout": "swap_out_bps", "pgmajfault": "majfault_ps"} {
		if n, ok := vm[k]; ok {
			factor := 1
			if k != "pgmajfault" {
				factor = os.Getpagesize()
			}
			s.rate("mem."+label, "", n, float64(factor))
		}
	}
}

func (s sample) pressures(dir, prefix, source string) {
	for _, resource := range []string{"cpu", "io", "memory"} {
		path := dir + "/" + resource
		if source != "" {
			path += ".pressure"
		}
		s.pressure(readText(path), prefix+resource, source, resource == "cpu")
	}
}

// PSI's total is cumulative stall time in microseconds. The kernel's avg10
// would smear a five-second spike across several samples.
func (s sample) pressure(text, prefix, source string, cpu bool) {
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || (f[0] != "some" && (cpu || f[0] != "full")) {
			continue
		}
		key := prefix + "_" + f[0]
		for _, v := range f[1:] {
			if n, found := strings.CutPrefix(v, "total="); found {
				if us, ok := uintField(n); ok {
					if d, ok := s.delta(source+key, us); ok {
						s.out[key] = percent(d, s.seconds*1e6)
					}
				}
				break
			}
		}
	}
}
