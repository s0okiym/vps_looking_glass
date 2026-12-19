package metrics

import (
	"os"
	"strings"
)

// A NIC on a virtual PCI bus is the guest's physical interface. Counting
// software tunnels as well would double most forwarded bytes.
func uplinks() map[string]bool {
	nics := map[string]bool{}
	entries, _ := os.ReadDir("/sys/class/net")
	for _, e := range entries {
		if _, err := os.Stat("/sys/class/net/" + e.Name() + "/device"); err == nil {
			nics[e.Name()] = true
		}
	}
	if len(nics) > 0 {
		return nics
	}
	for _, line := range strings.Split(readText("/proc/net/route"), "\n") {
		f := strings.Fields(line)
		if len(f) >= 8 && f[0] != "lo" && f[1] == "00000000" && f[7] == "00000000" {
			nics[f[0]] = true
		}
	}
	return nics
}

func (s sample) network(text string, nics map[string]bool) {
	columns := map[int]string{
		0: "rx_bps", 2: "rx_err_ps", 3: "rx_drop_ps",
		8: "tx_bps", 10: "tx_err_ps", 11: "tx_drop_ps",
	}
	sums := map[string]float64{}
	for _, line := range strings.Split(text, "\n") {
		iface, values, ok := strings.Cut(line, ":")
		iface = strings.TrimSpace(iface)
		if !ok || !nics[iface] {
			continue
		}
		f := strings.Fields(values)
		if len(f) < 16 {
			continue
		}
		for col, key := range columns {
			n, ok := uintField(f[col])
			if !ok {
				continue
			}
			if d, ok := s.delta(iface+"/"+key, n); ok {
				sums[key] += d / s.seconds
			}
		}
	}
	for key, val := range sums {
		s.out["net."+key] = val
	}
}

func (s sample) tcp(text string) {
	names := map[string]string{
		"InSegs": "in_ps", "OutSegs": "out_ps", "RetransSegs": "retrans_ps",
		"OutRsts": "resets_ps", "ActiveOpens": "active_ps", "PassiveOpens": "passive_ps",
	}
	var header []string
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(line, "Tcp:") {
			continue
		}
		f := strings.Fields(line)
		if header == nil {
			header = f
			continue
		}
		if len(f) != len(header) {
			return
		}
		for i, label := range header {
			n, ok := uintField(f[i])
			if !ok {
				continue
			}
			if label == "CurrEstab" {
				s.out["tcp.established"] = float64(n)
			}
			if key, ok := names[label]; ok {
				s.rate("tcp."+key, "", n, 1)
			}
		}
		return
	}
}
