package metrics

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func (s sample) space() {
	var stat syscall.Statfs_t
	if err := syscall.Statfs("/", &stat); err != nil || stat.Bsize <= 0 || stat.Blocks < stat.Bfree {
		return
	}
	block := float64(stat.Bsize)
	used := float64(stat.Blocks-stat.Bfree) * block
	available := float64(stat.Bavail) * block
	s.out["disk.total"] = float64(stat.Blocks) * block
	s.out["disk.used"] = used
	s.out["disk.available"] = available
	if used+available > 0 {
		s.out["disk.used_pct"] = percent(used, used+available)
	}
}

// Resolve the root mount's device through sysfs instead of guessing names.
// For a partition use its containing disk. For dm-crypt or LVM observe the
// mapped device itself and do not sum the queue a second time on its slaves.
func rootDevice() string {
	var stat syscall.Stat_t
	if err := syscall.Stat("/", &stat); err != nil {
		return ""
	}
	dev := uint64(stat.Dev)
	major := (dev>>8)&0xfff | (dev>>32)&0xfffff000
	minor := dev&0xff | (dev>>12)&0xffffff00
	return diskDevice(fmt.Sprintf("/sys/dev/block/%d:%d", major, minor))
}

func diskDevice(link string) string {
	path, err := filepath.EvalSymlinks(link)
	if err != nil {
		return ""
	}
	if _, err := os.Stat(filepath.Join(path, "partition")); err == nil {
		path = filepath.Dir(path)
	}
	return filepath.Base(path)
}

func (s sample) disk(text, device string) {
	// All sector counters in /proc/diskstats count 512-byte sectors.
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 14 || f[2] != device {
			continue
		}
		source := "disk." + f[0] + ":" + f[1] + ":" + device + "."
		var count [7]uint64
		for i, j := range []int{3, 5, 6, 7, 9, 10, 12} {
			value, ok := uintField(f[j])
			if !ok {
				return
			}
			count[i] = value
		}
		s.rate("disk.read_bps", source, count[1], 512)
		s.rate("disk.write_bps", source, count[4], 512)
		if d, ok := s.delta(source+"busy", count[6]); ok {
			s.out["disk.util"] = percent(d, s.seconds*1000)
		}
		var ops, ms float64
		complete := true
		for i, key := range []string{"read", "write"} {
			n, nOK := s.delta(source+key, count[3*i])
			t, tOK := s.delta(source+key+".ms", count[3*i+2])
			if nOK {
				s.out["disk."+key+"_iops"] = n / s.seconds
			}
			if !nOK || !tOK {
				complete = false
				continue
			}
			if n > 0 {
				s.out["disk."+key+"_ms"] = t / n
			}
			ops += n
			ms += t
		}
		if complete && ops > 0 {
			s.out["disk.await_ms"] = ms / ops
		}
		return
	}
}
