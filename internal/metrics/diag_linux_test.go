package metrics

import (
	"encoding/binary"
	"syscall"
	"testing"
)

func diagMsg(local, remote uint16, rtt uint32, cgroup uint64) []byte {
	const infoSize = tcpRTTOffset + 4
	var b [diagMessageSize + 4 + infoSize + 12]byte
	b[0], b[1] = syscall.AF_INET, tcpEstablished
	binary.BigEndian.PutUint16(b[4:], local)
	binary.BigEndian.PutUint16(b[6:], remote)
	// Addresses are placeholders. The socket attribute framing and field
	// offsets correspond to the inet_diag_msg and tcp_info kernel ABI.
	b[8], b[24] = 192, 203
	info := b[diagMessageSize:]
	native.PutUint16(info, 4+infoSize)
	native.PutUint16(info[2:], inetDiagInfo)
	native.PutUint32(info[4+tcpRTTOffset:], rtt)
	cg := info[4+infoSize:]
	native.PutUint16(cg, 12)
	native.PutUint16(cg[2:], inetDiagCgroupID)
	native.PutUint64(cg[4:], cgroup)
	return b[:]
}

func TestTCPGroupAndPercentiles(t *testing.T) {
	s := newSnapshot(22)
	for _, rtt := range []uint32{300, 0, 500, 125, 1080} {
		if err := s.observe(diagMsg(443, 5678, rtt, 45)); err != nil {
			t.Fatal(err)
		}
	}
	for _, tg := range []struct {
		local, remote uint16
		group         uint64
	}{
		{30100, 22, 22}, {8443, 30000, 111}, {30001, 443, 55}, {28103, 40000, 10},
	} {
		if err := s.observe(diagMsg(tg.local, tg.remote, 23201, tg.group)); err != nil {
			t.Fatal(err)
		}
	}
	if s.tunnelPort != 30100 {
		t.Fatalf("unmatched SSH tunnel, port %d", s.tunnelPort)
	}
	m := map[string]float64{}
	s.export(m)
	expect(t, m, map[string]float64{
		"rtt.edge.count": 5, "rtt.edge.samples": 4, "rtt.edge.p50_ms": .3, "rtt.edge.p95_ms": 1.08,
		"rtt.stream.count": 1, "rtt.tunnel.p50_ms": 23.201, "rtt.other.count": 1, "rtt.llm.count": 1,
		"rtt.tts.count": 0, "rtt.tts.samples": 0,
	})
	notSet(t, m, "rtt.tts.p95_ms")
	if err := s.observe(diagMsg(30101, 22, 5000, 22)); err != nil {
		t.Fatal(err)
	}
	if s.tunnelPort >= 0 {
		t.Errorf("ambiguous tunnel must not be used, got %d", s.tunnelPort)
	}
}

func TestLoopbackConnectionsCountOnce(t *testing.T) {
	for _, tc := range []struct {
		family byte
		addr   []byte
	}{
		{syscall.AF_INET, []byte{127, 0, 0, 1}},
		{syscall.AF_INET6, []byte{15: 1}},
		{syscall.AF_INET6, []byte{10: 255, 11: 255, 12: 127, 15: 1}},
	} {
		s := newSnapshot(22)
		for _, ports := range [][2]uint16{{46500, 28100}, {28100, 46500}, {11111, 5555}, {5555, 11111}} {
			b := diagMsg(ports[0], ports[1], 230, 22)
			b[0] = tc.family
			copy(b[8:24], tc.addr)
			copy(b[24:40], tc.addr)
			if err := s.observe(b); err != nil {
				t.Fatal(err)
			}
		}
		m := map[string]float64{}
		s.export(m)
		expect(t, m, map[string]float64{"rtt.tts.count": 1, "rtt.other.count": 1, "rtt.tunnel.count": 0})
	}
}

func TestSGForwardedListenersAndSSH(t *testing.T) {
	t.Setenv("VLG_PROFILE", "sg")
	s := newSnapshot(New().tunnelID())
	const sshd = 420
	if err := s.observe(diagMsg(22, 40001, 45000, sshd)); err != nil {
		t.Fatal(err)
	}
	want := map[string]float64{"rtt.other.count": 1}
	for i, group := range []string{"tts", "design", "sfx", "llm"} {
		port := uint16(28100 + i)
		for _, pair := range [][2]uint16{{port, 46500}, {46500, port}} {
			b := diagMsg(pair[0], pair[1], 120, sshd)
			b[8], b[24] = 127, 127
			if err := s.observe(b); err != nil {
				t.Fatal(err)
			}
		}
		want["rtt."+group+".count"] = 1
		want["rtt."+group+".p50_ms"] = .12
	}
	out := map[string]float64{}
	s.export(out)
	expect(t, out, want)
	notSet(t, out, "rtt.tunnel.count", "rtt.tunnel.samples", "rtt.tunnel.p50_ms")
	if s.tunnelPort != 0 {
		t.Errorf("misclassified sshd port %d as dedicated tunnel", s.tunnelPort)
	}
}

func TestTruncatedDiag(t *testing.T) {
	b := diagMsg(443, 1234, 100, 1)
	s := newSnapshot(0)
	for _, bad := range [][]byte{nil, b[:40], b[:71], b[:73], b[:80], b[:len(b)-1], append(b[:diagMessageSize:diagMessageSize], 0, 0, 0, 0)} {
		if err := s.observe(bad); err == nil {
			t.Errorf("accepted malformed %d-byte diag", len(bad))
		}
	}
	if s.groups["edge"].count != 0 {
		t.Error("counted corrupt samples")
	}
}
