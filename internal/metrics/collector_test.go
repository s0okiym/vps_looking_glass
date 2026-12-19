package metrics

import (
	"maps"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestServiceProfiles(t *testing.T) {
	mira := map[string]string{
		"nginx": "nginx", "xray": "xray", "studio": "voice-design-studio", "ssh": "ssh",
		"tunnel": "mira-sg-tunnel", "tts": "mira-tts", "design": "mira-voicedesign",
		"sfx": "mira-sfx", "llm": "llama-qwen9b",
	}
	sg := map[string]string{
		"nginx": "nginx", "xray": "xray", "studio": "voice-design-studio", "ssh": "ssh",
		"docker": "docker",
	}
	for _, profile := range []string{"", "mira"} {
		t.Setenv("VLG_PROFILE", profile)
		c := New()
		if !maps.Equal(c.services, mira) || !c.TracksTunnel() {
			t.Errorf("profile %q has services %v", profile, c.services)
		}
	}
	t.Setenv("VLG_PROFILE", "sg")
	c := New()
	t.Setenv("VLG_PROFILE", "mira") // profile stays fixed for this collector
	if !maps.Equal(c.services, sg) || c.TracksTunnel() || c.tunnelID() != 0 || c.TunnelPort() != 0 {
		t.Errorf("sg has services %v", c.services)
	}
}

func expect(t *testing.T, values map[string]float64, want map[string]float64) {
	t.Helper()
	for key, value := range want {
		if got, ok := values[key]; !ok || math.IsNaN(got) || math.Abs(got-value) > 1e-8 {
			t.Errorf("%s = %v (present %t), want %v", key, got, ok, value)
		}
	}
}

func notSet(t *testing.T, values map[string]float64, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if got, ok := values[key]; ok {
			t.Errorf("%s = %v, want omitted", key, got)
		}
	}
}

func TestRateResetsAndMissingSources(t *testing.T) {
	c := New()
	type point struct {
		hasCounter, hasValue bool
		n                    uint64
		want                 float64
	}
	timeline := []point{
		{true, false, 1000, 0},
		{true, true, 1020, 4},
		{true, false, 1, 0},
		{true, true, 1, 0},
		{false, false, 0, 0},
		{true, false, 100, 0},
		{true, true, 105, 1},
	}
	for i, p := range timeline {
		s := c.begin(time.Unix(int64(5*i), 0))
		if p.hasCounter {
			s.rate("events", "", p.n, 1)
		}
		got, ok := s.out["events"]
		if ok != p.hasValue || got != p.want {
			t.Errorf("sample %d got %v, %v", i, got, ok)
		}
	}
}

func TestHostMetrics(t *testing.T) {
	c := New()
	s := c.begin(time.Unix(1, 0))
	s.cpu("cpu 10 5 1 4 2 0 0 0 3 2\ncpu0\ncpu1\n")
	s.memory("", "pswpin 1\npswpout 2\npgmajfault 1")
	s.pressure("some avg10=9.9 total=1000", "psi.cpu", "", true)
	s.pressure("full avg10=0 total=100", "psi.memory", "", false)
	notSet(t, s.out, "cpu.busy", "mem.swap_in_bps", "psi.cpu_some")
	s = c.begin(time.Unix(3, 0))
	s.cpu("cpu 20 10 11 54 7 3 2 15 9 2\ncpu0\ncpu1\n")
	s.memory("MemTotal: 20 kB\nMemAvailable: 4 kB\nSwapTotal: 1024 kB\nSwapFree: 512 kB\n", "pswpin 3\npswpout 8\npgmajfault 4")
	s.pressure("some avg10=0.0 total=501000\nfull avg10=2 total=120", "psi.cpu", "", true)
	s.pressure("full avg10=0 total=20100", "psi.memory", "", false)
	s.load("0.12 0.26 0.46 2/500 999")
	page := float64(os.Getpagesize())
	expect(t, s.out, map[string]float64{
		"cpu.cores": 2, "cpu.busy": 30, "cpu.user": 15, "cpu.system": 15, "cpu.steal": 15, "cpu.iowait": 5,
		"mem.total": 20480, "mem.used_pct": 80, "mem.used": 16384, "mem.swap_used": 524288,
		"mem.swap_in_bps": page, "mem.swap_out_bps": 3 * page, "mem.majfault_ps": 1.5,
		"psi.cpu_some": 25, "psi.memory_full": 1, "load.1": .12, "load.5": .26, "load.15": .46,
	})
	notSet(t, s.out, "psi.cpu_full")
}

func TestDiskRatesAndNoSpuriousLatency(t *testing.T) {
	c := New()
	const data = "8 0 vda 12 0 40 104 18 0 56 216 0 800 1000\n8 1 vda1 900 0 900 500 1 2 3 4 0 50 0"
	s := c.begin(time.Unix(0, 0))
	s.disk("8 0 vda 8 0 32 100 10 0 40 200 1 300 800", "vda")
	s = c.begin(time.Unix(2, 0))
	s.disk(data, "vda")
	expect(t, s.out, map[string]float64{
		"disk.read_bps": 2048, "disk.write_bps": 4096, "disk.read_iops": 2, "disk.write_iops": 4,
		"disk.read_ms": 1, "disk.write_ms": 2, "disk.await_ms": 20.0 / 12, "disk.util": 25,
	})
	s = c.begin(time.Unix(4, 0))
	s.disk(data, "vda")
	notSet(t, s.out, "disk.await_ms", "disk.read_ms", "disk.write_ms")
	expect(t, s.out, map[string]float64{"disk.read_bps": 0, "disk.write_iops": 0})
}

