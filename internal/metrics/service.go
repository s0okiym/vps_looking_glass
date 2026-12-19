package metrics

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

func serviceUnits(profile string) map[string]string {
	units := map[string]string{
		"nginx":  "nginx",
		"xray":   "xray",
		"studio": "voice-design-studio",
		"ssh":    "ssh",
	}
	if profile == "sg" {
		// Ports 28100–28103 are reverse forwards here. The local sshd
		// cgroup also handles unrelated sessions and cannot identify them.
		units["docker"] = "docker"
		return units
	}
	units["tunnel"] = "mira-sg-tunnel"
	units["tts"] = "mira-tts"
	units["design"] = "mira-voicedesign"
	units["sfx"] = "mira-sfx"
	units["llm"] = "llama-qwen9b"
	return units
}

func serviceDir(unit string) string {
	return "/sys/fs/cgroup/system.slice/" + unit + ".service"
}

// The inode doubles as the cgroup v2 identity in INET_DIAG_CGROUP_ID.
// A restarted service must not inherit the previous group's counters.
func groupID(path string) uint64 {
	var st syscall.Stat_t
	if syscall.Stat(path, &st) != nil {
		return 0
	}
	return st.Ino
}

func (s sample) service(id, path string) {
	group := groupID(path)
	if group == 0 {
		return
	}
	source := strconv.FormatUint(group, 10) + "/"
	prefix := "svc." + id + "."
	for file, label := range map[string]string{"cpu.weight": "weight", "memory.current": "memory", "pids.current": "tasks"} {
		if n, ok := uintField(readText(path + "/" + file)); ok {
			s.out[prefix+label] = float64(n)
		}
	}
	cpu := fields(readText(path + "/cpu.stat"))
	if n, ok := cpu["usage_usec"]; ok {
		s.rate(prefix+"cpu", source, n, 100.0/1e6)
	}
	if n, ok := cpu["throttled_usec"]; ok {
		s.rate(prefix+"throttled_ms_ps", source, n, .001)
	}
	if n, ok := cpu["nr_throttled"]; ok {
		s.rate(prefix+"throttled_ps", source, n, 1)
	}
	if n, ok := fields(readText(path + "/memory.stat"))["pgmajfault"]; ok {
		s.rate(prefix+"majfault_ps", source, n, 1)
	}
	if n, ok := fields(readText(path + "/memory.events"))["oom"]; ok {
		s.rate(prefix+"oom_ps", source, n, 1)
	}
	s.pressures(path, prefix, source)
	s.serviceIO(path, prefix, source)
}

func (s sample) serviceIO(path, prefix, source string) {
	raw, err := os.ReadFile(path + "/io.stat")
	if err != nil {
		s.processIO(path, prefix, source)
		return
	}
	var totalRead, totalWritten uint64
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		var read, write bool
		for _, kv := range f[1:] {
			k, v, _ := strings.Cut(kv, "=")
			n, ok := uintField(v)
			switch k {
			case "rbytes":
				read = ok
				totalRead += n
			case "wbytes":
				write = ok
				totalWritten += n
			}
		}
		if !read || !write {
			return
		}
	}
	s.rate(prefix+"read_bps", source, totalRead, 1)
	s.rate(prefix+"write_bps", source, totalWritten, 1)
}

// On a host without the cgroup io controller, ask only for byte counters
// from direct service processes. If one process is inaccessible, omit both
// rates. Cap the work and track start time so PID reuse cannot inflate rates.
func (s sample) processIO(path, prefix, source string) {
	pids := strings.Fields(readText(path + "/cgroup.procs"))
	if len(pids) == 0 || len(pids) > 128 {
		return
	}
	var read, written float64
	complete := true
	for _, pid := range pids {
		if _, ok := uintField(pid); !ok {
			return
		}
		proc := "/proc/" + pid + "/"
		stat := readText(proc + "stat")
		commEnd := strings.LastIndexByte(stat, ')')
		f := strings.Fields(stat[commEnd+1:])
		if commEnd < 0 || len(f) <= 19 {
			return
		}
		// Field 22, after "(comm)" and PID.
		identity := source + pid + "/" + f[19] + "/"
		io := fields(readText(proc + "io"))
		r, rok := io["read_bytes"]
		w, wok := io["write_bytes"]
		if !rok || !wok {
			return
		}
		dr, rok := s.delta(identity+"read", r)
		dw, wok := s.delta(identity+"write", w)
		complete = complete && rok && wok
		read += dr
		written += dw
	}
	if complete {
		s.out[prefix+"read_bps"] = read / s.seconds
		s.out[prefix+"write_bps"] = written / s.seconds
	}
}