func TestRootPartitionUsesContainingDisk(t *testing.T) {
	dir := t.TempDir()
	partition := filepath.Join(dir, "block", "vda", "vda3")
	if err := os.MkdirAll(partition, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(partition, "partition"), []byte("3\n"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "254:3")
	if err := os.Symlink(partition, link); err != nil {
		t.Fatal(err)
	}
	if got := diskDevice(link); got != "vda" {
		t.Errorf("root disk = %q, want vda", got)
	}
}

func TestNetworkRates(t *testing.T) {
	c := New()
	nics := map[string]bool{"eth0": true}
	const tcp = "Tcp: RtoAlgorithm InSegs OutSegs CurrEstab RetransSegs OutRsts ActiveOpens PassiveOpens\n"
	const dev = " lo: 88888 1 0 0 0 0 0 0 0 0 0 0 0 0 0 0\n"
	s := c.begin(time.Unix(0, 0))
	s.network(dev+"eth0: 100 0 1 0 0 0 0 0 50 0 0 0 0 0 0 0", nics)
	s.tcp(tcp + "Tcp: 1 100 80 7 3 8 0 2")
	s = c.begin(time.Unix(5, 0))
	s.network(dev+"eth0: 350 0 6 10 0 0 0 0 200 0 5 2 0 0 0 0", nics)
	s.tcp(tcp + "Tcp: 1 200 200 4 5 11 3 5")
	expect(t, s.out, map[string]float64{
		"net.rx_bps": 50, "net.tx_bps": 30, "net.rx_err_ps": 1, "net.rx_drop_ps": 2, "net.tx_drop_ps": .4,
		"tcp.in_ps": 20, "tcp.out_ps": 24, "tcp.established": 4, "tcp.retrans_ps": .4, "tcp.resets_ps": .6,
	})
}

func TestService(t *testing.T) {
	dir := t.TempDir()
	write := func(file, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	c := New()
	s := c.begin(time.Unix(0, 0))
	write("memory.current", "10240")
	write("pids.current", "5")
	write("cpu.weight", "20")
	write("cpu.stat", "usage_usec 100\nthrottled_usec 20\nnr_throttled 1")
	write("io.stat", "8:0 wbytes=400 rbytes=200\n8:16 wbytes=200 rbytes=100")
	write("memory.stat", "pgfault 31\npgmajfault 1")
	write("memory.events", "oom 0")
	write("io.pressure", "full total=10000\n")
	s.service("tts", dir)
	s = c.begin(time.Unix(1, 0))
	write("cpu.stat", "usage_usec 1100100\nthrottled_usec 20020\nnr_throttled 3")
	write("io.stat", "8:0 wbytes=500 rbytes=250\n8:16 wbytes=300 rbytes=400")
	write("memory.stat", "pgfault 58\npgmajfault 11")
	write("memory.events", "oom 1")
	write("io.pressure", "full total=20000\n")
	s.service("tts", dir)
	expect(t, s.out, map[string]float64{
		"svc.tts.cpu": 110, "svc.tts.weight": 20, "svc.tts.memory": 10240, "svc.tts.tasks": 5,
		"svc.tts.io_full": 1, "svc.tts.majfault_ps": 10, "svc.tts.oom_ps": 1,
		"svc.tts.read_bps": 350, "svc.tts.write_bps": 200,
		"svc.tts.throttled_ps": 2, "svc.tts.throttled_ms_ps": 20,
	})
	notSet(t, s.out, "svc.tts.io_some", "svc.tts.memory_some")
}

func TestServiceRestart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ssh.service")
	c := New()
	read := func(i int64, usage string) map[string]float64 {
		t.Helper()
		if usage != "" {
			if err := os.MkdirAll(path, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(path, "cpu.stat"), []byte("usage_usec "+usage), 0600); err != nil {
				t.Fatal(err)
			}
		}
		s := c.begin(time.Unix(i, 0))
		s.service("ssh", path)
		return s.out
	}
	notSet(t, read(0, ""), "svc.ssh.cpu")
	notSet(t, read(1, "10"), "svc.ssh.cpu")
	expect(t, read(2, "500010"), map[string]float64{"svc.ssh.cpu": 50})
	// Keep the old inode allocated. A faster replacement can already have
	// higher counters than the old service by the next observation.
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	notSet(t, read(3, "900000"), "svc.ssh.cpu")
	expect(t, read(4, "1200000"), map[string]float64{"svc.ssh.cpu": 30})
}

func TestLive(t *testing.T) {
	if os.Getenv("VLG_LIVE") != "1" {
		t.Skip("requires a live Linux host")
	}
	c := New()
	c.Sample()
	time.Sleep(500 * time.Millisecond)
	start := time.Now()
	m := c.Sample()
	t.Logf("%d keys in %v, root disk %q, has tunnel %t", len(m), time.Since(start), rootDevice(), c.TunnelPort() > 0)
	for _, k := range []string{"cpu.busy", "load.1", "mem.used_pct", "net.rx_bps", "tcp.established", "rtt.edge.count", "rtt.edge.p50_ms", "rtt.tunnel.count", "rtt.tunnel.p50_ms", "svc.tts.cpu", "svc.tts.read_bps", "disk.util", "disk.used_pct"} {
		v, ok := m[k]
		t.Logf("%s = %v (%v)", k, v, ok)
	}
	for _, k := range []string{"cpu.busy", "mem.total", "disk.used_pct", "tcp.established", "rtt.edge.count"} {
		if _, ok := m[k]; !ok {
			t.Errorf("missing %s", k)
		}
	}
}
